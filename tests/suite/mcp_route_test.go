package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	ngfAPI "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	"github.com/nginx/nginx-gateway-fabric/v2/tests/framework"
)

// The MCP servers are tests/mcp-mock: each answers with X-Mcp-Server: <name> and records requests, read via the
// API server Service proxy so the record never goes through NGINX.
var _ = Describe("MCPRoute", Ordered, Label("functional", "mcp-route"), func() {
	const (
		mcpProtocolVersion = "2026-07-28"
		// mcpReadTimeout is the proxy_read_timeout of MCPRoute members, so that idle streams stay open.
		mcpReadTimeout = "1h"
		// mcpTestToken is the credential in credentials.yaml. It is unique so that it can be searched for.
		mcpTestToken = "mcp-test-token-9f3a7c1d" //nolint:gosec // fake test-only credential
	)

	var (
		baseFiles = []string{
			"mcp-route/nginx-proxy.yaml",
			"mcp-route/servers.yaml",
			"mcp-route/gateway.yaml",
		}

		namespace      string
		otherNamespace string
		nginxPodName   string
		port           int
	)

	BeforeAll(func() {
		namespace = fmt.Sprintf("mcp-route-%d", GinkgoParallelProcess())
		otherNamespace = fmt.Sprintf("mcp-route-other-%d", GinkgoParallelProcess())
		resourceManager.AddTextReplacement("MCP_ROUTE_NAMESPACE", namespace)
		resourceManager.AddTextReplacement("MCP_OTHER_NAMESPACE", otherNamespace)

		for _, name := range []string{namespace, otherNamespace} {
			ns := &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}}
			Expect(resourceManager.Apply([]client.Object{ns})).To(Succeed())
		}

		Expect(resourceManager.ApplyFromFiles(baseFiles, namespace)).To(Succeed())
		Expect(resourceManager.WaitForAppsToBeReady(namespace)).To(Succeed())

		nginxPodNames, err := resourceManager.GetReadyNginxPodNames(namespace, timeoutConfig.GetStatusTimeout)
		Expect(err).ToNot(HaveOccurred())
		Expect(nginxPodNames).To(HaveLen(1))
		nginxPodName = nginxPodNames[0]

		setUpPortForward(nginxPodNames[0], namespace)
		port = 80
		if portFwdPort != 0 {
			port = portFwdPort
		}
	})

	AfterAll(func() {
		framework.AddNginxLogsAndEventsToReport(resourceManager, namespace)
		cleanUpPortForward()

		resourceManager.RemoveTextReplacement("MCP_ROUTE_NAMESPACE")
		resourceManager.RemoveTextReplacement("MCP_OTHER_NAMESPACE")

		Expect(resourceManager.DeleteNamespaces([]string{namespace, otherNamespace})).To(Succeed())
	})

	// send sends one MCP request and returns the response; body is the JSON-RPC request.
	send := func(host, path, mcpMethod string, body []byte, extraHeaders map[string]string) mcpResponse {
		GinkgoHelper()
		return sendMCPRequest(http.MethodPost, host, path, port, body, map[string]string{
			"Mcp-Method":           mcpMethod,
			"MCP-Protocol-Version": mcpProtocolVersion,
		}, extraHeaders)
	}

	// expectServedBy polls until an MCP request to host+path gets 200 from the named server.
	expectServedBy := func(host, path, server string, extraHeaders map[string]string) {
		GinkgoHelper()
		Eventually(func(g Gomega) {
			resp := send(host, path, "tools/list", newJSONRPCBody("tools/list"), extraHeaders)
			g.Expect(resp.err).ToNot(HaveOccurred())
			g.Expect(resp.status).To(Equal(http.StatusOK), "body: %s", resp.body)
			g.Expect(resp.headers.Get("X-Mcp-Server")).To(Equal(server))
		}).
			WithTimeout(timeoutConfig.RequestTimeout).
			WithPolling(500*time.Millisecond).
			Should(Succeed(), "%s%s should be answered by %s", host, path, server)
	}

	// sendUntilOK sends an MCP request until it gets 200 and returns the body that was sent with the response.
	sendUntilOK := func(host, path string, extraHeaders map[string]string) ([]byte, mcpResponse) {
		GinkgoHelper()
		var (
			sent []byte
			resp mcpResponse
		)
		Eventually(func(g Gomega) {
			sent = newJSONRPCBody("tools/list")
			resp = send(host, path, "tools/list", sent, extraHeaders)
			g.Expect(resp.err).ToNot(HaveOccurred())
			g.Expect(resp.status).To(Equal(http.StatusOK), "body: %s", resp.body)
		}).
			WithTimeout(timeoutConfig.RequestTimeout).
			WithPolling(500 * time.Millisecond).
			Should(Succeed())

		return sent, resp
	}

	// openStream opens an MCP stream and returns the 200 response. A response that is not 200 is closed
	// before the next attempt, so no connection is left open.
	openStream := func(ctx context.Context, host, path, mcpMethod string) *http.Response {
		GinkgoHelper()
		var resp *http.Response
		Eventually(func(g Gomega) {
			var err error
			resp, err = openMCPStream(ctx, host, path, port, mcpMethod)
			g.Expect(err).ToNot(HaveOccurred())
			if resp.StatusCode != http.StatusOK {
				resp.Body.Close()
			}
			g.Expect(resp.StatusCode).To(Equal(http.StatusOK))
		}).WithTimeout(timeoutConfig.RequestTimeout).WithPolling(500 * time.Millisecond).Should(Succeed())

		return resp
	}

	expectStatus := func(host, path string, status int) {
		GinkgoHelper()
		Eventually(func(g Gomega) {
			resp := send(host, path, "tools/list", newJSONRPCBody("tools/list"), nil)
			g.Expect(resp.err).ToNot(HaveOccurred())
			g.Expect(resp.status).To(Equal(status), "body: %s", resp.body)
		}).
			WithTimeout(timeoutConfig.RequestTimeout).
			WithPolling(500*time.Millisecond).
			Should(Succeed(), "%s%s should return %d", host, path, status)
	}

	routeNsName := func(name string) types.NamespacedName {
		return types.NamespacedName{Name: name, Namespace: namespace}
	}

	Context("Given an MCPRoute with one rule serving Exact /mcp with member mcp-a", func() {
		files := []string{"mcp-route/single-route.yaml"}
		const host = "single.example.com"

		BeforeAll(func() {
			Expect(resourceManager.ApplyFromFiles(files, namespace)).To(Succeed())
		})

		AfterAll(func() {
			Expect(resourceManager.DeleteFromFiles(files, namespace)).To(Succeed())
		})

		It("When a client sends an MCP request (tools/list) to /mcp, "+
			"then the response is 200 and bodies pass through byte-identical, and the route is Accepted and ResolvedRefs",
			func() {
				By("Given the MCPRoute single with member mcp-a")
				By("When a client sends an MCP request with Mcp-Method: tools/list to /mcp")
				var (
					sent []byte
					resp mcpResponse
				)
				Eventually(func(g Gomega) {
					sent = newJSONRPCBody("tools/list")
					resp = send(host, "/mcp", "tools/list", sent, nil)
					g.Expect(resp.err).ToNot(HaveOccurred())
					g.Expect(resp.status).To(Equal(http.StatusOK), "body: %s", resp.body)
				}).
					WithTimeout(timeoutConfig.RequestTimeout).
					WithPolling(500 * time.Millisecond).
					Should(Succeed())

				By("Then the server received the request body byte-identical and the client got its response unchanged")
				rec := findMCPRecord(namespace, "mcp-a", sent)
				Expect(rec.Body).To(Equal(sent))
				Expect(resp.body).To(Equal(rec.ResponseBody))

				By("Then the MCPRoute reports Accepted=True and ResolvedRefs=True for the Gateway")
				expectMCPRouteCondition(routeNsName("single"), "", gatewayv1.RouteConditionAccepted,
					metav1.ConditionTrue, string(gatewayv1.RouteReasonAccepted))
				expectMCPRouteCondition(routeNsName("single"), "", gatewayv1.RouteConditionResolvedRefs,
					metav1.ConditionTrue, string(gatewayv1.RouteReasonResolvedRefs))
			})

		It("When the client sends MCP requests for tools/list, server/discover and resources/read, "+
			"then each response body and Content-Type is byte-identical to what the server sent", func() {
			// The mock's responses carry a tool name (tools/list) and a resource URI (resources/read).
			for _, tc := range []struct {
				method   string
				contains string
			}{
				{method: "tools/list", contains: `"name":"mcp-a_echo"`},
				{method: "server/discover", contains: `"serverInfo"`},
				{method: "resources/read", contains: `"uri":"file:///mcp-a/readme.txt"`},
			} {
				By("When the client sends an MCP request for " + tc.method)
				var (
					sent []byte
					resp mcpResponse
				)
				Eventually(func(g Gomega) {
					sent = newJSONRPCBody(tc.method)
					resp = send(host, "/mcp", tc.method, sent, nil)
					g.Expect(resp.err).ToNot(HaveOccurred())
					g.Expect(resp.status).To(Equal(http.StatusOK), "body: %s", resp.body)
				}).
					WithTimeout(timeoutConfig.RequestTimeout).
					WithPolling(500 * time.Millisecond).
					Should(Succeed())

				By("Then the body and Content-Type of the " + tc.method + " response are what the server sent")
				rec := findMCPRecord(namespace, "mcp-a", sent)
				Expect(rec.ResponseBody).To(ContainSubstring(tc.contains))
				Expect(resp.body).To(Equal(rec.ResponseBody))
				Expect(resp.headers.Values("Content-Type")).To(Equal([]string{rec.ResponseContentType}))
			}
		})

		It("When a request does not follow the MCP transport, "+
			"then it is rejected (400 or 405) before reaching the server", func() {
			By("Given the route serves MCP requests")
			expectServedBy(host, "/mcp", "mcp-a", nil)
			before := getMCPServerLog(namespace, "mcp-a").Count

			body := newJSONRPCBody("tools/list")
			cases := []struct {
				headers map[string]string
				name    string
				method  string
				body    []byte
				status  int
			}{
				{
					name:    "POST without Mcp-Method",
					method:  http.MethodPost,
					body:    body,
					headers: map[string]string{"MCP-Protocol-Version": mcpProtocolVersion},
					status:  http.StatusBadRequest,
				},
				{
					name:   "POST with an unsupported MCP-Protocol-Version",
					method: http.MethodPost,
					body:   body,
					headers: map[string]string{
						"Mcp-Method":           "tools/list",
						"MCP-Protocol-Version": "2025-03-26",
					},
					status: http.StatusBadRequest,
				},
				{
					name:   "POST without MCP-Protocol-Version",
					method: http.MethodPost,
					body:   body,
					headers: map[string]string{
						"Mcp-Method": "tools/list",
					},
					status: http.StatusBadRequest,
				},
				{
					name:    "GET",
					method:  http.MethodGet,
					headers: map[string]string{"MCP-Protocol-Version": mcpProtocolVersion},
					status:  http.StatusMethodNotAllowed,
				},
				{
					name:    "DELETE",
					method:  http.MethodDelete,
					headers: map[string]string{"MCP-Protocol-Version": mcpProtocolVersion},
					status:  http.StatusMethodNotAllowed,
				},
			}

			for _, tc := range cases {
				By("When a client sends " + tc.name)
				resp := sendMCPRequest(tc.method, host, "/mcp", port, tc.body, tc.headers)
				Expect(resp.err).ToNot(HaveOccurred())

				By(fmt.Sprintf("Then the response is %d", tc.status))
				Expect(resp.status).To(Equal(tc.status), "body: %s", resp.body)
			}

			By("Then the server received none of them")
			Expect(getMCPServerLog(namespace, "mcp-a").Count).To(Equal(before))
		})

		It("When a client calls a tool, then the SSE response reaches the client event by event, not buffered", func() {
			ctx, cancel := context.WithTimeout(context.Background(), timeoutConfig.RequestTimeout)
			defer cancel()

			By("When a client sends tools/call, which the server answers with several SSE events 1s apart")
			resp := openStream(ctx, host, "/mcp", "tools/call")
			defer resp.Body.Close()

			By("Then the response is an event stream")
			Expect(resp.Header.Get("Content-Type")).To(HavePrefix("text/event-stream"))

			By("Then the first event arrives well before the last one")
			var (
				arrivals []time.Time
				events   []string
			)
			scanner := bufio.NewScanner(resp.Body)
			for scanner.Scan() {
				if strings.HasPrefix(scanner.Text(), "data:") {
					arrivals = append(arrivals, time.Now())
					events = append(events, scanner.Text())
				}
			}
			Expect(scanner.Err()).ToNot(HaveOccurred())
			Expect(arrivals).To(HaveLen(4))
			Expect(arrivals[len(arrivals)-1].Sub(arrivals[0])).To(BeNumerically(">=", time.Second))

			By("Then all events arrive: 3 progress events and the result, which is the last")
			Expect(events).To(HaveLen(4))
			Expect(events[len(events)-1]).To(ContainSubstring("done from mcp-a"))
		})

		It("When a client opens subscriptions/listen, "+
			"then the stream delivers its event and stays open while idle", func() {
			// Bounds the open, the 10s first-event wait and the 10s idle check, so a stalled stream fails instead of hanging.
			ctx, cancel := context.WithTimeout(context.Background(), timeoutConfig.RequestTimeout+40*time.Second)
			defer cancel()

			By("When a client sends subscriptions/listen")
			resp := openStream(ctx, host, "/mcp", "subscriptions/listen")
			defer resp.Body.Close()

			By("Then the MCP location has the long proxy_read_timeout, " +
				"because the idle check below is shorter than the NGINX default of 60s")
			conf := framework.MustGetNginxConfig(&resourceManager, nginxPodName, namespace)
			Expect(framework.ValidateNginxFieldExists(conf, framework.ExpectedNginxField{
				Directive: "proxy_read_timeout",
				Value:     mcpReadTimeout,
				File:      "http.conf",
				Server:    host,
				Location:  "/mcp",
			})).To(Succeed())

			By("Then the first event is delivered")
			reader := bufio.NewReader(resp.Body)
			Eventually(func(g Gomega) {
				line, err := reader.ReadString('\n')
				g.Expect(err).ToNot(HaveOccurred())
				g.Expect(line).To(HavePrefix("event:"))
			}).WithTimeout(10 * time.Second).Should(Succeed())

			By("Then the stream is still open after an idle period")
			closed := make(chan struct{})
			go func() {
				_, _ = io.Copy(io.Discard, reader)
				close(closed)
			}()
			Consistently(closed).WithTimeout(10 * time.Second).ShouldNot(BeClosed())
		})
	})

	Context("Given an MCPRoute with rules /a -> mcp-a and /b -> mcp-b and a second MCPRoute with /c -> mcp-c", func() {
		files := []string{"mcp-route/several-endpoints.yaml"}

		BeforeAll(func() {
			Expect(resourceManager.ApplyFromFiles(files, namespace)).To(Succeed())
		})

		AfterAll(func() {
			Expect(resourceManager.DeleteFromFiles(files, namespace)).To(Succeed())
		})

		It("When MCP requests are sent to /a, /b and /c, then each is answered by its own member", func() {
			By("When MCP requests are sent to /a, /b and /c")
			By("Then /a is answered by mcp-a, /b by mcp-b and /c by mcp-c")
			expectServedBy("several-endpoints.example.com", "/a", "mcp-a", nil)
			expectServedBy("several-endpoints.example.com", "/b", "mcp-b", nil)
			expectServedBy("several-endpoints.example.com", "/c", "mcp-c", nil)
		})
	})

	Context("Given an MCPRoute with rule plain (/mcp -> mcp-a) and rule blue (/mcp, X-Tenant: blue -> mcp-b)", func() {
		files := []string{"mcp-route/same-path.yaml"}

		BeforeAll(func() {
			Expect(resourceManager.ApplyFromFiles(files, namespace)).To(Succeed())
		})

		AfterAll(func() {
			Expect(resourceManager.DeleteFromFiles(files, namespace)).To(Succeed())
		})

		It("When MCP requests are sent with and without X-Tenant: blue, "+
			"then the first is answered by mcp-b and the second by mcp-a", func() {
			By("When an MCP request is sent with X-Tenant: blue")
			By("Then it is answered by mcp-b")
			expectServedBy("same-path.example.com", "/mcp", "mcp-b", map[string]string{"X-Tenant": "blue"})

			By("When an MCP request is sent without X-Tenant")
			By("Then it is answered by mcp-a")
			expectServedBy("same-path.example.com", "/mcp", "mcp-a", nil)
		})

		It("When two rules on the same path match with the same number of header matches, "+
			"then the rule that comes first wins", func() {
			const tieHost = "tie-break.example.com"

			By("Given rule first (X-Tenant: blue -> mcp-a) before rule second (X-Region: eu -> mcp-b)")
			By("When a request matches only the second rule, then mcp-b serves it")
			expectServedBy(tieHost, "/mcp", "mcp-b", map[string]string{"X-Region": "eu"})

			By("When a request matches both rules, then mcp-a, the first rule, serves it")
			expectServedBy(tieHost, "/mcp", "mcp-a", map[string]string{"X-Tenant": "blue", "X-Region": "eu"})
		})
	})

	Context("Given an MCPRoute whose member sets path /v1/mcp", func() {
		files := []string{"mcp-route/member-path.yaml"}

		BeforeAll(func() {
			Expect(resourceManager.ApplyFromFiles(files, namespace)).To(Succeed())
		})

		AfterAll(func() {
			Expect(resourceManager.DeleteFromFiles(files, namespace)).To(Succeed())
		})

		It("When a client sends an MCP request to /mcp, then the server receives it at /v1/mcp", func() {
			var (
				sent []byte
				resp mcpResponse
			)
			Eventually(func(g Gomega) {
				sent = newJSONRPCBody("tools/list")
				resp = send("member-path.example.com", "/mcp", "tools/list", sent, nil)
				g.Expect(resp.err).ToNot(HaveOccurred())
				g.Expect(resp.status).To(Equal(http.StatusOK), "body: %s", resp.body)
			}).WithTimeout(timeoutConfig.RequestTimeout).WithPolling(500 * time.Millisecond).Should(Succeed())

			Expect(findMCPRecord(namespace, "mcp-a", sent).Path).To(Equal("/v1/mcp"))
		})
	})

	Context("Given MCPRoute members with a credential Secret, without a credential, and with a missing Secret", func() {
		files := []string{"mcp-route/credentials.yaml"}

		BeforeAll(func() {
			resourceManager.AddTextReplacement("MCP_TEST_TOKEN", mcpTestToken)
			Expect(resourceManager.ApplyFromFiles(files, namespace)).To(Succeed())
		})

		AfterAll(func() {
			Expect(resourceManager.DeleteFromFiles(files, namespace)).To(Succeed())
			resourceManager.RemoveTextReplacement("MCP_TEST_TOKEN")
		})

		It("When a client sends its own Authorization header, then the member with a credential "+
			"receives only the configured Bearer token", func() {
			const clientAuth = "Bearer client-supplied-token"

			var (
				sent []byte
				resp mcpResponse
			)
			Eventually(func(g Gomega) {
				sent = newJSONRPCBody("tools/list")
				resp = send("credentials.example.com", "/with", "tools/list", sent,
					map[string]string{"Authorization": clientAuth})
				g.Expect(resp.err).ToNot(HaveOccurred())
				g.Expect(resp.status).To(Equal(http.StatusOK), "body: %s", resp.body)
			}).WithTimeout(timeoutConfig.RequestTimeout).WithPolling(500 * time.Millisecond).Should(Succeed())

			rec := findMCPRecord(namespace, "mcp-a", sent)
			Expect(rec.Authorization).To(Equal([]string{"Bearer " + mcpTestToken}))
			Expect(rec.MCPMethod).To(Equal("tools/list"))
			Expect(rec.ProtocolVersion).To(Equal(mcpProtocolVersion))
			expectMCPRouteCondition(routeNsName("credentials"), "", gatewayv1.RouteConditionResolvedRefs,
				metav1.ConditionTrue, string(gatewayv1.RouteReasonResolvedRefs))
		})

		It("When a client sends an Authorization header to a member without a credential, "+
			"then the member receives no Authorization header", func() {
			var (
				sent []byte
				resp mcpResponse
			)
			Eventually(func(g Gomega) {
				sent = newJSONRPCBody("tools/list")
				resp = send("credentials.example.com", "/without", "tools/list", sent,
					map[string]string{"Authorization": "Bearer client-supplied-token"})
				g.Expect(resp.err).ToNot(HaveOccurred())
				g.Expect(resp.status).To(Equal(http.StatusOK), "body: %s", resp.body)
			}).WithTimeout(timeoutConfig.RequestTimeout).WithPolling(500 * time.Millisecond).Should(Succeed())

			Expect(findMCPRecord(namespace, "mcp-b", sent).Authorization).To(BeEmpty())
		})

		It("When the credential Secret does not exist, then the route reports ResolvedRefs=False/SecretNotFound "+
			"and the endpoint returns 500 without reaching the server", func() {
			expectMCPRouteCondition(routeNsName("missing-secret"), "", gatewayv1.RouteConditionResolvedRefs,
				metav1.ConditionFalse, "SecretNotFound")

			before := getMCPServerLog(namespace, "mcp-c").Count
			expectStatus("missing-secret.example.com", "/mcp", http.StatusInternalServerError)
			Expect(getMCPServerLog(namespace, "mcp-c").Count).To(Equal(before))
		})

		It("When a credential is configured, then the token appears in no nginx.conf, status, event or log", func() {
			By("Given the credential is in use")
			expectServedBy("credentials.example.com", "/with", "mcp-a", nil)

			By("Then the token is not in nginx configuration other than the secrets files")
			conf := framework.MustGetNginxConfig(&resourceManager, nginxPodName, namespace)
			for _, cfg := range conf.Config {
				if strings.HasPrefix(cfg.File, "/etc/nginx/secrets/") {
					continue
				}
				raw, err := json.Marshal(cfg)
				Expect(err).ToNot(HaveOccurred())
				Expect(string(raw)).ToNot(ContainSubstring(mcpTestToken), "file %s", cfg.File)
			}

			By("Then the token is not in the status of the routes")
			var routes ngfAPI.MCPRouteList
			Expect(resourceManager.List(context.Background(), &routes, client.InNamespace(namespace))).To(Succeed())
			for _, r := range routes.Items {
				raw, err := json.Marshal(r.Status)
				Expect(err).ToNot(HaveOccurred())
				Expect(string(raw)).ToNot(ContainSubstring(mcpTestToken), "route %s", r.Name)
			}

			By("Then the token is not in the events")
			events, err := resourceManager.GetEvents(namespace)
			Expect(err).ToNot(HaveOccurred())
			rawEvents, err := json.Marshal(events.Items)
			Expect(err).ToNot(HaveOccurred())
			Expect(string(rawEvents)).ToNot(ContainSubstring(mcpTestToken))

			By("Then the token is not in the NGINX Gateway Fabric logs")
			ngfPodNames, err := resourceManager.GetReadyNGFPodNames(ngfNamespace, releaseName, timeoutConfig.GetStatusTimeout)
			Expect(err).ToNot(HaveOccurred())
			for _, pod := range ngfPodNames {
				logs, err := resourceManager.GetPodLogs(
					ngfNamespace, pod, &core.PodLogOptions{Container: ngfContainerName},
				)
				Expect(err).ToNot(HaveOccurred())
				Expect(logs).ToNot(ContainSubstring(mcpTestToken), "NGF pod %s", pod)
			}
		})
	})

	Context("Given listener *.example.com, MCPRoute A (a.example.com, /mcp -> mcp-a) "+
		"and MCPRoute B (no hostnames, /other -> mcp-b)", func() {
		files := []string{"mcp-route/hostnames.yaml"}

		BeforeAll(func() {
			Expect(resourceManager.ApplyFromFiles(files, namespace)).To(Succeed())
		})

		AfterAll(func() {
			Expect(resourceManager.DeleteFromFiles(files, namespace)).To(Succeed())
		})

		It("When MCP requests are sent to a.example.com/mcp, b.example.com/mcp and b.example.com/other, "+
			"then they get 200 from mcp-a, 404, and 200 from mcp-b", func() {
			By("When an MCP request is sent to a.example.com/mcp, then mcp-a answers with 200")
			expectServedBy("a.example.com", "/mcp", "mcp-a", nil)

			By("When an MCP request is sent to b.example.com/other, then mcp-b answers with 200")
			expectServedBy("b.example.com", "/other", "mcp-b", nil)

			By("When an MCP request is sent to b.example.com/mcp, then the response is 404")
			expectStatus("b.example.com", "/mcp", http.StatusNotFound)
		})
	})

	Context("Given MCPRoutes whose member is a missing Service, a non-Service kind, "+
		"and a Service in another namespace without a ReferenceGrant", func() {
		var (
			files       = []string{"mcp-route/backend-ref-errors.yaml"}
			otherFiles  = []string{"mcp-route/other-namespace-server.yaml"}
			grantFiles  = []string{"mcp-route/reference-grant.yaml"}
			allServers  = []string{"mcp-a", "mcp-b", "mcp-c"}
			totalServed = func() int {
				total := getMCPServerLog(otherNamespace, "mcp-x").Count
				for _, s := range allServers {
					total += getMCPServerLog(namespace, s).Count
				}
				return total
			}
		)

		BeforeAll(func() {
			Expect(resourceManager.ApplyFromFiles(otherFiles, otherNamespace)).To(Succeed())
			ctx, cancel := context.WithTimeout(context.Background(), timeoutConfig.CreateTimeout)
			defer cancel()
			Expect(resourceManager.WaitForPodsToBeReady(ctx, otherNamespace)).To(Succeed())

			Expect(resourceManager.ApplyFromFiles(files, namespace)).To(Succeed())
		})

		AfterAll(func() {
			Expect(resourceManager.DeleteFromFiles(grantFiles, otherNamespace)).To(Succeed())
			Expect(resourceManager.DeleteFromFiles(files, namespace)).To(Succeed())
			Expect(resourceManager.DeleteFromFiles(otherFiles, otherNamespace)).To(Succeed())
		})

		It("When the controller processes them, then each reports Accepted=True and ResolvedRefs=False "+
			"(BackendNotFound, InvalidKind, RefNotPermitted), its endpoint returns 500 without reaching a server, "+
			"and a ReferenceGrant makes the cross-namespace route resolve and serve", func() {
			cases := []struct {
				route  string
				host   string
				reason gatewayv1.RouteConditionReason
			}{
				{route: "missing-service", host: "missing-service.example.com", reason: gatewayv1.RouteReasonBackendNotFound},
				{route: "invalid-kind", host: "invalid-kind.example.com", reason: gatewayv1.RouteReasonInvalidKind},
				{route: "cross-namespace", host: "cross-namespace.example.com", reason: gatewayv1.RouteReasonRefNotPermitted},
			}

			By("When the controller processes the routes")
			for _, tc := range cases {
				By("Then " + tc.route + " reports Accepted=True and ResolvedRefs=False/" + string(tc.reason))
				expectMCPRouteCondition(routeNsName(tc.route), "", gatewayv1.RouteConditionAccepted,
					metav1.ConditionTrue, "")
				expectMCPRouteCondition(routeNsName(tc.route), "", gatewayv1.RouteConditionResolvedRefs,
					metav1.ConditionFalse, string(tc.reason))
			}

			By("Then an MCP request to each endpoint gets 500 and reaches no MCP server")
			before := totalServed()
			for _, tc := range cases {
				expectStatus(tc.host, "/mcp", http.StatusInternalServerError)
			}
			Expect(totalServed()).To(Equal(before))

			By("When a ReferenceGrant from MCPRoute to mcp-x is added in mcp-x's namespace")
			Expect(resourceManager.ApplyFromFiles(grantFiles, otherNamespace)).To(Succeed())

			By("Then cross-namespace reports ResolvedRefs=True and is served by mcp-x")
			expectMCPRouteCondition(routeNsName("cross-namespace"), "", gatewayv1.RouteConditionResolvedRefs,
				metav1.ConditionTrue, string(gatewayv1.RouteReasonResolvedRefs))
			expectServedBy("cross-namespace.example.com", "/mcp", "mcp-x", nil)
		})
	})

	Context("Given a Gateway with listeners restricted (HTTPRoute only), mcp (MCPRoute only) "+
		"and default (no kinds)", func() {
		files := []string{"mcp-route/listener-kinds.yaml"}

		BeforeAll(func() {
			Expect(resourceManager.ApplyFromFiles(files, namespace)).To(Succeed())
		})

		AfterAll(func() {
			Expect(resourceManager.DeleteFromFiles(files, namespace)).To(Succeed())
		})

		It("When an MCPRoute attaches to each listener by sectionName, then restricted rejects it with "+
			"NotAllowedByListeners and does not serve it, mcp and default accept and serve it, "+
			"and mcp and default list MCPRoute in supportedKinds", func() {
			By("When MCPRoutes attach to listeners restricted, mcp and default")

			By("Then the attachment to restricted reports Accepted=False/NotAllowedByListeners")
			expectMCPRouteCondition(routeNsName("on-restricted"), "restricted", gatewayv1.RouteConditionAccepted,
				metav1.ConditionFalse, string(gatewayv1.RouteReasonNotAllowedByListeners))

			By("Then the attachments to mcp and default report Accepted=True and are served")
			expectMCPRouteCondition(routeNsName("on-mcp"), "mcp", gatewayv1.RouteConditionAccepted,
				metav1.ConditionTrue, string(gatewayv1.RouteReasonAccepted))
			expectMCPRouteCondition(routeNsName("on-default"), "default", gatewayv1.RouteConditionAccepted,
				metav1.ConditionTrue, string(gatewayv1.RouteReasonAccepted))
			expectServedBy("mcp.listeners.test", "/mcp", "mcp-a", nil)
			expectServedBy("default.listeners.test", "/mcp", "mcp-a", nil)

			By("Then the endpoint is not served on listener restricted")
			before := getMCPServerLog(namespace, "mcp-a").Count
			resp := send("restricted.listeners.test", "/mcp", "tools/list", newJSONRPCBody("tools/list"), nil)
			Expect(resp.err).ToNot(HaveOccurred())
			Expect(resp.status).To(Equal(http.StatusNotFound), "body: %s", resp.body)
			Expect(getMCPServerLog(namespace, "mcp-a").Count).To(Equal(before))

			By("Then listener mcp reports ResolvedRefs=True and mcp and default list MCPRoute in supportedKinds")
			Eventually(func(g Gomega) {
				var gw gatewayv1.Gateway
				g.Expect(resourceManager.Get(
					context.Background(), types.NamespacedName{Name: "gateway", Namespace: namespace}, &gw,
				)).To(Succeed())

				mcpRouteKind := gatewayv1.RouteGroupKind{
					Group: new(gatewayv1.Group(ngfAPI.GroupName)),
					Kind:  "MCPRoute",
				}
				seen := map[gatewayv1.SectionName]bool{}
				for _, l := range gw.Status.Listeners {
					switch l.Name {
					case "mcp":
						cond := meta.FindStatusCondition(l.Conditions, string(gatewayv1.ListenerConditionResolvedRefs))
						g.Expect(cond).ToNot(BeNil())
						g.Expect(cond.Status).To(Equal(metav1.ConditionTrue))
						fallthrough
					case "default":
						g.Expect(l.SupportedKinds).To(ContainElement(mcpRouteKind), "listener %s", l.Name)
						seen[l.Name] = true
					}
				}
				g.Expect(seen).To(HaveLen(2), "listeners mcp and default must be in the Gateway status")
			}).
				WithTimeout(timeoutConfig.GetStatusTimeout).
				WithPolling(500 * time.Millisecond).
				Should(Succeed())
		})
	})

	Context("Given an ExternalName Service pointing at mcp-a and an MCPRoute whose member is that Service", func() {
		var (
			files    = []string{"mcp-route/external-name.yaml"}
			npFiles  = []string{"mcp-route/nginx-proxy.yaml"}
			dnsFiles = []string{"mcp-route/nginx-proxy-dns.yaml"}
		)

		BeforeAll(func() {
			ctx, cancel := context.WithTimeout(context.Background(), timeoutConfig.GetTimeout)
			defer cancel()

			var kubeDNS core.Service
			Expect(resourceManager.Get(
				ctx, types.NamespacedName{Name: "kube-dns", Namespace: "kube-system"}, &kubeDNS,
			)).To(Succeed())
			Expect(kubeDNS.Spec.ClusterIP).ToNot(BeEmpty())
			resourceManager.AddTextReplacement("KUBE_DNS_IP", kubeDNS.Spec.ClusterIP)

			// The Gateway's NginxProxy needs a DNS resolver for NGINX to resolve the ExternalName.
			Expect(resourceManager.ApplyFromFiles(dnsFiles, namespace)).To(Succeed())
			Expect(resourceManager.ApplyFromFiles(files, namespace)).To(Succeed())
		})

		AfterAll(func() {
			resourceManager.RemoveTextReplacement("KUBE_DNS_IP")
			Expect(resourceManager.DeleteFromFiles(files, namespace)).To(Succeed())
			// Restore the NginxProxy without a resolver.
			Expect(resourceManager.ApplyFromFiles(npFiles, namespace)).To(Succeed())
		})

		It("When a client sends an MCP request, then it is answered by mcp-a and the route is ResolvedRefs=True",
			func() {
				expectMCPRouteCondition(routeNsName("external-name"), "", gatewayv1.RouteConditionResolvedRefs,
					metav1.ConditionTrue, string(gatewayv1.RouteReasonResolvedRefs))
				expectServedBy("external-name.example.com", "/mcp", "mcp-a", nil)
			})
	})

	Context("Given an MCPRoute with rule /secure (Basic AuthenticationFilter), rule /open (no filter) "+
		"and rule /broken (missing AuthenticationFilter)", func() {
		const (
			authHost = "auth-filter.example.com"
			// Base64 of user1:password1, the htpasswd entry in auth-filter.yaml.
			validBasic = "Basic dXNlcjE6cGFzc3dvcmQx"
		)
		files := []string{"mcp-route/auth-filter.yaml"}

		BeforeAll(func() {
			Expect(resourceManager.ApplyFromFiles(files, namespace)).To(Succeed())
		})

		AfterAll(func() {
			Expect(resourceManager.DeleteFromFiles(files, namespace)).To(Succeed())
		})

		It("When MCP requests are sent to /secure without and with valid credentials, /open and /broken, "+
			"then they get 401, 200, 200 and 500, the route reports ResolvedRefs=False/InvalidFilter, "+
			"and transport checks run before authentication", func() {
			By("Given the MCPRoute auth-filter")

			By("When an MCP request with valid credentials is sent to /secure, then mcp-a answers with 200")
			sent, resp := sendUntilOK(authHost, "/secure", map[string]string{"Authorization": validBasic})
			Expect(resp.headers.Get("X-Mcp-Server")).To(Equal("mcp-a"))

			By("Then the client's Basic credentials are not sent to mcp-a")
			Expect(findMCPRecord(namespace, "mcp-a", sent).Authorization).To(BeEmpty())

			By("When an MCP request without credentials is sent to /secure, then the response is 401")
			expectStatus(authHost, "/secure", http.StatusUnauthorized)

			By("When an MCP request without credentials is sent to /open, then mcp-a answers with 200")
			expectServedBy(authHost, "/open", "mcp-a", nil)

			By("When an MCP request is sent to /broken, then the response is 500")
			expectStatus(authHost, "/broken", http.StatusInternalServerError)

			By("Then the route reports ResolvedRefs=False with reason InvalidFilter")
			expectMCPRouteCondition(routeNsName("auth-filter"), "", gatewayv1.RouteConditionResolvedRefs,
				metav1.ConditionFalse, "InvalidFilter")

			By("When a GET without credentials is sent to /secure, then the response is 405, not 401")
			resp = sendMCPRequest(http.MethodGet, authHost, "/secure", port, nil,
				map[string]string{"MCP-Protocol-Version": mcpProtocolVersion})
			Expect(resp.err).ToNot(HaveOccurred())
			Expect(resp.status).To(Equal(http.StatusMethodNotAllowed), "body: %s", resp.body)

			By("When a POST without credentials and without Mcp-Method is sent to /secure, then the response is 400, not 401")
			resp = sendMCPRequest(http.MethodPost, authHost, "/secure", port, newJSONRPCBody("tools/list"),
				map[string]string{"MCP-Protocol-Version": mcpProtocolVersion})
			Expect(resp.err).ToNot(HaveOccurred())
			Expect(resp.status).To(Equal(http.StatusBadRequest), "body: %s", resp.body)
		})
	})

	Context("Given a rule with a Basic AuthenticationFilter and a member credential", func() {
		const host = "auth-credential.example.com"
		files := []string{"mcp-route/auth-filter-credential.yaml"}

		BeforeAll(func() {
			resourceManager.AddTextReplacement("MCP_TEST_TOKEN", mcpTestToken)
			Expect(resourceManager.ApplyFromFiles(files, namespace)).To(Succeed())
		})

		AfterAll(func() {
			Expect(resourceManager.DeleteFromFiles(files, namespace)).To(Succeed())
			resourceManager.RemoveTextReplacement("MCP_TEST_TOKEN")
		})

		It("When a client authenticates with Basic, then mcp-a receives only the configured Bearer token, "+
			"and a client without credentials gets 401", func() {
			By("When a client sends valid Basic credentials")
			sent, _ := sendUntilOK(host, "/secure", map[string]string{"Authorization": "Basic dXNlcjE6cGFzc3dvcmQx"})

			By("Then mcp-a receives exactly one Authorization header: the configured Bearer token")
			Expect(findMCPRecord(namespace, "mcp-a", sent).Authorization).To(Equal([]string{"Bearer " + mcpTestToken}))

			By("When a client sends no credentials, then the response is 401")
			expectStatus(host, "/secure", http.StatusUnauthorized)
		})
	})

	Context("Given a rule with a JWT AuthenticationFilter mapping a claim to Authorization "+
		"and a member credential (NGINX Plus)", func() {
		const host = "auth-credential-jwt.example.com"

		var (
			files     = []string{"mcp-route/auth-filter-jwt-credential.yaml"}
			jwtHelper *JWTTestHelper
			jwksCred  *core.Secret
		)

		BeforeAll(func() {
			if !*plusEnabled {
				Skip("Skipping NGINX Plus JWT AuthenticationFilter test on NGINX OSS")
			}

			var err error
			jwtHelper, err = NewJWTTestHelper("mcp-test-key-id")
			Expect(err).ToNot(HaveOccurred())

			jwksCred = &core.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "mcp-jwks", Namespace: namespace},
				Type:       core.SecretTypeOpaque,
				StringData: map[string]string{"auth": jwtHelper.JWKS},
			}
			Expect(resourceManager.Apply([]client.Object{jwksCred})).To(Succeed())

			resourceManager.AddTextReplacement("MCP_TEST_TOKEN", mcpTestToken)
			Expect(resourceManager.ApplyFromFiles(files, namespace)).To(Succeed())
		})

		AfterAll(func() {
			if jwtHelper == nil {
				return
			}

			Expect(resourceManager.DeleteFromFiles(files, namespace)).To(Succeed())
			resourceManager.RemoveTextReplacement("MCP_TEST_TOKEN")

			ctx, cancel := context.WithTimeout(context.Background(), timeoutConfig.DeleteTimeout)
			defer cancel()
			Expect(resourceManager.Delete(ctx, jwksCred, nil)).To(Succeed())

			jwtHelper.Cleanup()
		})

		It("When a client sends a valid JWT, then mcp-a receives only the configured Bearer token "+
			"and the route warns that the filter's Authorization header is not sent", func() {
			By("When a client sends a valid JWT")
			sent, _ := sendUntilOK(host, "/secure", map[string]string{"Authorization": "Bearer " + jwtHelper.Token})

			By("Then mcp-a receives exactly one Authorization header: the configured Bearer token")
			Expect(findMCPRecord(namespace, "mcp-a", sent).Authorization).To(Equal([]string{"Bearer " + mcpTestToken}))

			By("Then the route is Accepted with an UnsupportedField warning")
			expectMCPRouteCondition(routeNsName("auth-credential-jwt"), "", gatewayv1.RouteConditionAccepted,
				metav1.ConditionTrue, "UnsupportedField")

			By("When a client sends no JWT, then the response is 401")
			expectStatus(host, "/secure", http.StatusUnauthorized)
		})
	})

	// Kept last: the NGINX container logs depend on the log level of the NGINX agent, and this Describe is Ordered,
	// so a failure skips every spec after it. Only being last keeps it from hiding the results of the other specs.
	Context("Given a member with a credential Secret", func() {
		files := []string{"mcp-route/credentials.yaml"}

		BeforeAll(func() {
			resourceManager.AddTextReplacement("MCP_TEST_TOKEN", mcpTestToken)
			Expect(resourceManager.ApplyFromFiles(files, namespace)).To(Succeed())
		})

		AfterAll(func() {
			Expect(resourceManager.DeleteFromFiles(files, namespace)).To(Succeed())
			resourceManager.RemoveTextReplacement("MCP_TEST_TOKEN")
		})

		It("When requests are proxied to the member, then the token does not appear in the NGINX container logs",
			func() {
				expectServedBy("credentials.example.com", "/with", "mcp-a", nil)

				nginxLogs, err := resourceManager.GetPodLogs(
					namespace, nginxPodName, &core.PodLogOptions{Container: nginxContainerName},
				)
				Expect(err).ToNot(HaveOccurred())
				Expect(nginxLogs).ToNot(ContainSubstring(mcpTestToken))
			})
	})
})

type mcpResponse struct {
	err     error
	headers http.Header
	body    []byte
	status  int
}

// mcpServerRecord mirrors one request record of tests/mcp-mock.
type mcpServerRecord struct {
	Method              string   `json:"method"`
	MCPMethod           string   `json:"mcpMethod"`
	ProtocolVersion     string   `json:"protocolVersion"`
	Path                string   `json:"path"`
	ResponseContentType string   `json:"responseContentType"`
	Authorization       []string `json:"authorization"`
	Body                []byte   `json:"body"`
	ResponseBody        []byte   `json:"responseBody"`
}

type mcpServerLog struct {
	Requests []mcpServerRecord `json:"requests"`
	Count    int               `json:"count"`
}

// newJSONRPCBody returns a single JSON-RPC request with a unique id, so the server-side record of
// this exact request can be found.
func newJSONRPCBody(method string) []byte {
	return fmt.Appendf(nil, `{"jsonrpc":"2.0","id":"req-%d","method":%q,"params":{}}`,
		time.Now().UnixNano(), method)
}

// sendMCPRequest POSTs body to http://<host><path> via the NGINX address and port.
func sendMCPRequest(
	method, host, path string,
	port int,
	body []byte,
	headers ...map[string]string,
) mcpResponse {
	req, err := newMCPRequest(context.Background(), method, host, path, port, body, headers...)
	if err != nil {
		return mcpResponse{err: err}
	}

	resp, err := (&http.Client{Timeout: timeoutConfig.RequestTimeout}).Do(req)
	if err != nil {
		GinkgoWriter.Printf("MCP request to %s%s failed: %v\n", host, path, err)
		return mcpResponse{err: err}
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	GinkgoWriter.Printf("MCP request to %s%s: %d, server %q\n", host, path, resp.StatusCode,
		resp.Header.Get("X-Mcp-Server"))

	return mcpResponse{status: resp.StatusCode, headers: resp.Header, body: respBody, err: err}
}

func newMCPRequest(
	ctx context.Context,
	method, host, path string,
	port int,
	body []byte,
	headers ...map[string]string,
) (*http.Request, error) {
	url := "http://" + net.JoinHostPort(address, strconv.Itoa(port)) + path

	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}

	req, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return nil, err
	}

	req.Host = host
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for _, h := range headers {
		for k, v := range h {
			req.Header.Set(k, v)
		}
	}

	return req, nil
}

// openMCPStream sends an MCP request and returns the response without reading the body, so a test can
// observe when each event of a streamed response arrives. The stream ends when ctx is done.
func openMCPStream(
	ctx context.Context,
	host, path string,
	port int,
	mcpMethod string,
) (*http.Response, error) {
	req, err := newMCPRequest(ctx, http.MethodPost, host, path, port, newJSONRPCBody(mcpMethod), map[string]string{
		"Mcp-Method":           mcpMethod,
		"MCP-Protocol-Version": "2026-07-28",
	})
	if err != nil {
		return nil, err
	}

	// No client timeout: it would also bound the time spent reading the body.
	return (&http.Client{}).Do(req)
}

// getMCPServerLog reads the mock's request log from its admin port through the API server Service
// proxy, bypassing NGINX.
func getMCPServerLog(namespace, service string) mcpServerLog {
	GinkgoHelper()
	var log mcpServerLog
	Eventually(func(g Gomega) {
		ctx, cancel := context.WithTimeout(context.Background(), timeoutConfig.GetTimeout)
		defer cancel()

		raw, err := resourceManager.ClientGoClient.CoreV1().Services(namespace).
			ProxyGet("http", service, "admin", "/requests", nil).DoRaw(ctx)
		g.Expect(err).ToNot(HaveOccurred())
		g.Expect(json.Unmarshal(raw, &log)).To(Succeed())
	}).
		WithTimeout(timeoutConfig.RequestTimeout).
		WithPolling(500 * time.Millisecond).
		Should(Succeed())

	return log
}

// findMCPRecord returns the record of the request whose body is sent.
func findMCPRecord(namespace, service string, sent []byte) mcpServerRecord {
	GinkgoHelper()
	for _, r := range getMCPServerLog(namespace, service).Requests {
		if bytes.Equal(r.Body, sent) {
			return r
		}
	}
	Fail(fmt.Sprintf("%s/%s did not receive the request body %s byte-identical", namespace, service, sent))
	return mcpServerRecord{}
}

// expectMCPRouteCondition polls until the MCPRoute's parent status for the Gateway "gateway"
// (and sectionName, when set) has the condition with the given status, and with the reason when set.
func expectMCPRouteCondition(
	nsName types.NamespacedName,
	sectionName string,
	condType gatewayv1.RouteConditionType,
	status metav1.ConditionStatus,
	reason string,
) {
	GinkgoHelper()
	Eventually(func(g Gomega) {
		var route ngfAPI.MCPRoute
		g.Expect(resourceManager.Get(context.Background(), nsName, &route)).To(Succeed())

		var parent *gatewayv1.RouteParentStatus
		for i := range route.Status.Parents {
			p := &route.Status.Parents[i]
			if p.ControllerName != gatewayv1.GatewayController(framework.NgfControllerName) ||
				p.ParentRef.Name != "gateway" {
				continue
			}
			if sectionName != "" && (p.ParentRef.SectionName == nil || string(*p.ParentRef.SectionName) != sectionName) {
				continue
			}
			parent = p
			break
		}
		g.Expect(parent).ToNot(BeNil(), "no parent status for Gateway %q section %q", "gateway", sectionName)

		cond := meta.FindStatusCondition(parent.Conditions, string(condType))
		g.Expect(cond).ToNot(BeNil(), "condition %q not yet present", condType)
		g.Expect(cond.Status).To(Equal(status), "condition %q status", condType)
		if reason != "" {
			g.Expect(cond.Reason).To(Equal(reason), "condition %q reason", condType)
		}
	}).
		WithTimeout(timeoutConfig.GetStatusTimeout).
		WithPolling(500*time.Millisecond).
		Should(Succeed(), "MCPRoute %s did not reach %s=%s/%s", nsName, condType, status, reason)
}
