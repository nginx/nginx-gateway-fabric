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
				case http.RedirectLocationType:
					expStrings = test.expRedirectStrings
				case http.InternalLocationType:
					expStrings = test.expInternalStrings
				}
				resFiles = generator.GenerateForLocation([]policies.Policy{test.policy}, http.Location{Type: locType})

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

	internalLoc := http.Location{Type: http.InternalLocationType}

	resFiles = generator.GenerateForLocation([]policies.Policy{}, internalLoc)
	g.Expect(resFiles).To(BeEmpty())

	resFiles = generator.GenerateForLocation([]policies.Policy{&ngfAPIv1alpha1.ClientSettingsPolicy{}}, internalLoc)
	g.Expect(resFiles).To(BeEmpty())
}

func TestGenerateForLocation_DefaultSpanName(t *testing.T) {
	t.Parallel()

	newPolicy := func(spanName *string) *ngfAPIv1alpha2.ObservabilityPolicy {
		return &ngfAPIv1alpha2.ObservabilityPolicy{
			ObjectMeta: metav1.ObjectMeta{Name: "pol", Namespace: "ns"},
			Spec: ngfAPIv1alpha2.ObservabilityPolicySpec{
				Tracing: &ngfAPIv1alpha2.Tracing{
					Strategy: ngfAPIv1alpha2.TraceStrategyRatio,
					SpanName: spanName,
				},
			},
		}
	}

	const defaultSpanName = "otel_span_name $request_uri_path;"

	tests := []struct {
		name        string
		spanName    *string
		expFileName string
		expPresent  []string
		expAbsent   []string
		location    http.Location
	}{
		{
			name:        "predicate location without span name uses the request URI path",
			location:    http.Location{Path: "$ngf_match_1_0_0", Type: http.ExternalLocationType},
			expFileName: "ObservabilityPolicy_ns_pol_ext-uri.conf",
			expPresent:  []string{"otel_trace on;", defaultSpanName},
		},
		{
			name:        "always-true predicate location without span name uses the request URI path",
			location:    http.Location{Path: "$ngf_true", Type: http.CORSLocationType},
			expFileName: "ObservabilityPolicy_ns_pol_ext-uri.conf",
			expPresent:  []string{"otel_trace on;", defaultSpanName},
		},
		{
			name: "internal location without span name uses the request URI path",
			location: http.Location{
				Path: "/_ngf-internal-inference-6162-backend0",
				Type: http.InternalLocationType,
			},
			expFileName: "ObservabilityPolicy_ns_pol_ext-uri.conf",
			expPresent:  []string{"otel_trace on;", defaultSpanName},
		},
		{
			name:        "normal location without span name keeps the location name",
			location:    http.Location{Path: "/coffee", Type: http.ExternalLocationType},
			expFileName: "ObservabilityPolicy_ns_pol_ext.conf",
			expPresent:  []string{"otel_trace on;"},
			expAbsent:   []string{"otel_span_name"},
		},
		{
			name:        "predicate location with span name uses the span name",
			spanName:    helpers.GetPointer("my-span"),
			location:    http.Location{Path: "$ngf_match_1_0_0", Type: http.ExternalLocationType},
			expFileName: "ObservabilityPolicy_ns_pol_ext.conf",
			expPresent:  []string{`otel_span_name "my-span";`},
			expAbsent:   []string{defaultSpanName},
		},
		{
			name:        "normal location with span name uses the span name",
			spanName:    helpers.GetPointer("my-span"),
			location:    http.Location{Path: "/coffee", Type: http.ExternalLocationType},
			expFileName: "ObservabilityPolicy_ns_pol_ext.conf",
			expPresent:  []string{`otel_span_name "my-span";`},
			expAbsent:   []string{defaultSpanName},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			generator := observability.NewGenerator(dataplane.Telemetry{})
			resFiles := generator.GenerateForLocation([]policies.Policy{newPolicy(test.spanName)}, test.location)

			g.Expect(resFiles).To(HaveLen(1))
			g.Expect(resFiles[0].Name).To(Equal(test.expFileName))

			content := string(resFiles[0].Content)
			for _, str := range test.expPresent {
				g.Expect(content).To(ContainSubstring(str))
			}
			for _, str := range test.expAbsent {
				g.Expect(content).ToNot(ContainSubstring(str))
			}
		})
	}
}
