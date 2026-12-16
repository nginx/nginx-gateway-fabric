package config

//nolint:lll
const baseHTTPTemplateText = `
{{- if .HTTP2 }}http2 on;{{ end }}

{{- if .DNSResolver }}
# DNS resolver configuration for ExternalName services
resolver{{ range $addr := .DNSResolver.Addresses }} {{ $addr }}{{ end }}{{ if .DNSResolver.Valid }} valid={{ .DNSResolver.Valid }}{{ end }}{{ if .DNSResolver.DisableIPv6 }} ipv6=off{{ end }};
{{- if .DNSResolver.Timeout }}
resolver_timeout {{ .DNSResolver.Timeout }};
{{- end }}
{{- end }}
{{ if .WAF -}}
app_protect_enforcer_address 127.0.0.1:50000;
{{- if .WAFCookieSeed }}
app_protect_cookie_seed {{ .WAFCookieSeed }};
{{- end }}
{{ end -}}

# Set $gw_api_compliant_host variable to the value of $http_host unless $http_host is empty, then set it to the value
# of $host. We prefer $http_host because it contains the original value of the host header, which is required by the
# Gateway API. However, in an HTTP/1.0 request, it's possible that $http_host can be empty. In this case, we will use
# the value of $host. See http://nginx.org/en/docs/http/ngx_http_core_module.html#var_host.
map $http_host $gw_api_compliant_host {
    '' $host;
    default $http_host;
}

# Understanding the Connection header behavior:
# For normal HTTP proxying with keepAlive disabled, we set Connection header to close. This tells the upstream to close the connection after the response.
# When upgrading the connection to WebSocket, we set Connection header to upgrade to inform the upstream to switch protocols.
# For normal HTTP proxying with keepAlive enabled, we leave the Connection header empty. This allows NGINX to manage persistent connections with the upstream.

# Set $connection_header variable to upgrade when the $http_upgrade header is set, otherwise, set it to close. This
# allows support for websocket connections. See https://nginx.org/en/docs/http/websocket.html.
map $http_upgrade $connection_upgrade {
    default upgrade;
    '' close;
}

# Set $connection_keepalive variable to upgrade when the $http_upgrade header is set, otherwise, set it to empty for when
# keepAlive is enabled.
map $http_upgrade $connection_keepalive {
    default upgrade;
    '' '';
}

# $ngf_true always evaluates to 1. It is the predicate of nested locations for path-only route matches.
map "" $ngf_true {
    default 1;
}

## Returns just the path from the original request URI.
map $request_uri $request_uri_path {
  "~^(?P<path>[^?]*)(\?.*)?$"  $path;
}

# NGINX health check server block.
server {
		{{- if $.IPFamily.IPv4 }}
    listen {{ .NginxReadinessProbePort }};
		{{- end }}
		{{- if $.IPFamily.IPv6 }}
    listen [::]:{{ .NginxReadinessProbePort }};
		{{- end }}

    location = {{ .NginxReadinessProbePath }} {
        access_log off;
        return 200;
    }
}

{{- /* Define custom log format */ -}}
{{- /* We use a fixed name for user-defined log format to avoid complexity of passing the name around. */ -}}
{{- if .AccessLog }}
{{- if .AccessLog.Disable }}
access_log off;
{{- else }}
{{- if .AccessLog.Format }}
log_format {{ .AccessLog.FormatName }}{{ if .AccessLog.Escape }} escape={{ .AccessLog.Escape }}{{ end }} '{{ .AccessLog.Format }}';
access_log {{ .AccessLog.Path }} {{ .AccessLog.FormatName }};
{{- end }}
{{- end }}
{{- end }}

{{- if .HasAPIKeyAuth }}
log_format {{ .APIKeySafeLogFormatName }} '$remote_addr - $remote_user [$time_local] '
                         '"$request_method $request_uri_path $server_protocol" '
                         '$status $body_bytes_sent "$http_referer" '
                         '"$http_user_agent"';
{{- end }}

{{- if $.GatewaySecretID }}
# Gateway Certificate
proxy_ssl_certificate /etc/nginx/secrets/{{ $.GatewaySecretID }}.pem;
proxy_ssl_certificate_key /etc/nginx/secrets/{{ $.GatewaySecretID }}.pem;
{{- end }}

{{- with .Cache }}
proxy_cache_path {{ .Path }} use_temp_path=off
    {{- if .Levels }} levels={{ .Levels }}{{ end }}
    {{- if and .ZoneName .ZoneSize }} keys_zone={{ .ZoneName }}:{{ .ZoneSize }}{{ end }}
    {{- if .Inactive }} inactive={{ .Inactive }}{{ end }}
    {{- if .MaxSize }} max_size={{ .MaxSize }}{{ end }}
    {{- if .MinFree }} min_free={{ .MinFree }}{{ end }}
    {{- with .Manager }}
    {{- if .Files }} manager_files={{ .Files }}{{ end }}
    {{- if .Sleep }} manager_sleep={{ .Sleep }}{{ end }}
    {{- if .Threshold }} manager_threshold={{ .Threshold }}{{ end }}
    {{- end }};
{{- if $.DefaultCacheKey }}
proxy_cache_key "{{ $.DefaultCacheKey }}";
{{- end }}
{{- end }}

{{- range .ClaimSets }}
auth_jwt_claim_set {{ .Variable }}{{ range .Claims }} {{ . }}{{ end }};
{{- end }}

{{ range $i := .Includes -}}
include {{ $i.Name }};
{{ end -}}

server_tokens {{ .ServerTokens }};

{{- if .Compression }}
gzip on;
{{- if .Compression.Level }}
gzip_comp_level {{ .Compression.Level }};
{{- end }}
{{- if ne .Compression.MinLength nil }}
gzip_min_length {{ .Compression.MinLength }};
{{- end }}
{{- if .Compression.BufferNumber }}
gzip_buffers {{ .Compression.BufferNumber }} {{ .Compression.BufferSize }};
{{- end }}
{{- if .Compression.HTTPVersion }}
gzip_http_version {{ .Compression.HTTPVersion }};
{{- end }}
{{- if .Compression.MimeTypes }}
gzip_types{{ range .Compression.MimeTypes }} "{{ . }}"{{ end }};
{{- end }}
{{- if .Compression.Proxied }}
gzip_proxied{{ range .Compression.Proxied }} {{ . }}{{ end }};
{{- end }}
{{- if .Compression.Disable }}
gzip_disable{{ range .Compression.Disable }} "{{ . }}"{{ end }};
{{- end }}
{{- if .Compression.Vary }}
gzip_vary on;
{{- end }}
{{- end }}


{{- range .OIDCProviders }}
oidc_provider {{ .Name }} {
    issuer {{ .Issuer }};
    client_id "{{ .ClientID }}";
    client_secret "{{ .ClientSecret }}";
    redirect_uri {{ .RedirectURI }};

    {{- if .TrustedCertificatePath }}
    ssl_trusted_certificate {{ .TrustedCertificatePath }};
    {{- end }}

    {{- if .CRLPath }}
    ssl_crl {{ .CRLPath }};
    {{- end }}

    {{- if .ConfigURL }}
    config_url {{ .ConfigURL }};
    {{- end }}

    {{- if .PKCE }}
    pkce {{ .PKCE }};
    {{- end }}

    {{- if .ExtraAuthArgs }}
    extra_auth_args "{{ .ExtraAuthArgs }}";
    {{- end }}

    {{- if .CookieName }}
    cookie_name "{{ .CookieName }}";
    {{- end }}

    {{- if .Timeout }}
    session_timeout {{ .Timeout }};
    {{- end }}

    {{- if .LogoutURI }}
    logout_uri {{ .LogoutURI }};
    {{- end }}

    {{- if .PostLogoutURI }}
    post_logout_uri {{ .PostLogoutURI }};
    {{- end }}

    {{- if .FrontChannelLogoutURI }}
    frontchannel_logout_uri {{ .FrontChannelLogoutURI }};
    {{- end }}

    {{- if .TokenHint }}
    logout_token_hint {{ .TokenHint }};
    {{- end }}
}
{{- end }}
`
