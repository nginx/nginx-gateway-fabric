package config

import (
	"fmt"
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
		"locCtx":             newLocationContext,
	}).Parse(serversTemplateText + locationTemplateText),
)

// locationContext is the data passed to the "location" sub-template, which cannot see the root template data ($).
type locationContext struct {
	Loc  http.Location
	Root http.ServerConfig
}

func newLocationContext(root http.ServerConfig, loc http.Location) locationContext {
	return locationContext{Root: root, Loc: loc}
}

// headerToNginxVar converts an HTTP header name to its NGINX variable form.
func headerToNginxVar(h string) string {
	return strings.ToLower(strings.ReplaceAll(h, "-", "_"))
}

const (
	rootPath = "/"

	// requestURIRewrite rewrites $uri back to the original request URI.
	requestURIRewrite = "^ $request_uri"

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
	// extAuthAuthorizationValue is the NGINX variable for the original request Authorization header.
	extAuthAuthorizationValue = "$http_authorization"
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
	servers := createServers(conf, generator, keepAliveCheck, g.endpointPickerConfig)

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

	includeFileResults := createIncludeExecuteResultsFromServers(servers)

	allResults := make([]executeResult, 0, len(includeFileResults)+1)
	allResults = append(allResults, includeFileResults...)
	allResults = append(allResults, serverResult)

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
) []http.Server {
	servers := make([]http.Server, 0, len(conf.HTTPServers)+len(conf.SSLServers))
	sharedTLSPorts := make(map[int32]struct{})

	for _, tlsServer := range conf.TLSServers {
		sharedTLSPorts[tlsServer.Port] = struct{}{}
	}

	for idx, s := range conf.HTTPServers {
		serverID := createServerID(httpServerIDPrefix, idx)
		httpServer := createServer(
			s,
			serverID,
			generator,
			keepAliveCheck,
			conf.BaseHTTPConfig.DisableBaseProxySetHeaders,
			eppTLS,
		)
		servers = append(servers, httpServer)
	}

	disableSNI := conf.BaseHTTPConfig.DisableSNIHostValidation

	for idx, s := range conf.SSLServers {
		serverID := createServerID(sslServerIDPrefix, idx)

		sslServer := createSSLServer(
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
	}

	return servers
}

func createSSLServer(
	virtualServer dataplane.VirtualServer,
	serverID string,
	generator policies.Generator,
	keepAliveCheck keepAliveChecker,
	disableSNIHostValidation bool,
	disableBaseProxySetHeaders []string,
	eppTLS *ngfConfig.EndpointPickerConfig,
) http.Server {
	listen := fmt.Sprint(virtualServer.Port)
	if virtualServer.IsDefault {
		server := http.Server{
			IsDefaultSSL: true,
			Listen:       listen,
		}
		if virtualServer.SSL != nil {
			server.SSL = buildHTTPSSL(virtualServer.SSL)
		}

		return server
	}

	locs, grpc := createLocations(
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

	return server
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
) http.Server {
	listen := fmt.Sprint(virtualServer.Port)

	if virtualServer.IsDefault {
		return http.Server{
			IsDefaultHTTP: true,
			Listen:        listen,
		}
	}

	locs, grpc := createLocations(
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

	return server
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

The outer location holds one nested predicate location per match rule; nginx picks the first whose map variable
is non-zero ($ngf_true for a path-only rule), else 404. Policies and filters go on the nested locations.

location /coffee {
    location $ngf_match_0_0_0 {
        proxy_pass http://backend1;
    }
    location $ngf_true {
        proxy_pass http://backend2;
    }
    return 404;
}

On a server with regex paths, predicates nested in prefix locations also require that no regex location matches.

An exact location cannot hold nested locations, so it rewrites to an internal "^~" holder location that holds them.

location = /coffee {
    rewrite ^ /_ngf-internal-exact-0-0 last;
}
location ^~ /_ngf-internal-exact-0-0 {
    internal;
    location $ngf_match_0_0_0 {
        proxy_pass http://backend1;
    }
    return 404;
}

Hop locations only hand off with "rewrite ... last" and have RedirectLocationType.
---------------
Inference extension, no HTTP matching conditions (single backend).

The inference_epp module resolves the endpoint via gRPC EPP and sets $inference_endpoint.
External location has inference_epp directives and proxies to the selected endpoint.

location /coffee {
    inference_epp on;
    inference_epp_endpoint epp-svc.ns.svc.cluster.local:9002;
    proxy_pass http://$inference_endpoint;
}
---------------
Inference extension with multiple inference backends.

The location that would proxy is a hop location that rewrites via split_clients to a per-backend internal location.
Each internal location has its own inference_epp config, policies, and proxy_pass.
Internal paths use hex-encoded backend group names to avoid special characters.

location /coffee {
    rewrite ^ $inference_split_var last; // split_clients selects backend0 or backend1
}
location /_ngf-internal-inference-<hex>-backend0 {
    internal;
    inference_epp on;
    inference_epp_endpoint epp-svc.ns.svc.cluster.local:9002;
    proxy_pass http://$inference_endpoint;
}
location /_ngf-internal-inference-<hex>-backend1 {
    internal;
    inference_epp on;
    inference_epp_endpoint epp-svc.ns.svc.cluster.local:9002;
    proxy_pass http://$inference_endpoint;
}

With HTTP matching conditions and a single inference backend, the nested predicate location proxies itself.
*/

// uriRestore controls whether a location restores the original request URI.
type uriRestore int

const (
	uriRestoreOff uriRestore = iota
	uriRestoreOn
)

// grpcRestoreURIRewrite restores the original request URI for gRPC locations, as grpc_pass cannot set it.
const grpcRestoreURIRewrite = "^ $request_uri break"

// locationDeps holds the server-level dependencies needed to build the locations of a PathRule.
type locationDeps struct {
	generator                  policies.Generator
	keepAliveCheck             keepAliveChecker
	mirrorPercentage           *float64
	eppTLS                     *ngfConfig.EndpointPickerConfig
	disableBaseProxySetHeaders []string
	port                       int32
}

func createLocations(
	server *dataplane.VirtualServer,
	serverID string,
	generator policies.Generator,
	keepAliveCheck keepAliveChecker,
	disableBaseProxySetHeaders []string,
	eppTLS *ngfConfig.EndpointPickerConfig,
) ([]http.Location, bool) {
	maxLocs, pathsAndTypes := getMaxLocationCountAndPathMap(server.PathRules)
	locs := make([]http.Location, 0, maxLocs)

	var rootPathExists bool
	var grpcServer bool

	mirrorPathToPercentage := extractMirrorTargetsWithPercentages(server.PathRules)
	serverGuard := serverRegexGuard(server.PathRules)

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

		deps := locationDeps{
			generator:                  generator,
			port:                       server.Port,
			keepAliveCheck:             keepAliveCheck,
			disableBaseProxySetHeaders: disableBaseProxySetHeaders,
			mirrorPercentage:           mirrorPathToPercentage[rule.Path],
			eppTLS:                     eppTLS,
		}
		extLocations := initializeExternalLocations(rule, pathsAndTypes)

		if needsMatchLocations(rule) {
			locs = append(locs, createMatchLocationsForRule(
				serverID,
				pathRuleIdx,
				rule,
				extLocations,
				serverGuard,
				deps,
			)...)
			continue
		}

		if rule.HasInferenceBackends {
			locs = append(locs, createInferenceLocationsForRule(
				serverID,
				pathRuleIdx,
				rule,
				extLocations,
				generator,
				server.Port,
				keepAliveCheck,
				disableBaseProxySetHeaders,
				deps.mirrorPercentage,
				eppTLS)...,
			)
			continue
		}

		for i := range extLocations {
			extLocations[i].Includes = createIncludesFromPolicyGenerateResult(
				generator.GenerateForLocation(rule.Policies, extLocations[i]),
			)
		}

		locs = append(locs, updateExternalLocationsForRule(
			serverID,
			pathRuleIdx,
			rule,
			extLocations,
			server.Port,
			keepAliveCheck,
			disableBaseProxySetHeaders,
			deps.mirrorPercentage)...,
		)
	}

	locs = append(locs, createOIDCLocations(server.PathRules)...)

	if !rootPathExists {
		locs = append(locs, createDefaultRootLocation())
	}

	allLocs := flattenLocations(locs)

	// Add internal JWKS locations for remote JWT authentication
	locs = append(locs, extractUniqueJWKSLocations(allLocs)...)

	// Add internal auth_request locations for ExternalAuth filters
	locs = append(locs, extractExternalAuthInternalLocations(allLocs)...)

	// Add internal locations for ai-guardrails inspection subrequests
	locs = append(locs, extractGuardrailsInternalLocations(allLocs)...)

	return locs, grpcServer
}

// flattenLocations returns the provided locations followed, depth-first, by their nested Children.
func flattenLocations(locs []http.Location) []http.Location {
	result := make([]http.Location, 0, len(locs))
	for _, loc := range locs {
		result = append(result, loc)
		result = append(result, flattenLocations(loc.Children)...)
	}

	return result
}

// createMatchLocationsForRule builds the outer locations of a PathRule that needs matching, each holding one
// nested predicate location per MatchRule. An exact path rewrites to an internal holder location instead.
func createMatchLocationsForRule(
	serverID string,
	pathRuleIdx int,
	rule dataplane.PathRule,
	extLocations []http.Location,
	serverGuard regexGuard,
	deps locationDeps,
) []http.Location {
	if len(extLocations) == 0 {
		return nil
	}

	locs := make([]http.Location, 0, 2*len(extLocations))

	for _, loc := range extLocations {
		if !strings.HasPrefix(loc.Path, "= ") {
			guarded := outerLocationRegexGuard(rule, loc, serverGuard)
			loc.Children = createMatchChildren(serverID, pathRuleIdx, rule, guarded, uriRestoreOff, deps)
			loc.Return = &http.Return{Code: http.StatusNotFound}
			locs = append(locs, loc)

			continue
		}

		holderPath := createExactHolderPath(serverID, pathRuleIdx)
		loc.Rewrites = []string{fmt.Sprintf("^ %s last", holderPath)}
		loc = setHopLocation(loc, rule, deps.generator)
		locs = append(locs, loc, http.Location{
			Path: "^~ " + holderPath,
			Type: http.InternalLocationType,
			Children: createMatchChildren(
				serverID,
				pathRuleIdx,
				rule,
				outerLocationRegexGuard(rule, loc, serverGuard),
				uriRestoreOn,
				deps,
			),
			Return: &http.Return{Code: http.StatusNotFound},
		})
	}

	if rule.HasInferenceBackends {
		locs = append(locs, createInferenceBackendLocationsForMatches(serverID, pathRuleIdx, rule, deps)...)
	}

	return locs
}

// setHopLocation marks a location that only hands the request off with an internal "rewrite ... last".
// Tracing starts in the first location a request enters, so the hop location carries the trace-start policy config.
func setHopLocation(loc http.Location, rule dataplane.PathRule, generator policies.Generator) http.Location {
	loc.Type = http.RedirectLocationType
	loc.Includes = createIncludesFromPolicyGenerateResult(generator.GenerateForLocation(rule.Policies, loc))

	return loc
}

// createExactHolderPath returns the URI of the internal location holding an exact path's predicate locations.
func createExactHolderPath(serverID string, pathRuleIdx int) string {
	return fmt.Sprintf("%s-exact-%s-%d", http.InternalRoutePathPrefix, serverID, pathRuleIdx)
}

// matchRulesToEmit returns the MatchRules that get a predicate location, dropping those after the first path-only one.
func matchRulesToEmit(rules []dataplane.MatchRule) []dataplane.MatchRule {
	for i, r := range rules {
		if isPathOnlyMatch(r.Match) {
			return rules[:i+1]
		}
	}

	return rules
}

// matchPredicateVariable returns the predicate variable that selects the nested location of a MatchRule.
func matchPredicateVariable(
	serverID string,
	pathRuleIdx,
	matchRuleIdx int,
	match dataplane.Match,
	guarded regexGuard,
) string {
	if guarded == regexGuardOff && isPathOnlyMatch(match) {
		return alwaysTrueVariable
	}

	return matchPredicateVariableName(serverID, pathRuleIdx, matchRuleIdx, guarded)
}

// createMatchChildren builds one nested predicate location per MatchRule of the PathRule, in MatchRule order.
func createMatchChildren(
	serverID string,
	pathRuleIdx int,
	rule dataplane.PathRule,
	guarded regexGuard,
	restore uriRestore,
	deps locationDeps,
) []http.Location {
	matchRules := matchRulesToEmit(rule.MatchRules)
	children := make([]http.Location, 0, len(matchRules))

	for matchRuleIdx, r := range matchRules {
		child := http.Location{
			Path:              matchPredicateVariable(serverID, pathRuleIdx, matchRuleIdx, r.Match, guarded),
			Type:              getLocationTypeForMatchRule(r),
			RestoreRequestURI: restore == uriRestoreOn,
		}

		if rule.HasInferenceBackends && len(r.BackendGroup.Backends) > 1 {
			// The rewrite restarts location lookup before location-phase policies run, so they go on the per-backend locations.
			child.Rewrites = append(child.Rewrites, inferenceSplitClientsRewrite(r.BackendGroup.Name()))
			children = append(children, setHopLocation(child, rule, deps.generator))

			continue
		}

		child.Includes = createIncludesFromPolicyGenerateResult(
			deps.generator.GenerateForLocation(rule.Policies, child),
		)

		child = updateLocation(
			r,
			rule,
			child,
			deps.port,
			deps.keepAliveCheck,
			deps.disableBaseProxySetHeaders,
			deps.mirrorPercentage,
			serverID,
			matchRuleIdx,
			pathRuleIdx,
		)

		if rule.HasInferenceBackends && len(r.BackendGroup.Backends) == 1 {
			child.InferenceEPP = buildInferenceEPPConfig(r.BackendGroup.Backends[0], deps.eppTLS)
		}

		children = append(children, child)
	}

	return children
}

// createInferenceBackendLocationsForMatches creates the per-backend internal locations that predicate locations
// with several inference backends rewrite to. MatchRules sharing a BackendGroup share its locations.
func createInferenceBackendLocationsForMatches(
	serverID string,
	pathRuleIdx int,
	rule dataplane.PathRule,
	deps locationDeps,
) []http.Location {
	var locs []http.Location

	// The BackendGroup name is unique across routes.
	seenBackendGroups := make(map[string]struct{})

	for matchRuleIdx, r := range matchRulesToEmit(rule.MatchRules) {
		if len(r.BackendGroup.Backends) <= 1 {
			continue
		}

		bgName := r.BackendGroup.Name()
		if _, seen := seenBackendGroups[bgName]; seen {
			continue
		}
		seenBackendGroups[bgName] = struct{}{}

		locs = appendInferenceBackendLocations(
			locs,
			serverID,
			pathRuleIdx,
			matchRuleIdx,
			r,
			rule,
			deps.generator,
			deps.port,
			deps.keepAliveCheck,
			deps.disableBaseProxySetHeaders,
			deps.mirrorPercentage,
			deps.eppTLS,
		)
	}

	return locs
}

const (
	// httpServerIDPrefix prefixes the index of an HTTP server to form its server ID.
	httpServerIDPrefix = ""
	// sslServerIDPrefix prefixes the index of an SSL server to form its server ID.
	sslServerIDPrefix = "SSL_"
)

// createServerID returns the ID of the server at index idx, used in the names of its variables and locations.
func createServerID(prefix string, idx int) string {
	return fmt.Sprintf("%s%d", prefix, idx)
}

// buildMatchMaps returns the predicate maps of every PathRule that needs matching, plus the regex hit maps.
// It must make the same decisions as createLocations, so it uses the same helpers.
func buildMatchMaps(servers []dataplane.VirtualServer, serverIDPrefix string) []shared.Map {
	var result []shared.Map
	seen := make(map[string]struct{})

	add := func(maps ...shared.Map) {
		for _, m := range maps {
			if _, exists := seen[m.Variable]; exists {
				continue
			}
			seen[m.Variable] = struct{}{}
			result = append(result, m)
		}
	}

	for serverIdx, s := range servers {
		if s.IsDefault {
			continue
		}

		serverID := createServerID(serverIDPrefix, serverIdx)
		serverGuard := serverRegexGuard(s.PathRules)

		if hitMap := buildRegexHitMap(serverID, s.PathRules); hitMap != nil {
			add(*hitMap)
		}

		_, pathsAndTypes := getMaxLocationCountAndPathMap(s.PathRules)

		for pathRuleIdx, rule := range s.PathRules {
			if !needsMatchLocations(rule) {
				continue
			}

			for _, loc := range initializeExternalLocations(rule, pathsAndTypes) {
				guarded := outerLocationRegexGuard(rule, loc, serverGuard)

				for matchRuleIdx, r := range matchRulesToEmit(rule.MatchRules) {
					add(buildMatchPredicateMaps(serverID, pathRuleIdx, matchRuleIdx, r.Match, guarded)...)
				}
			}
		}
	}

	return result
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
	// There will only be one rule.MatchRules, since if there are multiple, createMatchLocationsForRule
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
			// that selects a per-backend internal location. The rewrite restarts location lookup before
			// location-phase policies run, so they go on the per-backend locations.
			rewrite := inferenceSplitClientsRewrite(r.BackendGroup.Name())
			for i := range extLocations {
				extLocations[i].Rewrites = append(extLocations[i].Rewrites, rewrite)
				extLocations[i] = setHopLocation(extLocations[i], rule, generator)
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
			)
		} else {
			// Single inference backend: the external location does everything.
			b := r.BackendGroup.Backends[0]
			for i := range extLocations {
				extLocations[i].Includes = createIncludesFromPolicyGenerateResult(
					generator.GenerateForLocation(rule.Policies, extLocations[i]),
				)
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
// backend group, each with its own inference_epp config and proxy_pass.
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
) []http.Location {
	bgName := r.BackendGroup.Name()
	for backendIdx, b := range r.BackendGroup.Backends {
		intLoc := http.Location{
			Path:              createInternalInferenceBackendPath(bgName, backendIdx),
			Type:              http.InternalLocationType,
			RestoreRequestURI: true,
		}
		intLoc.Includes = createIncludesFromPolicyGenerateResult(generator.GenerateForLocation(rule.Policies, intLoc))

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

// needsMatchLocations reports whether a PathRule needs nested predicate locations to select a MatchRule.
func needsMatchLocations(rule dataplane.PathRule) bool {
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
	// 4. A path rule that needs matching adds an internal holder location for each exact path.
	// 5. For inference backends, a match rule with multiple backends adds one internal location per backend.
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

		matches := needsMatchLocations(rule)

		// Check if we need an additional external location for non-slashed prefix paths
		if isNonSlashedPrefixPath(rule.PathType, rule.Path) {
			maxLocs++ // Additional external location for exact match
			if matches {
				maxLocs++ // Internal holder location for the exact match
			}
		}

		if matches && rule.PathType == dataplane.PathTypeExact {
			maxLocs++ // Internal holder location for the exact path
		}

		if !rule.HasInferenceBackends {
			continue
		}

		for _, matchRule := range rule.MatchRules {
			if numBackends := len(matchRule.BackendGroup.Backends); numBackends > 1 {
				maxLocs += numBackends // EPP and proxy pass share one location per backend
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
) []http.Location {
	extLocations := make([]http.Location, 0, 2)
	locType := getLocationTypeForPathRule(rule)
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

func getLocationTypeForPathRule(rule dataplane.PathRule) http.LocationType {
	if needsMatchLocations(rule) {
		return http.ExternalLocationType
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

// getLocationTypeForMatchRule returns the type of the nested predicate location of a MatchRule.
func getLocationTypeForMatchRule(r dataplane.MatchRule) http.LocationType {
	if r.Filters.RequestRedirect != nil {
		return http.HTTPRedirectLocationType
	}

	if r.Filters.CORSFilter != nil {
		return http.CORSLocationType
	}

	return http.ExternalLocationType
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

	location = updateLocationMirrorRoute(location, pathRule.Path)
	if grpc && location.RestoreRequestURI {
		// grpc_pass cannot set the upstream URI, so restore the original request URI with a rewrite.
		location.Rewrites = append(location.Rewrites, grpcRestoreURIRewrite)
	}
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

// extractExternalAuthInternalLocations extracts unique internal auth_request locations from a list of locations.
func extractExternalAuthInternalLocations(locations []http.Location) []http.Location {
	seen := make(map[string]struct{})
	var result []http.Location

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
		proxyPass := generateProtocolString(ar.ProxySSLVerify, false) + "://" + ar.UpstreamName
		if ar.PathPrefix != "" {
			proxyPass += ar.PathPrefix
		}

		headers := []http.Header{
			{Name: "Host", Value: "$gw_api_compliant_host"},
			{Name: extAuthPathHeader, Value: extAuthPathValue},
			{Name: extAuthMethodHeader, Value: extAuthMethodValue},
			{Name: extAuthAuthorizationHeader, Value: extAuthAuthorizationValue},
		}
		for _, h := range ar.AllowedRequestHeaders {
			headers = append(headers, http.Header{Name: h, Value: httpHeaderVarPrefix + headerToNginxVar(h)})
		}

		var proxyPassBody string
		if !ar.ForwardBody {
			proxyPassBody = proxyPassRequestBodyOff
		}
		authLoc := http.Location{
			Path:                    path,
			Type:                    http.AuxiliaryInternalLocationType,
			ProxyPass:               proxyPass,
			ProxySetHeaders:         headers,
			ProxySSLVerify:          ar.ProxySSLVerify,
			ProxyPassRequestBody:    proxyPassBody,
			ProxyPassRequestHeaders: proxyPassRequestHeadersOff,
		}
		result = append(result, authLoc)
	}
	return result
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

// updateLocationMirrorRoute marks a mirror target location as internal and restores the original request URI.
func updateLocationMirrorRoute(location http.Location, path string) http.Location {
	if strings.HasPrefix(path, http.InternalMirrorRoutePathPrefix) {
		location.Type = http.InternalLocationType
		location.DisableProxyCache = true
		location.RestoreRequestURI = true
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
	if rewrite != nil && rewrite.MainRewrite != "" {
		// The main rewrite must run against the original request URI.
		if location.RestoreRequestURI {
			location.Rewrites = append(location.Rewrites, requestURIRewrite)
		}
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
		if location.RestoreRequestURI && rewrites.InternalRewrite != "" {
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
		uriRestoreFor(location),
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
		rewrites.InternalRewrite = requestURIRewrite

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

func isPathOnlyMatch(match dataplane.Match) bool {
	return match.Method == nil && len(match.Headers) == 0 && len(match.QueryParams) == 0
}

// uriRestoreFor returns whether the location restores the original request URI.
func uriRestoreFor(location http.Location) uriRestore {
	if location.RestoreRequestURI {
		return uriRestoreOn
	}

	return uriRestoreOff
}

func createProxyPass(
	backendGroup dataplane.BackendGroup,
	filter *dataplane.HTTPURLRewriteFilter,
	protocol string,
	grpc bool,
	inferenceBackend bool,
	restore uriRestore,
) string {
	var requestURI string
	// Only append $request_uri where an internal redirect changed the URI; otherwise nginx's processed URI
	// is correct and works with SSI (server-side includes).
	if !grpc && restore == uriRestoreOn {
		if filter == nil || filter.Path == nil {
			requestURI = "$request_uri"
		}
	}

	backendName := backendGroupName(backendGroup)

	if inferenceBackend && !strings.Contains(backendName, invalidBackendRef) {
		return "http://$inference_endpoint" + requestURI
	}

	if backendGroupNeedsSplit(backendGroup) {
		return protocol + "://$" + convertStringToSafeVariableName(backendName) + requestURI
	}

	return protocol + "://" + backendName + requestURI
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

// createOIDCLocations creates redirect, logout, and front-channel logout locations for all OIDC providers.
// A location is only created for path-only URIs (starting with /). A location is skipped if an exact-match
// route already occupies the same path or if the location has already been generated. These OIDC
// locations use exact nginx matches, so they safely take precedence over any prefix route.
func createOIDCLocations(pathRules []dataplane.PathRule) []http.Location {
	existingExact := existingExactPathSet(pathRules)

	var locs []http.Location
	seenPaths := make(map[string]struct{})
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
			if _, exists := existingExact[path]; !exists {
				if _, seen := seenPaths[path]; !seen {
					seenPaths[path] = struct{}{}
					locs = append(locs, createOIDCCallbackLocation(provider, path))
				}
			}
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
