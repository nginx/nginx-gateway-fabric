package proxysettings

import (
	"fmt"
	"strings"
	"text/template"

	ngfAPI "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/http"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/dataplane"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
)

var tmpl = template.Must(template.New("proxy settings policy").Parse(proxySettingsTemplate))

const proxySettingsTemplate = `
{{- if .ProxyBufferingDirective }}
proxy_buffering {{ .ProxyBufferingDirective }};
{{- end }}
{{- if .ProxyBufferSize }}
proxy_buffer_size {{ .ProxyBufferSize }};
{{- end }}
{{- if .ProxyBuffers }}
proxy_buffers {{ .ProxyBuffers }};
{{- end }}
{{- if .ProxyBusyBuffersSize }}
proxy_busy_buffers_size {{ .ProxyBusyBuffersSize }};
{{- end }}
{{- if .ProxyConnectTimeout }}
proxy_connect_timeout {{ .ProxyConnectTimeout }};
{{- end }}
{{- if .ProxyReadTimeout }}
proxy_read_timeout {{ .ProxyReadTimeout }};
{{- end }}
{{- if .ProxySendTimeout }}
proxy_send_timeout {{ .ProxySendTimeout }};
{{- end }}
{{- with .ProxyCache }}
{{- if .Enable }}
proxy_cache {{ .Enable }};
{{- end }}
{{- range .Valid }}
{{- if .Time }}
proxy_cache_valid{{ range .Codes }} {{ . }}{{ end }} {{ .Time }};
{{- end }}
{{- end }}
{{- if .Key }}
proxy_cache_key "{{ .Key }}";
{{- end }}
{{- if .UseStale }}
proxy_cache_use_stale{{ range .UseStale }} {{ . }}{{ end }};
{{- end }}
{{- if .Revalidate }}
proxy_cache_revalidate {{ .Revalidate }};
{{- end }}
{{- if .BackgroundUpdate }}
proxy_cache_background_update {{ .BackgroundUpdate }};
{{- end }}
{{- if .MinUses }}
proxy_cache_min_uses {{ .MinUses }};
{{- end }}
{{- if .Methods }}
proxy_cache_methods{{ range .Methods }} {{ . }}{{ end }};
{{- end }}
{{- with .Lock }}
{{- if .Enable }}
proxy_cache_lock {{ .Enable }};
{{- end }}
{{- if .Age }}
proxy_cache_lock_age {{ .Age }};
{{- end }}
{{- if .Timeout }}
proxy_cache_lock_timeout {{ .Timeout }};
{{- end }}
{{- end }}
{{- with .Conditions }}
{{- if .NoCache }}
proxy_no_cache{{ range .NoCache }} "{{ . }}"{{ end }};
{{- end }}
{{- if .Bypass }}
proxy_cache_bypass{{ range .Bypass }} "{{ . }}"{{ end }};
{{- end }}
{{- end }}
{{- if .IgnoreHeaders }}
proxy_ignore_headers{{ range .IgnoreHeaders }} {{ . }}{{ end }};
{{- end }}
{{- if and $.Plus .CachePurgeVar }}
proxy_cache_purge {{ .CachePurgeVar }};
{{- end }}
{{- end }}
`

var geoBlockTmpl = template.Must(template.New("cache purge geo block").Parse(geoBlockTemplateText))

const geoBlockTemplateText = `
geo {{ .AllowVariable }} {
    default 0;
{{- range .Entries }}
    {{ . }} 1;
{{- end }}
}

map $request_method {{ .PurgeVariable }} {
    PURGE   {{ .AllowVariable }};
    default 0;
}
`

// cachePurgeGeoBlock holds the data for rendering the cache purge geo and map blocks.
type cachePurgeGeoBlock struct {
	// AllowVariable is set to 1 when the client's address is in the allowlist.
	AllowVariable string
	// PurgeVariable is set to the allowlist result only when the request method is PURGE.
	PurgeVariable string
	Entries       []string
}

type proxySettings struct {
	ProxyCache              *http.ProxyCache
	ProxyBufferingDirective string
	ProxyBufferSize         string
	ProxyBuffers            string
	ProxyBusyBuffersSize    string
	ProxyConnectTimeout     string
	ProxyReadTimeout        string
	ProxySendTimeout        string
	Plus                    bool
}

func getProxySettings(
	psp *ngfAPI.ProxySettingsPolicy,
	plus bool,
	cacheZoneName string,
	skipCaching bool,
) proxySettings {
	spec := psp.Spec
	settings := proxySettings{Plus: plus}

	if spec.Buffering != nil {
		settings = getBufferingSettings(spec.Buffering, settings)
	}

	if spec.Timeout != nil {
		settings = getTimeoutSettings(spec.Timeout, settings)
	}

	if spec.Caching != nil && !skipCaching {
		settings = getCachingSettings(psp, spec.Caching, cacheZoneName, settings)
	}

	return settings
}

func getBufferingSettings(buffering *ngfAPI.ProxyBuffering, settings proxySettings) proxySettings {
	if buffering.Disable != nil {
		if *buffering.Disable {
			settings.ProxyBufferingDirective = "off"
		} else {
			settings.ProxyBufferingDirective = "on"
		}
	}

	if buffering.BufferSize != nil {
		settings.ProxyBufferSize = string(*buffering.BufferSize)
	}

	if buffering.Buffers != nil {
		settings.ProxyBuffers = fmt.Sprintf("%d %s", buffering.Buffers.Number, buffering.Buffers.Size)
	}

	if buffering.BusyBuffersSize != nil {
		settings.ProxyBusyBuffersSize = string(*buffering.BusyBuffersSize)
	}

	return settings
}

func getTimeoutSettings(timeout *ngfAPI.ProxyTimeout, settings proxySettings) proxySettings {
	if timeout.Connect != nil {
		settings.ProxyConnectTimeout = string(*timeout.Connect)
	}

	if timeout.Read != nil {
		settings.ProxyReadTimeout = string(*timeout.Read)
	}

	if timeout.Send != nil {
		settings.ProxySendTimeout = string(*timeout.Send)
	}

	return settings
}

func getCachingSettings(
	psp *ngfAPI.ProxySettingsPolicy,
	caching *ngfAPI.ProxyCache,
	cacheZoneName string,
	settings proxySettings,
) proxySettings {
	settings.ProxyCache = &http.ProxyCache{}
	settings.ProxyCache.ZoneName = cacheZoneName

	if caching.Enable != nil {
		settings.ProxyCache.Enable = cacheEnableDirective(*caching.Enable, settings.ProxyCache.ZoneName)
	}

	if caching.Valid != nil {
		settings = getCacheValidSettings(caching.Valid, settings)
	}

	// The hostname-safe default key is set once in the http context, so only an explicit key is emitted here.
	// This keeps each policy's include file identical across every location that includes it.
	if caching.Key != nil {
		settings.ProxyCache.Key = caching.Key
	}

	if caching.UseStale != nil {
		settings.ProxyCache.UseStale = make([]string, 0, len(caching.UseStale))
		for _, value := range caching.UseStale {
			settings.ProxyCache.UseStale = append(settings.ProxyCache.UseStale, string(value))
		}
	}

	if caching.Revalidate != nil {
		settings.ProxyCache.Revalidate = string(*caching.Revalidate)
	}

	if caching.BackgroundUpdate != nil {
		settings.ProxyCache.BackgroundUpdate = string(*caching.BackgroundUpdate)
	}

	if caching.MinUses != nil {
		settings.ProxyCache.MinUses = caching.MinUses
	}

	if caching.Methods != nil {
		settings.ProxyCache.Methods = caching.Methods
	}

	if caching.Lock != nil {
		settings = getCacheLockSettings(caching.Lock, settings)
	}

	if caching.Conditions != nil {
		settings.ProxyCache.Conditions = &http.ProxyCacheConditions{
			NoCache: caching.Conditions.NoCache,
			Bypass:  caching.Conditions.Bypass,
		}
	}

	if caching.IgnoreHeaders != nil {
		settings.ProxyCache.IgnoreHeaders = make([]string, len(caching.IgnoreHeaders))
		for i, header := range caching.IgnoreHeaders {
			settings.ProxyCache.IgnoreHeaders[i] = string(header)
		}
	}

	if len(caching.CachePurgeAllow) > 0 {
		settings.ProxyCache.CachePurgeVar = cachePurgeVarName(psp)
	}

	return settings
}

func cacheEnableDirective(enable bool, zoneName string) string {
	if enable {
		return zoneName
	}
	return "off"
}

func getCacheValidSettings(valid []ngfAPI.ProxyCacheValid, settings proxySettings) proxySettings {
	settings.ProxyCache.Valid = make([]http.ProxyCacheValid, 0, len(valid))
	for _, entry := range valid {
		cacheValid := http.ProxyCacheValid{}
		if entry.Codes != nil {
			cacheValid.Codes = entry.Codes
		}
		if entry.Time != nil {
			cacheValid.Time = (*string)(entry.Time)
		}
		settings.ProxyCache.Valid = append(settings.ProxyCache.Valid, cacheValid)
	}

	return settings
}

func getCacheLockSettings(lock *ngfAPI.ProxyCacheLock, settings proxySettings) proxySettings {
	settings.ProxyCache.Lock = &http.ProxyCacheLock{}
	if lock.Enable != nil {
		settings.ProxyCache.Lock.Enable = string(*lock.Enable)
	}
	if lock.Timeout != nil {
		settings.ProxyCache.Lock.Timeout = (*string)(lock.Timeout)
	}
	if lock.Age != nil {
		settings.ProxyCache.Lock.Age = (*string)(lock.Age)
	}

	return settings
}

// Generator generates nginx configuration based on a ProxySettingsPolicy.
type Generator struct {
	policies.UnimplementedGenerator
	cacheZoneName string
	plus          bool
}

// NewGenerator returns a new instance of Generator.
func NewGenerator(plus bool, cacheZoneName string) *Generator {
	return &Generator{plus: plus, cacheZoneName: cacheZoneName}
}

// GenerateForHTTP generates http context configuration for ProxySettingsPolicies.
func (g Generator) GenerateForHTTP(pols []policies.Policy) policies.GenerateResultFiles {
	var files policies.GenerateResultFiles

	for _, pol := range pols {
		psp, ok := pol.(*ngfAPI.ProxySettingsPolicy)
		if !ok {
			continue
		}

		if g.plus && psp.Spec.Caching != nil && len(psp.Spec.Caching.CachePurgeAllow) > 0 {
			files = append(files, geoBlockFile(psp))
		}
	}

	var normalPolicies []policies.Policy
	for _, pol := range pols {
		psp, ok := pol.(*ngfAPI.ProxySettingsPolicy)
		if !ok || !isHTTPContextOnly(psp) {
			normalPolicies = append(normalPolicies, pol)
		}
	}
	files = append(files, generate(normalPolicies, g.plus, g.cacheZoneName, false)...)

	return files
}

func isHTTPContextOnly(psp *ngfAPI.ProxySettingsPolicy) bool {
	value, exists := psp.Annotations[dataplane.InternalPSPAnnotationKey]
	return exists && value == dataplane.InternalPSPAnnotationValue
}

// GenerateForLocation generates policy configuration for a normal location block.
func (g Generator) GenerateForLocation(pols []policies.Policy, location http.Location) policies.GenerateResultFiles {
	return g.generateForLocation(pols, location)
}

// GenerateForInternalLocation generates policy configuration for an internal location block.
func (g Generator) GenerateForInternalLocation(
	pols []policies.Policy,
	location http.Location,
) policies.GenerateResultFiles {
	return g.generateForLocation(pols, location)
}

func (g Generator) generateForLocation(pols []policies.Policy, location http.Location) policies.GenerateResultFiles {
	switch location.MCPLocation {
	case http.MCPLocationNone:
		return generate(pols, g.plus, g.cacheZoneName, false)
	case http.MCPLocationMemberList:
		// The timeouts of a member list location are tied to the aggregator's list deadline, and the aggregator
		// reads the list responses from memory, so ProxySettingsPolicies don't apply.
		return nil
	case http.MCPLocationProxy, http.MCPLocationMemberCall:
		files := generate(pols, g.plus, g.cacheZoneName, true)
		if defaults, ok := mcpDefaultsFile(pols); ok {
			files = append(files, defaults)
		}

		return files
	default:
		// Aggregator and redirect locations don't proxy, so they don't need the MCP proxy defaults.
		return generate(pols, g.plus, g.cacheZoneName, true)
	}
}

// mcpDefaultsFile returns the include file with the MCP proxy buffering and read timeout defaults that no
// ProxySettingsPolicy on the location replaces. Each directive must be set only once in a location.
func mcpDefaultsFile(pols []policies.Policy) (policies.File, bool) {
	bufferingReplaced, readTimeoutReplaced := mcpDefaultsReplaced(pols)

	var name string
	var content strings.Builder
	switch {
	case bufferingReplaced && readTimeoutReplaced:
		return policies.File{}, false
	case bufferingReplaced:
		name = "MCPProxyDefaults_read_timeout.conf"
	case readTimeoutReplaced:
		name = "MCPProxyDefaults_buffering.conf"
	default:
		name = "MCPProxyDefaults.conf"
	}

	if !bufferingReplaced {
		// Buffering is off so that streamed (SSE) responses aren't delayed.
		content.WriteString("proxy_buffering off;\n")
	}
	if !readTimeoutReplaced {
		// The read timeout is long enough for idle streamed (SSE) responses.
		content.WriteString("proxy_read_timeout " + mcpReadTimeout + ";\n")
	}

	return policies.File{Name: name, Content: []byte(content.String())}, true
}

// mcpReadTimeout is the default proxy_read_timeout of MCP locations.
const mcpReadTimeout = "1h"

// mcpDefaultsReplaced reports whether the ProxySettingsPolicies set proxy buffering or the read timeout. On an
// MCP location these replace the MCP defaults.
func mcpDefaultsReplaced(pols []policies.Policy) (buffering, readTimeout bool) {
	for _, pol := range pols {
		psp, ok := pol.(*ngfAPI.ProxySettingsPolicy)
		if !ok {
			continue
		}

		if psp.Spec.Buffering != nil && psp.Spec.Buffering.Disable != nil {
			buffering = true
		}

		if psp.Spec.Timeout != nil && psp.Spec.Timeout.Read != nil {
			readTimeout = true
		}
	}

	return buffering, readTimeout
}

// generate generates the include files of the ProxySettingsPolicies. Caching is not supported for MCPRoute,
// so an MCP location gets its own include file without the caching settings for a policy with caching.
func generate(
	pols []policies.Policy,
	plus bool,
	cacheZoneName string,
	mcp bool,
) policies.GenerateResultFiles {
	files := make(policies.GenerateResultFiles, 0, len(pols))

	for _, pol := range pols {
		psp, ok := pol.(*ngfAPI.ProxySettingsPolicy)
		if !ok {
			continue
		}

		settings := getProxySettings(psp, plus, cacheZoneName, mcp)
		filename := fmt.Sprintf("ProxySettingsPolicy_%s_%s.conf", psp.Namespace, psp.Name)
		if mcp && psp.Spec.Caching != nil {
			filename = fmt.Sprintf("ProxySettingsPolicy_%s_%s_mcp.conf", psp.Namespace, psp.Name)
		}

		files = append(files, policies.File{
			Name:    filename,
			Content: helpers.MustExecuteTemplate(tmpl, settings),
		})
	}

	return files
}

// geoBlockFile builds the include file with the geo block that maps the client's address to the
// policy's cache purge allowlist variable and the map block that only permits a purge when the
// request method is PURGE.
func geoBlockFile(psp *ngfAPI.ProxySettingsPolicy) policies.File {
	block := cachePurgeGeoBlock{
		AllowVariable: cachePurgeAllowVarName(psp),
		PurgeVariable: cachePurgeVarName(psp),
		Entries:       psp.Spec.Caching.CachePurgeAllow,
	}

	return policies.File{
		Name:    fmt.Sprintf("ProxySettingsPolicy_%s_%s_cache_purge_geo.conf", psp.Namespace, psp.Name),
		Content: helpers.MustExecuteTemplate(geoBlockTmpl, block),
	}
}

// cachePurgeVarName returns the NGINX variable name referenced by proxy_cache_purge, which is only
// set when the request method is PURGE and the client is in the allowlist.
func cachePurgeVarName(psp *ngfAPI.ProxySettingsPolicy) string {
	return strings.Join([]string{
		"$nginx_gateway_cache_purge",
		fmt.Sprintf("%x", psp.Namespace),
		fmt.Sprintf("%x", psp.Name),
	}, "_")
}

// cachePurgeAllowVarName returns the NGINX variable name set when the client's address is in the
// policy's cache purge allowlist.
func cachePurgeAllowVarName(psp *ngfAPI.ProxySettingsPolicy) string {
	return strings.Join([]string{
		"$nginx_gateway_cache_allow",
		fmt.Sprintf("%x", psp.Namespace),
		fmt.Sprintf("%x", psp.Name),
	}, "_")
}
