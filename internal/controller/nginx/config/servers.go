package config

import (
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	gotemplate "text/template"

	inference "sigs.k8s.io/gateway-api-inference-extension/api/v1"

	"github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha2"
	ngfConfig "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/config"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/http"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/shared"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/validation"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/dataplane"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
)

var serversTemplate = gotemplate.Must(
	gotemplate.New("servers").Funcs(gotemplate.FuncMap{
		"contains": func(str http.LocationType, substr string) bool {
			return strings.Contains(string(str), substr)
		},
		"isTrue":             func(value *bool) bool { return value != nil && *value },
		"headerToNginxVar":   headerToNginxVar,
		"extAuthResponseVar": func(h string) string { return extAuthResponseVarPrefix + headerToNginxVar(h) },
		"upstreamHTTPVar":    func(h string) string { return upstreamHTTPVarPrefix + headerToNginxVar(h) },
	}).Parse(serversTemplateText),
)

// headerToNginxVar converts an HTTP header name to its NGINX variable form.
func headerToNginxVar(h string) string {
	return strings.ToLower(strings.ReplaceAll(h, "-", "_"))
}

const (
	// HeaderMatchSeparator is the separator for constructing header-based match for NJS.
	HeaderMatchSeparator = ":"
	rootPath             = "/"

	// extAuthPathHeader is the header name used to pass the original request path to the auth server.
	extAuthPathHeader = "Path"
	// extAuthPathValue is the NGINX variable for the original request URI.
	extAuthPathValue = "$request_uri"
	// extAuthMethodHeader is the header name used to pass the original request method to the auth server.
	extAuthMethodHeader = "Method"
	// extAuthMethodValue is the NGINX variable for the original request method.
	extAuthMethodValue = "$request_method"
	// extAuthAuthorizationHeader forward the client's Authorization header to the
	// auth server.
	extAuthAuthorizationHeader = "Authorization"
	// proxyPassRequestHeadersOff disables forwarding of all client request headers to the proxied server.
	proxyPassRequestHeadersOff = "off"
	// httpHeaderVarPrefix is the NGINX variable prefix for accessing request headers.
	httpHeaderVarPrefix = "$http_"
	// extAuthResponseVarPrefix is the NGINX variable prefix for storing auth response header values.
	extAuthResponseVarPrefix = "$ext_auth_response_"
	// upstreamHTTPVarPrefix is the NGINX variable prefix for accessing upstream response headers.
	upstreamHTTPVarPrefix = "$upstream_http_"
	// proxyPassRequestBodyOff disables forwarding the request body to the proxied server.
	proxyPassRequestBodyOff = "off"

	// misdirectedRequestSNIVarPrefix is the prefix for the per-port SNI listener ID variable.
	misdirectedRequestSNIVarPrefix = "$sni_listener_id_"
	// misdirectedRequestHostVarPrefix is the prefix for the per-port Host listener ID variable.
	misdirectedRequestHostVarPrefix = "$host_listener_id_"

	clusterDomainDefault = ".cluster.local"
)

// misdirectedRequestSNIVar returns the NGINX variable name for the SNI-derived listener ID for a given port.
func misdirectedRequestSNIVar(port int32) string {
	return misdirectedRequestSNIVarPrefix + strconv.Itoa(int(port))
}

// misdirectedRequestHostVar returns the NGINX variable name for the Host-derived listener ID for a given port.
func misdirectedRequestHostVar(port int32) string {
	return misdirectedRequestHostVarPrefix + strconv.Itoa(int(port))
}

var grpcAuthorityHeader = http.Header{
	Name:  "Authority",
	Value: "$gw_api_compliant_host",
}

var httpConnectionHeader = http.Header{
	Name:  "Connection",
	Value: "$connection_upgrade",
}

var keepAliveConnectionHeader = http.Header{
	Name:  "Connection",
	Value: "$connection_keepalive",
}

var httpUpgradeHeader = http.Header{
	Name:  "Upgrade",
	Value: "$http_upgrade",
}

func (g GeneratorImpl) newExecuteServersFunc(
	generator policies.Generator,
	keepAliveCheck keepAliveChecker,
	upstreams []http.Upstream,
) executeFunc {
	return func(configuration dataplane.Configuration) []executeResult {
		return g.executeServers(configuration, generator, keepAliveCheck, upstreams)
	}
}

func (g GeneratorImpl) executeServers(
	conf dataplane.Configuration,
	generator policies.Generator,
	keepAliveCheck keepAliveChecker,
	upstreams []http.Upstream,
) []executeResult {
	servers, httpMatchPairs := createServers(conf, generator, keepAliveCheck, g.endpointPickerConfig)

	if g.plus {
		healthCheckServer := createHealthCheckServer(upstreams)
		if len(healthCheckServer.Locations) > 0 {
			servers = append(servers, healthCheckServer)
		}
	}

	apiKeySafeLogPath := dataplane.DefaultAccessLogPath
	apiKeySafeLogDisable := false

	if conf.Logging.AccessLog != nil {
		if conf.Logging.AccessLog.Disable {
			apiKeySafeLogDisable = true
		} else if conf.Logging.AccessLog.Path != "" {
			apiKeySafeLogPath = conf.Logging.AccessLog.Path
		}
	}

	serverConfig := http.ServerConfig{
		Servers:                  servers,
		Upstreams:                upstreams,
		APIKeySafeLogPath:        apiKeySafeLogPath,
		APIKeySafeLogFormatName:  dataplane.APIKeySafeLogFormatName,
		APIKeySafeLogDisable:     apiKeySafeLogDisable,
		IPFamily:                 getIPFamily(conf.BaseHTTPConfig),
		Plus:                     g.plus,
		RewriteClientIP:          getRewriteClientIPSettings(conf.BaseHTTPConfig.RewriteClientIPSettings),
		DisableSNIHostValidation: conf.BaseHTTPConfig.DisableSNIHostValidation,
	}

	serverResult := executeResult{
		dest: httpConfigFile,
		data: helpers.MustExecuteTemplate(serversTemplate, serverConfig),
	}

	// create httpMatchPair conf
	httpMatchConf, err := json.Marshal(httpMatchPairs)
	if err != nil {
		// panic is safe here because we should never fail to marshal the match unless we constructed it incorrectly.
		panic(fmt.Errorf("could not marshal http match pairs: %w", err))
	}

	httpMatchResult := executeResult{
		dest: httpMatchVarsFile,
		data: httpMatchConf,
	}

	includeFileResults := createIncludeExecuteResultsFromServers(servers)

	allResults := make([]executeResult, 0, len(includeFileResults)+2)
	allResults = append(allResults, includeFileResults...)
	allResults = append(allResults, serverResult, httpMatchResult)

	return allResults
}

// getIPFamily returns whether the server should be configured for IPv4, IPv6, or both.
func getIPFamily(baseHTTPConfig dataplane.BaseHTTPConfig) shared.IPFamily {
	switch baseHTTPConfig.IPFamily {
	case dataplane.IPv4:
		return shared.IPFamily{IPv4: true}
	case dataplane.IPv6:
		return shared.IPFamily{IPv6: true}
	}

	return shared.IPFamily{IPv4: true, IPv6: true}
}

func createServers(
	conf dataplane.Configuration,
	generator policies.Generator,
	keepAliveCheck keepAliveChecker,
	eppTLS *ngfConfig.EndpointPickerConfig,
) ([]http.Server, httpMatchPairs) {
	servers := make([]http.Server, 0, len(conf.HTTPServers)+len(conf.SSLServers))
	finalMatchPairs := make(httpMatchPairs)
	sharedTLSPorts := make(map[int32]struct{})

	for _, tlsServer := range conf.TLSServers {
		sharedTLSPorts[tlsServer.Port] = struct{}{}
	}

	for idx, s := range conf.HTTPServers {
		serverID := fmt.Sprintf("%d", idx)
		httpServer, matchPairs := createServer(
			s,
			serverID,
			generator,
			keepAliveCheck,
			conf.BaseHTTPConfig.DisableBaseProxySetHeaders,
			eppTLS,
		)
		servers = append(servers, httpServer)
		maps.Copy(finalMatchPairs, matchPairs)
	}

	disableSNI := conf.BaseHTTPConfig.DisableSNIHostValidation

	for idx, s := range conf.SSLServers {
		serverID := fmt.Sprintf("SSL_%d", idx)

		sslServer, matchPairs := createSSLServer(
			s,
			serverID,
			generator,
			keepAliveCheck,
			disableSNI,
			conf.BaseHTTPConfig.DisableBaseProxySetHeaders,
			eppTLS,
		)
		if _, portInUse := sharedTLSPorts[s.Port]; portInUse {
			sslServer.Listen = getSocketNameHTTPS(s.Port)
			sslServer.IsSocket = true
		}
		servers = append(servers, sslServer)
		maps.Copy(finalMatchPairs, matchPairs)
	}

	return servers, finalMatchPairs
}

func createSSLServer(
	virtualServer dataplane.VirtualServer,
	serverID string,
	generator policies.Generator,
	keepAliveCheck keepAliveChecker,
	disableSNIHostValidation bool,
	disableBaseProxySetHeaders []string,
	eppTLS *ngfConfig.EndpointPickerConfig,
) (http.Server, httpMatchPairs) {
	listen := fmt.Sprint(virtualServer.Port)
	if virtualServer.IsDefault {
		server := http.Server{
			IsDefaultSSL: true,
			Listen:       listen,
		}
		if virtualServer.SSL != nil {
			server.SSL = buildHTTPSSL(virtualServer.SSL)
		}

		return server, nil
	}

	locs, matchPairs, grpc := createLocations(
		&virtualServer,
		serverID,
		generator,
		keepAliveCheck,
		disableBaseProxySetHeaders,
		eppTLS,
	)

	server := http.Server{
		ServerName: virtualServer.Hostname,
		SSL:        buildHTTPSSL(virtualServer.SSL),
		Locations:  locs,
		GRPC:       grpc,
		Listen:     listen,
	}

	if !disableSNIHostValidation {
		server.MisdirectedRequestVars = &http.MisdirectedRequestVars{
			SNIVar:  misdirectedRequestSNIVar(virtualServer.Port),
			HostVar: misdirectedRequestHostVar(virtualServer.Port),
		}
	}

	policyIncludes := createIncludesFromPolicyGenerateResult(
		generator.GenerateForServer(virtualServer.Policies, server),
	)
	snippetIncludes := createIncludesFromServerSnippetsFilters(virtualServer)

	server.Includes = make([]shared.Include, 0, len(policyIncludes)+len(snippetIncludes))
	server.Includes = append(server.Includes, policyIncludes...)
	server.Includes = append(server.Includes, snippetIncludes...)

	return server, matchPairs
}

// buildHTTPSSL converts a dataplane SSL config into an http.SSL config,
// generating the PEM file paths for each certificate/key pair.
func buildHTTPSSL(ssl *dataplane.SSL) *http.SSL {
	certs := make([]string, 0, len(ssl.KeyPairIDs))
	keys := make([]string, 0, len(ssl.KeyPairIDs))

	var sslCertificateID string

	for _, id := range ssl.KeyPairIDs {
		pemFile := generatePEMFileName(id)
		certs = append(certs, pemFile)
		keys = append(keys, pemFile)
	}

	// ClientCertBundleID can be empty for mode: AllowInsecureFallback
	// In this case, we don't want to generate an ID.
	if ssl.ClientCertBundleID != "" {
		sslCertificateID = generateCertBundleFileName(ssl.ClientCertBundleID)
	}

	return &http.SSL{
		Certificates:        certs,
		CertificateKeys:     keys,
		Protocols:           ssl.Protocols,
		Ciphers:             ssl.Ciphers,
		PreferServerCiphers: ssl.PreferServerCiphers,
		SessionCache:        ssl.SessionCache,
		SessionTimeout:      ssl.SessionTimeout,
		EcdhCurve:           ssl.EcdhCurve,
		CertificateCache:    ssl.CertificateCache,
		ClientCertificate:   sslCertificateID,
		VerifyClient:        string(ssl.VerifyClient),
		RequireVerifiedCert: ssl.RequireVerifiedCert,
	}
}

func createServer(
	virtualServer dataplane.VirtualServer,
	serverID string,
	generator policies.Generator,
	keepAliveCheck keepAliveChecker,
	disableBaseProxySetHeaders []string,
	eppTLS *ngfConfig.EndpointPickerConfig,
) (http.Server, httpMatchPairs) {
	listen := fmt.Sprint(virtualServer.Port)

	if virtualServer.IsDefault {
		return http.Server{
			IsDefaultHTTP: true,
			Listen:        listen,
		}, nil
	}

	locs, matchPairs, grpc := createLocations(
		&virtualServer,
		serverID,
		generator,
		keepAliveCheck,
		disableBaseProxySetHeaders,
		eppTLS,
	)

	server := http.Server{
		ServerName: virtualServer.Hostname,
		Locations:  locs,
		Listen:     listen,
		GRPC:       grpc,
	}

	policyIncludes := createIncludesFromPolicyGenerateResult(
		generator.GenerateForServer(virtualServer.Policies, server),
	)
	snippetIncludes := createIncludesFromServerSnippetsFilters(virtualServer)

	server.Includes = make([]shared.Include, 0, len(policyIncludes)+len(snippetIncludes))
	server.Includes = append(server.Includes, policyIncludes...)
	server.Includes = append(server.Includes, snippetIncludes...)

	return server, matchPairs
}

// rewriteConfig contains the configuration for a location to rewrite paths,
// as specified in a URLRewrite filter.
type rewriteConfig struct {
	// InternalRewrite rewrites an internal URI to the original URI (ex: /coffee_prefix_route0 -> /coffee)
	InternalRewrite string
	// MainRewrite rewrites the original URI to the new URI (ex: /coffee -> /beans)
	MainRewrite string
}

// extractMirrorTargetsWithPercentages extracts mirror targets and their percentages from path rules.
func extractMirrorTargetsWithPercentages(pathRules []dataplane.PathRule) map[string]*float64 {
	mirrorTargets := make(map[string]*float64)

	for _, rule := range pathRules {
		for _, matchRule := range rule.MatchRules {
			for _, mirrorFilter := range matchRule.Filters.RequestMirrors {
				if mirrorFilter.Target != nil && isSafeMirrorTarget(*mirrorFilter.Target) {
					if mirrorFilter.Percent == nil {
						mirrorTargets[*mirrorFilter.Target] = helpers.GetPointer(100.0)
						continue
					}

					percentage := mirrorFilter.Percent

					if _, exists := mirrorTargets[*mirrorFilter.Target]; !exists ||
						*percentage > *mirrorTargets[*mirrorFilter.Target] {
						mirrorTargets[*mirrorFilter.Target] = percentage // set a higher percentage if it exists
					}
				}
			}
		}
	}

	return mirrorTargets
}

/*
There are several different flows of location blocks, depending on the user configuration.
The following describes them, with basic location examples.

---------------
Base case, no HTTP matching conditions or inference extension.

External location proxies straight to backend.

location /coffee {
    proxy_pass http://backend;
}
---------------
HTTP matching conditions.

External location calls httpmatch NJS module. The module determines the HTTP request conditions that exist
and which backend to use, then redirects to the appropriate internal location.
The internal location proxies to the backend.

location /coffee {
    js_content httpmatches.match; // chooses backend1 or backend2, and redirects to appropriate internal location
}
location /_ngf-internal-rule0-route0 {
    internal;
    proxy_pass http://backend1;
}
location /_ngf-internal-rule1-route0 {
    internal;
    proxy_pass http://backend2;
}
---------------
Inference extension, no HTTP matching conditions (single backend).

The inference_epp module resolves the endpoint via gRPC EPP and sets $inference_endpoint.
External location has inference_epp directives and proxies to the pool's upstream, whose
inference_peer balancer connects to the selected endpoint.

location /coffee {
    inference_epp on;
    inference_epp_endpoint epp-svc.ns.svc.cluster.local:9002;
    proxy_pass http://pool-upstream;
}
---------------
Inference extension with multiple inference backends, no HTTP matching conditions.

External location rewrites via split_clients to a per-backend internal location.
Each internal location has its own inference_epp config and proxy_pass.
Internal paths use hex-encoded backend group names to avoid special characters.

location /coffee {
    rewrite ^ $inference_split_var last; // split_clients selects backend0 or backend1
}
location /_ngf-internal-inference-<hex>-backend0 {
    internal;
    inference_epp on;
    inference_epp_endpoint epp-svc.ns.svc.cluster.local:9002;
    proxy_pass http://pool0-upstream;
}
location /_ngf-internal-inference-<hex>-backend1 {
    internal;
    inference_epp on;
    inference_epp_endpoint epp-svc.ns.svc.cluster.local:9002;
    proxy_pass http://pool1-upstream;
}
---------------
Inference extension with HTTP matching conditions (single backend).

External location calls httpmatch NJS module. The module determines the match and redirects
to the internal inference location. That location has inference_epp + proxy_pass.

location /coffee {
    js_content httpmatches.match; // redirects to internal inference location
}
location /_ngf-internal-inference-<hex>-backend0 {
    internal;
    inference_epp on;
    inference_epp_endpoint epp-svc.ns.svc.cluster.local:9002;
    proxy_pass http://pool-upstream;
}
---------------
Inference extension with multiple backends and HTTP matching conditions.

External location calls httpmatch. Match redirects to the split_clients location, which rewrites
to the correct per-backend internal location (each with inference_epp + proxy_pass).

location /coffee {
    js_content httpmatches.match; // redirects to split_clients location
}
location /_ngf-internal-inference-<hex>-split-clients {
    internal;
    rewrite ^ $inference_split_var last; // split_clients selects backend0 or backend1
}
location /_ngf-internal-inference-<hex>-backend0 {
    internal;
    inference_epp on;
    inference_epp_endpoint epp-svc.ns.svc.cluster.local:9002;
    proxy_pass http://pool0-upstream;
}
location /_ngf-internal-inference-<hex>-backend1 {
    internal;
    inference_epp on;
    inference_epp_endpoint epp-svc.ns.svc.cluster.local:9002;
    proxy_pass http://pool1-upstream;
}
*/

type httpMatchPairs map[string][]routeMatch

func createLocations(
	server *dataplane.VirtualServer,
	serverID string,
	generator policies.Generator,
	keepAliveCheck keepAliveChecker,
	disableBaseProxySetHeaders []string,
	eppTLS *ngfConfig.EndpointPickerConfig,
) ([]http.Location, httpMatchPairs, bool) {
	maxLocs, pathsAndTypes := getMaxLocationCountAndPathMap(server.PathRules)
	locs := make([]http.Location, 0, maxLocs)
	matchPairs := make(httpMatchPairs)

	preRouting := server.PreRouting
	if preRouting != nil && preRouting.FailClosed {
		return createPreRoutingFailClosedLocations(server, pathsAndTypes), matchPairs, hasGRPCRule(server.PathRules)
	}
	prCtx := newPreRoutingCtx(serverID, preRouting)
	prActive := prCtx != nil

	rootPathExists := hasRootPath(server.PathRules)
	grpcServer := hasGRPCRule(server.PathRules)

	mirrorPathToPercentage := extractMirrorTargetsWithPercentages(server.PathRules)

	for pathRuleIdx, rule := range server.PathRules {
		if isUnsafeMirrorPath(rule.Path) || isUnsafeRegexPath(rule) {
			continue
		}

		if !rootPathExists && matchesRootPath(rule) {
			rootPathExists = true
		}

		if rule.GRPC {
			grpcServer = true
		}

		locs = append(locs, createLocationsForRule(
			serverID,
			pathRuleIdx,
			rule,
			server.Port,
			pathsAndTypes,
			generator,
			keepAliveCheck,
			disableBaseProxySetHeaders,
			mirrorPathToPercentage[rule.Path],
			eppTLS,
			prCtx,
			matchPairs,
		)...)
	}

	locs = append(locs, createOIDCLocations(server.PathRules, prCtx)...)

	if prActive {
		// Requests whose path matches no route would otherwise be answered by NGINX before any
		// filter runs, so they get a catch-all that runs the chain and then returns 404.
		if !hasPrefixRootPath(server.PathRules) {
			locs = append(locs, createPreRoutingCatchAllLocations(prCtx)...)
		}
	} else if !rootPathExists {
		locs = append(locs, createDefaultRootLocation())
	}

	// Add internal JWKS locations for remote JWT authentication
	locs = append(locs, extractUniqueJWKSLocations(locs)...)

	// Add internal auth_request locations for ExternalAuth filters
	locs = append(locs, extractExternalAuthInternalLocations(locs, prCtx)...)

	// Add internal locations for ai-guardrails inspection subrequests
	locs = append(locs, extractGuardrailsInternalLocations(locs)...)

	// Add internal auth_request locations for listener-level pre-routing filters
	if prActive {
		locs = append(locs, prCtx.authLocations()...)
	}

	return locs, matchPairs, grpcServer
}

// createLocationsForRule returns all locations (external, internal and match-chain) generated for a
// single path rule, and records the match pairs of that rule in matchPairs.
func createLocationsForRule(
	serverID string,
	pathRuleIdx int,
	rule dataplane.PathRule,
	port int32,
	pathsAndTypes pathAndTypeMap,
	generator policies.Generator,
	keepAliveCheck keepAliveChecker,
	disableBaseProxySetHeaders []string,
	mirrorPercentage *float64,
	eppTLS *ngfConfig.EndpointPickerConfig,
	prCtx *preRoutingCtx,
	matchPairs httpMatchPairs,
) []http.Location {
	rulePRCtx := preRoutingForRule(prCtx, rule)
	rulePR := rulePRCtx != nil

	extLocations := initializeExternalLocations(rule, pathsAndTypes, rulePR)

	for i := range extLocations {
		extLocations[i].Includes = createIncludesFromPolicyGenerateResult(
			generator.GenerateForLocation(rule.Policies, extLocations[i]),
		)
	}

	switch {
	case !needsInternalLocationsForMatches(rule) && !rule.HasInferenceBackends && !rulePR:
		return applyPreRoutingHeadersToMirrorLocations(
			updateExternalLocationsForRule(
				serverID,
				pathRuleIdx,
				rule,
				extLocations,
				port,
				keepAliveCheck,
				disableBaseProxySetHeaders,
				mirrorPercentage,
			),
			prCtx,
			rule,
		)
	case needsInternalLocationsForMatches(rule) || rulePR:
		chainID := strconv.Itoa(pathRuleIdx)

		internalLocations, matches := createInternalLocationsForRule(
			serverID,
			pathRuleIdx,
			rule,
			generator,
			port,
			keepAliveCheck,
			disableBaseProxySetHeaders,
			mirrorPercentage,
			eppTLS,
			rulePRCtx,
		)

		chainLocs := wireMatchLocations(rulePRCtx, serverID, chainID, rule.GRPC, extLocations, matches, matchPairs)

		locs := make([]http.Location, 0, len(extLocations)+len(internalLocations)+len(chainLocs))
		locs = append(locs, extLocations...)
		locs = append(locs, internalLocations...)
		locs = append(locs, chainLocs...)

		return applyPreRoutingHeadersToMirrorLocations(locs, prCtx, rule)
	case rule.HasInferenceBackends:
		return applyPreRoutingHeadersToMirrorLocations(
			createInferenceLocationsForRule(
				serverID,
				pathRuleIdx,
				rule,
				extLocations,
				generator,
				port,
				keepAliveCheck,
				disableBaseProxySetHeaders,
				mirrorPercentage,
				eppTLS,
			),
			prCtx,
			rule,
		)
	default:
		return nil
	}
}

// applyPreRoutingHeadersToMirrorLocations carries the listener auth response headers into the
// mirror location without putting the mirror subrequest through the pre-routing chain.
func applyPreRoutingHeadersToMirrorLocations(
	locs []http.Location,
	prCtx *preRoutingCtx,
	rule dataplane.PathRule,
) []http.Location {
	if prCtx == nil || !strings.HasPrefix(rule.Path, http.InternalMirrorRoutePathPrefix) {
		return locs
	}

	var mod *dataplane.HTTPHeaderFilter
	if len(rule.MatchRules) > 0 {
		mod = rule.MatchRules[len(rule.MatchRules)-1].Filters.RequestHeaderModifiers
	}

	for i := range locs {
		applyPreRoutingHeaders(&locs[i], prCtx, mod)
	}

	return locs
}

// hasPrefixRootPath reports whether a path rule already catches every path on the server, in which
// case NGINX has a catch-all location and pre-routing does not need to add one. Exact and regex
// rules that happen to match "/" do not count: they still leave other paths unmatched.
func hasPrefixRootPath(rules []dataplane.PathRule) bool {
	return slices.ContainsFunc(rules, func(rule dataplane.PathRule) bool {
		return rule.PathType == dataplane.PathTypePrefix && rule.Path == rootPath
	})
}

func hasRootPath(rules []dataplane.PathRule) bool {
	return slices.ContainsFunc(rules, matchesRootPath)
}

func hasGRPCRule(rules []dataplane.PathRule) bool {
	return slices.ContainsFunc(rules, func(rule dataplane.PathRule) bool { return rule.GRPC })
}

// allRulesGRPC reports whether every path rule is gRPC, which lets the catch-all use gRPC status
// codes when no HTTP route can reach it.
func allRulesGRPC(rules []dataplane.PathRule) bool {
	return len(rules) > 0 && !slices.ContainsFunc(rules, func(rule dataplane.PathRule) bool { return !rule.GRPC })
}

// createPreRoutingCatchAllLocations builds the catch-all location for a server with pre-routing
// filters, so that requests matching no route still run the whole chain before being rejected with
// a 404. It also adds the named locations the chain hops through.
func createPreRoutingCatchAllLocations(prCtx *preRoutingCtx) []http.Location {
	notFoundLoc := http.Location{
		Path:   generatePreRoutingNotFoundName(prCtx.serverID),
		Type:   http.ExternalLocationType,
		Return: &http.Return{Code: http.StatusNotFound},
	}

	entry, chainLocs := prCtx.chain(catchAllChainID, notFoundLoc)
	locs := []http.Location{{
		Path:             rootPath,
		Type:             http.ExternalLocationType,
		PreRoutingFilter: entry,
	}}

	return append(locs, chainLocs...)
}

// createPreRoutingFailClosedLocations builds locations that reject every request to a server
// with a 500 error because a pre-routing filter's backend could not be resolved.
func createPreRoutingFailClosedLocations(
	server *dataplane.VirtualServer,
	pathsAndTypes pathAndTypeMap,
) []http.Location {
	locs := make([]http.Location, 0, len(server.PathRules)+1)

	for _, rule := range server.PathRules {
		extLocations := initializeExternalLocations(rule, pathsAndTypes, false)
		for i := range extLocations {
			extLocations[i].Type = http.ExternalLocationType
			extLocations[i].Return = &http.Return{Code: http.StatusInternalServerError}
			extLocations[i].GRPC = rule.GRPC
		}
		locs = append(locs, extLocations...)
	}

	if !hasPrefixRootPath(server.PathRules) {
		locs = append(locs, http.Location{
			Path:   "/",
			Type:   http.ExternalLocationType,
			Return: &http.Return{Code: http.StatusInternalServerError},
			GRPC:   allRulesGRPC(server.PathRules),
		})
	}

	return locs
}

// preRoutingCtx holds the per-server derivation of the pre-routing auth response headers, computed
// once and reused by the location and map builders. Pre-routing NGINX variable names are positional:
// the header validator rejects underscores, so two headers cannot normalize onto the same name, but
// positional names keep the variables independent of the header text all the same.
type preRoutingCtx struct {
	// preRouting is the server's pre-routing configuration.
	preRouting *dataplane.PreRouting
	// indexes maps each lowercase auth response header to its index in the sorted header list.
	indexes map[string]int
	// authHeaders maps each lowercase auth response header to its merged variable name (without $)
	// for the njs route matcher to read instead of client-supplied values.
	authHeaders map[string]string
	// serverID identifies the server the chain belongs to.
	serverID string
	// setHeaders are the proxy_set_header entries for the merged header variables, sorted by name.
	setHeaders []http.Header
}

// preRoutingForRule returns the pre-routing context for a path rule's locations, or nil for a mirror
// path rule: only the mirror subrequest of a request that already ran the chain reaches it.
func preRoutingForRule(prCtx *preRoutingCtx, rule dataplane.PathRule) *preRoutingCtx {
	if strings.HasPrefix(rule.Path, http.InternalMirrorRoutePathPrefix) {
		return nil
	}

	return prCtx
}

func newPreRoutingCtx(serverID string, preRouting *dataplane.PreRouting) *preRoutingCtx {
	if preRouting == nil {
		return nil
	}

	names := preRoutingResponseHeaderNames(preRouting)

	indexes := make(map[string]int, len(names))
	authHeaders := make(map[string]string, len(names))
	setHeaders := make([]http.Header, 0, len(names))

	for i, h := range names {
		indexes[strings.ToLower(h)] = i
		merged := generatePreRoutingMergedVarName(serverID, i)
		authHeaders[strings.ToLower(h)] = strings.TrimPrefix(merged, "$")
		setHeaders = append(setHeaders, http.Header{Name: h, Value: merged})
	}

	return &preRoutingCtx{
		setHeaders:  setHeaders,
		serverID:    serverID,
		preRouting:  preRouting,
		indexes:     indexes,
		authHeaders: authHeaders,
	}
}

// chain builds the entry filter that runs filter 0 plus the named locations the remaining filters
// hop through, ending at finalLoc. The entry is meant to be attached to the caller's entry location.
func (pr *preRoutingCtx) chain(chainID string, finalLoc http.Location) (*http.PreRoutingFilter, []http.Location) {
	n := len(pr.preRouting.Filters)

	// next is the location filter i hands off to: the next filter in the chain, or the final location
	// once the last filter has run.
	next := func(i int) string {
		if i == n-1 {
			return finalLoc.Path
		}
		return generatePreRoutingChainName(pr.serverID, chainID, i+1)
	}

	entry := pr.filter(0, next(0))

	locs := make([]http.Location, 0, n)
	for i := 1; i < n; i++ {
		locs = append(locs, http.Location{
			Path:             generatePreRoutingChainName(pr.serverID, chainID, i),
			Type:             http.RedirectLocationType,
			PreRoutingFilter: pr.filter(i, next(i)),
		})
	}

	return entry, append(locs, finalLoc)
}

// wireMatchLocations registers a path rule's njs matches under the key shared by its external
// locations. When the server has pre-routing filters (pr is non-nil), the external locations also
// become the entry of the filter chain, and the named locations the chain hops through are returned
// so the caller can append them.
func wireMatchLocations(
	pr *preRoutingCtx,
	serverID, chainID string,
	grpc bool,
	extLocations []http.Location,
	matches []routeMatch,
	matchPairs httpMatchPairs,
) []http.Location {
	httpMatchKey := serverID + "_" + chainID

	var chainLocs []http.Location

	if pr != nil {
		var entry *http.PreRoutingFilter
		entry, chainLocs = pr.chain(chainID, http.Location{
			Path:         generatePreRoutingMatchName(serverID, chainID),
			Type:         http.RedirectLocationType,
			HTTPMatchKey: httpMatchKey,
		})

		for i := range chainLocs {
			chainLocs[i].GRPC = grpc
		}
		for i := range extLocations {
			extLocations[i].PreRoutingFilter = entry
			extLocations[i].GRPC = grpc
		}
	}

	for i := range extLocations {
		extLocations[i].HTTPMatchKey = httpMatchKey
		matchPairs[extLocations[i].HTTPMatchKey] = matches
	}

	return chainLocs
}

// filter builds the chain-step config that runs filter filterIdx and hands off to next.
func (pr *preRoutingCtx) filter(filterIdx int, next string) *http.PreRoutingFilter {
	allowed := pr.preRouting.Filters[filterIdx].AllowedResponseHeaders

	headers := make([]http.Header, 0, len(allowed))
	for _, h := range allowed {
		headers = append(headers, http.Header{
			Name:  h,
			Value: generatePreRoutingFilterVarName(pr.serverID, filterIdx, pr.indexes[strings.ToLower(h)]),
		})
	}

	return &http.PreRoutingFilter{
		ResponseHeaders:  headers,
		AuthInternalPath: generatePreRoutingAuthPath(pr.serverID, filterIdx),
		ChainNext:        next,
	}
}

// authLocations builds the internal auth_request locations that the pre-routing chain subrequests
// target, one per filter.
func (pr *preRoutingCtx) authLocations() []http.Location {
	locs := make([]http.Location, 0, len(pr.preRouting.Filters))

	for i, f := range pr.preRouting.Filters {
		locs = append(locs, newExternalAuthLocation(
			generatePreRoutingAuthPath(pr.serverID, i),
			f.UpstreamName,
			f.PathPrefix,
			createProxySSLVerify(f.VerifyTLS),
			f.AllowedRequestHeaders,
			/* forwardBody */ false,
			func(header string) string { return pr.effectiveAuthHeaderValue(i, header) },
		))
	}

	return locs
}

// effectiveAuthHeaderValue returns the NGINX variable that filter filterIdx must read for a
// forwarded request header: the value merged from the earlier filters that returned it, or the
// client-supplied value if none did. It never reads the final merged variable early: NGINX caches a
// map variable on first read, which would freeze out the filters after filterIdx.
func (pr *preRoutingCtx) effectiveAuthHeaderValue(filterIdx int, header string) string {
	idx, ok := pr.indexes[strings.ToLower(header)]
	if !ok {
		return httpHeaderVarPrefix + headerToNginxVar(header)
	}

	allowed := filtersAllowingHeader(pr.preRouting.Filters, header)

	last := -1
	for _, j := range allowed {
		if j >= filterIdx {
			break
		}
		last = j
	}
	if last < 0 {
		return httpHeaderVarPrefix + headerToNginxVar(header)
	}

	// No later filter can change the header once the last filter that allows it has run.
	if last == allowed[len(allowed)-1] {
		return generatePreRoutingMergedVarName(pr.serverID, idx)
	}

	return generatePreRoutingMergeVarName(pr.serverID, idx, last)
}

// applyPreRoutingHeaders reconciles the merged listener-auth headers with what the location itself
// sets. Auth wins over the base proxy_set_header entries; the location's own route filters and
// request header modifier win over auth; and a route Add appends to the auth value instead of
// replacing it with the client-supplied one.
func applyPreRoutingHeaders(location *http.Location, pr *preRoutingCtx, mod *dataplane.HTTPHeaderFilter) {
	owned, kept, adds := preRoutingHeaderOwnership(location, mod)

	setHeaders := make([]http.Header, 0, len(pr.setHeaders))
	for _, h := range pr.setHeaders {
		if _, ok := owned[strings.ToLower(h.Name)]; !ok {
			setHeaders = append(setHeaders, h)
		}
	}
	location.PreRoutingSetHeaders = setHeaders

	proxySetHeaders := make([]http.Header, 0, len(location.ProxySetHeaders))
	for _, h := range location.ProxySetHeaders {
		lower := strings.ToLower(h.Name)

		idx, authControlled := pr.indexes[lower]
		_, routeSet := kept[lower]

		if !authControlled || routeSet {
			proxySetHeaders = append(proxySetHeaders, h)
			continue
		}

		// A base value for an auth-controlled header is dropped: the merged auth value set on the
		// location is what the backend gets. An Add keeps its route value, prefixed with the auth
		// value instead of the client-supplied one.
		if routeVal, ok := adds[lower]; ok {
			proxySetHeaders = append(proxySetHeaders, http.Header{
				Name: h.Name,
				Value: fmt.Sprintf(
					"${%s}%s", generatePreRoutingAddHeaderMapVariableName(pr.serverID, idx), routeVal,
				),
			})
		}
	}

	location.ProxySetHeaders = proxySetHeaders
}

// preRoutingHeaderOwnership reports, by lowercase header name, the headers the location sets through
// a directive of its own and so excludes from the auth chain (owned), the headers whose route-set
// value generateProxySetHeaders already made final (kept), and the values of the route's Add headers.
func preRoutingHeaderOwnership(
	location *http.Location,
	mod *dataplane.HTTPHeaderFilter,
) (owned, kept map[string]struct{}, adds map[string]string) {
	owned = make(map[string]struct{})
	kept = make(map[string]struct{})
	adds = make(map[string]string)

	addLower := func(dst map[string]struct{}, names ...string) {
		for _, name := range names {
			dst[strings.ToLower(name)] = struct{}{}
		}
	}

	if extAuth := location.AuthExternalRequest; extAuth != nil {
		addLower(owned, extAuth.AllowedResponseHeaders...)
	}
	if jwt := location.AuthJWT; jwt != nil && jwt.AuthZConfig != nil {
		for _, h := range jwt.AuthZConfig.ProxySetHeaders {
			addLower(owned, h.Name)
		}
	}
	if oidc := location.AuthOIDC; oidc != nil && oidc.AuthZConfig != nil {
		for _, h := range oidc.AuthZConfig.ProxySetHeaders {
			addLower(owned, h.Name)
		}
	}
	if guardrails := location.Guardrails; guardrails != nil && guardrails.Enabled {
		addLower(owned, "Accept-Encoding")
		addLower(kept, "Accept-Encoding")
	}

	if mod == nil {
		return owned, kept, adds
	}

	for _, h := range mod.Set {
		addLower(owned, h.Name)
		addLower(kept, h.Name)
	}
	for _, name := range mod.Remove {
		addLower(owned, name)
		addLower(kept, name)
	}
	for _, h := range mod.Add {
		addLower(owned, h.Name)
		adds[strings.ToLower(h.Name)] = h.Value
	}

	return owned, kept, adds
}

func updateExternalLocationsForRule(
	serverID string,
	pathRuleIdx int,
	rule dataplane.PathRule,
	extLocations []http.Location,
	port int32,
	keepAliveCheck keepAliveChecker,
	disableBaseProxySetHeaders []string,
	mirrorPercentage *float64,
) []http.Location {
	for matchRuleIndex, r := range rule.MatchRules {
		extLocations = updateLocations(
			serverID,
			pathRuleIdx,
			matchRuleIndex,
			r,
			rule,
			extLocations,
			port,
			keepAliveCheck,
			disableBaseProxySetHeaders,
			mirrorPercentage,
		)
	}

	return extLocations
}

func createInternalLocationsForRule(
	serverID string,
	pathRuleIdx int,
	rule dataplane.PathRule,
	generator policies.Generator,
	port int32,
	keepAliveCheck keepAliveChecker,
	disableBaseProxySetHeaders []string,
	mirrorPercentage *float64,
	eppTLS *ngfConfig.EndpointPickerConfig,
	pr *preRoutingCtx,
) ([]http.Location, []routeMatch) {
	// Calculate the capacity needed (may over-estimate due to dedup of shared backend groups).
	capacity := 0
	for _, r := range rule.MatchRules {
		if !rule.HasInferenceBackends {
			capacity++ // intLocation (always created for non-inference)
		} else {
			if len(r.BackendGroup.Backends) > 1 {
				capacity++ // intSplitClientsLocation (created for multiple backends)
			}
			capacity += len(r.BackendGroup.Backends) // one internal proxy-pass location per backend
		}
	}

	internalLocations := make([]http.Location, 0, capacity)
	matches := make([]routeMatch, 0, len(rule.MatchRules))

	// Multiple matches on a single route rule share the same internal inference
	// locations. Track backend groups whose locations have already been created.
	seenBackendGroups := make(map[string]struct{})

	for matchRuleIdx, r := range rule.MatchRules {
		var intLocation http.Location
		var match routeMatch

		if !rule.HasInferenceBackends {
			intLocation, match = initializeInternalMatchLocation(pathRuleIdx, matchRuleIdx, r.Match, rule.GRPC)
			intLocation.Includes = createIncludesFromPolicyGenerateResult(
				generator.GenerateForInternalLocation(rule.Policies),
			)
			intLocation = updateLocation(
				r,
				rule,
				intLocation,
				port,
				keepAliveCheck,
				disableBaseProxySetHeaders,
				mirrorPercentage,
				serverID,
				matchRuleIdx,
				pathRuleIdx,
			)
			if pr != nil {
				match.AuthHeaders = pr.authHeaders
				applyPreRoutingHeaders(&intLocation, pr, r.Filters.RequestHeaderModifiers)
			}
			internalLocations = append(internalLocations, intLocation)
		} else {
			// Multiple inference backends with matches need 3 location types:
			// 1. (external location) external match location → redirects to split clients location
			// 2. (intSplitClientsLocation) internal split clients location → rewrites to per-backend location
			// 3. (intLocation) per-backend internal location with inference_epp + proxy_pass
			//
			// Single inference backend with matches needs 2 locations:
			// 1. (external location) external match location → redirects to internal location
			// 2. (intLocation) internal location with inference_epp + proxy_pass

			// Check if locations for this backend group already exist (multiple matches
			// sharing the same backend group should share internal locations).
			// Use the BackendGroup name as the dedup key — it includes the route's
			// namespace, name, and rule index, making it unique across routes.
			bgName := r.BackendGroup.Name()
			multipleBackends := len(r.BackendGroup.Backends) > 1

			if _, seen := seenBackendGroups[bgName]; !seen {
				seenBackendGroups[bgName] = struct{}{}
				internalLocations = appendInferenceBackendLocations(
					internalLocations,
					serverID,
					pathRuleIdx,
					matchRuleIdx,
					r,
					rule,
					generator,
					port,
					keepAliveCheck,
					disableBaseProxySetHeaders,
					mirrorPercentage,
					eppTLS,
					pr,
				)

				if multipleBackends {
					intSplitClientsLocation := initializeInternalInferenceSplitClientsLocation(bgName)
					intSplitClientsLocation.Includes = createIncludesFromPolicyGenerateResult(
						generator.GenerateForInternalLocation(rule.Policies),
					)
					intSplitClientsLocation.Rewrites = append(
						intSplitClientsLocation.Rewrites,
						inferenceSplitClientsRewrite(bgName),
					)
					internalLocations = append(internalLocations, intSplitClientsLocation)
				}
			}

			// Point the match at the group's locations, whether created above or
			// by a previous match rule.
			if multipleBackends {
				match = createRouteMatch(r.Match, createInternalInferenceSplitClientsPath(bgName))
			} else {
				match = createRouteMatch(r.Match, createInternalInferenceBackendPath(bgName, 0))
			}

			if pr != nil {
				match.AuthHeaders = pr.authHeaders
			}
		}

		matches = append(matches, match)
	}

	return internalLocations, matches
}

func createInferenceLocationsForRule(
	serverID string,
	pathRuleIdx int,
	rule dataplane.PathRule,
	extLocations []http.Location,
	generator policies.Generator,
	port int32,
	keepAliveCheck keepAliveChecker,
	disableBaseProxySetHeaders []string,
	mirrorPercentage *float64,
	eppTLS *ngfConfig.EndpointPickerConfig,
) []http.Location {
	// There will only be one rule.MatchRules, since if there are multiple, createInternalLocationsForRule
	// would have been called instead.
	//
	// Single backend:  1 external location with inference_epp + proxy_pass (no internal locations).
	// Multiple backends: external location rewrites via split_clients to per-backend internal
	//                    locations, each with its own inference_epp config + proxy_pass.

	capacity := len(extLocations)
	for _, r := range rule.MatchRules {
		if len(r.BackendGroup.Backends) > 1 {
			capacity += len(r.BackendGroup.Backends) // one internal location per backend
		}
	}
	locs := make([]http.Location, 0, capacity)

	for matchRuleIdx, r := range rule.MatchRules {
		if len(r.BackendGroup.Backends) > 1 {
			// Multiple inference backends: external location rewrites to a split_clients variable
			// that selects a per-backend internal location.
			rewrite := inferenceSplitClientsRewrite(r.BackendGroup.Name())
			for i := range extLocations {
				extLocations[i].Rewrites = append(extLocations[i].Rewrites, rewrite)
				extLocations[i].Type = http.ExternalLocationType
			}

			locs = appendInferenceBackendLocations(
				locs,
				serverID,
				pathRuleIdx,
				matchRuleIdx,
				r,
				rule,
				generator,
				port,
				keepAliveCheck,
				disableBaseProxySetHeaders,
				mirrorPercentage,
				eppTLS,
				nil,
			)
		} else {
			// Single inference backend: the external location does everything.
			b := r.BackendGroup.Backends[0]
			for i := range extLocations {
				extLocations[i] = updateLocation(
					r,
					rule,
					extLocations[i],
					port,
					keepAliveCheck,
					disableBaseProxySetHeaders,
					mirrorPercentage,
					serverID,
					matchRuleIdx,
					pathRuleIdx,
				)
				extLocations[i].InferenceEPP = buildInferenceEPPConfig(b, eppTLS)
			}
		}
	}
	locs = append(locs, extLocations...)

	return locs
}

// appendInferenceBackendLocations appends one internal location per inference backend in the match rule's
// backend group. Each location carries its own inference_epp config and proxy_pass to that backend.
// pr is the server's pre-routing context, and is nil when the Listener has no filters.
func appendInferenceBackendLocations(
	locs []http.Location,
	serverID string,
	pathRuleIdx,
	matchRuleIdx int,
	r dataplane.MatchRule,
	rule dataplane.PathRule,
	generator policies.Generator,
	port int32,
	keepAliveCheck keepAliveChecker,
	disableBaseProxySetHeaders []string,
	mirrorPercentage *float64,
	eppTLS *ngfConfig.EndpointPickerConfig,
	pr *preRoutingCtx,
) []http.Location {
	bgName := r.BackendGroup.Name()
	for backendIdx, b := range r.BackendGroup.Backends {
		intLoc := http.Location{
			Path: createInternalInferenceBackendPath(bgName, backendIdx),
			Type: http.InternalLocationType,
			Includes: createIncludesFromPolicyGenerateResult(
				generator.GenerateForInternalLocation(rule.Policies),
			),
		}

		singleBackendRule := r
		singleBackendRule.BackendGroup.Backends = []dataplane.Backend{b}
		intLoc = updateLocation(
			singleBackendRule,
			rule,
			intLoc,
			port,
			keepAliveCheck,
			disableBaseProxySetHeaders,
			mirrorPercentage,
			serverID,
			matchRuleIdx,
			pathRuleIdx,
		)
		intLoc.InferenceEPP = buildInferenceEPPConfig(b, eppTLS)

		if pr != nil {
			applyPreRoutingHeaders(&intLoc, pr, r.Filters.RequestHeaderModifiers)
		}

		locs = append(locs, intLoc)
	}
	return locs
}

// inferenceSplitClientsRewrite returns the rewrite that dispatches to the backend selected by the
// group's inference split_clients variable.
func inferenceSplitClientsRewrite(groupName string) string {
	return fmt.Sprintf(
		"^ $%s last",
		createInferenceSplitClientsVariableName(convertStringToSafeVariableName(groupName)),
	)
}

// buildInferenceEPPConfig creates the InferenceEPPConfig for a backend with an endpoint picker.
// Returns nil if the backend has no endpoint picker configuration.
func buildInferenceEPPConfig(b dataplane.Backend, eppTLS *ngfConfig.EndpointPickerConfig) *http.InferenceEPPConfig {
	if b.EndpointPickerConfig == nil || b.EndpointPickerConfig.EndpointPickerRef == nil {
		return nil
	}

	eppRef := b.EndpointPickerConfig.EndpointPickerRef
	endpoint := buildInferenceEPPEndpoint(b.EndpointPickerConfig, eppRef)
	if endpoint == "" {
		return nil
	}

	cfg := &http.InferenceEPPConfig{
		Endpoint: endpoint,
	}

	buildInferenceEPPTLSConfig(cfg, b.EndpointPickerConfig, eppTLS)

	switch eppRef.FailureMode {
	case inference.EndpointPickerFailOpen:
		cfg.Failopen = b.UpstreamName
	case inference.EndpointPickerFailClose:
		// Fail-close is the default behavior; leave Failopen empty.
	}

	if eppTLS != nil && eppTLS.ResponsePhase != "" && eppTLS.ResponsePhase != "notify" {
		cfg.ResponsePhase = eppTLS.ResponsePhase
	}

	return cfg
}

// buildInferenceEPPEndpoint builds the EPP endpoint address as ClusterIP:port.
// Returns an empty string if the ClusterIP is not available.
func buildInferenceEPPEndpoint(
	epc *dataplane.EndpointPickerConfig,
	eppRef *inference.EndpointPickerRef,
) string {
	if epc.ClusterIP == "" {
		return ""
	}
	if eppRef.Port != nil {
		return net.JoinHostPort(epc.ClusterIP, strconv.FormatInt(int64(eppRef.Port.Number), 10))
	}
	return epc.ClusterIP
}

// buildInferenceEPPFQDN returns the service FQDN for the EPP endpoint, used
// for TLS SNI when no BackendTLSPolicy provides an explicit hostname.
func buildInferenceEPPFQDN(
	epc *dataplane.EndpointPickerConfig,
	eppTLS *ngfConfig.EndpointPickerConfig,
) string {
	if epc.NsName == "" || epc.EndpointPickerRef == nil {
		return ""
	}
	domain := clusterDomainDefault
	if eppTLS != nil && eppTLS.ClusterDomain != "" {
		domain = eppTLS.ClusterDomain
	}
	return fmt.Sprintf("%s.%s.svc.%s", epc.EndpointPickerRef.Name, epc.NsName, domain)
}

// buildInferenceEPPTLSConfig populates the TLS fields of an InferenceEPPConfig.
func buildInferenceEPPTLSConfig(
	cfg *http.InferenceEPPConfig,
	epc *dataplane.EndpointPickerConfig,
	eppTLS *ngfConfig.EndpointPickerConfig,
) {
	disableTLS := eppTLS != nil && eppTLS.DisableTLS
	if disableTLS {
		return
	}

	if epc.VerifyTLS != nil {
		cfg.SSLName = epc.VerifyTLS.Hostname
		if eppTLS == nil || !eppTLS.SkipVerify {
			setSSLTrustedCertificate(cfg, epc.VerifyTLS)
		}
		return
	}

	if eppTLS == nil {
		return
	}

	// EPP TLS is configured and not disabled, but no BackendTLSPolicy — emit
	// ssl_name from the service FQDN so SNI and certificate verification use a
	// hostname rather than the ClusterIP. The certificate is NOT verified in
	// this case (encryption only); attach a BackendTLSPolicy to the EPP Service
	// to enable verification. The module enables TLS when ssl_name is present.
	sslName := buildInferenceEPPFQDN(epc, eppTLS)
	if sslName != "" {
		cfg.SSLName = sslName
	}
}

// setSSLTrustedCertificate sets the trusted certificate path on cfg from the VerifyTLS config.
func setSSLTrustedCertificate(cfg *http.InferenceEPPConfig, v *dataplane.VerifyTLS) {
	if v.CertBundleID != "" {
		cfg.SSLTrustedCertificate = generateCertBundleFileName(v.CertBundleID)
		cfg.SSLVerify = true
	} else if v.RootCAPath != "" {
		cfg.SSLTrustedCertificate = v.RootCAPath
		cfg.SSLVerify = true
	}
}

// ruleHasRedirect reports whether any match rule has a RequestRedirect filter.
func ruleHasRedirect(rule dataplane.PathRule) bool {
	for _, mr := range rule.MatchRules {
		if mr.Filters.RequestRedirect != nil {
			return true
		}
	}
	return false
}

// ruleHasCORS reports whether any match rule has a CORS filter.
func ruleHasCORS(rule dataplane.PathRule) bool {
	for _, mr := range rule.MatchRules {
		if mr.Filters.CORSFilter != nil {
			return true
		}
	}
	return false
}

func needsInternalLocationsForMatches(rule dataplane.PathRule) bool {
	if len(rule.MatchRules) > 1 {
		return true
	}

	return len(rule.MatchRules) == 1 && !isPathOnlyMatch(rule.MatchRules[0].Match)
}

// pathAndTypeMap contains a map of paths and any path types defined for that path
// for example, {/foo: {exact: {}, prefix: {}}}.
type pathAndTypeMap map[string]map[dataplane.PathType]struct{}

func getMaxLocationCountAndPathMap(pathRules []dataplane.PathRule) (int, pathAndTypeMap) {
	// To calculate the maximum number of locations, we need to take into account the following:
	// 1. Each path rule will have at least one external location.
	// 2. Each path rule may have an additional external location if it's a non-slashed prefix path.
	// 3. There may be an additional location for the default root path.
	// 4. For inference backends:
	//    - Single backend without matches: 1 external location with EPP and proxy pass
	//    - Single backend with matches: 1 external + 1 internal location with EPP and proxy pass
	//    - Multiple backends without matches: 1 external + numBackends internal locations
	//    - Multiple backends with matches: 1 external + 1 split clients + numBackends internal locations
	//    Shared backend groups may be counted more than once, so this is an upper bound.
	// 5. For non-inference backends with matches:
	//    - Each match rule gets an internal location
	// We also return a map of all paths and their types.

	maxLocs := 0
	pathsAndTypes := make(pathAndTypeMap)

	for _, rule := range pathRules {
		// External locations calculation
		maxLocs++ // Base external location for the path

		// Add the path to the map
		if pathsAndTypes[rule.Path] == nil {
			pathsAndTypes[rule.Path] = make(map[dataplane.PathType]struct{})
		}
		pathsAndTypes[rule.Path][rule.PathType] = struct{}{}

		// Check if we need an additional external location for non-slashed prefix paths
		if isNonSlashedPrefixPath(rule.PathType, rule.Path) {
			maxLocs++ // Additional external location for exact match
		}

		// Determine if we need internal locations for matches
		needsInternalMatches := needsInternalLocationsForMatches(rule)

		// Internal locations calculation
		for _, matchRule := range rule.MatchRules {
			if !rule.HasInferenceBackends {
				// Non-inference backends with matches need internal locations
				if needsInternalMatches {
					maxLocs++ // Internal match location per match rule
				}
			} else {
				// Inference backends calculation
				numBackends := len(matchRule.BackendGroup.Backends)

				if needsInternalMatches && numBackends > 1 {
					maxLocs++ // Internal split clients location
				}
				if needsInternalMatches || numBackends > 1 {
					maxLocs += numBackends // EPP and proxy pass share one location per backend
				}
			}
		}
	}

	// Add 1 for potential default root location
	maxLocs++

	return maxLocs, pathsAndTypes
}

func initializeExternalLocations(
	rule dataplane.PathRule,
	pathsAndTypes pathAndTypeMap,
	preRouting bool,
) []http.Location {
	extLocations := make([]http.Location, 0, 2)
	locType := getLocationTypeForPathRule(rule, preRouting)
	externalLocPath := createPath(rule)

	// If the path type is Prefix and doesn't contain a trailing slash, then we need a second location
	// that handles the Exact prefix case (if it doesn't already exist), and the first location is updated
	// to handle the trailing slash prefix case (if it doesn't already exist)
	if isNonSlashedPrefixPath(rule.PathType, externalLocPath) {
		// if Exact path and/or trailing slash Prefix path already exists, this means some routing rule
		// configures it. The routing rule location has priority over this location, so we don't try to
		// overwrite it and we don't add a duplicate location to NGINX because that will cause an NGINX config error.
		_, exactPathExists := pathsAndTypes[rule.Path][dataplane.PathTypeExact]
		var trailingSlashPrefixPathExists bool
		if pathTypes, exists := pathsAndTypes[rule.Path+"/"]; exists {
			_, trailingSlashPrefixPathExists = pathTypes[dataplane.PathTypePrefix]
		}

		if exactPathExists && trailingSlashPrefixPathExists {
			return []http.Location{}
		}

		if !trailingSlashPrefixPathExists {
			externalLocTrailing := http.Location{
				Path: externalLocPath + "/",
				Type: locType,
			}
			extLocations = append(extLocations, externalLocTrailing)
		}
		if !exactPathExists {
			externalLocExact := http.Location{
				Path: exactPath(rule.Path),
				Type: locType,
			}
			extLocations = append(extLocations, externalLocExact)
		}
	} else {
		externalLoc := http.Location{
			Path: externalLocPath,
			Type: locType,
		}
		extLocations = []http.Location{externalLoc}
	}

	return extLocations
}

func getLocationTypeForPathRule(rule dataplane.PathRule, preRouting bool) http.LocationType {
	// With pre-routing filters, every request must enter through the njs-redirect flow so the
	// auth chain runs before routing, regardless of the route's own filters or match shape.
	if preRouting {
		return http.RedirectLocationType
	}

	if needsInternalLocationsForMatches(rule) {
		return http.RedirectLocationType
	}

	if rule.HasInferenceBackends {
		return http.InferenceExternalLocationType
	}

	if ruleHasRedirect(rule) {
		return http.HTTPRedirectLocationType
	}

	if ruleHasCORS(rule) {
		return http.CORSLocationType
	}

	return http.ExternalLocationType
}

// initializeInternalMatchLocation initializes the internal location that is redirected to by an
// external location HTTP matching decision. This location will proxy_pass to the backend.
func initializeInternalMatchLocation(
	pathruleIdx,
	matchRuleIdx int,
	match dataplane.Match,
	grpc bool,
) (http.Location, routeMatch) {
	path := fmt.Sprintf("%s-rule%d-route%d", http.InternalRoutePathPrefix, pathruleIdx, matchRuleIdx)
	return createMatchLocation(path, grpc), createRouteMatch(match, path)
}

// createInternalInferenceLocationPath uses the globally unique backend group name for all inference destinations.
// Hex encoding preserves its identity without introducing URI or NGINX configuration metacharacters.
func createInternalInferenceLocationPath(groupName, suffix string) string {
	return fmt.Sprintf("%s-inference-%x-%s", http.InternalRoutePathPrefix, groupName, suffix)
}

// createInternalInferenceBackendPath returns the path of the internal location that carries
// inference_epp_* directives and proxy_pass to one inference backend.
func createInternalInferenceBackendPath(groupName string, backendIdx int) string {
	return createInternalInferenceLocationPath(groupName, fmt.Sprintf("backend%d", backendIdx))
}

// createInternalInferenceSplitClientsPath returns the path of the internal location that rewrites
// to a location determined by a split_clients variable.
func createInternalInferenceSplitClientsPath(groupName string) string {
	return createInternalInferenceLocationPath(groupName, "split-clients")
}

// initializeInternalInferenceSplitClientsLocation initializes the internal inference split_clients location.
func initializeInternalInferenceSplitClientsLocation(groupName string) http.Location {
	return http.Location{
		Path: createInternalInferenceSplitClientsPath(groupName),
		Type: http.InternalLocationType,
	}
}

// updateLocation updates a location with any relevant configurations, like proxy_pass, filters, tls settings, etc.
func updateLocation(
	matchRule dataplane.MatchRule,
	pathRule dataplane.PathRule,
	location http.Location,
	listenerPort int32,
	keepAliveCheck keepAliveChecker,
	disableBaseProxySetHeaders []string,
	mirrorPercentage *float64,
	serverID string,
	matchRuleIndex int,
	pathRuleIndex int,
) http.Location {
	filters := matchRule.Filters
	grpc := pathRule.GRPC
	inferenceBackend := pathRule.HasInferenceBackends

	if filters.InvalidFilter != nil {
		location.Return = &http.Return{Code: http.StatusInternalServerError}
		return location
	}

	location = updateLocationMirrorRoute(location, pathRule.Path, grpc)
	location.Includes = append(location.Includes, createIncludesFromLocationSnippetsFilters(filters.SnippetsFilters)...)
	location = updateLocationAuthenticationFilter(location, filters.AuthenticationFilter)
	location = updateLocationExternalAuthFilter(location, filters.ExternalAuthFilter)
	location = updateLocationCORSFilter(location, filters.CORSFilter, serverID, pathRuleIndex, matchRuleIndex)
	location = updateLocationGuardrails(location, matchRule.Guardrails)

	if filters.RequestRedirect != nil {
		return updateLocationRedirectFilter(location, filters.RequestRedirect, listenerPort, pathRule)
	}

	location = updateLocationRewriteFilter(location, filters.RequestURLRewrite, pathRule)
	location = updateLocationMirrorFilters(location, filters.RequestMirrors, pathRule.Path, mirrorPercentage)
	location = updateLocationProxySettings(
		location,
		matchRule,
		grpc,
		inferenceBackend,
		keepAliveCheck,
		disableBaseProxySetHeaders,
	)

	return location
}

func updateLocationAuthenticationFilter(
	location http.Location,
	authenticationFilter *dataplane.AuthenticationFilter,
) http.Location {
	if authenticationFilter == nil {
		return location
	}

	if authenticationFilter.Basic != nil {
		id := dataplane.GenerateAuthBasicFileID(
			authenticationFilter.Basic.SecretNamespace,
			authenticationFilter.Basic.SecretName,
		)
		location.AuthBasic = &http.AuthBasic{
			Realm: authenticationFilter.Basic.Realm,
			File:  generateAuthFileName(id),
		}
	}

	if authenticationFilter.JWT != nil {
		location.AuthJWT = getAuthJWTLocationConfig(authenticationFilter.JWT)
	}

	if authenticationFilter.APIKey != nil {
		location.AuthAPIKey = getAuthAPIKeyLocationConfig(authenticationFilter.APIKey)
	}

	if authenticationFilter.OIDC != nil && authenticationFilter.OIDC.Provider != nil {
		location.AuthOIDC = getAuthOIDCLocationConfig(authenticationFilter.OIDC)
	}

	return location
}

func getAuthAPIKeyLocationConfig(apiKey *dataplane.AuthAPIKey) *http.AuthAPIKey {
	return &http.AuthAPIKey{
		ResultVar: apiKeyCompositeResultVar(apiKeyVarBase(apiKey.SecretNamespace, apiKey.SecretName), apiKey.Sources),
	}
}

func apiKeySourceToNginxVar(source dataplane.AuthAPIKeySource) string {
	switch source.Type {
	case "Header":
		return "$http_" + strings.ToLower(strings.ReplaceAll(source.Name, "-", "_"))
	case "Query":
		return "$arg_" + source.Name
	default:
		return ""
	}
}

// updateLocationGuardrails applies the ai-guardrails (PayloadProcessor ExtProcess) configuration
// to a location, if present.
func updateLocationGuardrails(
	location http.Location,
	guardrails *dataplane.GuardrailsConfig,
) http.Location {
	if guardrails == nil {
		return location
	}

	gc := &http.GuardrailsConfig{
		Enabled:      guardrails.Enabled,
		APIURL:       guardrails.APIURL,
		InternalPath: guardrails.InternalPath,
		VerifyTLS:    createProxySSLVerify(guardrails.VerifyTLS),
		FailOpen:     guardrails.FailOpen,
	}

	if guardrails.APITokenAuthFileID != "" {
		gc.APITokenFile = generateAuthFileName(guardrails.APITokenAuthFileID)
	}

	location.Guardrails = gc

	return location
}

func createHealthCheckServer(upstreams []http.Upstream) http.Server {
	server := http.Server{
		IsHealthCheck: true,
	}

	for _, upstream := range upstreams {
		active := upstream.HealthCheck.Active
		if active == nil {
			continue
		}

		grpc := active.GRPC != nil

		server.Locations = append(server.Locations, http.Location{
			Path:            "@hc-" + upstream.Name,
			Type:            http.InternalLocationType,
			ProxyPass:       generateProtocolString(upstream.ProxySSLVerify, grpc) + "://" + upstream.Name,
			ProxySSLVerify:  upstream.ProxySSLVerify,
			ProxySetHeaders: convertHealthCheckHeaders(active.Headers),
			HealthCheck: &http.HealthCheckConfig{
				Active:    active,
				MatchName: upstream.Name + "_match",
			},
			GRPC: grpc,
		})
	}

	return server
}

func convertHealthCheckHeaders(headers []http.RequestHeader) []http.Header {
	result := make([]http.Header, len(headers))

	for i, header := range headers {
		result[i] = http.Header(header)
	}

	return result
}

// getAuthJWTLocationConfig returns the AuthJWT configuration for a given JWT authentication filter.
// It handles both remote and local JWT configurations.
func getAuthJWTLocationConfig(jwtAuthFilter *dataplane.AuthJWT) *http.AuthJWT {
	jwt := &http.AuthJWT{
		Realm:    jwtAuthFilter.Realm,
		KeyCache: jwtAuthFilter.KeyCache,
		Leeway:   jwtAuthFilter.Leeway,
	}

	if jwtAuthFilter.Remote != nil {
		remote := &http.AuthJWTRemote{
			URI:  jwtAuthFilter.Remote.URI,
			Path: jwtAuthFilter.Remote.Path,
		}

		if jwtAuthFilter.Remote.CACertBundlePath != "" {
			remote.TrustedCertificate = generateCertBundleFileName(
				jwtAuthFilter.Remote.CACertBundlePath,
			)
		} else {
			remote.TrustedCertificate = dataplane.AlpineSSLRootCAPath
		}

		jwt.Remote = remote
	} else {
		id := dataplane.GenerateAuthJWTFileID(
			jwtAuthFilter.SecretNamespace,
			jwtAuthFilter.SecretName,
		)
		jwt.File = generateAuthFileName(id)
	}

	if jwtAuthFilter.AuthRequireVariable != "" {
		jwt.AuthZConfig = &http.AuthZConfig{
			AuthRequire: jwtAuthFilter.AuthRequireVariable,
		}
	}
	if len(jwtAuthFilter.AuthZProxySetHeaders) > 0 {
		proxySetHeaders := make([]http.Header, 0, len(jwtAuthFilter.AuthZProxySetHeaders))
		for _, psh := range jwtAuthFilter.AuthZProxySetHeaders {
			proxySetHeaders = append(proxySetHeaders, http.Header{
				Name:  psh.Name,
				Value: psh.Value,
			})
		}
		if jwt.AuthZConfig == nil {
			jwt.AuthZConfig = &http.AuthZConfig{}
		}
		jwt.AuthZConfig.ProxySetHeaders = proxySetHeaders
	}
	return jwt
}

// getAuthOIDCLocationConfig returns the AuthOIDC configuration for a given OIDC authentication filter.
func getAuthOIDCLocationConfig(oidcAuthFilter *dataplane.AuthOIDC) *http.AuthOIDC {
	oidc := &http.AuthOIDC{
		ProviderName: oidcAuthFilter.Provider.Name,
	}

	// If OIDC has authorization config, add auth_jwt for ID token claim validation
	if oidcAuthFilter.AuthRequireVariable != "" {
		oidc.AuthZConfig = &http.AuthZConfig{
			AuthRequire: oidcAuthFilter.AuthRequireVariable,
		}
	}
	if len(oidcAuthFilter.AuthZProxySetHeaders) > 0 {
		proxySetHeaders := make([]http.Header, 0, len(oidcAuthFilter.AuthZProxySetHeaders))
		for _, psh := range oidcAuthFilter.AuthZProxySetHeaders {
			proxySetHeaders = append(proxySetHeaders, http.Header{
				Name:  psh.Name,
				Value: psh.Value,
			})
		}
		if oidc.AuthZConfig == nil {
			oidc.AuthZConfig = &http.AuthZConfig{}
		}
		oidc.AuthZConfig.ProxySetHeaders = proxySetHeaders
	}
	return oidc
}

func updateLocationExternalAuthFilter(
	location http.Location,
	f *dataplane.HTTPExternalAuthFilter,
) http.Location {
	if f == nil {
		return location
	}
	location.AuthExternalRequest = &http.AuthExternalRequest{
		InternalPath:           f.InternalPath,
		UpstreamName:           f.UpstreamName,
		PathPrefix:             f.PathPrefix,
		AllowedRequestHeaders:  f.AllowedRequestHeaders,
		AllowedResponseHeaders: f.AllowedResponseHeaders,
		ForwardBody:            f.ForwardBody,
		ProxySSLVerify:         createProxySSLVerify(f.VerifyTLS),
	}
	if f.MaxBodySize > 0 {
		location.ClientMaxBodySize = f.MaxBodySize
	}
	return location
}

// newExternalAuthLocation builds the internal auth_request location that a route-level or
// listener-level pre-routing ExternalAuth filter's auth_request subrequest targets.
// headerValue resolves the NGINX variable a forwarded request header reads; nil means the
// client-supplied value.
func newExternalAuthLocation(
	path, upstreamName, pathPrefix string,
	sslVerify *http.ProxySSLVerify,
	allowedRequestHeaders []string,
	forwardBody bool,
	headerValue func(header string) string,
) http.Location {
	proxyPass := generateProtocolString(sslVerify, false) + "://" + upstreamName
	if pathPrefix != "" {
		proxyPass += pathPrefix
	}

	if headerValue == nil {
		headerValue = func(header string) string {
			return httpHeaderVarPrefix + headerToNginxVar(header)
		}
	}

	headers := []http.Header{
		{Name: "Host", Value: "$gw_api_compliant_host"},
		{Name: extAuthPathHeader, Value: extAuthPathValue},
		{Name: extAuthMethodHeader, Value: extAuthMethodValue},
		{Name: extAuthAuthorizationHeader, Value: headerValue(extAuthAuthorizationHeader)},
	}
	for _, h := range allowedRequestHeaders {
		// Skip headers that are already set above, or that NGINX sets itself (Content-Length).
		if strings.EqualFold(h, "Content-Length") || slices.ContainsFunc(headers, func(set http.Header) bool {
			return strings.EqualFold(set.Name, h)
		}) {
			continue
		}
		headers = append(headers, http.Header{Name: h, Value: headerValue(h)})
	}

	var proxyPassBody string
	if !forwardBody {
		proxyPassBody = proxyPassRequestBodyOff
	}

	return http.Location{
		// Exact match, so that a regex route location cannot intercept the auth_request subrequest.
		Path:                    exactPath(path),
		Type:                    http.AuxiliaryInternalLocationType,
		ProxyPass:               proxyPass,
		ProxySetHeaders:         headers,
		ProxySSLVerify:          sslVerify,
		ProxyPassRequestBody:    proxyPassBody,
		ProxyPassRequestHeaders: proxyPassRequestHeadersOff,
	}
}

// extractExternalAuthInternalLocations extracts unique internal auth_request locations from a list of
// locations. On a server with pre-routing filters, route-level auth runs after the listener chain, so
// headers controlled by that chain are read from their merged variables.
func extractExternalAuthInternalLocations(locations []http.Location, pr *preRoutingCtx) []http.Location {
	seen := make(map[string]struct{})
	var result []http.Location

	var headerValue func(string) string
	if pr != nil {
		headerValue = pr.finalAuthHeaderValue
	}

	for _, loc := range locations {
		if loc.AuthExternalRequest == nil {
			continue
		}
		path := loc.AuthExternalRequest.InternalPath
		if _, exists := seen[path]; exists {
			continue
		}
		seen[path] = struct{}{}

		ar := loc.AuthExternalRequest
		result = append(result, newExternalAuthLocation(
			path,
			ar.UpstreamName,
			ar.PathPrefix,
			ar.ProxySSLVerify,
			ar.AllowedRequestHeaders,
			ar.ForwardBody,
			headerValue,
		))
	}
	return result
}

// finalAuthHeaderValue returns the variable for a header read after the whole pre-routing chain has
// run: the merged auth value for auth-controlled headers, and the client-supplied value otherwise.
func (pr *preRoutingCtx) finalAuthHeaderValue(header string) string {
	idx, ok := pr.indexes[strings.ToLower(header)]
	if !ok {
		return httpHeaderVarPrefix + headerToNginxVar(header)
	}

	return generatePreRoutingMergedVarName(pr.serverID, idx)
}

// guardrailsScansPath is the guardrails backend endpoint that inspection requests are POSTed to.
// It is appended to the configured guardrails APIURL to form the internal location's proxy_pass
// target.
const guardrailsScansPath = "/backend/v1/scans"

// guardrailsProxyPassVar is the NGINX variable name used in a guardrails internal
// location's proxy_pass so the ExternalName backend is re-resolved per request via the
// global resolver. It is location-scoped (each internal location has its own `set`), so
// a single shared name is safe even with multiple distinct guardrails backends.
const guardrailsProxyPassVar = "$guardrails_backend"

// extractGuardrailsInternalLocations synthesizes the internal NGINX locations that the ai-guardrails
// module issues its non-blocking inspection subrequests to. Each unique GuardrailsConfig.InternalPath
// yields one internal location that proxies to the guardrails backend's scans endpoint.
//
// Modeled on extractExternalAuthInternalLocations: a post-processing pass over already-built
// locations, deduplicating by internal path so multiple matches sharing a guardrails backend
// produce a single internal location.
//
// Two HTTPS backend shapes are supported:
//   - ExternalName: verified against the image's system trust store, with a variable-based proxy_pass
//     so NGINX re-resolves the backend per request (avoiding a stale IP pinned at worker startup).
//     This requires a DNS resolver, guaranteed for such backends: an ExternalName guardrails backend
//     attached to a Gateway without a resolver is rejected during policy resolution
//     (payloadProcessorResolverMissing) and never reaches config generation.
//   - In-cluster (ClusterIP) fronted by a BackendTLSPolicy (Guardrails.VerifyTLS set): verified
//     against the policy's CA bundle (private/self-signed supported) and hostname, with a fixed
//     proxy_pass to the stable cluster DNS Service name (no resolver needed).
func extractGuardrailsInternalLocations(locations []http.Location) []http.Location {
	seen := make(map[string]struct{})
	var result []http.Location

	for _, loc := range locations {
		if loc.Guardrails == nil || loc.Guardrails.InternalPath == "" {
			continue
		}
		path := loc.Guardrails.InternalPath
		if _, exists := seen[path]; exists {
			continue
		}
		seen[path] = struct{}{}

		trimmedURL := strings.TrimRight(loc.Guardrails.APIURL, "/")
		proxyPass := trimmedURL + guardrailsScansPath

		// For an HTTPS backend, NGINX must verify the backend's certificate and hostname
		// before sending the guardrails auth token and the inspected request/response
		// content. Enable proxy_ssl_verify and set proxy_ssl_name to the verified hostname
		// so both the certificate chain and the hostname are checked. This also sends SNI
		// during the TLS handshake, which multi-tenant TLS terminators require (they
		// otherwise reject with alert 40). Both the request and response paths inspect via
		// this same NGINX subrequest, so this proxy_ssl config governs backend TLS for both
		// directions; there is no in-module TLS client.
		//
		// Two HTTPS backend shapes are supported:
		//   - ExternalName: verified against the image's system trust store
		//     (AlpineSSLRootCAPath) using the APIURL hostname, with a variable proxy_pass for
		//     per-request re-resolution.
		//   - In-cluster (ClusterIP) fronted by a BackendTLSPolicy (Guardrails.VerifyTLS set):
		//     verified against the policy's CA bundle (private-CA and self-signed supported, or
		//     the system store when the policy references no CA) and hostname, with a fixed
		//     proxy_pass to the stable cluster DNS name.
		//
		// The HTTP Host header must ALSO carry the backend authority (host[:port]):
		// when proxy_pass targets an ExternalName that NGINX resolves to a rotating
		// IP, the default Host header does not match what a hostname-routing edge
		// (API gateway/CDN) expects, and the edge rejects the request with 403 before
		// it reaches the backend app.
		// In-cluster HTTP backends need neither TLS verification nor a Host override.
		var proxySSLVerify *http.ProxySSLVerify
		var proxyPassVar string
		var proxySetHeaders []http.Header
		if parsed, err := url.Parse(loc.Guardrails.APIURL); err == nil && parsed.Scheme == "https" {
			switch {
			case loc.Guardrails.VerifyTLS != nil:
				// In-cluster (ClusterIP) HTTPS backend fronted by a BackendTLSPolicy. Verify against
				// the policy's CA bundle (or system store when the policy references none) and its
				// configured hostname, which also drives SNI and the Host header. The backend resolves
				// via the cluster DNS Service name.
				verify := *loc.Guardrails.VerifyTLS
				if verify.Name == "" {
					verify.Name = parsed.Hostname()
				}
				proxySSLVerify = &verify
				proxySetHeaders = []http.Header{{Name: "Host", Value: verify.Name}}

			default:
				// ExternalName HTTPS backend verified against the image's system trust store. This
				// branch is reached only for ExternalName backends: the scheme is https and
				// VerifyTLS is nil. The dataplane layer (convertGraphGuardrails) is the single source
				// of truth: it sets VerifyTLS only for in-cluster (non-ExternalName) backends fronted
				// by a per-Gateway-effective BackendTLSPolicy, and deliberately leaves VerifyTLS nil
				// for ExternalName backends even when a BackendTLSPolicy targets their Service (such a
				// policy is ignored for scheme/proxy purposes). Therefore "https with VerifyTLS == nil"
				// is always an ExternalName backend, and no in-cluster backend can fall through to this
				// system-trust, variable-proxy_pass path.
				// Set proxy_ssl_name/Host to the APIURL hostname (certificate + hostname verification,
				// SNI, and hostname-routing edges). Re-resolve per request via a variable proxy_pass;
				// a DNS resolver is guaranteed present.
				proxySSLVerify = &http.ProxySSLVerify{
					Name:               parsed.Hostname(),
					TrustedCertificate: dataplane.AlpineSSLRootCAPath,
				}
				proxySetHeaders = []http.Header{{Name: "Host", Value: parsed.Host}}
				proxyPassVar = parsed.Host
				proxyPass = guardrailsVariableProxyPass(parsed)
			}
		}

		result = append(result, http.Location{
			Path:                   path,
			Type:                   http.AuxiliaryInternalLocationType,
			ProxyPass:              proxyPass,
			ProxySSLVerify:         proxySSLVerify,
			GuardrailsProxyPassVar: proxyPassVar,
			ProxySetHeaders:        proxySetHeaders,
		})
	}
	return result
}

// guardrailsVariableProxyPass builds a variable-based proxy_pass target for an HTTPS guardrails
// backend, e.g. "https://$guardrails_backend/backend/v1/scans". The authority is replaced by the
// guardrailsProxyPassVar variable (set via a `set` directive to parsed.Host) so NGINX re-resolves
// it per request.
func guardrailsVariableProxyPass(parsed *url.URL) string {
	return parsed.Scheme + "://" + guardrailsProxyPassVar + guardrailsScansPath
}

func updateLocationCORSFilter(
	location http.Location,
	corsFilter *dataplane.HTTPCORSFilter,
	serverID string,
	pathRuleIndex int,
	matchRuleIndex int,
) http.Location {
	if corsFilter != nil {
		corsHeaders := generateCORSHeaders(corsFilter, serverID, pathRuleIndex, matchRuleIndex)

		if len(corsHeaders) > 0 {
			location.CORSHeaders = corsHeaders
		}
	}

	return location
}

// safeMirrorTargetRegexp matches the internal mirror location paths NGF builds from a mirror backendRef
// (see state/mirror): the internal prefix followed by the namespaces and names of the mirrored Service and
// the Route, which are DNS names, and the rule index.
var safeMirrorTargetRegexp = regexp.MustCompile(
	"^" + regexp.QuoteMeta(http.InternalMirrorRoutePathPrefix) + `[a-z0-9./-]*$`,
)

// isSafeMirrorTarget reports whether target has the shape of an internal mirror location path, so it can be
// written into the mirror directive and into the location directive of the internal mirror location. The
// values a mirror target is built from are already validated when the resource graph is built; targets of
// any other shape are dropped.
func isSafeMirrorTarget(target string) bool {
	return safeMirrorTargetRegexp.MatchString(target)
}

// isUnsafeMirrorPath reports whether path is the path of an internal mirror location that fails
// isSafeMirrorTarget. Such a location is not generated.
func isUnsafeMirrorPath(path string) bool {
	return strings.HasPrefix(path, http.InternalMirrorRoutePathPrefix) && !isSafeMirrorTarget(path)
}

// isUnsafeRegexPath reports whether rule has a RegularExpression path that cannot be written into a location
// directive without named capturing groups; see validation.NginxRegexLocationPattern. Validation rejects such
// paths when the resource graph is built, so this only guards against a path that skipped validation. No
// location is generated for it.
func isUnsafeRegexPath(rule dataplane.PathRule) bool {
	if rule.PathType != dataplane.PathTypeRegularExpression {
		return false
	}

	_, err := validation.NginxRegexLocationPattern(rule.Path)
	return err != nil
}

func updateLocationMirrorRoute(location http.Location, path string, grpc bool) http.Location {
	if strings.HasPrefix(path, http.InternalMirrorRoutePathPrefix) {
		location.Type = http.InternalLocationType
		location.DisableProxyCache = true
		if grpc {
			location.Rewrites = []string{"^ $request_uri break"}
		}
	}

	return location
}

// extractUniqueJWKSLocations extracts unique internal JWKS locations from a list of locations.
// This prevents duplicate NGINX location blocks when multiple locations reference the same AuthenticationFilter.
func extractUniqueJWKSLocations(locations []http.Location) []http.Location {
	seen := make(map[string]string) // map of path to remoteURI
	var result []http.Location

	for _, loc := range locations {
		if loc.AuthJWT != nil && loc.AuthJWT.Remote != nil {
			path := loc.AuthJWT.Remote.Path

			if _, exists := seen[path]; !exists {
				seen[path] = loc.AuthJWT.Remote.URI

				jwksLocation := http.Location{
					Path:      path,
					Type:      http.AuxiliaryInternalLocationType,
					ProxyPass: loc.AuthJWT.Remote.URI,
				}

				if loc.AuthJWT.Remote.TrustedCertificate != "" {
					jwksLocation.ProxySSLVerify = &http.ProxySSLVerify{
						TrustedCertificate: loc.AuthJWT.Remote.TrustedCertificate,
					}
				}

				result = append(result, jwksLocation)
			}
		}
	}

	return result
}

func updateLocationRedirectFilter(
	location http.Location,
	redirectFilter *dataplane.HTTPRequestRedirectFilter,
	listenerPort int32,
	pathRule dataplane.PathRule,
) http.Location {
	ret, rewrite := createReturnAndRewriteConfigForRedirectFilter(redirectFilter, listenerPort, pathRule)
	if rewrite.MainRewrite != "" {
		location.Rewrites = append(location.Rewrites, rewrite.MainRewrite)
	}
	location.Return = ret

	return location
}

func updateLocationRewriteFilter(
	location http.Location,
	rewriteFilter *dataplane.HTTPURLRewriteFilter,
	pathRule dataplane.PathRule,
) http.Location {
	rewrites := createRewritesValForRewriteFilter(rewriteFilter, pathRule)
	if rewrites != nil {
		if location.Type == http.InternalLocationType && rewrites.InternalRewrite != "" {
			location.Rewrites = append(location.Rewrites, rewrites.InternalRewrite)
		}
		if rewrites.MainRewrite != "" {
			location.Rewrites = append(location.Rewrites, rewrites.MainRewrite)
		}
	}

	return location
}

func updateLocationMirrorFilters(
	location http.Location,
	mirrorFilters []*dataplane.HTTPRequestMirrorFilter,
	path string,
	mirrorPercentage *float64,
) http.Location {
	for _, filter := range mirrorFilters {
		if filter.Target != nil && isSafeMirrorTarget(*filter.Target) {
			location.MirrorPaths = append(location.MirrorPaths, *filter.Target)
		}
	}

	if location.MirrorPaths != nil {
		location.MirrorPaths = deduplicateStrings(location.MirrorPaths)
	}

	// if mirrorPercentage is nil (no mirror filter configured) or 100.0, the split clients variable is not generated,
	// and we let all traffic get mirrored.
	if mirrorPercentage != nil && *mirrorPercentage != 100.0 {
		location.MirrorSplitClientsVariableName = convertSplitClientVariableName(
			fmt.Sprintf("%s_%.2f", path, *mirrorPercentage),
		)
	}

	return location
}

func updateLocationProxySettings(
	location http.Location,
	matchRule dataplane.MatchRule,
	grpc bool,
	inferenceBackend bool,
	keepAliveCheck keepAliveChecker,
	disableBaseProxySetHeaders []string,
) http.Location {
	location.ProxyHTTPVersion = resolveProxyHTTPVersion(matchRule.BackendGroup.Backends, grpc)

	extraHeaders := make([]http.Header, 0, 3)

	switch {
	case location.ProxyHTTPVersion == "2":
	case grpc:
		extraHeaders = append(extraHeaders, grpcAuthorityHeader)
	default:
		extraHeaders = append(extraHeaders, httpUpgradeHeader)
		extraHeaders = append(extraHeaders, getConnectionHeader(keepAliveCheck, matchRule.BackendGroup.Backends))
	}

	// Check if we have an ExternalName service backend
	var externalHostname string
	for _, backend := range matchRule.BackendGroup.Backends {
		if backend.ExternalHostname != "" {
			externalHostname = backend.ExternalHostname
			break
		}
	}

	baseProxySetHeaders := createBaseProxySetHeaders(externalHostname, extraHeaders...)
	baseProxySetHeaders = filterBaseProxySetHeaders(baseProxySetHeaders, disableBaseProxySetHeaders)

	proxySetHeaders := generateProxySetHeaders(
		&matchRule.Filters,
		baseProxySetHeaders,
	)
	responseHeaders := generateResponseHeaders(&matchRule.Filters)

	// When guardrails inspection is enabled for this location, force
	// Accept-Encoding to empty so the upstream LLM does not return a
	// compressed body. A gzip/br response cannot be parsed by the guardrails
	// filter and would otherwise be released un-inspected.
	if matchRule.Guardrails != nil && matchRule.Guardrails.Enabled {
		proxySetHeaders = forceStripAcceptEncoding(proxySetHeaders)
	}

	location.ProxySetHeaders = proxySetHeaders
	location.ProxySSLVerify = createProxyTLSFromBackends(matchRule.BackendGroup.Backends)
	proxyPass := createProxyPass(
		matchRule.BackendGroup,
		matchRule.Filters.RequestURLRewrite,
		generateProtocolString(location.ProxySSLVerify, grpc),
		grpc,
		inferenceBackend,
		location.Type,
	)

	location.ResponseHeaders = responseHeaders
	location.ProxyPass = proxyPass
	location.GRPC = grpc

	return location
}

// resolveProxyHTTPVersion decides whether to emit a proxy_http_version directive for a location.
// The directive is only written when the value differs from NGINX's default (1.1).
//
// Priority:
//  1. All valid backends carry appProtocol kubernetes.io/h2c → return "2".
//  2. Otherwise → return "" (omit directive; NGINX default of 1.1 applies).
//
// h2c detection is skipped for gRPC locations because grpc_pass handles HTTP/2 internally.
func resolveProxyHTTPVersion(backends []dataplane.Backend, grpc bool) string {
	if !grpc && allValidBackendsAreH2C(backends) {
		return "2"
	}

	return ""
}

// allValidBackendsAreH2C returns true when at least one valid backend exists and every
// valid backend has AppProtocol kubernetes.io/h2c.
func allValidBackendsAreH2C(backends []dataplane.Backend) bool {
	hasValid := false
	for _, b := range backends {
		if !b.Valid {
			continue
		}
		if b.AppProtocol != graph.AppProtocolTypeH2C {
			return false
		}
		hasValid = true
	}
	return hasValid
}

// updateLocations updates the existing locations with any relevant configurations, like proxy_pass,
// filters, tls settings, etc.
func updateLocations(
	serverID string,
	pathRuleIdx int,
	matchRuleIdx int,
	matchRule dataplane.MatchRule,
	pathRule dataplane.PathRule,
	buildLocations []http.Location,
	listenerPort int32,
	keepAliveCheck keepAliveChecker,
	disableBaseProxySetHeaders []string,
	mirrorPercentage *float64,
) []http.Location {
	updatedLocations := make([]http.Location, len(buildLocations))

	for i, loc := range buildLocations {
		updatedLocations[i] = updateLocation(
			matchRule,
			pathRule,
			loc,
			listenerPort,
			keepAliveCheck,
			disableBaseProxySetHeaders,
			mirrorPercentage,
			serverID,
			matchRuleIdx,
			pathRuleIdx,
		)
	}

	return updatedLocations
}

func generateProtocolString(ssl *http.ProxySSLVerify, grpc bool) string {
	if !grpc {
		if ssl != nil {
			return "https"
		}
		return "http"
	}
	if ssl != nil {
		return "grpcs"
	}
	return "grpc"
}

func createProxyTLSFromBackends(backends []dataplane.Backend) *http.ProxySSLVerify {
	if len(backends) == 0 {
		return nil
	}
	for _, b := range backends {
		proxyVerify := createProxySSLVerify(b.VerifyTLS)
		if proxyVerify != nil {
			// If any backend has a backend TLS policy defined, then we use that for the proxy SSL verification.
			// We require that all backends in a group have the same backend TLS policy.
			// Verification that all backends in a group have the same backend TLS policy is done in the graph package.
			return proxyVerify
		}
	}
	return nil
}

func createProxySSLVerify(v *dataplane.VerifyTLS) *http.ProxySSLVerify {
	if v == nil {
		return nil
	}
	var trustedCert string
	if v.CertBundleID != "" {
		trustedCert = generateCertBundleFileName(v.CertBundleID)
	} else {
		trustedCert = v.RootCAPath
	}
	return &http.ProxySSLVerify{
		TrustedCertificate: trustedCert,
		Name:               v.Hostname,
	}
}

func createReturnAndRewriteConfigForRedirectFilter(
	filter *dataplane.HTTPRequestRedirectFilter,
	listenerPort int32,
	pathRule dataplane.PathRule,
) (*http.Return, *rewriteConfig) {
	if filter == nil {
		return nil, nil
	}

	hostname := "$host"
	if filter.Hostname != nil {
		hostname = *filter.Hostname
	}

	code := http.StatusFound
	if filter.StatusCode != nil {
		code = http.StatusCode(*filter.StatusCode)
	}

	port := listenerPort
	if filter.Port != nil {
		port = *filter.Port
	}

	hostnamePort := fmt.Sprintf("%s:%d", hostname, port)

	scheme := "$scheme"
	if filter.Scheme != nil {
		scheme = *filter.Scheme
		// Don't specify the port in the return url if the scheme is
		// well known and the port is already set to the correct well known port
		if (port == 80 && scheme == "http") || (port == 443 && scheme == "https") {
			hostnamePort = hostname
		}
		if filter.Port == nil {
			// Don't specify the port in the return url if the scheme is
			// well known and the port is not specified by the user
			if scheme == "http" || scheme == "https" {
				hostnamePort = hostname
			}
		}
	}

	body := fmt.Sprintf("%s://%s$request_uri", scheme, hostnamePort)

	rewrites := &rewriteConfig{}
	if filter.Path != nil {
		mainRewrite := createMainRewriteForFilters(filter.Path, pathRule)
		if mainRewrite == "" {
			// Invalid configuration for the rewrite filter
			return nil, nil
		}
		rewrites.MainRewrite = mainRewrite
		body = fmt.Sprintf("%s://%s$uri$is_args$args", scheme, hostnamePort)
	}

	return &http.Return{
		Code: code,
		Body: body,
	}, rewrites
}

func createMainRewriteForFilters(pathModifier *dataplane.HTTPPathModifier, pathRule dataplane.PathRule) string {
	var mainRewrite string
	switch pathModifier.Type {
	case dataplane.ReplaceFullPath:
		mainRewrite = fmt.Sprintf("^ %s", pathModifier.Replacement)
	case dataplane.ReplacePrefixMatch:
		// ReplacePrefixMatch is only compatible with a PathPrefix HTTPRouteMatch.
		// ReplaceFullPath is compatible with PathTypeExact/PathTypePrefix/PathTypeRegularExpression HTTPRouteMatch.
		// see https://gateway-api.sigs.k8s.io/reference/api-spec/?h=replaceprefixmatch#httppathmodifier
		if pathRule.PathType != dataplane.PathTypePrefix {
			return ""
		}

		filterPrefix := pathModifier.Replacement
		if filterPrefix == "" {
			filterPrefix = "/"
		}

		escapedPath := escapePrefixPathForRewriteRegex(pathRule.Path)

		// capture everything following the configured prefix up to the first ?, if present.
		regex := fmt.Sprintf("^%s([^?]*)?", escapedPath)
		// replace the configured prefix with the filter prefix, append the captured segment,
		// and include the request arguments stored in nginx variable $args.
		// https://nginx.org/en/docs/http/ngx_http_core_module.html#var_args
		replacement := fmt.Sprintf("%s$1?$args?", filterPrefix)

		// if configured prefix does not end in /, but replacement prefix does end in /,
		// then make sure that we *require* but *don't capture* a trailing slash in the request,
		// otherwise we'll get duplicate slashes in the full replacement
		if strings.HasSuffix(filterPrefix, "/") && !strings.HasSuffix(pathRule.Path, "/") {
			regex = fmt.Sprintf("^%s(?:/([^?]*))?", escapedPath)
		}

		// if configured prefix ends in / we won't capture it for a request (since it's not in the regex),
		// so append it to the replacement prefix if the replacement prefix doesn't already end in /
		if strings.HasSuffix(pathRule.Path, "/") && !strings.HasSuffix(filterPrefix, "/") {
			replacement = fmt.Sprintf("%s/$1?$args?", filterPrefix)
		}

		mainRewrite = fmt.Sprintf("%s %s", regex, replacement)
	}

	return mainRewrite
}

// escapePrefixPathForRewriteRegex escapes a PathPrefix value so that the regex of a rewrite directive matches
// it literally. A PathPrefix is a literal path, but characters such as $, ( and . have special meaning in PCRE,
// so every regex metacharacter is escaped. NGINX reads \\ in its configuration as a single backslash before
// compiling the regex, so an escaped backslash is doubled again to reach PCRE intact. Other escapes, such as \(,
// are kept by NGINX as written.
func escapePrefixPathForRewriteRegex(path string) string {
	return strings.ReplaceAll(regexp.QuoteMeta(path), `\\`, `\\\\`)
}

func createRewritesValForRewriteFilter(
	filter *dataplane.HTTPURLRewriteFilter,
	pathRule dataplane.PathRule,
) *rewriteConfig {
	if filter == nil {
		return nil
	}

	rewrites := &rewriteConfig{}
	if filter.Path != nil {
		rewrites.InternalRewrite = "^ $request_uri"

		mainRewrite := createMainRewriteForFilters(filter.Path, pathRule)
		if mainRewrite == "" {
			// Invalid configuration for the rewrite filter
			return nil
		}
		// For URLRewriteFilter, add "break" to prevent further processing of the request.
		rewrites.MainRewrite = fmt.Sprintf("%s break", mainRewrite)
	}

	return rewrites
}

// routeMatch is an internal representation of an HTTPRouteMatch.
// This struct is stored as a key-value pair in /etc/nginx/conf.d/matches.json with a key for the route's path.
// The NJS httpmatches module will look up key specified in the nginx location on the request object
// and compare the request against the Method, Headers, and QueryParams contained in routeMatch.
// If the request satisfies the routeMatch, NGINX will redirect the request to the location RedirectPath.
type routeMatch struct {
	// AuthHeaders maps a lowercase auth response header to the NGINX variable holding its merged
	// value, so the njs matcher reads that instead of the client-supplied request header.
	AuthHeaders map[string]string `json:"authHeaders,omitempty"`
	// Method is the HTTPMethod of the HTTPRouteMatch.
	Method string `json:"method,omitempty"`
	// RedirectPath is the path to redirect the request to if the request satisfies the match conditions.
	RedirectPath string `json:"redirectPath,omitempty"`
	// Headers is a list of HTTPHeaders name value pairs with the format "{name}:{value}".
	Headers []string `json:"headers,omitempty"`
	// QueryParams is a list of HTTPQueryParams name value pairs with the format "{name}={value}".
	QueryParams []string `json:"params,omitempty"`
	// Any represents a match with no match conditions.
	Any bool `json:"any,omitempty"`
}

func createRouteMatch(match dataplane.Match, redirectPath string) routeMatch {
	hm := routeMatch{
		RedirectPath: redirectPath,
	}

	if isPathOnlyMatch(match) {
		hm.Any = true
		return hm
	}

	if match.Method != nil {
		hm.Method = *match.Method
	}

	if match.Headers != nil {
		headers := make([]string, 0, len(match.Headers))
		headerNames := make(map[string]struct{})

		for _, h := range match.Headers {
			// duplicate header names are not permitted by the spec
			// only configure the first entry for every header name (case-insensitive)
			lowerName := strings.ToLower(h.Name)
			if _, ok := headerNames[lowerName]; !ok {
				headers = append(headers, createHeaderKeyValString(h))
				headerNames[lowerName] = struct{}{}
			}
		}
		hm.Headers = headers
	}

	if match.QueryParams != nil {
		params := make([]string, 0, len(match.QueryParams))

		for _, p := range match.QueryParams {
			params = append(params, createQueryParamKeyValString(p))
		}
		hm.QueryParams = params
	}

	return hm
}

// The name, match type and values are delimited by "=".
// A name, match type and value can always be recovered using strings.SplitN(arg,"=", 3).
// Query Parameters are case-sensitive so case is preserved.
// The match type is optional and defaults to "Exact".
func createQueryParamKeyValString(p dataplane.HTTPQueryParamMatch) string {
	return p.Name + "=" + string(p.Type) + "=" + p.Value
}

// The name, match type and values are delimited by ":".
// A name, match type and value can always be recovered using strings.Split(arg, ":").
// Header names are case-insensitive and header values are case-sensitive.
// The match type is optional and defaults to "Exact".
// Ex. foo:bar == FOO:bar, but foo:bar != foo:BAR,
// We preserve the case of the name here because NGINX allows us to look up the header names in a case-insensitive
// manner.
func createHeaderKeyValString(h dataplane.HTTPHeaderMatch) string {
	return h.Name + HeaderMatchSeparator + string(h.Type) + HeaderMatchSeparator + h.Value
}

func isPathOnlyMatch(match dataplane.Match) bool {
	return match.Method == nil && len(match.Headers) == 0 && len(match.QueryParams) == 0
}

func createProxyPass(
	backendGroup dataplane.BackendGroup,
	filter *dataplane.HTTPURLRewriteFilter,
	protocol string,
	grpc bool,
	inferenceBackend bool,
	locationType http.LocationType,
) string {
	var requestURI string
	// Only append $request_uri for internal locations where the URI has been changed by an
	// internal redirect and needs to be restored to the original client request URI.
	// For external locations, nginx's default behavior of using the processed URI is correct
	// and also works properly with SSI (server-side includes).
	if !grpc && locationType == http.InternalLocationType {
		if filter == nil || filter.Path == nil {
			requestURI = "$request_uri"
		}
	}

	backendName := backendGroupName(backendGroup)

	if inferenceBackend && !strings.Contains(backendName, invalidBackendRef) {
		return protocol + "://" + backendName + requestURI
	}

	if backendGroupNeedsSplit(backendGroup) {
		return protocol + "://$" + convertStringToSafeVariableName(backendName) + requestURI
	}

	return protocol + "://" + backendName + requestURI
}

func createMatchLocation(path string, grpc bool) http.Location {
	var rewrites []string
	if grpc {
		rewrites = []string{"^ $request_uri break"}
	}

	loc := http.Location{
		Path:     path,
		Rewrites: rewrites,
		Type:     http.InternalLocationType,
	}

	return loc
}

func generateProxySetHeaders(
	filters *dataplane.HTTPFilters,
	baseHeaders []http.Header,
) []http.Header {
	if filters != nil && filters.RequestURLRewrite != nil && filters.RequestURLRewrite.Hostname != nil {
		for i, header := range baseHeaders {
			if header.Name == "Host" {
				baseHeaders[i].Value = *filters.RequestURLRewrite.Hostname
				break
			}
		}
	}

	if filters == nil || filters.RequestHeaderModifiers == nil {
		return baseHeaders
	}

	headerFilter := filters.RequestHeaderModifiers

	headerLen := len(headerFilter.Add) + len(headerFilter.Set) + len(headerFilter.Remove) + len(baseHeaders)
	proxySetHeaders := make([]http.Header, 0, headerLen)
	if len(headerFilter.Add) > 0 {
		addHeaders := createHeadersWithVarName(headerFilter.Add)
		proxySetHeaders = append(proxySetHeaders, addHeaders...)
	}
	if len(headerFilter.Set) > 0 {
		setHeaders := createHeaders(headerFilter.Set)
		proxySetHeaders = append(proxySetHeaders, setHeaders...)
	}
	// If the value of a header field is an empty string then this field will not be passed to a proxied server
	for _, h := range headerFilter.Remove {
		proxySetHeaders = append(proxySetHeaders, http.Header{
			Name:  h,
			Value: "",
		})
	}

	for _, header := range baseHeaders {
		if !slices.ContainsFunc(proxySetHeaders, func(h http.Header) bool {
			return header.Name == h.Name
		}) {
			proxySetHeaders = append(proxySetHeaders, header)
		}
	}

	return proxySetHeaders
}

// forceStripAcceptEncoding removes any existing Accept-Encoding entry (e.g. one
// added by a RequestHeaderModifier filter) and appends a single empty-valued
// Accept-Encoding header.
func forceStripAcceptEncoding(headers []http.Header) []http.Header {
	const acceptEncoding = "Accept-Encoding"

	stripped := make([]http.Header, 0, len(headers)+1)
	for _, h := range headers {
		if strings.EqualFold(h.Name, acceptEncoding) {
			continue
		}
		stripped = append(stripped, h)
	}
	stripped = append(stripped, http.Header{Name: acceptEncoding, Value: ""})

	return stripped
}

func generateResponseHeaders(filters *dataplane.HTTPFilters) http.ResponseHeaders {
	if filters == nil || filters.ResponseHeaderModifiers == nil {
		return http.ResponseHeaders{}
	}

	headerFilter := filters.ResponseHeaderModifiers
	responseRemoveHeaders := make([]string, len(headerFilter.Remove))

	// Make a deep copy to prevent the slice from being accidentally modified.
	copy(responseRemoveHeaders, headerFilter.Remove)

	return http.ResponseHeaders{
		Add:    createHeaders(headerFilter.Add),
		Set:    createHeaders(headerFilter.Set),
		Remove: responseRemoveHeaders,
	}
}

func createHeadersWithVarName(headers []dataplane.HTTPHeader) []http.Header {
	locHeaders := make([]http.Header, 0, len(headers))
	for _, h := range headers {
		mapVarName := "${" + generateAddHeaderMapVariableName(h.Name) + "}"
		locHeaders = append(locHeaders, http.Header{
			Name:  h.Name,
			Value: mapVarName + h.Value,
		})
	}
	return locHeaders
}

func createHeaders(headers []dataplane.HTTPHeader) []http.Header {
	locHeaders := make([]http.Header, 0, len(headers))
	for _, h := range headers {
		locHeaders = append(locHeaders, http.Header{
			Name:  h.Name,
			Value: h.Value,
		})
	}
	return locHeaders
}

func exactPath(path string) string {
	return fmt.Sprintf("= %s", path)
}

// neverMatchingRegexLocationPath is a regex location path that matches no request.
const neverMatchingRegexLocationPath = "~ ^(?!)"

// createPath builds the location path depending on the path type.
func createPath(rule dataplane.PathRule) string {
	switch rule.PathType {
	case dataplane.PathTypeExact:
		return exactPath(rule.Path)
	case dataplane.PathTypePrefix:
		return rule.Path
	case dataplane.PathTypeRegularExpression:
		pattern, err := validation.NginxRegexLocationPattern(rule.Path)
		if err != nil {
			// isUnsafeRegexPath drops these rules before any location is created. If one ever got here, a
			// pattern that never matches keeps it from catching requests meant for other locations.
			return neverMatchingRegexLocationPath
		}
		return fmt.Sprintf("~ ^%s", pattern)
	default:
		panic(fmt.Errorf("unknown path type %q for path %q", rule.PathType, rule.Path))
	}
}

func createDefaultRootLocation() http.Location {
	return http.Location{
		Path:   "= /",
		Return: &http.Return{Code: http.StatusNotFound},
	}
}

func matchesRootPath(rule dataplane.PathRule) (matched bool) {
	if rule.Path == rootPath {
		return true
	}
	if rule.PathType != dataplane.PathTypeRegularExpression {
		return false
	}

	// regexp2 can panic on some malformed patterns; treat those as not matching the root path rather than
	// crashing config generation.
	defer func() {
		if recover() != nil {
			matched = false
		}
	}()

	// Compiles the regex NGINX compiles for the location, with regexp2 and its RE2 flag to match the engine
	// used by the validation layer.
	re, err := validation.CompileNginxRegexLocation(rule.Path)
	if err != nil {
		return false
	}
	matched, _ = re.MatchString("/")
	return matched
}

// findOIDCProviders returns all unique OIDCProviders referenced across the path rules, de-duped by provider name.
func findOIDCProviders(pathRules []dataplane.PathRule) []*dataplane.OIDCProvider {
	seen := make(map[string]struct{})
	var providers []*dataplane.OIDCProvider
	for _, rule := range pathRules {
		for _, matchRule := range rule.MatchRules {
			if matchRule.Filters.AuthenticationFilter == nil ||
				matchRule.Filters.AuthenticationFilter.OIDC == nil ||
				matchRule.Filters.AuthenticationFilter.OIDC.Provider == nil {
				continue
			}
			provider := matchRule.Filters.AuthenticationFilter.OIDC.Provider
			if _, exists := seen[provider.Name]; !exists {
				seen[provider.Name] = struct{}{}
				providers = append(providers, provider)
			}
		}
	}
	return providers
}

// createOIDCLocations creates the locations for the OIDC callback paths of every provider on the
// server: redirectURI, logoutURI and frontChannelLogoutURI. When the server has pre-routing filters,
// the callback paths run the filter chain first and only then hand off to a named location that runs
// auth_oidc, so a request the filters reject never reaches the IdP.
func createOIDCLocations(pathRules []dataplane.PathRule, prCtx *preRoutingCtx) []http.Location {
	existingExact := existingExactPathSet(pathRules)

	var locs []http.Location
	seenPaths := make(map[string]struct{})
	pathIdx := 0

	for _, provider := range findOIDCProviders(pathRules) {
		paths := make([]string, 0, 3)
		if strings.HasPrefix(provider.RedirectURI, "/") {
			paths = append(paths, provider.RedirectURI)
		}
		if provider.LogoutURI != nil {
			paths = append(paths, *provider.LogoutURI)
		}
		if provider.FrontChannelLogoutURI != nil {
			paths = append(paths, *provider.FrontChannelLogoutURI)
		}

		for _, path := range paths {
			if _, exists := existingExact[path]; exists {
				continue
			}
			if _, seen := seenPaths[path]; seen {
				continue
			}
			seenPaths[path] = struct{}{}

			callback := createOIDCCallbackLocation(provider, path)

			if prCtx == nil {
				locs = append(locs, callback)
				continue
			}

			callback.Path = generatePreRoutingOIDCName(prCtx.serverID, pathIdx)

			entry, chainLocs := prCtx.chain(fmt.Sprintf("oidc%d", pathIdx), callback)
			locs = append(locs, http.Location{
				Path:             exactPath(path),
				Type:             http.ExternalLocationType,
				PreRoutingFilter: entry,
			})
			locs = append(locs, chainLocs...)

			pathIdx++
		}
	}

	return locs
}

// existingExactPathSet returns the set of paths that correspond to exact locations.
// Paths that are treated as non-slashed PathPrefix rules are excluded, so that only
// exact (or otherwise non-prefix) paths are considered for conflict detection.
func existingExactPathSet(pathRules []dataplane.PathRule) map[string]struct{} {
	paths := make(map[string]struct{}, len(pathRules))
	for _, rule := range pathRules {
		if !isNonSlashedPrefixPath(rule.PathType, rule.Path) {
			paths[rule.Path] = struct{}{}
		}
	}
	return paths
}

// createOIDCCallbackLocation creates a OIDC callback location containing only the auth_oidc directive.
// This is created for path-only URIs: redirectURI, logoutURI, or frontChannelLogoutURI.
func createOIDCCallbackLocation(provider *dataplane.OIDCProvider, path string) http.Location {
	return http.Location{
		Path: "= " + path,
		Type: http.ExternalLocationType,
		AuthOIDC: &http.AuthOIDC{
			ProviderName: provider.Name,
		},
	}
}

// isNonSlashedPrefixPath returns whether or not a path is of type Prefix and does not contain a trailing slash.
func isNonSlashedPrefixPath(pathType dataplane.PathType, path string) bool {
	return pathType == dataplane.PathTypePrefix && !strings.HasSuffix(path, "/")
}

// getRewriteClientIPSettings returns the configuration for the rewriting client IP settings.
func getRewriteClientIPSettings(rewriteIPConfig dataplane.RewriteClientIPSettings) shared.RewriteClientIPSettings {
	var proxyProtocol string
	if rewriteIPConfig.Mode == dataplane.RewriteIPModeProxyProtocol {
		proxyProtocol = shared.ProxyProtocolDirective
	}

	return shared.RewriteClientIPSettings{
		RealIPHeader:  string(rewriteIPConfig.Mode),
		RealIPFrom:    rewriteIPConfig.TrustedAddresses,
		Recursive:     rewriteIPConfig.IPRecursive,
		ProxyProtocol: proxyProtocol,
	}
}

func createBaseProxySetHeaders(externalHostname string, extraHeaders ...http.Header) []http.Header {
	// For ExternalName services, use the external hostname as the Host header
	// For regular services, use the Gateway API compliant host header
	hostValue := "$gw_api_compliant_host"
	if externalHostname != "" {
		hostValue = externalHostname
	}

	baseHeaders := []http.Header{
		{
			Name:  "Host",
			Value: hostValue,
		},
		{
			Name:  string(v1alpha2.HeaderXForwardedFor),
			Value: "$proxy_add_x_forwarded_for",
		},
		{
			Name:  string(v1alpha2.HeaderXRealIP),
			Value: "$remote_addr",
		},
		{
			Name:  string(v1alpha2.HeaderXForwardedProto),
			Value: "$scheme",
		},
		{
			Name:  string(v1alpha2.HeaderXForwardedHost),
			Value: "$host",
		},
		{
			Name:  string(v1alpha2.HeaderXForwardedPort),
			Value: "$server_port",
		},
	}

	baseHeaders = append(baseHeaders, extraHeaders...)

	return baseHeaders
}

// filterBaseProxySetHeaders removes any headers from the base proxy set headers that are
// specified in the disableBaseProxySetHeaders list.
func filterBaseProxySetHeaders(baseHeaders []http.Header, disableBaseProxySetHeaders []string) []http.Header {
	if len(disableBaseProxySetHeaders) == 0 {
		return baseHeaders
	}

	disabledHeaders := make(map[string]struct{}, len(disableBaseProxySetHeaders))
	for _, header := range disableBaseProxySetHeaders {
		if header == "*" {
			disabledHeaders[string(v1alpha2.HeaderXForwardedFor)] = struct{}{}
			disabledHeaders[string(v1alpha2.HeaderXForwardedProto)] = struct{}{}
			disabledHeaders[string(v1alpha2.HeaderXForwardedHost)] = struct{}{}
			disabledHeaders[string(v1alpha2.HeaderXForwardedPort)] = struct{}{}
			disabledHeaders[string(v1alpha2.HeaderXRealIP)] = struct{}{}
			continue
		}
		disabledHeaders[header] = struct{}{}
	}

	filteredHeaders := make([]http.Header, 0, len(baseHeaders))
	for _, header := range baseHeaders {
		if _, disabled := disabledHeaders[header.Name]; disabled {
			continue
		}
		filteredHeaders = append(filteredHeaders, header)
	}

	return filteredHeaders
}

func getConnectionHeader(keepAliveCheck keepAliveChecker, backends []dataplane.Backend) http.Header {
	for _, backend := range backends {
		if keepAliveCheck(backend.UpstreamName) {
			// we set a custom value for connection header when keepAlive is enabled.
			// we map this header to `$connection_keepalive` variable which is determined by the value of
			// $http_upgrade header.
			// If there is an upgrade request, $connection_keepalive will be set to "upgrade", else
			// connection is set to empty for HTTP requests.
			return keepAliveConnectionHeader
		}
	}

	return httpConnectionHeader
}

// deduplicateStrings removes duplicate strings from a slice while preserving order.
func deduplicateStrings(content []string) []string {
	seen := make(map[string]struct{})
	result := make([]string, 0, len(content))

	for _, str := range content {
		if _, exists := seen[str]; !exists {
			seen[str] = struct{}{}
			result = append(result, str)
		}
	}

	return result
}

func generateCORSHeaders(
	corsFilter *dataplane.HTTPCORSFilter,
	serverID string,
	pathRuleIndex int,
	matchRuleIndex int,
) []http.Header {
	if corsFilter == nil {
		return nil
	}

	headers := make([]http.Header, 0)

	// Access-Control-Allow-Origin
	if len(corsFilter.AllowOrigins) > 0 {
		nginxVar := generateCORSAllowedOriginVariableName(serverID, pathRuleIndex, matchRuleIndex)
		headers = append(headers, http.Header{
			Name:  "Access-Control-Allow-Origin",
			Value: nginxVar,
		})
	}

	// Access-Control-Allow-Methods
	if len(corsFilter.AllowMethods) > 0 {
		methods := strings.Join(corsFilter.AllowMethods, ", ")
		headers = append(headers, http.Header{
			Name:  "Access-Control-Allow-Methods",
			Value: methods,
		})
	}

	// Access-Control-Allow-Headers
	if len(corsFilter.AllowHeaders) > 0 {
		allowHeaders := strings.Join(corsFilter.AllowHeaders, ", ")
		headers = append(headers, http.Header{
			Name:  "Access-Control-Allow-Headers",
			Value: allowHeaders,
		})
	}

	// Access-Control-Expose-Headers
	if len(corsFilter.ExposeHeaders) > 0 {
		exposeHeaders := strings.Join(corsFilter.ExposeHeaders, ", ")
		headers = append(headers, http.Header{
			Name:  "Access-Control-Expose-Headers",
			Value: exposeHeaders,
		})
	}

	// Access-Control-Allow-Credentials
	if corsFilter.AllowCredentials {
		nginxVar := generateCORSAllowCredentialsVariableName(serverID, pathRuleIndex, matchRuleIndex)
		headers = append(headers, http.Header{
			Name:  "Access-Control-Allow-Credentials",
			Value: nginxVar,
		})
	}

	if corsFilter.MaxAge > 0 {
		// Access-Control-Max-Age
		headers = append(headers, http.Header{
			Name:  "Access-Control-Max-Age",
			Value: fmt.Sprintf("%d", corsFilter.MaxAge),
		})
	}

	return headers
}
