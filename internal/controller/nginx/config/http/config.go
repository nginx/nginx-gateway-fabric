package http //nolint:revive,nolintlint // ignoring conflicting package name

import (
	"k8s.io/apimachinery/pkg/util/intstr"

	ngfAPI "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/shared"
)

const (
	InternalRoutePathPrefix       = "/_ngf-internal"
	InternalMirrorRoutePathPrefix = InternalRoutePathPrefix + "-mirror"
	HTTPSScheme                   = "https"
)

// Server holds all configuration for an HTTP server.
type Server struct {
	SSL                    *SSL
	MisdirectedRequestVars *MisdirectedRequestVars
	ServerName             string
	Listen                 string
	Locations              []Location
	Includes               []shared.Include
	IsDefaultHTTP          bool
	IsDefaultSSL           bool
	GRPC                   bool
	IsSocket               bool
	IsHealthCheck          bool
}

// MisdirectedRequestVars holds the per-port NGINX variable names used
// for misdirected request (421) detection via SNI-to-Host comparison maps.
type MisdirectedRequestVars struct {
	// SNIVar is the NGINX variable for the SNI-derived listener ID (e.g., "$sni_listener_id_443").
	SNIVar string
	// HostVar is the NGINX variable for the Host-derived listener ID (e.g., "$host_listener_id_443").
	HostVar string
}

type LocationType string

// MCPLocationKind is the kind of location that serves MCPRoute traffic.
type MCPLocationKind string

const (
	// MCPLocationNone is a location that doesn't serve MCPRoute traffic.
	MCPLocationNone MCPLocationKind = ""
	// MCPLocationProxy is a location that proxies to the single member of an MCPRoute rule.
	MCPLocationProxy MCPLocationKind = "proxy"
	// MCPLocationAggregator is a location that serves the members of an MCPRoute rule through the mcp-aggregator
	// module. It doesn't proxy.
	MCPLocationAggregator MCPLocationKind = "aggregator"
	// MCPLocationRedirect is an external location that redirects to the internal locations of a path that an
	// MCPRoute shares. It doesn't proxy.
	MCPLocationRedirect MCPLocationKind = "redirect"
	// MCPLocationMemberCall is an internal location that the aggregator redirects the requests other than
	// list requests of a member to.
	MCPLocationMemberCall MCPLocationKind = "member-call"
	// MCPLocationMemberList is an internal location that the aggregator sends the list requests of a member to.
	// Its buffering and timeouts are tied to the aggregator's list deadline, so ProxySettingsPolicies don't apply
	// to it. The other policies of the rule (AccessPolicy, ClientSettingsPolicy, ObservabilityPolicy and
	// SnippetsPolicy) apply as they do to the member call locations.
	MCPLocationMemberList MCPLocationKind = "member-list"
)

const (
	// InternalLocationType defines an internal location that is only accessible within NGINX.
	InternalLocationType LocationType = "internal"
	// AuxiliaryInternalLocationType defines an internal location that serves auxiliary subrequests
	// (JWKS retrieval, external auth, ai-guardrails) rather than proxying application traffic.
	AuxiliaryInternalLocationType LocationType = "internal-auxiliary"
	// ExternalLocationType defines a normal external location that is accessible by clients.
	ExternalLocationType LocationType = "external"
	// RedirectLocationType defines an external location that redirects to an internal location
	// based on HTTP matching conditions.
	RedirectLocationType LocationType = "redirect"
	// InferenceExternalLocationType defines an external location that uses the inference_epp
	// Rust module to resolve the backend endpoint, then proxy_passes to $inference_endpoint.
	InferenceExternalLocationType LocationType = "inference-external"
	// HTTPRedirectLocationType defines an external location that issues an HTTP redirect via a
	// rewrite-phase return directive.
	HTTPRedirectLocationType LocationType = "http-redirect"
	// CORSLocationType defines an external location that handles CORS requests.
	CORSLocationType LocationType = "cors"
)

// Location holds all configuration for an HTTP location.
type Location struct {
	// Return specifies a return directive (e.g., HTTP status or redirect) for this location block.
	Return *Return
	// ProxySSLVerify controls SSL verification for upstreams when proxying requests.
	ProxySSLVerify *ProxySSLVerify
	// AuthExternalRequest holds external auth (auth_request) configuration.
	AuthExternalRequest *AuthExternalRequest
	// AuthJWT contains the configuration for JWT authentication.
	AuthJWT *AuthJWT
	// AuthBasic contains the configuration for basic authentication.
	AuthBasic *AuthBasic
	// AuthAPIKey contains the configuration for API key authentication.
	AuthAPIKey *AuthAPIKey
	// Guardrails holds the ai-guardrails (PayloadProcessor ExtProcess) configuration for this location.
	Guardrails *GuardrailsConfig
	// MCP holds the configuration for proxying MCP traffic to a member of an MCPRoute.
	MCP *MCPConfig
	// InferenceEPP holds the inference endpoint picker configuration for this location.
	// When non-nil, the inference_epp Rust module directives are rendered.
	InferenceEPP *InferenceEPPConfig
	// HealthCheck holds the health check configuration for this location.
	HealthCheck *HealthCheckConfig
	// AuthOIDC holds the OIDC authentication configuration for this location.
	AuthOIDC *AuthOIDC
	// Path is the NGINX location path.
	Path string
	// ProxyHTTPVersion is the HTTP protocol version for proxying (e.g. "1.1" or "2").
	// When empty, NGINX defaults to "1.1".
	ProxyHTTPVersion string
	// Type indicates the type of location (external, internal, redirect, etc).
	// ProxyPassRequestBody renders proxy_pass_request_body ("on"/"off"); unset leaves the directive out.
	ProxyPassRequestBody string
	// MirrorSplitClientsVariableName is the variable name for split_clients, used in traffic mirroring scenarios.
	MirrorSplitClientsVariableName string
	// Type indicates the type of location (external, internal, redirect, cors etc).
	Type LocationType
	// ProxyPassRequestHeaders renders proxy_pass_request_headers ("on"/"off"); unset leaves the directive out.
	ProxyPassRequestHeaders string
	// HTTPMatchKey is the key for associating HTTP match rules, used for routing and NJS module logic.
	HTTPMatchKey string
	// MCPProtocolVersion, when non-empty, makes the location reject requests that aren't MCP transport requests:
	// any method other than POST gets a 405, and a request without an Mcp-Method header, or with an
	// MCP-Protocol-Version header other than this value, gets a 400.
	MCPProtocolVersion string
	// ProxyPass is the upstream backend (URL or name) to which requests are proxied.
	ProxyPass string
	// GuardrailsProxyPassVar, when non-empty, emits `set $guardrails_backend <value>;`
	// immediately before proxy_pass in a guardrails internal location. The value is the
	// backend authority (host:port). Because the accompanying ProxyPass references the
	// $guardrails_backend variable, NGINX re-resolves the backend via the global resolver
	// on every request instead of pinning the IP resolved once at worker startup. This is
	// required for ExternalName backends behind rotating-IP CDNs, where a stale cached IP
	// causes TLS handshake failures and the module fail-closing with 403. A DNS resolver is
	// required for this variable proxy_pass and is guaranteed to be present: an ExternalName
	// guardrails backend attached to a Gateway without a resolver is rejected during policy
	// resolution and never reaches config generation.
	GuardrailsProxyPassVar string
	// MCPLocation is the kind of MCPRoute location this is, if any. Policy generators use it, because they run
	// before the MCP configuration of the location is set.
	MCPLocation MCPLocationKind
	// ResponseHeaders are custom response headers to be sent.
	ResponseHeaders ResponseHeaders
	// ProxySetHeaders are headers to set when proxying requests upstream.
	ProxySetHeaders []Header
	// Rewrites are rewrite rules for modifying request paths.
	Rewrites []string
	// MirrorPaths are paths to which requests are mirrored.
	MirrorPaths []string
	// Includes are additional NGINX config snippets or policies to include in this location.
	Includes []shared.Include
	// CORSHeaders are the CORS headers to be added for this location.
	CORSHeaders []Header
	// ClientMaxBodySize renders client_max_body_size in bytes; unset leaves the directive out.
	ClientMaxBodySize int32
	// GRPC indicates if this location proxies gRPC traffic.
	GRPC bool
	// DisableProxyCache renders proxy_cache off in internal locations, preventing them from inheriting
	// caching configured at a higher context.
	DisableProxyCache bool
}

// AuthOIDC holds the OIDC authentication configuration for a location.
type AuthOIDC struct {
	// AuthZConfig holds the authorization configuration for OIDC.
	// When set, the `auth_jwt` directive is enabled to process JWT claims.
	AuthZConfig *AuthZConfig
	// ProviderName is the name of the oidc_provider to be referenced in this location.
	ProviderName string
}

// AuthExternalRequest holds the auth_request configuration for a location.
type AuthExternalRequest struct {
	// ProxySSLVerify holds TLS verification config for the auth backend.
	ProxySSLVerify *ProxySSLVerify
	// InternalPath is the auth subrequest location path.
	InternalPath string
	// UpstreamName is the upstream to proxy_pass to in the internal location.
	UpstreamName string
	// PathPrefix is an optional path prefix forwarded to the auth server.
	PathPrefix string
	// AllowedRequestHeaders are extra headers to proxy_set_header to the auth server.
	AllowedRequestHeaders []string
	// AllowedResponseHeaders are headers to copy from auth response via auth_request_set.
	AllowedResponseHeaders []string
	// ForwardBody, if true, enables proxy_pass_request_body in the internal location.
	ForwardBody bool
}

// Header defines an HTTP header to be passed to the proxied server.
type Header struct {
	Name  string
	Value string
}

// ResponseHeaders holds all response headers to be added, set, or removed.
type ResponseHeaders struct {
	Add    []Header
	Set    []Header
	Remove []string
}

// Return represents an HTTP return.
type Return struct {
	Body string
	Code StatusCode
}

// SSL holds all SSL related configuration.
type SSL struct {
	Protocols           string
	Ciphers             string
	ClientCertificate   string
	VerifyClient        string
	SessionCache        string
	SessionTimeout      string
	EcdhCurve           string
	CertificateCache    string
	Certificates        []string
	CertificateKeys     []string
	RequireVerifiedCert bool
	PreferServerCiphers bool
}

// StatusCode is an HTTP status code.
type StatusCode int

const (
	// StatusOK is the HTTP 200 status code.
	StatusOK StatusCode = 200
	// StatusFound is the HTTP 302 status code.
	StatusFound StatusCode = 302
	// StatusNotFound is the HTTP 404 status code.
	StatusNotFound StatusCode = 404
	// StatusInternalServerError is the HTTP 500 status code.
	StatusInternalServerError StatusCode = 500
)

// Upstream holds all configuration for an HTTP upstream.
type Upstream struct {
	SessionPersistence  UpstreamSessionPersistence
	Name                string
	ZoneSize            string // format: 512k, 1m
	ProxySSLVerify      *ProxySSLVerify
	HealthCheck         HealthCheck
	StateFile           string
	HashMethodKey       string
	LoadBalancingMethod string
	KeepAlive           UpstreamKeepAlive
	Servers             []UpstreamServer
}

// UpstreamSessionPersistence holds the session persistence configuration for an upstream.
type UpstreamSessionPersistence struct {
	Name        string
	Expiry      string
	Path        string
	SessionType string
}

// UpstreamKeepAlive holds the keepalive configuration for an HTTP upstream.
type UpstreamKeepAlive struct {
	Connections *int32
	Time        string
	Timeout     string
	Requests    int32
}

// HealthCheck holds the passive and active health check configurations for an HTTP upstream.
type HealthCheck struct {
	Passive *PassiveHealthCheck
	Active  *ActiveHealthCheck
}

// PassiveHealthCheck holds the passive health check configuration for an HTTP upstream.
type PassiveHealthCheck struct {
	MaxFails    *int32
	FailTimeout string
}

// ActiveHealthCheck holds the active health check configuration for an HTTP upstream.
type ActiveHealthCheck struct {
	Interval      *string
	Jitter        *string
	Fails         *int32
	Passes        *int32
	Path          *string
	Port          *int32
	Match         *Match
	GRPC          *GRPCHealthCheck
	Mandatory     *bool
	Persistent    *bool
	KeepAliveTime *string
	Timeout       *ProxyTimeout
	Headers       []RequestHeader
}

// Match holds the match directive configuration for active health checks.
type Match struct {
	Status *string
}

// GRPCHealthCheck holds the grpc configuration for active health checks.
type GRPCHealthCheck struct {
	Service *string
	Status  *string
}

// ProxyTimeout holds the timeout settings for an upstream.
type ProxyTimeout struct {
	Connect *string
	Read    *string
	Send    *string
}

// ProxyCache holds the caching settings for an upstream.
type ProxyCache struct {
	Lock             *ProxyCacheLock
	Valid            []ProxyCacheValid
	Key              *string
	MinUses          *int32
	Conditions       *ProxyCacheConditions
	Enable           string
	Revalidate       string
	BackgroundUpdate string
	ZoneName         string
	CachePurgeVar    string
	UseStale         []string
	Methods          []string
	IgnoreHeaders    []string
}

// ProxyCacheValid sets the caching time for different response codes.
type ProxyCacheValid struct {
	Time  *string
	Codes []intstr.IntOrString
}

// ProxyCacheLock configures cache locking to prevent multiple identical requests from populating
// the same element simultaneously.
type ProxyCacheLock struct {
	Timeout *string
	Age     *string
	Enable  string
}

// ProxyCacheConditions defines when responses should not be cached or taken from cache.
type ProxyCacheConditions struct {
	NoCache []string
	Bypass  []string
}

// RequestHeader holds the key-value pairs of a HTTP header for an upstream.
type RequestHeader struct {
	Name  string
	Value string
}

// UpstreamServer holds all configuration for an HTTP upstream server.
type UpstreamServer struct {
	Address string
	Resolve bool
}

// SplitClient holds all configuration for an HTTP split client.
type SplitClient struct {
	VariableName  string
	Distributions []SplitClientDistribution
}

// SplitClientDistribution maps Percentage to Value in a SplitClient.
type SplitClientDistribution struct {
	Percent string
	Value   string
}

// ProxySSLVerify holds the proxied HTTPS server verification configuration.
type ProxySSLVerify struct {
	TrustedCertificate string
	Name               string
}

// AuthBasic holds the values for the auth_basic and auth_basic_user_file directives.
// See https://nginx.org/en/docs/http/ngx_http_auth_basic_module.html
type AuthBasic struct {
	Realm string
	File  string
}

// InferenceEPPConfig holds the values for the inference_epp Rust module directives on a location.
type InferenceEPPConfig struct {
	// Endpoint is the EPP gRPC server address (host:port).
	Endpoint string
	// Timeout is the gRPC call timeout (e.g. "5s").
	Timeout string
	// SSLTrustedCertificate is the path to the CA bundle for verifying the EPP server certificate.
	SSLTrustedCertificate string
	// SSLName is the TLS server name for SNI and certificate verification.
	SSLName string
	// Failopen is the upstream name to fall back to when the EPP is unreachable.
	// When empty, the module fails closed (returns 500).
	Failopen string
	// ResponsePhase controls response processing: "notify" (without delaying the client) or
	// "headers" (wait for EPP response-header mutations). Hidden; conformance only.
	ResponsePhase string
	// SSLVerify enables certificate verification for the EPP connection.
	SSLVerify bool
}

// AuthAPIKey holds the configuration for API key authentication on a location.
type AuthAPIKey struct {
	// ResultVar is the composite map output variable name without `$`.
	ResultVar string
}

// MCPConfig holds the values for proxying MCP traffic to a member of an MCPRoute.
type MCPConfig struct {
	// Aggregator, when set, serves the members of the rule through the mcp-aggregator module.
	Aggregator *MCPAggregator
	// CredentialKey is the key of the credential Secret in the credential map. The location sets $mcp_member to it
	// so that only this location reads the credential. When empty, the member has no credential.
	CredentialKey string
	// CredentialVar is the name, without $, of the variable that holds the Authorization header value of the
	// proxied request. When empty, the member has no credential.
	CredentialVar string
	// ListTimeout, when set, renders proxy_buffering off and the connect, send and read timeouts of a member list
	// location, which must not outlive the aggregator's list deadline. ProxySettingsPolicies don't apply to these.
	// Other locations get proxy_buffering and proxy_read_timeout from their ProxySettingsPolicy includes.
	ListTimeout string
	// ClearAuthorization clears the Authorization header if it's not needed by MCP or JWT auth.
	ClearAuthorization bool
}

// MCPAggregator holds the mcp-aggregator module directives of a location.
type MCPAggregator struct {
	// Generation identifies the members; merged list cursors of another generation are rejected.
	Generation string
	// Members holds the members in order.
	Members []MCPAggregatorMember
	// Headers are set on the requests to the members, replacing same-named client headers.
	Headers []Header
}

// MCPAggregatorMember holds the internal locations of one member of an MCPRoute rule.
type MCPAggregatorMember struct {
	// Prefix is the member's tool name prefix.
	Prefix string
	// ListPath is the location that list requests to the member are sent to.
	ListPath string
	// CallPath is the location that other requests to the member are redirected to.
	CallPath string
}

// GuardrailsConfig holds the values for the ai-guardrails module directives on a location.
type GuardrailsConfig struct {
	// VerifyTLS holds the resolved backend TLS verification settings (trusted certificate path +
	// hostname) for an in-cluster HTTPS Guardrails backend fronted by a BackendTLSPolicy. When set,
	// the guardrails internal location proxies over https with a fixed proxy_pass and proxy_ssl_verify
	// against these settings.
	VerifyTLS *ProxySSLVerify
	// APIURL is the ExtProcess backend base URL. It is not emitted as a directive; the control plane
	// uses it to build the guardrails internal location's proxy_pass (<APIURL>/backend/v1/scans).
	APIURL string
	// APITokenFile renders guardrails_api_token_file (absolute path to the auth token file).
	APITokenFile string
	// InternalPath renders guardrails_internal_uri: the NGINX internal location that the guardrails
	// module issues its non-blocking inspection subrequest to. That internal location proxies to APIURL.
	InternalPath string
	// Enabled renders guardrails_filter as on/off.
	Enabled bool
	// FailOpen renders guardrails_failure_mode as fail_open/fail_closed. When true, a runtime failure
	// reaching the Guardrails backend allows the request through; when false (the default), it is
	// rejected (fail closed).
	FailOpen bool
}

// HealthCheckConfig holds the values for the health check directive on a location.
type HealthCheckConfig struct {
	// Active holds the active health check configuration for an upstream.
	Active *ActiveHealthCheck
	// MatchName holds the name of the match parameter specified in an active health check.
	MatchName string
}

// AuthJWT holds the configuration for JWT authentication using the auth_jwt directive.
// See https://nginx.org/en/docs/http/ngx_http_auth_jwt_module.html
type AuthJWT struct {
	KeyCache    *ngfAPI.Duration
	Remote      *AuthJWTRemote
	Leeway      *ngfAPI.Duration
	AuthZConfig *AuthZConfig
	Realm       string
	File        string
}

// ProxySetHeaderClaim maps a claim variable to a proxy_set_header name.
type ProxySetHeaderClaim struct {
	HeaderName    string
	ClaimVariable string
}

// AuthJWTRemote holds configuration for remote JWKS retrieval.
type AuthJWTRemote struct {
	TrustedCertificate string
	URI                string
	Path               string
}

// AuthZConfig is the authorization configuration for JWT and OIDC authentication.
// This includes the auth_jwt_require variable and claim-based proxy_set_header directives.
type AuthZConfig struct {
	// AuthRequire is the variable name for the auth_jwt_require directive.
	AuthRequire string
	// ProxySetHeaders are claim-based proxy_set_header directives.
	ProxySetHeaders []Header
}

// ServerConfig holds configuration for an HTTP server and IP family to be used by NGINX.
type ServerConfig struct {
	Servers                  []Server
	Upstreams                []Upstream
	APIKeySafeLogPath        string
	APIKeySafeLogFormatName  string
	Version                  string
	RewriteClientIP          shared.RewriteClientIPSettings
	IPFamily                 shared.IPFamily
	Plus                     bool
	DisableSNIHostValidation bool
	APIKeySafeLogDisable     bool
}

var (
	OSSAllowedLBMethods = map[ngfAPI.LoadBalancingType]struct{}{
		ngfAPI.LoadBalancingTypeRoundRobin:                {},
		ngfAPI.LoadBalancingTypeLeastConnection:           {},
		ngfAPI.LoadBalancingTypeIPHash:                    {},
		ngfAPI.LoadBalancingTypeRandom:                    {},
		ngfAPI.LoadBalancingTypeHash:                      {},
		ngfAPI.LoadBalancingTypeHashConsistent:            {},
		ngfAPI.LoadBalancingTypeRandomTwo:                 {},
		ngfAPI.LoadBalancingTypeRandomTwoLeastConnection:  {},
		ngfAPI.LoadBalancingTypeLeastTimeHeader:           {},
		ngfAPI.LoadBalancingTypeLeastTimeLastByte:         {},
		ngfAPI.LoadBalancingTypeLeastTimeHeaderInflight:   {},
		ngfAPI.LoadBalancingTypeLeastTimeLastByteInflight: {},
	}

	PlusAllowedLBMethods = map[ngfAPI.LoadBalancingType]struct{}{
		ngfAPI.LoadBalancingTypeRoundRobin:                 {},
		ngfAPI.LoadBalancingTypeLeastConnection:            {},
		ngfAPI.LoadBalancingTypeIPHash:                     {},
		ngfAPI.LoadBalancingTypeRandom:                     {},
		ngfAPI.LoadBalancingTypeHash:                       {},
		ngfAPI.LoadBalancingTypeHashConsistent:             {},
		ngfAPI.LoadBalancingTypeRandomTwo:                  {},
		ngfAPI.LoadBalancingTypeRandomTwoLeastConnection:   {},
		ngfAPI.LoadBalancingTypeLeastTimeHeader:            {},
		ngfAPI.LoadBalancingTypeLeastTimeLastByte:          {},
		ngfAPI.LoadBalancingTypeLeastTimeHeaderInflight:    {},
		ngfAPI.LoadBalancingTypeLeastTimeLastByteInflight:  {},
		ngfAPI.LoadBalancingTypeRandomTwoLeastTimeHeader:   {},
		ngfAPI.LoadBalancingTypeRandomTwoLeastTimeLastByte: {},
	}
)

var (
	GRPCStatusCodes = map[ngfAPI.GRPCStatus]struct{}{
		ngfAPI.GRPCStatusCode1:  {},
		ngfAPI.GRPCStatusCode2:  {},
		ngfAPI.GRPCStatusCode3:  {},
		ngfAPI.GRPCStatusCode4:  {},
		ngfAPI.GRPCStatusCode5:  {},
		ngfAPI.GRPCStatusCode6:  {},
		ngfAPI.GRPCStatusCode7:  {},
		ngfAPI.GRPCStatusCode8:  {},
		ngfAPI.GRPCStatusCode9:  {},
		ngfAPI.GRPCStatusCode10: {},
		ngfAPI.GRPCStatusCode11: {},
		ngfAPI.GRPCStatusCode12: {},
		ngfAPI.GRPCStatusCode13: {},
		ngfAPI.GRPCStatusCode14: {},
		ngfAPI.GRPCStatusCode15: {},
		ngfAPI.GRPCStatusCode16: {},
	}

	GRPCStatuses = map[ngfAPI.GRPCStatus]ngfAPI.GRPCStatus{
		ngfAPI.GRPCStatusCancelled:          ngfAPI.GRPCStatusCode1,
		ngfAPI.GRPCStatusUnknown:            ngfAPI.GRPCStatusCode2,
		ngfAPI.GRPCStatusInvalidArgument:    ngfAPI.GRPCStatusCode3,
		ngfAPI.GRPCStatusDeadlineExceeded:   ngfAPI.GRPCStatusCode4,
		ngfAPI.GRPCStatusNotFound:           ngfAPI.GRPCStatusCode5,
		ngfAPI.GRPCStatusAlreadyExists:      ngfAPI.GRPCStatusCode6,
		ngfAPI.GRPCStatusPermissionDenied:   ngfAPI.GRPCStatusCode7,
		ngfAPI.GRPCStatusResourceExhausted:  ngfAPI.GRPCStatusCode8,
		ngfAPI.GRPCStatusFailedPrecondition: ngfAPI.GRPCStatusCode9,
		ngfAPI.GRPCStatusAborted:            ngfAPI.GRPCStatusCode10,
		ngfAPI.GRPCStatusOutOfRange:         ngfAPI.GRPCStatusCode11,
		ngfAPI.GRPCStatusUnimplemented:      ngfAPI.GRPCStatusCode12,
		ngfAPI.GRPCStatusInternal:           ngfAPI.GRPCStatusCode13,
		ngfAPI.GRPCStatusUnavailable:        ngfAPI.GRPCStatusCode14,
		ngfAPI.GRPCStatusDataLoss:           ngfAPI.GRPCStatusCode15,
		ngfAPI.GRPCStatusUnauthenticated:    ngfAPI.GRPCStatusCode16,
	}
)

var (
	SupportedUseStaleResponses = map[ngfAPI.UseStale]struct{}{
		ngfAPI.UseStaleError:         {},
		ngfAPI.UseStaleTimeout:       {},
		ngfAPI.UseStaleInvalidHeader: {},
		ngfAPI.UseStaleUpdating:      {},
		ngfAPI.UseStaleHTTP500:       {},
		ngfAPI.UseStaleHTTP502:       {},
		ngfAPI.UseStaleHTTP503:       {},
		ngfAPI.UseStaleHTTP504:       {},
		ngfAPI.UseStaleHTTP403:       {},
		ngfAPI.UseStaleHTTP404:       {},
		ngfAPI.UseStaleHTTP429:       {},
		ngfAPI.UseStaleOff:           {},
	}

	SupportedRevalidateValues = map[ngfAPI.ProxyCacheRevalidate]struct{}{
		ngfAPI.ProxyCacheRevalidateOn:  {},
		ngfAPI.ProxyCacheRevalidateOff: {},
	}

	SupportedBackgroundUpdateValues = map[ngfAPI.ProxyCacheBackgroundUpdate]struct{}{
		ngfAPI.ProxyCacheBackgroundUpdateOn:  {},
		ngfAPI.ProxyCacheBackgroundUpdateOff: {},
	}

	SupportedLockEnableValues = map[ngfAPI.ProxyCacheLockEnable]struct{}{
		ngfAPI.ProxyCacheLockEnableOn:  {},
		ngfAPI.ProxyCacheLockEnableOff: {},
	}

	SupportedHeaders = map[ngfAPI.ProxyCacheIgnoreHeader]struct{}{
		ngfAPI.ProxyCacheIgnoreHeaderXAccelExpires: {},
		ngfAPI.ProxyCacheIgnoreHeaderExpires:       {},
		ngfAPI.ProxyCacheIgnoreHeaderCacheControl:  {},
		ngfAPI.ProxyCacheIgnoreHeaderSetCookie:     {},
		ngfAPI.ProxyCacheIgnoreHeaderVary:          {},
	}
)
