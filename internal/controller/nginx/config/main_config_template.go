package config

const mainConfigTemplateText = `
{{ if .Conf.Telemetry.Endpoint -}}
load_module modules/ngx_otel_module.so;
{{ end -}}

{{ if .Conf.WAF.Enabled -}}
load_module modules/ngx_http_app_protect_module.so;
{{ end -}}

{{ if .Conf.GuardrailsEnabled -}}
load_module modules/libai_guardrails.so;
{{ end -}}

{{ if .Conf.ExtAuthBodyEnabled -}}
load_module modules/libext_auth_body.so;
{{ end -}}

{{ if .Conf.InferenceEnabled -}}
load_module modules/libinference.so;
{{ end -}}

error_log stderr {{ .Conf.Logging.ErrorLevel }}{{ if eq .Conf.Logging.ErrorLogFormat "json" }} json{{ end }};

worker_processes {{ .Conf.WorkerProcesses }};
{{ if .Conf.WorkerRlimitNofile -}}
worker_rlimit_nofile {{ .Conf.WorkerRlimitNofile }};
{{ end -}}

{{ range $i := .Includes -}}
include {{ $i.Name }};
{{ end -}}
`

const eventsConfigTemplateText = `
worker_connections {{ .WorkerConnections }};
`

const mgmtConfigTemplateText = `
mgmt {
	{{- if .Endpoint }}
	usage_report endpoint={{ .Endpoint }};
	{{- end }}
	{{- if .Resolver }}
	resolver {{ .Resolver }};
	{{- end }}
	{{- if .ProxyHost }}
	proxy {{ .ProxyHost }};
	{{- end }}
	{{- if .ProxyUsername }}
	proxy_username {{ .ProxyUsername }};
	{{- end }}
	{{- if .ProxyPassword }}
	proxy_password {{ .ProxyPassword }};
	{{- end }}
	license_token {{ .LicenseTokenFile }};
	deployment_context /etc/nginx/main-includes/deployment_ctx.json;
	{{- if .SkipVerify }}
	ssl_verify off;
	{{- end }}
	{{- if .CACertFile }}
	ssl_trusted_certificate {{ .CACertFile }};
	{{- end }}
	{{- if and .ClientSSLCertFile .ClientSSLKeyFile }}
	ssl_certificate {{ .ClientSSLCertFile }};
	ssl_certificate_key {{ .ClientSSLKeyFile }};
	{{- end }}
	{{- if not .EnforceInitialReport }}
	enforce_initial_report off;
	{{- end }}
}
`
