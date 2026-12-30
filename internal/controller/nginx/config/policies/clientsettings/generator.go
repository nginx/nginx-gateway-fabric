package clientsettings

import (
	"fmt"
	"text/template"

	ngfAPI "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/http"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
)

var tmpl = template.Must(template.New("client settings policy").Parse(clientSettingsTemplate))

const clientSettingsTemplate = `
{{- if .Body }}
	{{- if .Body.MaxSize }}
client_max_body_size {{ .Body.MaxSize }};
	{{- end }}
	{{- if .Body.BufferSize }}
client_body_buffer_size {{ .Body.BufferSize }};
	{{- end }}
	{{- if .Body.Timeout }}
client_body_timeout {{ .Body.Timeout }};
	{{- end }}
{{- end }}
{{- if .KeepAlive }}
	{{- if .KeepAlive.Requests }}
keepalive_requests {{ .KeepAlive.Requests }};
	{{- end }}
	{{- if .KeepAlive.Time }}
keepalive_time {{ .KeepAlive.Time }};
	{{- end }}
	{{- if .KeepAlive.MinTimeout }}
keepalive_min_timeout {{ .KeepAlive.MinTimeout }};
	{{- end }}
    {{- if .KeepAlive.Timeout }}
        {{- if and .KeepAlive.Timeout.Server .KeepAlive.Timeout.Header }}
keepalive_timeout {{ .KeepAlive.Timeout.Server }} {{ .KeepAlive.Timeout.Header }};
        {{- else if .KeepAlive.Timeout.Server }}
keepalive_timeout {{ .KeepAlive.Timeout.Server }};
        {{- end }}
    {{- end }}
{{- end }}
`

// Generator generates nginx configuration based on a clientsettings policy.
type Generator struct {
	policies.UnimplementedGenerator
}

// NewGenerator returns a new instance of Generator.
func NewGenerator() *Generator {
	return &Generator{}
}

// GenerateForServer generates policy configuration for the server block.
func (g Generator) GenerateForServer(pols []policies.Policy, _ http.Server) policies.GenerateResultFiles {
	return generate(pols, false)
}

// GenerateForLocation generates policy configuration for a normal location block.
func (g Generator) GenerateForLocation(pols []policies.Policy, location http.Location) policies.GenerateResultFiles {
	return generate(pols, skipBodyBufferSize(location))
}

// GenerateForInternalLocation generates policy configuration for an internal location block.
func (g Generator) GenerateForInternalLocation(
	pols []policies.Policy,
	location http.Location,
) policies.GenerateResultFiles {
	return generate(pols, skipBodyBufferSize(location))
}

// skipBodyBufferSize reports whether the body buffer size is left out of the location. An MCP aggregator location
// sets its own client_body_buffer_size, because the aggregator reads request bodies from memory.
func skipBodyBufferSize(location http.Location) bool {
	return location.MCPLocation == http.MCPLocationAggregator
}

// generate generates the include files of the ClientSettingsPolicies. When skipBufferSize is set, a policy
// that sets the body buffer size gets its own include file without it, since other locations include the full one.
func generate(pols []policies.Policy, skipBufferSize bool) policies.GenerateResultFiles {
	files := make(policies.GenerateResultFiles, 0, len(pols))

	for _, pol := range pols {
		csp, ok := pol.(*ngfAPI.ClientSettingsPolicy)
		if !ok {
			continue
		}

		spec := csp.Spec
		name := fmt.Sprintf("ClientSettingsPolicy_%s_%s.conf", csp.Namespace, csp.Name)
		if skipBufferSize && spec.Body != nil && spec.Body.BufferSize != nil {
			body := *spec.Body
			body.BufferSize = nil
			spec.Body = &body
			name = fmt.Sprintf("ClientSettingsPolicy_%s_%s_mcp_aggregator.conf", csp.Namespace, csp.Name)
		}

		files = append(files, policies.File{
			Name:    name,
			Content: helpers.MustExecuteTemplate(tmpl, spec),
		})
	}

	return files
}
