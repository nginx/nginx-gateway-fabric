package observability

import (
	"fmt"
	"text/template"

	ngfAPIv1alpha2 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha2"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/http"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies/observability/mcp"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/dataplane"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
)

var (
	tmpl            = template.Must(template.New("observability policy").Parse(observabilityTemplate))
	tmplInternal    = template.Must(template.New("observability policy internal").Parse(internalTemplate))
	tmplExtRedirect = template.Must(template.New("observability policy ext redirect").Parse(externalRedirectTemplate))
)

const spanAttributesTemplate = `
  {{- range $attr := .SpanAttributes }}
    {{- if $attr.Variable }}
otel_span_attr "{{ $attr.Key }}" {{ $attr.Variable }};
    {{- else }}
otel_span_attr "{{ $attr.Key }}" "{{ $attr.Value }}";
    {{- end }}
  {{- end }}
  {{- if .ClientBodyBufferSize }}
client_body_buffer_size {{ .ClientBodyBufferSize }};
  {{- end }}
  {{- if .BodyFilter }}
js_var {{ .SampledVariable }} {{ .Strategy }};
js_body_filter {{ .BodyFilter }} buffer_type=buffer;
  {{- end }}`

const observabilityTemplate = `
{{- if .Tracing }}
otel_trace {{ .Strategy }};
  {{- if .Tracing.Context }}
otel_trace_context {{ .Tracing.Context }};
  {{- end }}
  {{- if .Tracing.SpanName }}
otel_span_name "{{ .Tracing.SpanName }}";
  {{- else if .SpanNameVariable }}
otel_span_name {{ .SpanNameVariable }};
  {{- end }}` + spanAttributesTemplate + `
{{- end }}
`

const internalTemplate = `
{{- if .Tracing }}
  {{- if .Tracing.SpanName }}
otel_span_name "{{ .Tracing.SpanName }}";
  {{- else if .SpanNameVariable }}
otel_span_name {{ .SpanNameVariable }};
  {{- else }}
otel_span_name $request_uri_path;
  {{- end }}` + spanAttributesTemplate + `
{{- end }}
`

const externalRedirectTemplate = `
{{- if .Tracing }}
otel_trace {{ .Strategy }};
  {{- if .Tracing.Context }}
otel_trace_context {{ .Tracing.Context }};
  {{- end }}
  {{- if .ClientBodyBufferSize }}
client_body_buffer_size {{ .ClientBodyBufferSize }};
  {{- end }}
{{- end }}
`

// spanAttribute is a span attribute to render with otel_span_attr.
// If Variable is set, the value is an NGINX variable, otherwise it is the literal Value.
type spanAttribute struct {
	Key      string
	Value    string
	Variable string
}

// Generator generates nginx configuration based on an observability policy.
type Generator struct {
	policies.UnimplementedGenerator

	telemetryConf dataplane.Telemetry
}

// NewGenerator returns a new instance of Generator.
func NewGenerator(telemetry dataplane.Telemetry) *Generator {
	return &Generator{telemetryConf: telemetry}
}

// GenerateForLocation generates policy configuration for a normal location block.
// For a normal location, all directives are applied.
// When the configuration involves a normal location redirecting to an internal location,
// only otel_trace and otel_trace_context are applied to the normal location.
func (g Generator) GenerateForLocation(pols []policies.Policy, location http.Location) policies.GenerateResultFiles {
	if location.Type == http.RedirectLocationType {
		return g.generate(pols, tmplExtRedirect, "redirect", false)
	}

	return g.generate(pols, tmpl, "ext", true)
}

// GenerateForInternalLocation generates policy configuration for an internal location block.
// otel_span_attr and otel_span_name are set in the internal location, with otel_trace and otel_trace_context
// being specified in the external location that redirects to the internal location.
func (g Generator) GenerateForInternalLocation(pols []policies.Policy) policies.GenerateResultFiles {
	return g.generate(pols, tmplInternal, "int", true)
}

func (g Generator) generate(
	pols []policies.Policy,
	tmplate *template.Template,
	fileSuffix string,
	includeAttrs bool,
) policies.GenerateResultFiles {
	for _, pol := range pols {
		obs, ok := pol.(*ngfAPIv1alpha2.ObservabilityPolicy)
		if !ok {
			continue
		}

		fields := map[string]any{
			"Tracing":  obs.Spec.Tracing,
			"Strategy": getStrategy(obs),
		}

		grpc := obs.Annotations[dataplane.ObservabilityGRPCAnnotationKey] == dataplane.ObservabilityAnnotationValueTrue
		bufferSizeSet := obs.Annotations[dataplane.ObservabilityBufferSizeSetAnnotationKey] ==
			dataplane.ObservabilityAnnotationValueTrue
		if grpc {
			fileSuffix += "_grpc"
		}

		if obs.Spec.Tracing != nil {
			g.addMCPFields(fields, obs, grpc, bufferSizeSet, includeAttrs)
		}

		if bufferSizeSet {
			fileSuffix += "_csp"
		}

		return policies.GenerateResultFiles{
			{
				Name:    fmt.Sprintf("ObservabilityPolicy_%s_%s_%s.conf", obs.Namespace, obs.Name, fileSuffix),
				Content: helpers.MustExecuteTemplate(tmplate, fields),
			},
		}
	}

	return nil
}

// addMCPFields adds the span attributes, and the MCP span name, request body buffer size and response body
// filter, to the template fields.
func (g Generator) addMCPFields(
	fields map[string]any,
	obs *ngfAPIv1alpha2.ObservabilityPolicy,
	grpc, bufferSizeSet, includeAttrs bool,
) {
	attrs := g.buildSpanAttributes(obs, grpc)

	var requestSide, responseSide bool
	for _, attr := range attrs {
		switch {
		case attr.Variable == "":
		case mcp.IsResponseSide(attr.Key):
			responseSide = true
		default:
			requestSide = true
		}

		if attr.Key == mcp.KeyMethodName && attr.Variable != "" {
			fields["SpanNameVariable"] = mcp.VarSpanName
		}
	}

	// With tracing off, NGINX doesn't evaluate the span attributes, so the request and response bodies
	// don't need to be read.
	tracingOff := fields["Strategy"] == "off"

	// The request body buffer is also set on the location that redirects to the internal location,
	// since the redirect location reads the request body before the internal location runs.
	if requestSide && !bufferSizeSet && !tracingOff {
		fields["ClientBodyBufferSize"] = mcp.ClientBodyBufferSize
	}

	if !includeAttrs {
		return
	}

	fields["SpanAttributes"] = attrs

	if responseSide && !tracingOff {
		fields["BodyFilter"] = mcp.BodyFilter
		fields["SampledVariable"] = mcp.VarSampled
	}
}

// buildSpanAttributes merges the policy span attributes with the NginxProxy span attributes. When both set the
// same key, the policy value wins. Policy attributes come first, in order, followed by the remaining NginxProxy
// attributes, in order.
// Reserved MCP keys with an empty value are set to the NGINX variable that holds the value, except on gRPC
// locations, where they are left out.
func (g Generator) buildSpanAttributes(obs *ngfAPIv1alpha2.ObservabilityPolicy, grpc bool) []spanAttribute {
	policyAttrs := obs.Spec.Tracing.SpanAttributes
	globalAttrs := g.telemetryConf.SpanAttributes

	attrs := make([]spanAttribute, 0, len(policyAttrs)+len(globalAttrs))
	seen := make(map[string]struct{}, len(policyAttrs)+len(globalAttrs))

	add := func(key, value string) {
		if _, exists := seen[key]; exists {
			return
		}
		seen[key] = struct{}{}

		if !mcp.IsGenerated(key, value) {
			attrs = append(attrs, spanAttribute{Key: key, Value: value})
			return
		}

		if grpc {
			return
		}

		attrs = append(attrs, spanAttribute{Key: key, Variable: mcp.Variable(key)})
	}

	for _, attr := range policyAttrs {
		add(attr.Key, attr.Value)
	}

	for _, attr := range globalAttrs {
		add(attr.Key, attr.Value)
	}

	return attrs
}

func getStrategy(obs *ngfAPIv1alpha2.ObservabilityPolicy) string {
	var strategy string
	if obs.Spec.Tracing != nil {
		switch obs.Spec.Tracing.Strategy {
		case ngfAPIv1alpha2.TraceStrategyParent:
			strategy = "$otel_parent_sampled"
		case ngfAPIv1alpha2.TraceStrategyRatio:
			strategy = "on"
			if obs.Spec.Tracing.Ratio != nil {
				if *obs.Spec.Tracing.Ratio > 0 {
					strategy = dataplane.CreateRatioVarName(*obs.Spec.Tracing.Ratio)
				} else {
					strategy = "off"
				}
			}
		default:
			strategy = "off"
		}
	}

	return strategy
}
