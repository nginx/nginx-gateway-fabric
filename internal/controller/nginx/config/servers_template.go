package config

const serversTemplateText = `
js_preload_object matches from /etc/nginx/conf.d/matches.json;


{{- range $s := .Servers -}}
    {{ if and (not $s.IsHealthCheck) $s.IsDefaultSSL -}}
server {
        {{- if or ($.IPFamily.IPv4) ($s.IsSocket) }}
    listen {{ $s.Listen }} ssl default_server{{ $.RewriteClientIP.ProxyProtocol }};
        {{- end }}
        {{- if and ($.IPFamily.IPv6) (not $s.IsSocket) }}
    listen [::]:{{ $s.Listen }} ssl default_server{{ $.RewriteClientIP.ProxyProtocol }};
        {{- end }}
    {{- if $s.SSL }}
        {{- range $cert := $s.SSL.Certificates }}
    ssl_certificate $dynamic_cert_prefix{{ $cert }};
        {{- end }}
        {{- range $key := $s.SSL.CertificateKeys }}
    ssl_certificate_key $dynamic_cert_prefix{{ $key }};
        {{- end }}
        {{- if $s.SSL.Protocols }}
    ssl_protocols {{ $s.SSL.Protocols }};
        {{- end }}
        {{- if $s.SSL.Ciphers }}
    ssl_ciphers {{ $s.SSL.Ciphers }};
        {{- end }}
        {{- if $s.SSL.PreferServerCiphers }}
    ssl_prefer_server_ciphers on;
        {{- end }}
        {{- if $s.SSL.SessionCache }}
    ssl_session_cache {{ $s.SSL.SessionCache }};
        {{- end }}
        {{- if $s.SSL.SessionTimeout }}
    ssl_session_timeout {{ $s.SSL.SessionTimeout }};
        {{- end }}
        {{- if $s.SSL.EcdhCurve }}
    ssl_ecdh_curve {{ $s.SSL.EcdhCurve }};
        {{- end }}
        {{- if $s.SSL.CertificateCache }}
    ssl_certificate_cache {{ $s.SSL.CertificateCache }};
        {{- end }}
        {{- if $s.SSL.ClientCertificate }}
    ssl_client_certificate {{ $s.SSL.ClientCertificate }};
        {{- end }}
        {{- if $s.SSL.VerifyClient }}
    ssl_verify_client {{ $s.SSL.VerifyClient }};
        {{- end }}
        {{- if $s.SSL.RequireVerifiedCert }}
    ssl_verify_depth 4;
    error_page 495 496 = @frontend_tls_verify_failed;
        {{- end }}
        {{- if and $s.SSL $s.SSL.RequireVerifiedCert }}
    location @frontend_tls_verify_failed {
        return 444;
    }
        {{- end}}
    {{- else }}
    ssl_reject_handshake on;
    {{- end }}
        {{- range $address := $.RewriteClientIP.RealIPFrom }}
    set_real_ip_from {{ $address }};
        {{- end}}
        {{- if $.RewriteClientIP.RealIPHeader}}
    real_ip_header {{ $.RewriteClientIP.RealIPHeader }};
        {{- end}}
        {{- if $.RewriteClientIP.Recursive}}
    real_ip_recursive on;
        {{- end }}
}
    {{- else if and (not $s.IsHealthCheck) $s.IsDefaultHTTP }}
server {
        {{- if $.IPFamily.IPv4 }}
    listen {{ $s.Listen }} default_server{{ $.RewriteClientIP.ProxyProtocol }};
        {{- end }}
        {{- if $.IPFamily.IPv6 }}
    listen [::]:{{ $s.Listen }} default_server{{ $.RewriteClientIP.ProxyProtocol }};
        {{- end }}
        {{- range $address := $.RewriteClientIP.RealIPFrom }}
    set_real_ip_from {{ $address }};
        {{- end}}
        {{- if $.RewriteClientIP.RealIPHeader}}
    real_ip_header {{ $.RewriteClientIP.RealIPHeader }};
        {{- end}}
        {{- if $.RewriteClientIP.Recursive}}
    real_ip_recursive on;
        {{- end }}
    default_type text/html;
    return 404;
}
    {{- else }}
server {
    {{- if not $s.IsHealthCheck }}
        {{- if $s.SSL }}
          {{- if or ($.IPFamily.IPv4) ($s.IsSocket) }}
    listen {{ $s.Listen }} ssl{{ $.RewriteClientIP.ProxyProtocol }};
          {{- end }}
          {{- if and ($.IPFamily.IPv6) (not $s.IsSocket) }}
    listen [::]:{{ $s.Listen }} ssl{{ $.RewriteClientIP.ProxyProtocol }};
          {{- end }}
        {{- range $cert := $s.SSL.Certificates }}
    ssl_certificate $dynamic_cert_prefix{{ $cert }};
        {{- end }}
        {{- range $key := $s.SSL.CertificateKeys }}
    ssl_certificate_key $dynamic_cert_prefix{{ $key }};
        {{- end }}

          {{- if $s.SSL.Protocols }}
    ssl_protocols {{ $s.SSL.Protocols }};
          {{- end }}
          {{- if $s.SSL.Ciphers }}
    ssl_ciphers {{ $s.SSL.Ciphers }};
          {{- end }}
          {{- if $s.SSL.PreferServerCiphers }}
    ssl_prefer_server_ciphers on;
          {{- end }}
          {{- if $s.SSL.SessionCache }}
    ssl_session_cache {{ $s.SSL.SessionCache }};
          {{- end }}
          {{- if $s.SSL.SessionTimeout }}
    ssl_session_timeout {{ $s.SSL.SessionTimeout }};
          {{- end }}
          {{- if $s.SSL.EcdhCurve }}
    ssl_ecdh_curve {{ $s.SSL.EcdhCurve }};
          {{- end }}
          {{- if $s.SSL.CertificateCache }}
    ssl_certificate_cache {{ $s.SSL.CertificateCache }};
          {{- end }}
          {{- if $s.SSL.ClientCertificate }}
    ssl_client_certificate {{ $s.SSL.ClientCertificate }};
          {{- end }}
          {{- if $s.SSL.VerifyClient }}
    ssl_verify_client {{ $s.SSL.VerifyClient }};
          {{- end }}
          {{- if $s.SSL.RequireVerifiedCert }}
    ssl_verify_depth 4;
    error_page 495 496 = @frontend_tls_verify_failed;
          {{- end }}
          {{- if and $s.SSL $s.SSL.RequireVerifiedCert }}
    location @frontend_tls_verify_failed {
        return 444;
    }
          {{- end }}

          {{- if $s.MisdirectedRequestVars }}
    if ({{ $s.MisdirectedRequestVars.SNIVar }} != {{ $s.MisdirectedRequestVars.HostVar }}) {
        return 421;
    }
          {{- end }}
        {{- else }}
          {{- if $.IPFamily.IPv4 }}
    listen {{ $s.Listen }}{{ $.RewriteClientIP.ProxyProtocol }};
          {{- end }}
          {{- if $.IPFamily.IPv6 }}
    listen [::]:{{ $s.Listen }}{{ $.RewriteClientIP.ProxyProtocol }};
          {{- end }}
        {{- end }}

    server_name {{ $s.ServerName }};

        {{- if $.Plus }}
    status_zone {{ $s.ServerName }};
        {{- end }}

        {{- range $i := $s.Includes }}
    include {{ $i.Name }};
        {{- end }}

        {{- range $address := $.RewriteClientIP.RealIPFrom }}
    set_real_ip_from {{ $address }};
        {{- end}}
        {{- if $.RewriteClientIP.RealIPHeader}}
    real_ip_header {{ $.RewriteClientIP.RealIPHeader }};
        {{- end}}
        {{- if $.RewriteClientIP.Recursive}}
    real_ip_recursive on;
        {{- end }}
    {{- end }}

        {{ range $l := $s.Locations }}
    location {{ $l.Path }} {
        {{ if contains $l.Type "internal" -}}
        internal;
        {{- if or (eq $l.Type "internal-auxiliary") $l.DisableProxyCache }}
        proxy_cache off;
        {{- end }}
        {{ end }}

        {{ if ne $l.MirrorSplitClientsVariableName "" -}}
        if (${{ $l.MirrorSplitClientsVariableName }} = "") {
            return 204;
        }
        {{- end }}

        {{- if and $l.MCP $l.MCP.CredentialKey }}
        set $mcp_member "{{ $l.MCP.CredentialKey }}";
        {{- end }}

        {{- if $l.MCPProtocolVersion }}
        if ($request_method != POST) {
            return 405;
        }
        if ($http_mcp_method = "") {
            return 400;
        }
        if ($http_mcp_protocol_version != "{{ $l.MCPProtocolVersion }}") {
            return 400;
        }
        {{- end }}

        {{- range $i := $l.Includes }}
        include {{ $i.Name }};
        {{- end }}

        {{- if $l.CORSHeaders }}
        if ($request_method = OPTIONS) {
            return 200;
        }
        {{- end }}

        {{- if $l.AuthBasic }}
        auth_basic "{{ $l.AuthBasic.Realm }}";
        auth_basic_user_file {{ $l.AuthBasic.File }};
        {{- end }}

        {{- if $l.AuthAPIKey }}
        {{- if not $.APIKeySafeLogDisable }}
        access_log {{ $.APIKeySafeLogPath }} {{ $.APIKeySafeLogFormatName }};
        {{- end }}
        if (${{ $l.AuthAPIKey.ResultVar }} = "nokey") {
            return 401;
        }
        if (${{ $l.AuthAPIKey.ResultVar }} = "denied") {
            return 403;
        }
        {{- end }}

        {{- if $l.Guardrails }}
        guardrails_filter {{ if $l.Guardrails.Enabled }}on{{ else }}off{{ end }};
        guardrails_failure_mode {{ if $l.Guardrails.FailOpen }}fail_open{{ else }}fail_closed{{ end }};
        {{- if $l.Guardrails.APITokenFile }}
        guardrails_api_token_file {{ $l.Guardrails.APITokenFile }};
        {{- end }}
        {{- if $l.Guardrails.InternalPath }}
        guardrails_internal_uri {{ $l.Guardrails.InternalPath }};
        {{- end }}
        {{- end }}

        {{- if $l.AuthOIDC }}
        {{- if $l.AuthOIDC.ProviderName }}
        auth_oidc {{ $l.AuthOIDC.ProviderName }};
            {{- if $l.AuthOIDC.AuthZConfig }}
        auth_jwt "" token=$oidc_id_token;
                {{- if $l.AuthOIDC.AuthZConfig.AuthRequire }}
        auth_jwt_require {{ $l.AuthOIDC.AuthZConfig.AuthRequire }};
                {{- end }}
                {{- range $l.AuthOIDC.AuthZConfig.ProxySetHeaders }}
        proxy_set_header {{ .Name }} {{ .Value }};
                {{- end }}
            {{- end }}
        {{- end }}
        {{- end }}

        {{- if $l.AuthJWT }}
        auth_jwt "{{ $l.AuthJWT.Realm }}";
            {{- if $l.AuthJWT.Remote }}
        auth_jwt_key_request {{ $l.AuthJWT.Remote.Path }};
            {{- else if $l.AuthJWT.File }}
        auth_jwt_key_file {{ $l.AuthJWT.File }};
            {{- end }}
            {{- if $l.AuthJWT.KeyCache }}
        auth_jwt_key_cache {{ $l.AuthJWT.KeyCache }};
            {{- end }}
            {{- if $l.AuthJWT.Leeway }}
        auth_jwt_leeway {{ $l.AuthJWT.Leeway }};
            {{- end }}
            {{- if $l.AuthJWT.AuthZConfig }}
                {{- if $l.AuthJWT.AuthZConfig.AuthRequire }}
        auth_jwt_require {{ $l.AuthJWT.AuthZConfig.AuthRequire }};
                {{- end }}
                {{- range $l.AuthJWT.AuthZConfig.ProxySetHeaders }}
        proxy_set_header {{ .Name }} {{ .Value }};
                {{- end }}
            {{- end }}
        {{- end }}

        {{- if $l.ClientMaxBodySize }}
        client_max_body_size {{ $l.ClientMaxBodySize }};
        {{- end }}

        {{- if and $l.AuthExternalRequest $l.AuthExternalRequest.InternalPath }}
        auth_request {{ $l.AuthExternalRequest.InternalPath }};
            {{- range $h := $l.AuthExternalRequest.AllowedResponseHeaders }}
        auth_request_set {{ extAuthResponseVar $h }} {{ upstreamHTTPVar $h }};
                {{- if not (and $l.MCP $l.MCP.Aggregator) }}
        proxy_set_header {{ $h }} {{ extAuthResponseVar $h }};
                {{- end }}
            {{- end }}
        {{- end }}

        {{- if and $l.MCP $l.MCP.Aggregator }}
            {{- with $l.MCP.Aggregator }}
        {{- /* The aggregator reads request bodies from memory. */}}
        client_body_buffer_size 1m;
        mcp_aggregator_generation {{ .Generation }};
                {{- if $.Version }}
        mcp_aggregator_server_version {{ $.Version }};
                {{- end }}
                {{- range .Members }}
        mcp_aggregator_member {{ .Prefix }} {{ .ListPath }} {{ .CallPath }};
                {{- end }}
                {{- range .Headers }}
        mcp_aggregator_header {{ .Name }} {{ .Value }};
                {{- end }}
            {{- end }}
        {{- end }}

        {{ range $r := $l.Rewrites }}
        rewrite {{ $r }};
        {{- end }}

        {{- range $m := $l.MirrorPaths }}
        mirror {{ $m }};
        {{- end }}

        {{- if $l.Return }}
        return {{ $l.Return.Code }} "{{ $l.Return.Body }}";
        {{- end }}

        {{- if $l.CORSHeaders }}
            {{- range $h := $l.CORSHeaders }}
                {{- if eq $h.Name "Access-Control-Allow-Headers" }}
                    {{- if eq $h.Value "*" }}
        add_header {{ $h.Name }} $http_access_control_request_headers always;
                    {{- else }}
        add_header {{ $h.Name }} "{{ $h.Value }}" always;
                    {{- end }}
                {{- else if eq $h.Name "Access-Control-Allow-Methods" }}
                    {{- if eq $h.Value "*" }}
        add_header {{ $h.Name }} $http_access_control_request_method always;
                    {{- else }}
        add_header {{ $h.Name }} "{{ $h.Value }}" always;
                    {{- end }}
                {{- else }}
        add_header {{ $h.Name }} "{{ $h.Value }}" always;
                {{- end }}
            {{- end }}
        {{- end }}

        {{- if eq $l.Type "redirect" -}}
        set $match_key {{ $l.HTTPMatchKey }};
        js_content httpmatches.redirect;
        {{- end }}

        {{- if $l.InferenceEPP }}
        inference_epp on;
        inference_epp_endpoint {{ $l.InferenceEPP.Endpoint }};
        {{- if $l.InferenceEPP.Timeout }}
        inference_epp_timeout {{ $l.InferenceEPP.Timeout }};
        {{- end }}
        {{- if $l.InferenceEPP.SSLVerify }}
        inference_epp_ssl_verify on;
        {{- end }}
        {{- if $l.InferenceEPP.SSLTrustedCertificate }}
        inference_epp_ssl_trusted_certificate {{ $l.InferenceEPP.SSLTrustedCertificate }};
        {{- end }}
        {{- if $l.InferenceEPP.SSLName }}
        inference_epp_ssl_name {{ $l.InferenceEPP.SSLName }};
        {{- end }}
        {{- if $l.InferenceEPP.Failopen }}
        inference_failopen {{ $l.InferenceEPP.Failopen }};
        {{- end }}
        {{- if $l.InferenceEPP.ResponsePhase }}
        inference_epp_response_phase {{ $l.InferenceEPP.ResponsePhase }};
        {{- end }}
        {{- end }}

        {{ $proxyOrGRPC := "proxy" }}{{ if $l.GRPC }}{{ $proxyOrGRPC = "grpc" }}{{ end }}

        {{- if $l.GRPC }}
        include /etc/nginx/grpc-error-pages.conf;
        {{- end }}

        {{- if $l.ProxyHTTPVersion }}
        proxy_http_version {{ $l.ProxyHTTPVersion }};
        {{- end }}
        {{- if $l.ProxyPass -}}
            {{- if $l.GuardrailsProxyPassVar }}
        set $guardrails_backend {{ $l.GuardrailsProxyPassVar }};
            {{- end }}
            {{ range $h := $l.ProxySetHeaders }}
        {{ $proxyOrGRPC }}_set_header {{ $h.Name }} "{{ $h.Value }}";
            {{- end }}
            {{- if $l.MCP }}
                {{- if $l.MCP.CredentialVar }}
        proxy_set_header Authorization ${{ $l.MCP.CredentialVar }};
                {{- else if $l.MCP.ClearAuthorization }}
        proxy_set_header Authorization "";
                {{- end }}
        proxy_cache off;
                {{- if $l.MCP.ReadTimeout }}
        proxy_buffering off;
        proxy_read_timeout {{ $l.MCP.ReadTimeout }};
                {{- end }}
                {{- if $l.MCP.ConnectTimeout }}
        proxy_connect_timeout {{ $l.MCP.ConnectTimeout }};
        proxy_send_timeout {{ $l.MCP.ConnectTimeout }};
                {{- end }}
                {{- /* An internal redirect keeps $mcp_member, so the target location could read the credential. */}}
        proxy_ignore_headers X-Accel-Redirect;
            {{- end }}
        {{ $proxyOrGRPC }}_pass {{ $l.ProxyPass }};
            {{- if $l.ProxyPassRequestBody }}
        proxy_pass_request_body {{ $l.ProxyPassRequestBody }};
                {{- if eq $l.ProxyPassRequestBody "off" }}
        proxy_set_header Content-Length "";
                {{- end }}
            {{- end }}
            {{- if $l.ProxyPassRequestHeaders }}
        proxy_pass_request_headers {{ $l.ProxyPassRequestHeaders }};
            {{- end }}
            {{ range $h := $l.ResponseHeaders.Add }}
        add_header {{ $h.Name }} "{{ $h.Value }}" always;
            {{- end }}
            {{ range $h := $l.ResponseHeaders.Set }}
        proxy_hide_header {{ $h.Name }};
        add_header {{ $h.Name }} "{{ $h.Value }}" always;
            {{- end }}
            {{ range $h := $l.ResponseHeaders.Remove }}
        proxy_hide_header {{ $h }};
            {{- end }}
            {{- if $l.ProxySSLVerify }}
        {{ $proxyOrGRPC }}_ssl_server_name on;
        {{ $proxyOrGRPC }}_ssl_verify on;
        {{ $proxyOrGRPC }}_ssl_verify_depth 4;
                {{- if $l.ProxySSLVerify.Name}}
        {{ $proxyOrGRPC }}_ssl_name {{ $l.ProxySSLVerify.Name }};
                {{- end }}
                {{- if $l.ProxySSLVerify.TrustedCertificate }}
        {{ $proxyOrGRPC }}_ssl_trusted_certificate {{ $l.ProxySSLVerify.TrustedCertificate }};
                {{- end }}
            {{- end }}
        {{- end }}
        {{- if $l.HealthCheck }}
            {{- with $l.HealthCheck.Active.Timeout }}
        {{ if .Connect }}proxy_connect_timeout {{ .Connect }};{{ end }}
        {{ if .Read }}proxy_read_timeout {{ .Read }};{{ end }}
        {{ if .Send }}proxy_send_timeout {{ .Send }};{{ end }}
            {{- end }}
        health_check{{ with $l.HealthCheck.Active }}
            {{- if .Interval }} interval={{ .Interval }}{{ end }}
            {{- if .Jitter }} jitter={{ .Jitter }}{{ end }}
            {{- if .Fails }} fails={{ .Fails }}{{ end }}
            {{- if .Passes }} passes={{ .Passes }}{{ end }}
            {{- if .Path }} uri={{ .Path }}{{ end }}
            {{- if .Port }} port={{ .Port }}{{ end }}
            {{- if isTrue .Mandatory }} mandatory{{ end }}
            {{- if isTrue .Persistent }} persistent{{ end }}
            {{- if .KeepAliveTime }} keepalive_time={{ .KeepAliveTime }}{{ end }}
            {{- if and .Match .Match.Status }} match={{ $l.HealthCheck.MatchName }}{{ end }}
            {{- if .GRPC }} type=grpc
                {{- if .GRPC.Service }} grpc_service={{ .GRPC.Service }}{{ end }}
                {{- if .GRPC.Status }} grpc_status={{ .GRPC.Status }}{{ end }}
            {{- end }}{{ end }};
        {{- end }}
    }
        {{- end }}

        {{- if $s.GRPC }}
        include /etc/nginx/grpc-error-locations.conf;
        {{- end }}
}
    {{- end }}
{{ end }}
server {
    listen ` + SocketBasePath + `nginx-503-server.sock;
    access_log off;

    return 503;
}

server {
    listen ` + SocketBasePath + `nginx-500-server.sock;
    access_log off;

    return 500;
}

{{ if and $.Plus $.Upstreams }}
    {{- range $u := $.Upstreams }}
        {{- with $u.HealthCheck }}{{ with .Active }}
{{ if and .Match .Match.Status }}
match {{ $u.Name }}_match {
    status {{ .Match.Status }};
}
{{- end }}
        {{- end }}{{ end }}
    {{- end }}
{{- end }}
`
