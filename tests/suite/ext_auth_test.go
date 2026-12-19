package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
	"github.com/nginx/nginx-gateway-fabric/v2/tests/framework"
)

// The mock (tests/ext-auth-mock) runs as the auth server and the backend. Each request carries a
// unique token in its path; the auth verdict is chosen from words in the token (deny401, as-alice, ...).
var _ = Describe("ExternalAuth forwardBody", Ordered, Label("functional", "ext-auth"), func() {
	var (
		files = []string{
			"ext-auth/nginx-proxy.yaml",
			"ext-auth/apps.yaml",
			"ext-auth/gateway.yaml",
			"ext-auth/routes.yaml",
			"ext-auth/access-policy-routes.yaml",
			"ext-auth/access-policies.yaml",
		}

		namespace    string
		nginxPodName string
		baseURL      string
		httpsBaseURL string
		auth         extAuthMock
		backend      extAuthMock
	)

	BeforeAll(func() {
		namespace = fmt.Sprintf("ext-auth-%d", GinkgoParallelProcess())

		ns := &core.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name: namespace,
			},
		}
		Expect(resourceManager.Apply([]client.Object{ns})).To(Succeed())
		applySecret("ext-auth-tls", namespace, "ext-auth.example.com")
		Expect(resourceManager.ApplyFromFiles(files, namespace)).To(Succeed())
		Expect(resourceManager.WaitForAppsToBeReady(namespace)).To(Succeed())

		nginxPodNames, err := resourceManager.GetReadyNginxPodNames(
			namespace,
			timeoutConfig.GetStatusTimeout,
		)
		Expect(err).ToNot(HaveOccurred())
		Expect(nginxPodNames).To(HaveLen(1))

		nginxPodName = nginxPodNames[0]
		setUpPortForward(nginxPodName, namespace)

		port := helpers.BuildPortFwdPort(80, portFwdPort)
		baseURL = helpers.BuildPortFwdURL("http://ext-auth.example.com", port)
		httpsPort := helpers.BuildPortFwdPort(443, portFwdHTTPSPort)
		httpsBaseURL = helpers.BuildPortFwdURL("https://ext-auth.example.com", httpsPort)

		auth = extAuthMock{namespace: namespace, app: "ext-auth-server"}
		backend = extAuthMock{namespace: namespace, app: "ext-auth-backend"}
	})

	AfterAll(func() {
		framework.AddNginxLogsAndEventsToReport(resourceManager, namespace)
		cleanUpPortForward()

		Expect(resourceManager.DeleteNamespace(namespace)).To(Succeed())
	})

	// send issues a request and returns the status and headers; the body is not read.
	send := func(path, method string, body []byte, chunked bool, headers map[string]string) (int, http.Header, error) {
		req := framework.Request{
			URL:     baseURL + path,
			Address: address,
			Headers: headers,
			Timeout: timeoutConfig.RequestTimeout,
		}
		if method == http.MethodGet {
			resp, err := framework.Get(req)
			return resp.StatusCode, resp.Headers, err
		}

		var r io.Reader = bytes.NewReader(body)
		if chunked {
			// An unknown length makes the client use chunked transfer encoding.
			r = io.MultiReader(r)
		}
		req.Body = r
		resp, err := framework.Post(req)
		if err != nil {
			return 0, nil, err
		}
		defer resp.Body.Close()

		return resp.StatusCode, resp.Header, nil
	}

	// sendForwarded sends a request on the forwardBody rule and returns its token, path and body.
	sendForwarded := func(g Gomega, c extAuthBodyCase) (string, string, []byte) {
		body := extAuthRandomBytes(c.size)
		token := extAuthToken(c.name)
		path := "/fb/" + token + c.suffix

		status, _, err := send(path, c.method, body, c.chunked, nil)
		g.Expect(err).ToNot(HaveOccurred())
		g.Expect(status).To(Equal(http.StatusOK))

		return token, path, body
	}

	// expectForwarded checks the auth server and the backend each received the request's method,
	// body and URI, and returns the auth server's record.
	expectForwarded := func(g Gomega, c extAuthBodyCase, token, path string, body []byte) extAuthRecord {
		sum := sha256.Sum256(body)
		wantSHA := hex.EncodeToString(sum[:])

		authRec, err := auth.last(token)
		g.Expect(err).ToNot(HaveOccurred())
		g.Expect(authRec.Method).To(Equal(c.method))
		g.Expect(authRec.BodyLen).To(Equal(len(body)))
		g.Expect(authRec.BodySHA256).To(Equal(wantSHA))
		if c.chunked {
			g.Expect(authRec.Headers.Get("Content-Length")).To(Equal(strconv.Itoa(len(body))))
			g.Expect(authRec.TransferEncoding).To(BeEmpty())
		}

		backendRec, err := backend.last(token)
		g.Expect(err).ToNot(HaveOccurred())
		g.Expect(backendRec.Method).To(Equal(c.method))
		g.Expect(backendRec.Path).To(Equal(path))
		g.Expect(backendRec.BodyLen).To(Equal(len(body)))
		g.Expect(backendRec.BodySHA256).To(Equal(wantSHA))

		return authRec
	}

	expectNginxFields := func(fields []framework.ExpectedNginxField) {
		Eventually(func() error {
			conf, err := resourceManager.GetNginxConfig(nginxPodName, namespace, "")
			if err != nil {
				return err
			}

			for _, field := range fields {
				if err := framework.ValidateNginxFieldExists(conf, field); err != nil {
					return err
				}
			}
			return nil
		}).
			WithTimeout(timeoutConfig.GetStatusTimeout).
			WithPolling(500 * time.Millisecond).
			Should(Succeed())
	}

	It("renders ext_auth_body_request for forwardBody and auth_request otherwise", func() {
		// Internal locations are <prefix>-ext-auth-<namespace>_<route>_rule<index>; indices follow
		// the rule order in routes.yaml.
		fields := []framework.ExpectedNginxField{
			{
				Directive: "load_module",
				Value:     "modules/libext_auth_body.so",
				File:      "main.conf",
			},
			{
				Directive: "ext_auth_body_request",
				Value:     fmt.Sprintf("/_ngf-internal-ext-auth-%s_ext-auth_rule0", namespace),
				File:      "http.conf",
				Server:    "ext-auth.example.com",
				Location:  "/fb/",
			},
			{
				Directive: "auth_request",
				Value:     fmt.Sprintf("/_ngf-internal-ext-auth-%s_ext-auth_rule2", namespace),
				File:      "http.conf",
				Server:    "ext-auth.example.com",
				Location:  "/nofb/",
			},
		}

		expectNginxFields(fields)
	})

	It("route without forwardBody still uses auth_request", func() {
		Eventually(func(g Gomega) {
			token := extAuthToken("nofb")
			body := extAuthRandomBytes(1024)
			status, _, err := send("/nofb/"+token, http.MethodPost, body, false, nil)
			g.Expect(err).ToNot(HaveOccurred())
			g.Expect(status).To(Equal(http.StatusOK))

			// auth_request sends a bodiless GET subrequest.
			g.Expect(auth.count(token)).To(Equal(1))
			authRec, err := auth.last(token)
			g.Expect(err).ToNot(HaveOccurred())
			g.Expect(authRec.Method).To(Equal(http.MethodGet))
			g.Expect(authRec.BodyLen).To(BeZero())

			sum := sha256.Sum256(body)
			rec, err := backend.last(token)
			g.Expect(err).ToNot(HaveOccurred())
			g.Expect(rec.BodyLen).To(Equal(len(body)))
			g.Expect(rec.BodySHA256).To(Equal(hex.EncodeToString(sum[:])))
		}).
			WithTimeout(timeoutConfig.RequestTimeout).
			WithPolling(500 * time.Millisecond).
			Should(Succeed())
	})

	DescribeTable("body forwarding",
		func(c extAuthBodyCase) {
			Eventually(func(g Gomega) {
				token, path, body := sendForwarded(g, c)
				expectForwarded(g, c, token, path, body)
			}).
				WithTimeout(timeoutConfig.RequestTimeout).
				WithPolling(500 * time.Millisecond).
				Should(Succeed())
		},
		Entry("small POST", extAuthBodyCase{name: "small", method: http.MethodPost, size: 512}),
		Entry("Content-Length: 0 POST", extAuthBodyCase{name: "empty", method: http.MethodPost}),
		// Larger than the default client_body_buffer_size, so the body spills to a temp file.
		Entry("64 KiB POST", extAuthBodyCase{name: "spill", method: http.MethodPost, size: 64 * 1024}),
		// Over the NGINX default client_max_body_size (1 MiB) but within maxSize.
		Entry("1.5 MiB POST", extAuthBodyCase{name: "large", method: http.MethodPost, size: 1536 * 1024}),
		Entry("chunked POST", extAuthBodyCase{name: "chunked", method: http.MethodPost, size: 5 * 1024, chunked: true}),
		Entry("GET without a body", extAuthBodyCase{name: "get", method: http.MethodGet}),
		Entry("encoded path and query", extAuthBodyCase{
			name:   "encoded",
			method: http.MethodPost,
			size:   512,
			suffix: "a%2Fb?q=1",
		}),
	)

	DescribeTable("maxSize enforcement",
		func(c extAuthBodyCase, wantStatus int) {
			Eventually(func(g Gomega) {
				body := extAuthRandomBytes(c.size)
				token := extAuthToken(c.name)
				path := "/small/" + token
				status, _, err := send(path, c.method, body, c.chunked, nil)
				g.Expect(err).ToNot(HaveOccurred())
				g.Expect(status).To(Equal(wantStatus))

				if wantStatus == http.StatusOK {
					expectForwarded(g, c, token, path, body)
					return
				}
				g.Expect(auth.count(token)).To(BeZero())
				g.Expect(backend.count(token)).To(BeZero())
			}).
				WithTimeout(timeoutConfig.RequestTimeout).
				WithPolling(500 * time.Millisecond).
				Should(Succeed())
		},
		// The fixed-length entries can be removed once NGF runs the HTTPRouteExternalAuthForwardBodyLimit
		// conformance test (kubernetes-sigs/gateway-api#5527, not yet in a release).
		Entry("fixed-length body at maxSize",
			extAuthBodyCase{name: "atlimit", method: http.MethodPost, size: 1024}, http.StatusOK),
		Entry("fixed-length body over maxSize",
			extAuthBodyCase{name: "overlimit", method: http.MethodPost, size: 1025}, http.StatusRequestEntityTooLarge),
		Entry("chunked body over maxSize",
			extAuthBodyCase{name: "chunkedover", method: http.MethodPost, size: 2048, chunked: true},
			http.StatusRequestEntityTooLarge),
	)

	DescribeTable("deny status mapping",
		func(verdict string, wantStatus int, wantWWWAuthenticate []string) {
			Eventually(func(g Gomega) {
				token := extAuthToken(verdict)
				body := extAuthRandomBytes(512)
				status, headers, err := send("/fb/"+token, http.MethodPost, body, false, nil)
				g.Expect(err).ToNot(HaveOccurred())
				g.Expect(status).To(Equal(wantStatus))
				extAuthExpectValues(g, headers, "WWW-Authenticate", wantWWWAuthenticate)

				sum := sha256.Sum256(body)
				g.Expect(auth.count(token)).To(Equal(1))
				authRec, err := auth.last(token)
				g.Expect(err).ToNot(HaveOccurred())
				g.Expect(authRec.BodyLen).To(Equal(len(body)))
				g.Expect(authRec.BodySHA256).To(Equal(hex.EncodeToString(sum[:])))
				g.Expect(backend.count(token)).To(BeZero())
			}).
				WithTimeout(timeoutConfig.RequestTimeout).
				WithPolling(500 * time.Millisecond).
				Should(Succeed())
		},
		Entry("401 with one WWW-Authenticate", "deny401", http.StatusUnauthorized, []string{`Basic realm="x"`}),
		Entry("401 with two WWW-Authenticate", "www2", http.StatusUnauthorized,
			[]string{`Basic realm="x"`, `Bearer realm="y"`}),
		Entry("403", "deny403", http.StatusForbidden, nil),
		Entry("302 maps to 500", "status302", http.StatusInternalServerError, nil),
		Entry("404 maps to 500", "status404", http.StatusInternalServerError, nil),
		Entry("502 maps to 500", "status502", http.StatusInternalServerError, nil),
	)

	DescribeTable("auth response headers",
		func(verdict string, clientHeaders map[string]string, header string, want []string) {
			Eventually(func(g Gomega) {
				token := extAuthToken(verdict)
				status, _, err := send("/fb/"+token, http.MethodPost, extAuthRandomBytes(512), false, clientHeaders)
				g.Expect(err).ToNot(HaveOccurred())
				g.Expect(status).To(Equal(http.StatusOK))

				rec, err := backend.last(token)
				g.Expect(err).ToNot(HaveOccurred())
				extAuthExpectValues(g, rec.Headers, header, want)
			}).
				WithTimeout(timeoutConfig.RequestTimeout).
				WithPolling(500 * time.Millisecond).
				Should(Succeed())
		},
		Entry("allowed header is copied to the backend", "as-alice", nil, "X-Auth-User", []string{"alice"}),
		Entry("client copy is cleared when auth returns none", "noauthuser",
			map[string]string{"X-Auth-User": "client-value"}, "X-Auth-User", nil),
		Entry("client copy is replaced by the auth value", "as-alice",
			map[string]string{"X-Auth-User": "client-value"}, "X-Auth-User", []string{"alice"}),
		Entry("header outside the allowlist is not copied", "xother", nil, "X-Other", nil),
		Entry("repeated allowed header values are joined", "as-groups", nil, "X-Auth-Groups", []string{"admin, dev"}),
	)

	It("sends only allowed client headers to auth", func() {
		Eventually(func(g Gomega) {
			token := extAuthToken("clienthdrs")
			headers := map[string]string{
				"Authorization": "Bearer test-token",
				"Cookie":        "session=secret",
				"X-Secret":      "secret",
			}
			status, _, err := send("/fb/"+token, http.MethodPost, extAuthRandomBytes(512), false, headers)
			g.Expect(err).ToNot(HaveOccurred())
			g.Expect(status).To(Equal(http.StatusOK))

			rec, err := auth.last(token)
			g.Expect(err).ToNot(HaveOccurred())
			g.Expect(rec.Headers.Get("Authorization")).To(Equal("Bearer test-token"))
			g.Expect(rec.Headers.Values("Cookie")).To(BeEmpty())
			g.Expect(rec.Headers.Values("X-Secret")).To(BeEmpty())

			backendRec, err := backend.last(token)
			g.Expect(err).ToNot(HaveOccurred())
			g.Expect(backendRec.Headers.Get("X-Secret")).To(Equal("secret"))
		}).
			WithTimeout(timeoutConfig.RequestTimeout).
			WithPolling(500 * time.Millisecond).
			Should(Succeed())
	})

	It("fails closed when the auth server refuses the connection", func() {
		Eventually(func(g Gomega) {
			token := extAuthToken("refused")
			status, _, err := send("/refused/"+token, http.MethodPost, extAuthRandomBytes(512), false, nil)
			g.Expect(err).ToNot(HaveOccurred())
			g.Expect(status).To(Equal(http.StatusInternalServerError))

			g.Expect(backend.count(token)).To(BeZero())
		}).
			WithTimeout(timeoutConfig.RequestTimeout).
			WithPolling(500 * time.Millisecond).
			Should(Succeed())
	})

	It("applies ExternalAuth on a CORS route with multiple Allow AccessPolicies", func() {
		for _, name := range []string{"cors-allow-net1", "cors-allow-net1-low"} {
			Expect(waitForAccessPolicyAccepted(
				types.NamespacedName{Name: name, Namespace: namespace},
			)).To(Succeed(), fmt.Sprintf("%s was not accepted", name))
		}

		// Both policies match the client, so the request runs inside the combined allow if block.
		fields := []framework.ExpectedNginxField{
			{
				Directive:             "include",
				Value:                 "/etc/nginx/includes/AccessPolicy_effective_allow_",
				ValueSubstringAllowed: true,
				File:                  "http.conf",
				Server:                "ext-auth.example.com",
				Location:              "/apif/",
			},
			{
				Directive: "set",
				Value:     "$ngf_ap_allow_check 0",
				File:      "AccessPolicy_effective_allow_",
			},
			{
				Directive: "ext_auth_body_request",
				Value:     fmt.Sprintf("/_ngf-internal-ext-auth-%s_ext-auth-cors_rule0", namespace),
				File:      "http.conf",
				Server:    "ext-auth.example.com",
				Location:  "/apif/",
			},
		}
		expectNginxFields(fields)

		xff := map[string]string{"X-Forwarded-For": "192.0.2.10"}

		Eventually(func(g Gomega) {
			token := extAuthToken("deny403")
			status, _, err := send("/apif/"+token, http.MethodPost, extAuthRandomBytes(512), false, xff)
			g.Expect(err).ToNot(HaveOccurred())
			g.Expect(status).To(Equal(http.StatusForbidden))

			g.Expect(auth.count(token)).To(Equal(1))
			g.Expect(backend.count(token)).To(BeZero())
		}).
			WithTimeout(timeoutConfig.RequestTimeout).
			WithPolling(500 * time.Millisecond).
			Should(Succeed())

		Eventually(func(g Gomega) {
			c := extAuthBodyCase{method: http.MethodPost}
			body := extAuthRandomBytes(4096)
			token := extAuthToken("apif")
			path := "/apif/" + token
			status, _, err := send(path, c.method, body, false, xff)
			g.Expect(err).ToNot(HaveOccurred())
			g.Expect(status).To(Equal(http.StatusOK))

			expectForwarded(g, c, token, path, body)
		}).
			WithTimeout(timeoutConfig.RequestTimeout).
			WithPolling(500 * time.Millisecond).
			Should(Succeed())
	})

	It("AccessPolicy deny runs before auth", func() {
		Expect(waitForAccessPolicyAccepted(
			types.NamespacedName{Name: "route-deny", Namespace: namespace},
		)).To(Succeed())

		Eventually(func(g Gomega) {
			token := extAuthToken("apdeny")
			status, _, err := send("/apdeny/"+token, http.MethodPost, extAuthRandomBytes(512), false,
				map[string]string{"X-Forwarded-For": "203.0.113.10"})
			g.Expect(err).ToNot(HaveOccurred())
			g.Expect(status).To(Equal(http.StatusForbidden))

			g.Expect(auth.count(token)).To(BeZero())
			g.Expect(backend.count(token)).To(BeZero())
		}).
			WithTimeout(timeoutConfig.RequestTimeout).
			WithPolling(500 * time.Millisecond).
			Should(Succeed())
	})

	It("sequential requests stay in sync", func() {
		cases := []extAuthBodyCase{
			{name: "seq-spill", method: http.MethodPost, size: 64 * 1024},
			{name: "seq-chunked", method: http.MethodPost, size: 5 * 1024, chunked: true},
			{name: "seq-get", method: http.MethodGet},
			{name: "seq-small", method: http.MethodPost, size: 512},
		}

		// Each request is sent once; only reading the mock records is retried.
		const requests = 30
		authConns := make(map[string]struct{})
		for i := range requests {
			c := cases[i%len(cases)]
			token, path, body := sendForwarded(Default, c)
			Eventually(func(g Gomega) {
				conn := expectForwarded(g, c, token, path, body).RemoteAddr
				g.Expect(conn).ToNot(BeEmpty())
				authConns[conn] = struct{}{}
			}).
				WithTimeout(timeoutConfig.GetTimeout).
				WithPolling(500 * time.Millisecond).
				Should(Succeed())
		}

		// Framing only matters on a reused auth connection.
		Expect(len(authConns)).To(BeNumerically("<", requests))
	})

	It("forwards the body over HTTP/2", func() {
		c := extAuthBodyCase{name: "h2", method: http.MethodPost, size: 64 * 1024}

		Eventually(func(g Gomega) {
			body := extAuthRandomBytes(c.size)
			token := extAuthToken(c.name)
			path := "/fb/" + token

			resp, err := framework.Post(framework.Request{
				URL:     httpsBaseURL + path,
				Address: address,
				Body:    bytes.NewReader(body),
				Timeout: timeoutConfig.RequestTimeout,
			})
			g.Expect(err).ToNot(HaveOccurred())
			defer resp.Body.Close()
			g.Expect(resp.StatusCode).To(Equal(http.StatusOK))
			g.Expect(resp.ProtoMajor).To(Equal(2))

			expectForwarded(g, c, token, path, body)
		}).
			WithTimeout(timeoutConfig.RequestTimeout).
			WithPolling(500 * time.Millisecond).
			Should(Succeed())
	})

	It("exposes auth response headers to log_format", func() {
		token := extAuthToken("as-alice")
		Eventually(func(g Gomega) {
			status, _, err := send("/fb/"+token, http.MethodGet, nil, false, nil)
			g.Expect(err).ToNot(HaveOccurred())
			g.Expect(status).To(Equal(http.StatusOK))
		}).
			WithTimeout(timeoutConfig.RequestTimeout).
			WithPolling(500 * time.Millisecond).
			Should(Succeed())

		Eventually(func(g Gomega) {
			logs, err := resourceManager.GetPodLogs(
				namespace,
				nginxPodName,
				&core.PodLogOptions{Container: nginxContainerName},
			)
			g.Expect(err).ToNot(HaveOccurred())
			g.Expect(logs).To(ContainSubstring(token + " 200 auth_user=alice"))
		}).
			WithTimeout(timeoutConfig.GetTimeout).
			WithPolling(500 * time.Millisecond).
			Should(Succeed())
	})

	// Runs last: a crashed worker is respawned, so earlier retries could pass after a crash.
	It("no nginx worker crashed", func() {
		errorLogs := getNginxErrorLogs(nginxPodName, namespace)
		Expect(errorLogs).ToNot(ContainSubstring(framework.AlertNGINXLog))
		Expect(errorLogs).ToNot(ContainSubstring(framework.EmergNGINXLog))
		Expect(errorLogs).ToNot(ContainSubstring("exited on signal"))
	})
})

type extAuthBodyCase struct {
	name    string
	method  string
	suffix  string
	size    int
	chunked bool
}

type extAuthRecord struct {
	Headers          http.Header `json:"headers"`
	Method           string      `json:"method"`
	Path             string      `json:"path"`
	RemoteAddr       string      `json:"remoteAddr"`
	TransferEncoding string      `json:"transferEncoding"`
	BodySHA256       string      `json:"bodySHA256"`
	BodyLen          int         `json:"bodyLen"`
}

// extAuthMock reads a mock's recorded requests by exec'ing wget in its pod.
type extAuthMock struct {
	namespace string
	app       string
}

func (m extAuthMock) get(path string, out any) error {
	pods, err := resourceManager.GetPodNames(m.namespace, client.MatchingLabels{"app": m.app})
	if err != nil {
		return err
	}
	if len(pods) != 1 {
		return fmt.Errorf("expected 1 %s pod, got %d", m.app, len(pods))
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeoutConfig.GetTimeout)
	defer cancel()

	res, err := resourceManager.ExecInPod(
		ctx,
		m.namespace,
		pods[0],
		"",
		[]string{"wget", "-qO-", "http://127.0.0.1:8080" + path},
	)
	if err != nil {
		return err
	}

	return json.Unmarshal([]byte(res.Stdout), out)
}

func (m extAuthMock) last(token string) (extAuthRecord, error) {
	var rec extAuthRecord
	err := m.get("/_last?match="+token, &rec)
	return rec, err
}

func (m extAuthMock) count(token string) (int, error) {
	var res struct {
		Count int `json:"count"`
	}
	err := m.get("/_count?match="+token, &res)
	return res.Count, err
}

// extAuthToken returns a unique, delimited path segment so mock lookups cannot match other requests.
func extAuthToken(name string) string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return fmt.Sprintf("-%s-%s-", name, hex.EncodeToString(b))
}

// extAuthExpectValues checks the header values in order; an empty want means the header is absent.
func extAuthExpectValues(g Gomega, h http.Header, name string, want []string) {
	if len(want) == 0 {
		g.Expect(h.Values(name)).To(BeEmpty())
		return
	}
	g.Expect(h.Values(name)).To(Equal(want))
}

func extAuthRandomBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}
