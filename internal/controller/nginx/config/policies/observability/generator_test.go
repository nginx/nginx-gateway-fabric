package observability_test

import (
	"testing"

	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	ngfAPIv1alpha1 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	ngfAPIv1alpha2 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha2"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/http"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies/observability"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/dataplane"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
)

func TestGenerate(t *testing.T) {
	t.Parallel()
	ratio := helpers.GetPointer[int32](25)
	zeroRatio := helpers.GetPointer[int32](0)
	context := helpers.GetPointer(ngfAPIv1alpha2.TraceContextExtract)
	spanName := helpers.GetPointer("my-span")

	tests := []struct {
		name               string
		expExternalStrings []string
		expRedirectStrings []string
		expInternalStrings []string
		policy             policies.Policy
		telemetryConf      dataplane.Telemetry
	}{
		{
			name: "strategy set to default ratio",
			policy: &ngfAPIv1alpha2.ObservabilityPolicy{
				Spec: ngfAPIv1alpha2.ObservabilityPolicySpec{
					Tracing: &ngfAPIv1alpha2.Tracing{
						Strategy: ngfAPIv1alpha2.TraceStrategyRatio,
					},
				},
			},
			expExternalStrings: []string{
				"otel_trace on;",
			},
			expRedirectStrings: []string{
				"otel_trace on;",
			},
			expInternalStrings: []string{
				"otel_span_name $request_uri_path;",
			},
		},
		{
			name: "strategy set to custom ratio",
			policy: &ngfAPIv1alpha2.ObservabilityPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-policy",
					Namespace: "test-namespace",
				},
				Spec: ngfAPIv1alpha2.ObservabilityPolicySpec{
					Tracing: &ngfAPIv1alpha2.Tracing{
						Strategy: ngfAPIv1alpha2.TraceStrategyRatio,
						Ratio:    ratio,
					},
				},
			},
			expExternalStrings: []string{
				"otel_trace $otel_ratio_25;",
			},
			expRedirectStrings: []string{
				"otel_trace $otel_ratio_25;",
			},
			expInternalStrings: []string{
				"otel_span_name $request_uri_path;",
			},
		},
		{
			name: "strategy set to zero ratio",
			policy: &ngfAPIv1alpha2.ObservabilityPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-policy",
					Namespace: "test-namespace",
				},
				Spec: ngfAPIv1alpha2.ObservabilityPolicySpec{
					Tracing: &ngfAPIv1alpha2.Tracing{
						Strategy: ngfAPIv1alpha2.TraceStrategyRatio,
						Ratio:    zeroRatio,
					},
				},
			},
			expExternalStrings: []string{
				"otel_trace off;",
			},
			expRedirectStrings: []string{
				"otel_trace off;",
			},
			expInternalStrings: []string{
				"otel_span_name $request_uri_path;",
			},
		},
		{
			name: "strategy set to parent",
			policy: &ngfAPIv1alpha2.ObservabilityPolicy{
				Spec: ngfAPIv1alpha2.ObservabilityPolicySpec{
					Tracing: &ngfAPIv1alpha2.Tracing{
						Strategy: ngfAPIv1alpha2.TraceStrategyParent,
					},
				},
			},
			expExternalStrings: []string{
				"otel_trace $otel_parent_sampled;",
			},
			expRedirectStrings: []string{
				"otel_trace $otel_parent_sampled;",
			},
			expInternalStrings: []string{
				"otel_span_name $request_uri_path;",
			},
		},
		{
			name: "context is set",
			policy: &ngfAPIv1alpha2.ObservabilityPolicy{
				Spec: ngfAPIv1alpha2.ObservabilityPolicySpec{
					Tracing: &ngfAPIv1alpha2.Tracing{
						Context: context,
					},
				},
			},
			expExternalStrings: []string{
				"otel_trace off;",
				"otel_trace_context extract;",
			},
			expRedirectStrings: []string{
				"otel_trace off;",
				"otel_trace_context extract;",
			},
			expInternalStrings: []string{
				"otel_span_name $request_uri_path;",
			},
		},
		{
			name: "spanName is set",
			policy: &ngfAPIv1alpha2.ObservabilityPolicy{
				Spec: ngfAPIv1alpha2.ObservabilityPolicySpec{
					Tracing: &ngfAPIv1alpha2.Tracing{
						SpanName: spanName,
					},
				},
			},
			expExternalStrings: []string{
				"otel_trace off;",
				"otel_span_name \"my-span\";",
			},
			expRedirectStrings: []string{
				"otel_trace off;",
			},
			expInternalStrings: []string{
				"otel_span_name \"my-span\";",
			},
		},
		{
			name: "span attributes set",
			policy: &ngfAPIv1alpha2.ObservabilityPolicy{
				Spec: ngfAPIv1alpha2.ObservabilityPolicySpec{
					Tracing: &ngfAPIv1alpha2.Tracing{
						SpanAttributes: []ngfAPIv1alpha1.SpanAttribute{
							{Key: "test-key", Value: "test-value"},
						},
					},
				},
			},
			expExternalStrings: []string{
				"otel_trace off;",
				"otel_span_attr \"test-key\" \"test-value\";",
			},
			expRedirectStrings: []string{
				"otel_trace off;",
			},
			expInternalStrings: []string{
				"otel_span_name $request_uri_path;",
				"otel_span_attr \"test-key\" \"test-value\";",
			},
		},
		{
			name: "global span attributes set",
			policy: &ngfAPIv1alpha2.ObservabilityPolicy{
				Spec: ngfAPIv1alpha2.ObservabilityPolicySpec{
					Tracing: &ngfAPIv1alpha2.Tracing{},
				},
			},
			telemetryConf: dataplane.Telemetry{
				SpanAttributes: []dataplane.SpanAttribute{
					{Key: "test-global-key", Value: "test-global-value"},
				},
			},
			expExternalStrings: []string{
				"otel_trace off;",
				"otel_span_attr \"test-global-key\" \"test-global-value\";",
			},
			expRedirectStrings: []string{
				"otel_trace off;",
			},
			expInternalStrings: []string{
				"otel_span_name $request_uri_path;",
				"otel_span_attr \"test-global-key\" \"test-global-value\";",
			},
		},
		{
			name: "all fields populated",
			policy: &ngfAPIv1alpha2.ObservabilityPolicy{
				Spec: ngfAPIv1alpha2.ObservabilityPolicySpec{
					Tracing: &ngfAPIv1alpha2.Tracing{
						Strategy: ngfAPIv1alpha2.TraceStrategyRatio,
						Context:  context,
						SpanName: spanName,
						SpanAttributes: []ngfAPIv1alpha1.SpanAttribute{
							{Key: "test-key", Value: "test-value"},
						},
					},
				},
			},
			telemetryConf: dataplane.Telemetry{
				SpanAttributes: []dataplane.SpanAttribute{
					{Key: "test-global-key", Value: "test-global-value"},
				},
			},
			expExternalStrings: []string{
				"otel_trace on;",
				"otel_trace_context extract;",
				"otel_span_name \"my-span\";",
				"otel_span_attr \"test-key\" \"test-value\";",
				"otel_span_attr \"test-global-key\" \"test-global-value\";",
			},
			expRedirectStrings: []string{
				"otel_trace on;",
				"otel_trace_context extract;",
			},
			expInternalStrings: []string{
				"otel_span_name \"my-span\";",
				"otel_span_attr \"test-key\" \"test-value\";",
				"otel_span_attr \"test-global-key\" \"test-global-value\";",
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			generator := observability.NewGenerator(test.telemetryConf)

			for _, locType := range []http.LocationType{
				http.ExternalLocationType, http.InferenceExternalLocationType,
				http.RedirectLocationType, http.InternalLocationType,
			} {
				var expStrings []string
				var resFiles policies.GenerateResultFiles
				switch locType {
				case http.ExternalLocationType, http.InferenceExternalLocationType:
					expStrings = test.expExternalStrings
					resFiles = generator.GenerateForLocation([]policies.Policy{test.policy}, http.Location{Type: locType})
				case http.RedirectLocationType:
					expStrings = test.expRedirectStrings
					resFiles = generator.GenerateForLocation([]policies.Policy{test.policy}, http.Location{Type: locType})
				case http.InternalLocationType:
					expStrings = test.expInternalStrings
					resFiles = generator.GenerateForInternalLocation([]policies.Policy{test.policy})
				}

				g.Expect(resFiles).To(HaveLen(1))

				content := string(resFiles[0].Content)

				if len(expStrings) == 0 {
					g.Expect(content).To(Equal(""))
				}

				for _, str := range expStrings {
					g.Expect(content).To(ContainSubstring(str))
				}
			}
		})
	}
}

func TestGenerateNoPolicies(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	generator := observability.NewGenerator(dataplane.Telemetry{})

	resFiles := generator.GenerateForLocation([]policies.Policy{}, http.Location{})
	g.Expect(resFiles).To(BeEmpty())

	resFiles = generator.GenerateForLocation([]policies.Policy{&ngfAPIv1alpha1.ClientSettingsPolicy{}}, http.Location{})
	g.Expect(resFiles).To(BeEmpty())

	resFiles = generator.GenerateForInternalLocation([]policies.Policy{})
	g.Expect(resFiles).To(BeEmpty())

	resFiles = generator.GenerateForInternalLocation([]policies.Policy{&ngfAPIv1alpha1.ClientSettingsPolicy{}})
	g.Expect(resFiles).To(BeEmpty())
}

func TestGenerateSpanAttributeMerge(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	policy := &ngfAPIv1alpha2.ObservabilityPolicy{
		Spec: ngfAPIv1alpha2.ObservabilityPolicySpec{
			Tracing: &ngfAPIv1alpha2.Tracing{
				Strategy: ngfAPIv1alpha2.TraceStrategyRatio,
				SpanAttributes: []ngfAPIv1alpha1.SpanAttribute{
					{Key: "team", Value: "payments"},
					{Key: "policy-only", Value: "a"},
				},
			},
		},
	}
	telemetry := dataplane.Telemetry{
		SpanAttributes: []dataplane.SpanAttribute{
			{Key: "global-only", Value: "b"},
			{Key: "team", Value: "platform"},
			{Key: "empty", Value: ""},
		},
	}

	generator := observability.NewGenerator(telemetry)

	expected := "otel_span_attr \"team\" \"payments\";\n" +
		"otel_span_attr \"policy-only\" \"a\";\n" +
		"otel_span_attr \"global-only\" \"b\";\n" +
		"otel_span_attr \"empty\" \"\";"

	ext := generator.GenerateForLocation([]policies.Policy{policy}, http.Location{Type: http.ExternalLocationType})
	g.Expect(ext).To(HaveLen(1))
	g.Expect(string(ext[0].Content)).To(ContainSubstring(expected))
	g.Expect(string(ext[0].Content)).ToNot(ContainSubstring("platform"))
	g.Expect(string(ext[0].Content)).ToNot(ContainSubstring("js_body_filter"))
	g.Expect(string(ext[0].Content)).ToNot(ContainSubstring("client_body_buffer_size"))
	g.Expect(string(ext[0].Content)).ToNot(ContainSubstring("$ngf_mcp"))

	internal := generator.GenerateForInternalLocation([]policies.Policy{policy})
	g.Expect(internal).To(HaveLen(1))
	g.Expect(string(internal[0].Content)).To(ContainSubstring(expected))
	g.Expect(string(internal[0].Content)).To(ContainSubstring("otel_span_name $request_uri_path;"))
}

func TestGenerateMCP(t *testing.T) {
	t.Parallel()
	spanName := helpers.GetPointer("my-span")

	allMCPKeys := []ngfAPIv1alpha1.SpanAttribute{
		{Key: "mcp.method.name"},
		{Key: "gen_ai.tool.name"},
		{Key: "gen_ai.operation.name"},
		{Key: "error.type"},
		{Key: "rpc.status_code"},
		{Key: "jsonrpc.request.id"},
		{Key: "mcp.protocol.version"},
		{Key: "mcp.client.name"},
		{Key: "mcp.server.name"},
	}
	allMCPStrings := []string{
		"otel_span_attr \"mcp.method.name\" $ngf_mcp_method;",
		"otel_span_attr \"gen_ai.tool.name\" $ngf_mcp_tool_name;",
		"otel_span_attr \"gen_ai.operation.name\" $ngf_mcp_operation_name;",
		"otel_span_attr \"error.type\" $ngf_mcp_error_type;",
		"otel_span_attr \"rpc.status_code\" $ngf_mcp_rpc_status_code;",
		"otel_span_attr \"jsonrpc.request.id\" $ngf_mcp_request_id;",
		"otel_span_attr \"mcp.protocol.version\" $ngf_mcp_protocol_version;",
		"otel_span_attr \"mcp.client.name\" $ngf_mcp_client_name;",
		"otel_span_attr \"mcp.server.name\" $ngf_mcp_server_name;",
		"otel_span_name $ngf_mcp_span_name;",
		"client_body_buffer_size 64k;",
		"set $ngf_mcp_sampled on;\njs_body_filter ngf_mcp.observe buffer_type=buffer;",
	}

	tests := []struct {
		annotations   map[string]string
		policySpan    *string
		ratio         *int32
		policyAttrs   []ngfAPIv1alpha1.SpanAttribute
		expStrings    []string
		notExpStrings []string
		name          string
		telemetryConf dataplane.Telemetry
		// expRedirectBuffer is true when the redirect location must set the MCP request body buffer.
		expRedirectBuffer bool
	}{
		{
			name:              "all MCP keys from the policy",
			policyAttrs:       allMCPKeys,
			expStrings:        allMCPStrings,
			expRedirectBuffer: true,
		},
		{
			name: "all MCP keys from NginxProxy",
			telemetryConf: dataplane.Telemetry{
				SpanAttributes: []dataplane.SpanAttribute{
					{Key: "mcp.method.name"},
					{Key: "gen_ai.tool.name"},
					{Key: "gen_ai.operation.name"},
					{Key: "error.type"},
					{Key: "rpc.status_code"},
					{Key: "jsonrpc.request.id"},
					{Key: "mcp.protocol.version"},
					{Key: "mcp.client.name"},
					{Key: "mcp.server.name"},
				},
			},
			expStrings:        allMCPStrings,
			expRedirectBuffer: true,
		},
		{
			name: "request-side keys only, no body filter",
			policyAttrs: []ngfAPIv1alpha1.SpanAttribute{
				{Key: "gen_ai.tool.name"},
			},
			expStrings: []string{
				"otel_span_attr \"gen_ai.tool.name\" $ngf_mcp_tool_name;",
				"client_body_buffer_size 64k;",
			},
			notExpStrings:     []string{"js_body_filter", "$ngf_mcp_sampled", "$ngf_mcp_span_name"},
			expRedirectBuffer: true,
		},
		{
			name: "response-side keys only, no buffer size",
			policyAttrs: []ngfAPIv1alpha1.SpanAttribute{
				{Key: "rpc.status_code"},
			},
			expStrings: []string{
				"otel_span_attr \"rpc.status_code\" $ngf_mcp_rpc_status_code;",
				"js_body_filter ngf_mcp.observe buffer_type=buffer;",
			},
			notExpStrings: []string{"client_body_buffer_size", "$ngf_mcp_span_name"},
		},
		{
			name: "error.type reads the response body",
			policyAttrs: []ngfAPIv1alpha1.SpanAttribute{
				{Key: "error.type"},
			},
			expStrings: []string{
				"otel_span_attr \"error.type\" $ngf_mcp_error_type;",
				"set $ngf_mcp_sampled on;\njs_body_filter ngf_mcp.observe buffer_type=buffer;",
			},
			notExpStrings: []string{"client_body_buffer_size", "$ngf_mcp_span_name"},
		},
		{
			name: "policy literal overrides NginxProxy generated value",
			policyAttrs: []ngfAPIv1alpha1.SpanAttribute{
				{Key: "mcp.server.name", Value: "weather"},
			},
			telemetryConf: dataplane.Telemetry{
				SpanAttributes: []dataplane.SpanAttribute{
					{Key: "mcp.server.name"},
					{Key: "mcp.method.name"},
				},
			},
			expStrings: []string{
				"otel_span_attr \"mcp.server.name\" \"weather\";\notel_span_attr \"mcp.method.name\" $ngf_mcp_method;",
				"otel_span_name $ngf_mcp_span_name;",
			},
			notExpStrings:     []string{"js_body_filter", "$ngf_mcp_server_name"},
			expRedirectBuffer: true,
		},
		{
			name: "policy span name wins over MCP span name",
			policyAttrs: []ngfAPIv1alpha1.SpanAttribute{
				{Key: "mcp.method.name"},
			},
			policySpan: spanName,
			expStrings: []string{
				"otel_span_name \"my-span\";",
			},
			notExpStrings:     []string{"$ngf_mcp_span_name"},
			expRedirectBuffer: true,
		},
		{
			name:        "gRPC location leaves out MCP keys",
			policyAttrs: append([]ngfAPIv1alpha1.SpanAttribute{{Key: "team", Value: "a"}}, allMCPKeys...),
			annotations: map[string]string{
				dataplane.ObservabilityGRPCAnnotationKey: dataplane.ObservabilityAnnotationValueTrue,
			},
			expStrings: []string{
				"otel_span_attr \"team\" \"a\";",
			},
			notExpStrings: []string{"$ngf_mcp", "js_body_filter", "client_body_buffer_size", "mcp.method.name"},
		},
		{
			name: "gRPC location keeps literal MCP values",
			policyAttrs: []ngfAPIv1alpha1.SpanAttribute{
				{Key: "mcp.server.name", Value: "weather"},
			},
			annotations: map[string]string{
				dataplane.ObservabilityGRPCAnnotationKey: dataplane.ObservabilityAnnotationValueTrue,
			},
			expStrings: []string{
				"otel_span_attr \"mcp.server.name\" \"weather\";",
			},
		},
		{
			name:        "ClientSettingsPolicy buffer size wins",
			policyAttrs: allMCPKeys,
			annotations: map[string]string{
				dataplane.ObservabilityBufferSizeSetAnnotationKey: dataplane.ObservabilityAnnotationValueTrue,
			},
			expStrings: []string{
				"otel_span_attr \"mcp.method.name\" $ngf_mcp_method;",
				"js_body_filter ngf_mcp.observe buffer_type=buffer;",
			},
			notExpStrings: []string{"client_body_buffer_size"},
		},
		{
			name:        "tracing off with ratio 0 doesn't read the bodies",
			policyAttrs: allMCPKeys,
			ratio:       helpers.GetPointer[int32](0),
			expStrings: []string{
				"otel_span_attr \"mcp.method.name\" $ngf_mcp_method;",
			},
			notExpStrings: []string{"client_body_buffer_size", "js_body_filter", "$ngf_mcp_sampled"},
		},
		{
			name:        "sampled variable uses the ratio variable",
			policyAttrs: []ngfAPIv1alpha1.SpanAttribute{{Key: "rpc.status_code"}},
			ratio:       helpers.GetPointer[int32](25),
			expStrings: []string{
				"set $ngf_mcp_sampled $otel_ratio_25;",
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			policy := &ngfAPIv1alpha2.ObservabilityPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Name:        "policy",
					Namespace:   "test",
					Annotations: test.annotations,
				},
				Spec: ngfAPIv1alpha2.ObservabilityPolicySpec{
					Tracing: &ngfAPIv1alpha2.Tracing{
						Strategy:       ngfAPIv1alpha2.TraceStrategyRatio,
						Ratio:          test.ratio,
						SpanName:       test.policySpan,
						SpanAttributes: test.policyAttrs,
					},
				},
			}

			generator := observability.NewGenerator(test.telemetryConf)

			ext := generator.GenerateForLocation([]policies.Policy{policy}, http.Location{Type: http.ExternalLocationType})
			internal := generator.GenerateForInternalLocation([]policies.Policy{policy})
			redirect := generator.GenerateForLocation([]policies.Policy{policy}, http.Location{Type: http.RedirectLocationType})

			g.Expect(ext).To(HaveLen(1))
			g.Expect(internal).To(HaveLen(1))
			g.Expect(redirect).To(HaveLen(1))

			for _, content := range []string{string(ext[0].Content), string(internal[0].Content)} {
				for _, str := range test.expStrings {
					g.Expect(content).To(ContainSubstring(str))
				}
				for _, str := range test.notExpStrings {
					g.Expect(content).ToNot(ContainSubstring(str))
				}
			}

			g.Expect(string(redirect[0].Content)).ToNot(ContainSubstring("otel_span_attr"))
			g.Expect(string(redirect[0].Content)).ToNot(ContainSubstring("js_body_filter"))
			if test.expRedirectBuffer {
				g.Expect(string(redirect[0].Content)).To(ContainSubstring("client_body_buffer_size 64k;"))
			} else {
				g.Expect(string(redirect[0].Content)).ToNot(ContainSubstring("client_body_buffer_size"))
			}
		})
	}
}

func TestGenerateMCPFileNames(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	newPolicy := func(annotations map[string]string) *ngfAPIv1alpha2.ObservabilityPolicy {
		return &ngfAPIv1alpha2.ObservabilityPolicy{
			ObjectMeta: metav1.ObjectMeta{Name: "p", Namespace: "ns", Annotations: annotations},
			Spec: ngfAPIv1alpha2.ObservabilityPolicySpec{
				Tracing: &ngfAPIv1alpha2.Tracing{Strategy: ngfAPIv1alpha2.TraceStrategyRatio},
			},
		}
	}

	generator := observability.NewGenerator(dataplane.Telemetry{})
	loc := http.Location{Type: http.ExternalLocationType}

	plain := generator.GenerateForLocation([]policies.Policy{newPolicy(nil)}, loc)
	grpc := generator.GenerateForLocation([]policies.Policy{newPolicy(map[string]string{
		dataplane.ObservabilityGRPCAnnotationKey: dataplane.ObservabilityAnnotationValueTrue,
	})}, loc)
	csp := generator.GenerateForLocation([]policies.Policy{newPolicy(map[string]string{
		dataplane.ObservabilityBufferSizeSetAnnotationKey: dataplane.ObservabilityAnnotationValueTrue,
	})}, loc)

	g.Expect(plain[0].Name).To(Equal("ObservabilityPolicy_ns_p_ext.conf"))
	g.Expect(grpc[0].Name).To(Equal("ObservabilityPolicy_ns_p_ext_grpc.conf"))
	g.Expect(csp[0].Name).To(Equal("ObservabilityPolicy_ns_p_ext_csp.conf"))
}
