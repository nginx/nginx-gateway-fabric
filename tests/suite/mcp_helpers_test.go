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
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	ngfAPI "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/conditions"
	"github.com/nginx/nginx-gateway-fabric/v2/tests/framework"
)

// Helpers for tests that send MCP traffic through an MCPRoute. The MCP servers are tests/mcp-mock.

const (
	mcpProtocolVersion = "2026-07-28"
	// mcpReadTimeout is the proxy_read_timeout of MCPRoute members, so that idle streams stay open.
	mcpReadTimeout = "1h"
)

// mcpClient sends MCP requests to NGINX on port.
type mcpClient struct {
	port int
}

// send sends one MCP request and returns the response; body is the JSON-RPC request.
func (c mcpClient) send(host, path, mcpMethod string, body []byte, extraHeaders map[string]string) mcpResponse {
	GinkgoHelper()
	return sendMCPRequest(http.MethodPost, host, path, c.port, body, map[string]string{
		"Mcp-Method":           mcpMethod,
		"MCP-Protocol-Version": mcpProtocolVersion,
	}, extraHeaders)
}

// expectServedBy polls until an MCP request to host+path gets 200 from the named server.
func (c mcpClient) expectServedBy(host, path, server string, extraHeaders map[string]string) {
	GinkgoHelper()
	Eventually(func(g Gomega) {
		resp := c.send(host, path, "tools/list", newJSONRPCBody("tools/list"), extraHeaders)
		g.Expect(resp.err).ToNot(HaveOccurred())
		g.Expect(resp.status).To(Equal(http.StatusOK), "body: %s", resp.body)
		g.Expect(resp.headers.Get("X-Mcp-Server")).To(Equal(server))
	}).
		WithTimeout(timeoutConfig.RequestTimeout).
		WithPolling(500*time.Millisecond).
		Should(Succeed(), "%s%s should be answered by %s", host, path, server)
}

// sendUntilOK sends an MCP request until it gets 200 and returns the body that was sent with the response.
func (c mcpClient) sendUntilOK(host, path string, extraHeaders map[string]string) ([]byte, mcpResponse) {
	GinkgoHelper()
	var (
		sent []byte
		resp mcpResponse
	)
	Eventually(func(g Gomega) {
		sent = newJSONRPCBody("tools/list")
		resp = c.send(host, path, "tools/list", sent, extraHeaders)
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
func (c mcpClient) openStream(ctx context.Context, host, path, mcpMethod string) *http.Response {
	GinkgoHelper()
	var resp *http.Response
	Eventually(func(g Gomega) {
		var err error
		resp, err = openMCPStream(ctx, host, path, c.port, mcpMethod)
		g.Expect(err).ToNot(HaveOccurred())
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
		}
		g.Expect(resp.StatusCode).To(Equal(http.StatusOK))
	}).WithTimeout(timeoutConfig.RequestTimeout).WithPolling(500 * time.Millisecond).Should(Succeed())

	return resp
}

// expectStatusWithHeaders polls until an MCP request to host+path gets status.
func (c mcpClient) expectStatusWithHeaders(host, path string, status int, extraHeaders map[string]string) {
	GinkgoHelper()
	Eventually(func(g Gomega) {
		resp := c.send(host, path, "tools/list", newJSONRPCBody("tools/list"), extraHeaders)
		g.Expect(resp.err).ToNot(HaveOccurred())
		g.Expect(resp.status).To(Equal(status), "body: %s", resp.body)
	}).
		WithTimeout(timeoutConfig.RequestTimeout).
		WithPolling(500*time.Millisecond).
		Should(Succeed(), "%s%s should return %d", host, path, status)
}

func (c mcpClient) expectStatus(host, path string, status int) {
	GinkgoHelper()
	c.expectStatusWithHeaders(host, path, status, nil)
}

// expectMCPPolicyAffected waits until the policy is Accepted with the MCPRoute as ancestor, and the MCPRoute
// reports the policy's <Kind>Affected condition.
func expectMCPPolicyAffected(policy framework.Policy, policyNsName, routeNsName types.NamespacedName, condType string) {
	GinkgoHelper()
	Expect(resourceManager.WaitForPolicyStatus(
		policyNsName, policy, framework.PolicyAccepted, framework.AncestorsMatchTargetRefs,
	)).To(Succeed())
	expectMCPRouteCondition(routeNsName, "", gatewayv1.RouteConditionType(condType),
		metav1.ConditionTrue, string(conditions.PolicyAffectedReason))
}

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
		"MCP-Protocol-Version": mcpProtocolVersion,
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

// mcpLocationDirectives returns the directives of the /mcp location in the server for host, with the
// directives of the files it includes in place of each include. A missing location fails g, so inside Eventually
// it is retried.
func mcpLocationDirectives(g Gomega, conf *framework.Payload, host string) framework.Directives {
	const path = "/mcp"
	return findLocationDirectives(g, conf, host, func(locPath string) bool { return locPath == path }, path)
}

// mcpMemberLocationDirectives returns the directives, with includes expanded, of the internal member location of
// the server for host whose path ends with suffix, for example "-member0-call". A missing location fails g, so
// inside Eventually it is retried.
func mcpMemberLocationDirectives(g Gomega, conf *framework.Payload, host, suffix string) framework.Directives {
	return findLocationDirectives(
		g,
		conf,
		host,
		func(locPath string) bool { return strings.HasSuffix(locPath, suffix) },
		"ending with "+suffix,
	)
}

func findLocationDirectives(
	g Gomega,
	conf *framework.Payload,
	host string,
	matches func(string) bool,
	desc string,
) framework.Directives {
	for _, file := range conf.Config {
		for _, server := range file.Parsed {
			if server.Directive != "server" || !serverHasName(server, host) {
				continue
			}
			for _, loc := range server.Block {
				if loc.Directive == "location" && len(loc.Args) > 0 && matches(loc.Args[len(loc.Args)-1]) {
					return expandIncludes(conf, loc.Block)
				}
			}
		}
	}
	g.Expect(false).To(BeTrue(), "no location %s in server %s", desc, host)
	return nil
}

func serverHasName(server *framework.Directive, host string) bool {
	for _, d := range server.Block {
		if d.Directive == "server_name" && len(d.Args) > 0 && d.Args[0] == host {
			return true
		}
	}
	return false
}

func expandIncludes(conf *framework.Payload, directives framework.Directives) framework.Directives {
	var expanded framework.Directives
	for _, d := range directives {
		if d.Directive != "include" {
			expanded = append(expanded, d)
			continue
		}
		for _, idx := range d.Includes {
			expanded = append(expanded, expandIncludes(conf, conf.Config[idx].Parsed)...)
		}
	}
	return expanded
}

// directiveValues returns the arguments of each occurrence of the directive, so a test can check both its
// value and how many times it appears.
func directiveValues(directives framework.Directives, name string) []string {
	var values []string
	for _, d := range directives {
		if d.Directive == name {
			values = append(values, strings.Join(d.Args, " "))
		}
	}
	return values
}
