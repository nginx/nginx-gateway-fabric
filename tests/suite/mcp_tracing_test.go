package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	dto "github.com/prometheus/client_model/go"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	ngfAPIv1alpha1 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	ngfAPIv1alpha2 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha2"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
	"github.com/nginx/nginx-gateway-fabric/v2/tests/framework"
)

// The MCP tracing test checks that NGINX exports MCP span attributes and that an OpenTelemetry Collector
// can turn them into metrics. It runs Serial because it installs its own collector in the namespace that
// the Tracing test also uses.
var _ = Describe("MCP Tracing", Serial, Ordered, FlakeAttempts(2), Label("functional", "tracing", "mcp"), func() {
	const (
		collectorValuesFile = "manifests/telemetry/collector-values-mcp.yaml"
		mcpHost             = "mcp.example.com"
		helloHost           = "hello.example.com"
		grpcPolicyName      = "grpc-tracing"
		metricsPerTool      = 5
	)

	var (
		files = []string{
			"mcp-tracing/mcp-server.yaml",
			"mcp-tracing/gateway.yaml",
			"mcp-tracing/routes.yaml",
			"mcp-tracing/policies.yaml",
		}
		grpcFile = "mcp-tracing/grpc-route.yaml"

		namespace        string
		collectorPodName string
		mcpURL           string
		helloURL         string
		metricsScraper   *framework.CollectorMetricsScraper
	)

	updateNginxProxyTelemetrySpec := func(telemetry ngfAPIv1alpha2.Telemetry) {
		ctx, cancel := context.WithTimeout(context.Background(), timeoutConfig.UpdateTimeout)
		defer cancel()

		key := types.NamespacedName{Name: fmt.Sprintf("%s-proxy-config", releaseName), Namespace: ngfNamespace}
		var nginxProxy ngfAPIv1alpha2.NginxProxy
		Expect(resourceManager.Get(ctx, key, &nginxProxy)).To(Succeed())

		nginxProxy.Spec.Telemetry = &telemetry

		Expect(resourceManager.Update(ctx, &nginxProxy, nil)).To(Succeed())
	}

	BeforeAll(func() {
		namespace = fmt.Sprintf("mcp-tracing-%d", GinkgoParallelProcess())

		output, err := framework.InstallCollector(collectorValuesFile)
		Expect(err).ToNot(HaveOccurred(), string(output))

		collectorPodName, err = framework.GetCollectorPodName(resourceManager)
		Expect(err).ToNot(HaveOccurred())

		metricsScraper, err = framework.NewCollectorMetricsScraper(resourceManager, collectorPodName, getFreeLocalPort())
		Expect(err).ToNot(HaveOccurred())

		// Every MCP key is listed without a value, so NGINX fills in the values. "team" is a literal that the
		// ObservabilityPolicy on the MCP route overrides.
		mcpKeys := []string{
			"mcp.method.name",
			"gen_ai.tool.name",
			"gen_ai.operation.name",
			"error.type",
			"rpc.status_code",
			"jsonrpc.request.id",
			"mcp.protocol.version",
			"mcp.client.name",
			"mcp.server.name",
		}
		spanAttributes := []ngfAPIv1alpha1.SpanAttribute{{Key: "team", Value: "platform"}}
		for _, key := range mcpKeys {
			spanAttributes = append(spanAttributes, ngfAPIv1alpha1.SpanAttribute{Key: key})
		}

		updateNginxProxyTelemetrySpec(ngfAPIv1alpha2.Telemetry{
			Exporter: &ngfAPIv1alpha2.TelemetryExporter{
				Endpoint: helpers.GetPointer("otel-collector-opentelemetry-collector.collector.svc:4317"),
				Interval: helpers.GetPointer(ngfAPIv1alpha1.Duration("1s")),
			},
			ServiceName:    helpers.GetPointer("mcp-test-svc"),
			SpanAttributes: spanAttributes,
		})

		ns := &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace}}
		Expect(resourceManager.Apply([]client.Object{ns})).To(Succeed())
		Expect(resourceManager.ApplyFromFiles(files, namespace)).To(Succeed())
		Expect(resourceManager.WaitForAppsToBeReady(namespace)).To(Succeed())

		for _, name := range []string{"mcp-tracing", "hello-tracing"} {
			Expect(resourceManager.WaitForPolicyStatus(
				types.NamespacedName{Name: name, Namespace: namespace},
				&ngfAPIv1alpha2.ObservabilityPolicy{},
				framework.PolicyAccepted,
				framework.AncestorsMatchTargetRefs,
			)).To(Succeed())
		}

		nginxPodNames, err := resourceManager.GetReadyNginxPodNames(namespace, timeoutConfig.GetStatusTimeout)
		Expect(err).ToNot(HaveOccurred())
		Expect(nginxPodNames).To(HaveLen(1))

		setUpPortForward(nginxPodNames[0], namespace)

		port := helpers.BuildPortFwdPort(80, portFwdPort)
		mcpURL = helpers.BuildPortFwdURL(mcpHost, port) + "/mcp"
		helloURL = helpers.BuildPortFwdURL(helloHost, port) + "/hello"
	})

	AfterAll(func() {
		framework.AddNginxLogsAndEventsToReport(resourceManager, namespace)

		if metricsScraper != nil {
			metricsScraper.Stop()
		}

		cleanUpPortForward()

		Expect(resourceManager.DeleteFromFiles(append(files, grpcFile), namespace)).To(Succeed())
		Expect(resourceManager.DeleteNamespace(namespace)).To(Succeed())

		updateNginxProxyTelemetrySpec(ngfAPIv1alpha2.Telemetry{})

		output, err := framework.UninstallCollector(resourceManager)
		Expect(err).ToNot(HaveOccurred(), string(output))
	})

	// post sends a POST request to url and returns the status code.
	post := func(url, body string, headers map[string]string) (int, error) {
		allHeaders := map[string]string{
			"Content-Type": "application/json",
			"Accept":       "application/json, text/event-stream",
		}
		for k, v := range headers {
			allHeaders[k] = v
		}

		resp, err := framework.Post(framework.Request{
			URL:     url,
			Address: address,
			Body:    strings.NewReader(body),
			Headers: allHeaders,
			Timeout: timeoutConfig.RequestTimeout,
		})
		if err != nil {
			return 0, err
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)

		return resp.StatusCode, nil
	}

	// mustPost sends a POST request and checks the status code, retrying until the route is ready.
	mustPost := func(url, body string, headers map[string]string, expStatus int) {
		Eventually(func() (int, error) {
			return post(url, body, headers)
		}).
			WithTimeout(timeoutConfig.RequestTimeout * 5).
			WithPolling(500 * time.Millisecond).
			Should(Equal(expStatus))
	}

	toolCall := func(id int, tool, clientName string) string {
		meta := ""
		if clientName != "" {
			meta = fmt.Sprintf(`,"_meta":{"io.modelcontextprotocol/clientInfo":{"name":%q}}`, clientName)
		}

		return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":%q%s}}`, id, tool, meta)
	}

	collectorLogs := func() string {
		logs, err := resourceManager.GetPodLogs(framework.CollectorNamespace, collectorPodName, &core.PodLogOptions{})
		Expect(err).ToNot(HaveOccurred())

		return logs
	}

	It("exports MCP span attributes", func() {
		const initialize = `{"jsonrpc":"2.0","id":1001,"method":"initialize",` +
			`"params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"claude-code"}}}`

		sendRequests := func() {
			mustPost(mcpURL, initialize, nil, http.StatusOK)
			mustPost(
				mcpURL,
				toolCall(1002, "get_forecast", "cursor"),
				map[string]string{"MCP-Protocol-Version": "2025-06-18"},
				http.StatusOK,
			)
			mustPost(mcpURL, toolCall(1003, "bad_args", ""), nil, http.StatusOK)
			mustPost(mcpURL, toolCall(1004, "crash", ""), nil, http.StatusServiceUnavailable)
			mustPost(mcpURL, toolCall(1005, "stream", ""), nil, http.StatusOK)
			mustPost(mcpURL, toolCall(1008, "tool_error", ""), nil, http.StatusOK)
			mustPost(mcpURL, `{"jsonrpc":"2.0","id":null,"method":"ping"}`, nil, http.StatusOK)
			mustPost(mcpURL, `{"jsonrpc":"2.0","id":1006,"method":"made/up"}`, nil, http.StatusOK)
			// Bodies that aren't JSON-RPC 2.0 are proxied with empty MCP attributes. They have no usable
			// request ID, so their spans are found by path.
			mustPost(mcpURL+"/no-jsonrpc", `{"id":1007,"method":"tools/call","params":{"name":"x"}}`, nil, http.StatusOK)
			mustPost(mcpURL+"/not-json", `not json`, nil, http.StatusOK)

			Eventually(func() (int, error) {
				resp, err := framework.Get(framework.Request{
					URL:     helloURL,
					Address: address,
					Timeout: timeoutConfig.RequestTimeout,
				})
				return resp.StatusCode, err
			}).WithTimeout(timeoutConfig.RequestTimeout * 5).WithPolling(500 * time.Millisecond).Should(Equal(http.StatusOK))
		}

		// Attributes expected on every span of the MCP route: the policy values win over the NginxProxy values.
		policyAttrs := map[string]string{
			"team":            "weather-team",
			"mcp.server.name": "weather-server",
		}
		emptyRequestAttrs := map[string]string{
			"mcp.method.name":       "",
			"gen_ai.tool.name":      "",
			"gen_ai.operation.name": "",
			"jsonrpc.request.id":    "",
			"mcp.protocol.version":  "",
			"mcp.client.name":       "",
		}

		type expectedSpan struct {
			attrs   map[string]string
			findBy  func(s otelSpan) bool
			desc    string
			name    string
			mcpSpan bool
		}

		byRequestID := func(id string) func(s otelSpan) bool {
			return func(s otelSpan) bool { return s.attrs["jsonrpc.request.id"] == id }
		}
		byName := func(name string) func(s otelSpan) bool {
			return func(s otelSpan) bool { return s.name == name }
		}

		expected := []expectedSpan{
			{
				desc:    "initialize",
				findBy:  byRequestID("1001"),
				name:    "initialize",
				mcpSpan: true,
				attrs: map[string]string{
					"mcp.method.name":      "initialize",
					"mcp.protocol.version": "2025-06-18",
					"mcp.client.name":      "claude-code",
					"gen_ai.tool.name":     "",
					"error.type":           "",
					"rpc.status_code":      "",
				},
			},
			{
				desc:    "tools/call with protocol version header and _meta client",
				findBy:  byRequestID("1002"),
				name:    "tools/call get_forecast",
				mcpSpan: true,
				attrs: map[string]string{
					"mcp.method.name":       "tools/call",
					"gen_ai.tool.name":      "get_forecast",
					"gen_ai.operation.name": "execute_tool",
					"mcp.protocol.version":  "2025-06-18",
					"mcp.client.name":       "cursor",
					"error.type":            "",
					"rpc.status_code":       "",
				},
			},
			{
				desc:    "JSON-RPC error",
				findBy:  byRequestID("1003"),
				name:    "tools/call bad_args",
				mcpSpan: true,
				attrs: map[string]string{
					"gen_ai.tool.name": "bad_args",
					"rpc.status_code":  "-32602",
					"error.type":       "-32602",
				},
			},
			{
				desc:    "HTTP error",
				findBy:  byRequestID("1004"),
				name:    "tools/call crash",
				mcpSpan: true,
				attrs: map[string]string{
					"gen_ai.tool.name": "crash",
					"error.type":       "503",
					"rpc.status_code":  "",
				},
			},
			{
				desc:    "SSE response is not read",
				findBy:  byRequestID("1005"),
				name:    "tools/call stream",
				mcpSpan: true,
				attrs: map[string]string{
					"gen_ai.tool.name": "stream",
					"rpc.status_code":  "",
					"error.type":       "",
				},
			},
			{
				desc:    "tool result with isError",
				findBy:  byRequestID("1008"),
				name:    "tools/call tool_error",
				mcpSpan: true,
				attrs: map[string]string{
					"gen_ai.tool.name": "tool_error",
					"error.type":       "_OTHER",
					"rpc.status_code":  "",
				},
			},
			{
				desc:    "unknown method",
				findBy:  byRequestID("1006"),
				name:    "_OTHER",
				mcpSpan: true,
				attrs: map[string]string{
					"mcp.method.name":  "_OTHER",
					"rpc.status_code":  "-32601",
					"error.type":       "-32601",
					"gen_ai.tool.name": "",
				},
			},
			{
				desc:    "null id",
				findBy:  byName("ping"),
				name:    "ping",
				mcpSpan: true,
				attrs: map[string]string{
					"mcp.method.name":    "ping",
					"jsonrpc.request.id": "",
				},
			},
			{
				desc:    "body without jsonrpc 2.0",
				findBy:  byName("/mcp/no-jsonrpc"),
				name:    "/mcp/no-jsonrpc",
				mcpSpan: true,
				attrs:   emptyRequestAttrs,
			},
			{
				desc:    "body that isn't JSON",
				findBy:  byName("/mcp/not-json"),
				name:    "/mcp/not-json",
				mcpSpan: true,
				// The mock server answers with a JSON-RPC parse error, which is read from the response.
				attrs: mergeAttrs(emptyRequestAttrs, map[string]string{
					"error.type":      "-32700",
					"rpc.status_code": "-32700",
				}),
			},
			{
				desc:   "route without MCP policy keys",
				findBy: byName("/hello"),
				name:   "/hello",
				attrs: map[string]string{
					"team":                  "platform",
					"mcp.method.name":       "",
					"gen_ai.tool.name":      "",
					"gen_ai.operation.name": "",
					"error.type":            "",
					"rpc.status_code":       "",
					"jsonrpc.request.id":    "",
					"mcp.protocol.version":  "",
					"mcp.client.name":       "",
					"mcp.server.name":       "",
				},
			},
		}

		sendRequests()
		lastSent := time.Now()

		Eventually(func(g Gomega) {
			spans := parseCollectorSpans(collectorLogs())

			// The policy status can be updated before NGINX is reloaded with the tracing configuration, so the
			// first requests may not be traced. Send them again if their spans haven't shown up.
			if time.Since(lastSent) > 30*time.Second {
				for _, exp := range expected {
					if _, found := findSpan(spans, exp.findBy); !found {
						sendRequests()
						lastSent = time.Now()
						break
					}
				}
			}

			for _, exp := range expected {
				span, found := findSpan(spans, exp.findBy)
				g.Expect(found).To(BeTrue(), "no span found for %q", exp.desc)
				g.Expect(span.name).To(Equal(exp.name), "span name for %q", exp.desc)

				attrs := exp.attrs
				if exp.mcpSpan {
					attrs = mergeAttrs(attrs, policyAttrs)
				}
				for key, value := range attrs {
					g.Expect(span.attrs).To(HaveKeyWithValue(key, value), "attribute %q for %q", key, exp.desc)
				}
			}
		}).WithTimeout(3 * time.Minute).WithPolling(5 * time.Second).Should(Succeed())
	})

	It("produces MCP metrics in the collector", func() {
		const initialize = `{"jsonrpc":"2.0","id":2000,"method":"initialize",` +
			`"params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"claude-code"}}}`
		mustPost(mcpURL, initialize, nil, http.StatusOK)

		toolStatus := map[string]int{
			"get_forecast": http.StatusOK,
			"get_alerts":   http.StatusOK,
			"bad_args":     http.StatusOK,
			"crash":        http.StatusServiceUnavailable,
			"tool_error":   http.StatusOK,
		}
		id := 2001
		for range metricsPerTool {
			for tool, status := range toolStatus {
				mustPost(mcpURL, toolCall(id, tool, "cursor"), nil, status)
				id++
			}
		}

		Eventually(func(g Gomega) {
			families, err := metricsScraper.Scrape(timeoutConfig.RequestTimeout)
			g.Expect(err).ToNot(HaveOccurred())

			calls := families["traces_span_metrics_calls_total"]
			g.Expect(calls).ToNot(BeNil(), "traces_span_metrics_calls_total not found")
			durations := families["traces_span_metrics_duration_milliseconds"]
			g.Expect(durations).ToNot(BeNil(), "traces_span_metrics_duration_milliseconds not found")

			// Calls per tool, with the policy values as labels.
			for tool := range toolStatus {
				labels := map[string]string{
					"mcp_method_name":       "tools/call",
					"gen_ai_tool_name":      tool,
					"gen_ai_operation_name": "execute_tool",
					"team":                  "weather-team",
					"mcp_server_name":       "weather-server",
				}
				g.Expect(sumCounters(framework.MetricsWithLabels(calls, labels))).
					To(BeNumerically(">=", metricsPerTool), "calls for tool %q", tool)
			}

			// Traffic by client.
			for _, clientName := range []string{"cursor", "claude-code"} {
				g.Expect(sumCounters(framework.MetricsWithLabels(calls, map[string]string{"mcp_client_name": clientName}))).
					To(BeNumerically(">=", 1), "calls for client %q", clientName)
			}

			// Errors: error.type is the JSON-RPC error code, the HTTP status, or _OTHER for a tool error.
			for tool, errorType := range map[string]string{
				"crash":      "503",
				"bad_args":   "-32602",
				"tool_error": "_OTHER",
			} {
				g.Expect(sumCounters(framework.MetricsWithLabels(calls, map[string]string{
					"gen_ai_tool_name": tool,
					"error_type":       errorType,
				}))).To(BeNumerically(">=", metricsPerTool), "error type %q for tool %q", errorType, tool)
			}
			g.Expect(sumCounters(framework.MetricsWithLabels(calls, map[string]string{
				"gen_ai_tool_name": "bad_args",
				"rpc_status_code":  "-32602",
			}))).To(BeNumerically(">=", metricsPerTool), "JSON-RPC errors for bad_args")

			// Tool latency: get_alerts takes about 300ms in the mock server, get_forecast answers right away.
			slowMean, slowCount := meanDuration(framework.MetricsWithLabels(durations, map[string]string{
				"mcp_method_name":  "tools/call",
				"gen_ai_tool_name": "get_alerts",
			}))
			fastMean, fastCount := meanDuration(framework.MetricsWithLabels(durations, map[string]string{
				"mcp_method_name":  "tools/call",
				"gen_ai_tool_name": "get_forecast",
			}))
			g.Expect(slowCount).To(BeNumerically(">=", metricsPerTool))
			g.Expect(fastCount).To(BeNumerically(">=", metricsPerTool))
			g.Expect(slowMean).To(BeNumerically(">=", 250), "mean latency of get_alerts in ms")
			g.Expect(fastMean).To(BeNumerically("<", 250), "mean latency of get_forecast in ms")
		}).WithTimeout(2 * time.Minute).WithPolling(5 * time.Second).Should(Succeed())
	})

	It("ignores MCP keys without a value for GRPCRoute targets", func() {
		Expect(resourceManager.ApplyFromFiles([]string{grpcFile}, namespace)).To(Succeed())

		nsName := types.NamespacedName{Name: grpcPolicyName, Namespace: namespace}
		Expect(resourceManager.WaitForPolicyStatus(
			nsName,
			&ngfAPIv1alpha2.ObservabilityPolicy{},
			framework.PolicyAccepted,
			framework.AncestorsMatchTargetRefs,
		)).To(Succeed())

		Eventually(func(g Gomega) {
			ctx, cancel := context.WithTimeout(context.Background(), timeoutConfig.GetTimeout)
			defer cancel()

			var pol ngfAPIv1alpha2.ObservabilityPolicy
			g.Expect(resourceManager.Get(ctx, nsName, &pol)).To(Succeed())
			g.Expect(pol.Status.Ancestors).To(HaveLen(1))

			var message string
			for _, cond := range pol.Status.Ancestors[0].Conditions {
				if cond.Type == string(gatewayv1.PolicyConditionAccepted) {
					message = cond.Message
				}
			}
			g.Expect(message).To(ContainSubstring("MCP span attributes without a value are ignored for GRPCRoute targets"))
		}).WithTimeout(timeoutConfig.GetStatusTimeout).WithPolling(500 * time.Millisecond).Should(Succeed())
	})
})

// otelSpan is a span printed by the collector's debug exporter.
type otelSpan struct {
	attrs map[string]string
	name  string
}

// parseCollectorSpans parses the spans printed by the collector's debug exporter with detailed verbosity.
// Only string attributes are kept.
func parseCollectorSpans(logs string) []otelSpan {
	var (
		spans   []otelSpan
		current *otelSpan
	)

	flush := func() {
		if current != nil {
			spans = append(spans, *current)
			current = nil
		}
	}

	scanner := bufio.NewScanner(strings.NewReader(logs))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	for scanner.Scan() {
		line := scanner.Text()

		switch {
		case strings.HasPrefix(line, "Span #"):
			flush()
			current = &otelSpan{attrs: map[string]string{}}
		case strings.HasPrefix(line, "ResourceSpans #"), strings.HasPrefix(line, "ScopeSpans #"):
			flush()
		case current == nil:
		case strings.HasPrefix(strings.TrimSpace(line), "Name") && strings.Contains(line, ":"):
			if current.name == "" {
				_, value, _ := strings.Cut(line, ":")
				current.name = strings.TrimSpace(value)
			}
		case strings.HasPrefix(strings.TrimSpace(line), "-> "):
			key, value, ok := strings.Cut(strings.TrimPrefix(strings.TrimSpace(line), "-> "), ": ")
			if ok && strings.HasPrefix(value, "Str(") && strings.HasSuffix(value, ")") {
				current.attrs[key] = strings.TrimSuffix(strings.TrimPrefix(value, "Str("), ")")
			}
		}
	}
	flush()

	return spans
}

func findSpan(spans []otelSpan, match func(otelSpan) bool) (otelSpan, bool) {
	for _, s := range spans {
		if match(s) {
			return s, true
		}
	}

	return otelSpan{}, false
}

func mergeAttrs(maps ...map[string]string) map[string]string {
	merged := map[string]string{}
	for _, m := range maps {
		for k, v := range m {
			merged[k] = v
		}
	}

	return merged
}

func sumCounters(metrics []*dto.Metric) float64 {
	var sum float64
	for _, m := range metrics {
		sum += m.GetCounter().GetValue()
	}

	return sum
}

// meanDuration returns the mean of the histograms and their total sample count.
func meanDuration(metrics []*dto.Metric) (float64, uint64) {
	var (
		sum   float64
		count uint64
	)
	for _, m := range metrics {
		sum += m.GetHistogram().GetSampleSum()
		count += m.GetHistogram().GetSampleCount()
	}

	if count == 0 {
		return 0, 0
	}

	return sum / float64(count), count
}

func getFreeLocalPort() int {
	var lc net.ListenConfig
	listener, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	Expect(err).ToNot(HaveOccurred())
	defer listener.Close()

	addr, ok := listener.Addr().(*net.TCPAddr)
	Expect(ok).To(BeTrue())

	return addr.Port
}
