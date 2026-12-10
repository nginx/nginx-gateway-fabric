package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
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

// The MCP servers are tests/mcp-mock. Each answers with X-Mcp-Server: <name> and records every
// request it receives; the record is read from the Service's admin port through the API server
// Service proxy, so it never goes through NGINX or an MCPRoute.
var _ = Describe("MCPRoute", Ordered, Label("functional", "mcp-route"), func() {
	const (
		mcpProtocolVersion = "2026-07-28"
		unsupportedField   = "UnsupportedField"
	)

	var (
		baseFiles = []string{
			"mcp-route/nginx-proxy.yaml",
			"mcp-route/servers.yaml",
			"mcp-route/gateway.yaml",
		}

		namespace      string
		otherNamespace string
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
		return sendMCPRequest(host, path, port, body, map[string]string{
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
					metav1.ConditionTrue, string(gatewayv1.RouteReasonAccepted), "")
				expectMCPRouteCondition(routeNsName("single"), "", gatewayv1.RouteConditionResolvedRefs,
					metav1.ConditionTrue, string(gatewayv1.RouteReasonResolvedRefs), "")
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
	})

	Context("Given an MCPRoute whose rule lists two backendRefs, mcp-a then mcp-b", func() {
		files := []string{"mcp-route/two-backends.yaml"}

		BeforeAll(func() {
			Expect(resourceManager.ApplyFromFiles(files, namespace)).To(Succeed())
		})

		AfterAll(func() {
			Expect(resourceManager.DeleteFromFiles(files, namespace)).To(Succeed())
		})

		It("When an MCP request is sent to the rule's path, then it is answered by mcp-a, "+
			"the route reports Accepted=True/UnsupportedField naming the ignored backendRef, and mcp-b receives nothing",
			func() {
				By("Given the request count of mcp-b")
				before := getMCPServerLog(namespace, "mcp-b").Count

				By("When MCP requests are sent to /mcp")
				expectServedBy("two-backends.example.com", "/mcp", "mcp-a", nil)
				for range 5 {
					resp := send("two-backends.example.com", "/mcp", "tools/list", newJSONRPCBody("tools/list"), nil)
					Expect(resp.err).ToNot(HaveOccurred())
					Expect(resp.status).To(Equal(http.StatusOK))
					Expect(resp.headers.Get("X-Mcp-Server")).To(Equal("mcp-a"))
				}

				By("Then the route reports Accepted=True with reason UnsupportedField naming mcp-b")
				expectMCPRouteCondition(routeNsName("two-backends"), "", gatewayv1.RouteConditionAccepted,
					metav1.ConditionTrue, unsupportedField, "mcp-b")

				By("Then mcp-b received no request")
				Expect(getMCPServerLog(namespace, "mcp-b").Count).To(Equal(before))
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
					metav1.ConditionTrue, "", "")
				expectMCPRouteCondition(routeNsName(tc.route), "", gatewayv1.RouteConditionResolvedRefs,
					metav1.ConditionFalse, string(tc.reason), "")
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
				metav1.ConditionTrue, string(gatewayv1.RouteReasonResolvedRefs), "")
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
				metav1.ConditionFalse, string(gatewayv1.RouteReasonNotAllowedByListeners), "")

			By("Then the attachments to mcp and default report Accepted=True and are served")
			expectMCPRouteCondition(routeNsName("on-mcp"), "mcp", gatewayv1.RouteConditionAccepted,
				metav1.ConditionTrue, string(gatewayv1.RouteReasonAccepted), "")
			expectMCPRouteCondition(routeNsName("on-default"), "default", gatewayv1.RouteConditionAccepted,
				metav1.ConditionTrue, string(gatewayv1.RouteReasonAccepted), "")
			expectServedBy("mcp.listeners.test", "/mcp", "mcp-a", nil)
			expectServedBy("default.listeners.test", "/mcp", "mcp-a", nil)

			By("Then the endpoint is not served on listener restricted")
			before := getMCPServerLog(namespace, "mcp-a").Count
			resp := send("restricted.listeners.test", "/mcp", "tools/list", newJSONRPCBody("tools/list"), nil)
			Expect(resp.err).ToNot(HaveOccurred())
			Expect(resp.status).ToNot(Equal(http.StatusOK), "body: %s", resp.body)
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

			Expect(resourceManager.ApplyFromFiles(files, namespace)).To(Succeed())
		})

		AfterAll(func() {
			resourceManager.RemoveTextReplacement("KUBE_DNS_IP")
			Expect(resourceManager.DeleteFromFiles(files, namespace)).To(Succeed())
			// Restore the NginxProxy without a resolver.
			Expect(resourceManager.ApplyFromFiles(npFiles, namespace)).To(Succeed())
		})

		It("When the NginxProxy has no DNS resolver the route reports ResolvedRefs=False/UnsupportedValue "+
			"and returns 500, and when it configures one an MCP request is answered by mcp-a with ResolvedRefs=True",
			func() {
				By("Given the Gateway's NginxProxy has no DNS resolver")
				Expect(resourceManager.ApplyFromFiles(npFiles, namespace)).To(Succeed())

				By("Then the route reports ResolvedRefs=False/UnsupportedValue and the endpoint returns 500")
				expectMCPRouteCondition(routeNsName("external-name"), "", gatewayv1.RouteConditionResolvedRefs,
					metav1.ConditionFalse, string(gatewayv1.RouteReasonUnsupportedValue), "")
				expectStatus("external-name.example.com", "/mcp", http.StatusInternalServerError)

				By("When the Gateway's NginxProxy configures a DNS resolver")
				Expect(resourceManager.ApplyFromFiles(dnsFiles, namespace)).To(Succeed())

				By("Then the route reports ResolvedRefs=True and an MCP request is answered by mcp-a")
				expectMCPRouteCondition(routeNsName("external-name"), "", gatewayv1.RouteConditionResolvedRefs,
					metav1.ConditionTrue, string(gatewayv1.RouteReasonResolvedRefs), "")
				expectServedBy("external-name.example.com", "/mcp", "mcp-a", nil)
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
func sendMCPRequest(host, path string, port int, body []byte, headers ...map[string]string) mcpResponse {
	url := "http://" + net.JoinHostPort(address, strconv.Itoa(port)) + path
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return mcpResponse{err: err}
	}
	req.Host = host
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for _, h := range headers {
		for k, v := range h {
			req.Header.Set(k, v)
		}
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
// (and sectionName, when set) has the condition with the given status, and with the reason and a
// message containing msgSubstring when those are set.
func expectMCPRouteCondition(
	nsName types.NamespacedName,
	sectionName string,
	condType gatewayv1.RouteConditionType,
	status metav1.ConditionStatus,
	reason string,
	msgSubstring string,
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
		if msgSubstring != "" {
			g.Expect(cond.Message).To(ContainSubstring(msgSubstring), "condition %q message", condType)
		}
	}).
		WithTimeout(timeoutConfig.GetStatusTimeout).
		WithPolling(500*time.Millisecond).
		Should(Succeed(), "MCPRoute %s did not reach %s=%s/%s", nsName, condType, status, reason)
}
