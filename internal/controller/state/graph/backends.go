package graph

import (
	"fmt"
	"slices"
	"strings"

	"github.com/go-logr/logr"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"sigs.k8s.io/controller-runtime/pkg/client"
	apiv1 "sigs.k8s.io/gateway-api/apis/v1"
	apisx "sigs.k8s.io/gateway-api/apisx/v1alpha1"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/conditions"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph/shared/secrets"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/resolver"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/validation"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/kinds"
)

// MaxBackendAncestors is the number of ancestors a Backend status can hold, from the CRD's MaxItems.
// It is exported because the status setter enforces it across all controllers' ancestors together.
const MaxBackendAncestors = 32

// BackendTLSConfig holds the TLS configuration extracted from an XBackend's spec.tls field.
// It is set when the Backend's TLS mode is ServerOnly or ClientAndServer and the TLS config is valid.
type BackendTLSConfig struct {
	// CaCertRef is the resolved ConfigMap or Secret that contains the CA certificate for server verification.
	// Empty when WellKnownCACerts is set.
	CaCertRef types.NamespacedName
	// ClientCertRef is the resolved Secret that contains the client certificate (ClientAndServer only).
	ClientCertRef types.NamespacedName
	// Hostname is the SNI hostname used for server certificate verification.
	Hostname string
	// WellKnownCACerts indicates that the system trust store should be used instead of CaCertRef.
	WellKnownCACerts bool
}

// BackendAncestor represents a Gateway ancestor of a Backend.
type BackendAncestor struct {
	NsName types.NamespacedName
}

// A ReferencedBackend represents a Backend referenced by a Route and the Gateways it belongs to.
// Invalid Backends, and references to Backends that do not exist, are recorded with Valid=false so
// the Graph can report them.
type ReferencedBackend struct {
	// Source is the referenced Backend, or nil when it does not exist in the cluster.
	Source *apisx.XBackend
	// TLS holds the TLS configuration for the Backend, or nil when TLS mode is None or absent.
	TLS *BackendTLSConfig
	// PodSelector holds spec.endpointSelector.matchLabels, or nil when the backend selects no pods.
	PodSelector map[string]string
	// SessionPersistenceConfig is the processed session persistence configuration from the Backend spec
	SessionPersistenceConfig *SessionPersistenceConfig
	// Gateways are the Gateways this Backend is attached to through a Route, deduplicated, ordered by
	// creation time, and capped at MaxBackendAncestors (the limit of the Backend status).
	Gateways []BackendAncestor
	// Conditions are reported on the Backend for all Gateway ancestors; nil when the Backend does not exist.
	Conditions []conditions.Condition
	// Routes are the Routes that reference this ReferencedBackend.
	Routes []*L7Route
	// Valid indicates whether NGF can route traffic to this Backend.
	Valid bool
}

// buildReferencedBackends builds a map of Backends that are referenced by L7 Routes
// per Gateway that we process.
func buildReferencedBackends(
	routes map[RouteKey]*L7Route,
	gws map[types.NamespacedName]*Gateway,
	backends map[types.NamespacedName]*apisx.XBackend,
	listenerSets map[types.NamespacedName]*ListenerSet,
	resourceResolver resolver.Resolver,
	validator validation.HTTPFieldsValidator,
	logger logr.Logger,
) map[types.NamespacedName]*ReferencedBackend {
	referencedBackends := make(map[types.NamespacedName]*ReferencedBackend, len(backends))

	for _, gw := range gws {
		if gw == nil {
			continue
		}

		processBackendsForGateway(routes, gw, referencedBackends, backends, listenerSets)
	}

	if len(referencedBackends) == 0 {
		return nil
	}

	finalizeReferencedBackends(gws, referencedBackends, resourceResolver, validator, logger)

	return referencedBackends
}

// finalizeReferencedBackends turns the Gateways collected per Backend into the list of ancestors NGF
// reports in the Backend status, and sets the conditions that go with them.
func finalizeReferencedBackends(
	gws map[types.NamespacedName]*Gateway,
	referencedBackends map[types.NamespacedName]*ReferencedBackend,
	resourceResolver resolver.Resolver,
	validator validation.HTTPFieldsValidator,
	logger logr.Logger,
) {
	for nsname, refBackend := range referencedBackends {
		refBackend.Gateways = uniqueGatewayAncestors(refBackend.Gateways, gws, nsname, logger)

		valid := refBackend.PodSelector != nil && len(unsupportedBackendFields(refBackend.Source)) == 0
		if valid {
			tlsCfg, errMsg := validateBackendTLS(refBackend.Source, resourceResolver)
			if errMsg != "" {
				valid = false
				refBackend.Conditions = []conditions.Condition{conditions.NewBackendNotAccepted(errMsg)}
			}
			refBackend.TLS = tlsCfg
		}

		var spInvalidMsg string
		if valid && refBackend.Source != nil && refBackend.Source.Spec.SessionPersistence != nil {
			spConfig, invalidMsg := processBackendSessionPersistence(
				nsname,
				refBackend.Source.Spec.SessionPersistence,
				validator,
			)
			refBackend.SessionPersistenceConfig = spConfig
			spInvalidMsg = invalidMsg
		}

		refBackend.Valid = valid

		if refBackend.Conditions == nil {
			refBackend.Conditions = backendConditions(refBackend)
		}
		if spInvalidMsg != "" {
			refBackend.Valid = false
			refBackend.Conditions = conditions.DeduplicateConditions(append(
				refBackend.Conditions,
				conditions.NewBackendNotAccepted(spInvalidMsg),
			))
		}
	}
}

// getBackendSessionPersistenceKey returns a unique key for a Backend's session persistence
// configuration, used as the upstream name suffix and sticky-cookie name fallback.
// The "backend" suffix distinguishes it from route-rule-level SP upstream names.
func getBackendSessionPersistenceKey(backendNsName types.NamespacedName) string {
	return fmt.Sprintf("%s_%s_backend", backendNsName.Name, backendNsName.Namespace)
}

// processBackendSessionPersistence validates and converts the Backend's session persistence spec
// into an internal SessionPersistenceConfig.
func processBackendSessionPersistence(
	backendNsName types.NamespacedName,
	sp *apiv1.SessionPersistence,
	validator validation.HTTPFieldsValidator,
) (*SessionPersistenceConfig, string) {
	spPath := field.NewPath("spec").Child("sessionPersistence")
	spConfig, errors := processSessionPersistenceConfig(sp, spPath, validator)

	if len(errors.warn) > 0 {
		return nil, fmt.Sprintf(
			"spec.sessionPersistence is invalid; the Backend cannot accept traffic: %s",
			errors.warn[:len(errors.warn)-1].ToAggregate().Error(),
		)
	}

	if !spConfig.Valid {
		return nil, ""
	}

	spKey := getBackendSessionPersistenceKey(backendNsName)
	spConfig.Idx = spKey
	if spConfig.Name == "" {
		spConfig.Name = fmt.Sprintf("sp_%s", spKey)
	}

	return spConfig, ""
}

// uniqueGatewayAncestors deduplicates the Gateways referencing a Backend and orders them by creation
// time for a stable status. Gateways beyond MaxBackendAncestors are dropped and logged; the status setter
// also leaves room for other controllers' ancestors, using the freshly fetched Backend.
func uniqueGatewayAncestors(
	gateways []BackendAncestor,
	gws map[types.NamespacedName]*Gateway,
	backendNsName types.NamespacedName,
	logger logr.Logger,
) []BackendAncestor {
	seen := make(map[types.NamespacedName]struct{}, len(gateways))
	unique := make([]types.NamespacedName, 0, len(gateways))

	for _, entry := range gateways {
		if _, ok := seen[entry.NsName]; !ok {
			seen[entry.NsName] = struct{}{}
			unique = append(unique, entry.NsName)
		}
	}

	sortGatewaysByCreationTime(unique, gws)

	if len(unique) > MaxBackendAncestors {
		for _, gwNsName := range unique[MaxBackendAncestors:] {
			logger.Info(
				"XBackend ancestor limit reached",
				"xbackend", backendNsName.String(),
				"ancestor", gwNsName.String(),
			)
		}
		unique = unique[:MaxBackendAncestors]
	}

	result := make([]BackendAncestor, len(unique))
	for i, name := range unique {
		result[i] = BackendAncestor{NsName: name}
	}

	return result
}

// backendConditions returns the conditions NGF reports on the Backend for every Gateway using it. An
// Backend that doesn't exist has no status to report.
func backendConditions(refBackend *ReferencedBackend) []conditions.Condition {
	if refBackend.Valid {
		return []conditions.Condition{conditions.NewBackendAccepted()}
	}

	if refBackend.Source == nil {
		return nil
	}

	return []conditions.Condition{
		conditions.NewBackendNotAccepted(backendNotAcceptedMessage(refBackend)),
	}
}

// backendNotAcceptedMessage describes why NGF cannot route traffic to the Backend.
func backendNotAcceptedMessage(refBackend *ReferencedBackend) string {
	backend := refBackend.Source

	if backend.Spec.Type != apisx.BackendTypeEndpointSelector {
		return fmt.Sprintf(
			"The %q Backend type is not supported; only the EndpointSelector type is supported",
			backend.Spec.Type,
		)
	}

	if fields := unsupportedBackendFields(backend); len(fields) > 0 {
		return fmt.Sprintf("The Backend sets fields that are not supported: %s", strings.Join(fields, ", "))
	}

	return "The Backend does not select any pods; spec.endpointSelector.matchLabels must not be empty"
}

// supportedBackendProtocols holds the protocol values that NGF supports for the Backend resource.
// Backend resource API: https://gateway-api.sigs.k8s.io/reference/api-spec/main/specx/#xbackend
var supportedBackendProtocols = map[apisx.BackendProtocol]struct{}{
	apisx.BackendProtocolGRPC: {},
	apisx.BackendProtocolHTTP: {},
}

// unsupportedBackendFields returns the spec fields set on the Backend that are not supported yet.
// Accepting such a Backend would silently ignore them, for example sending plaintext when TLS is requested.
func unsupportedBackendFields(backend *apisx.XBackend) []string {
	var fields []string

	if backend.Spec.Protocol != nil {
		if _, ok := supportedBackendProtocols[*backend.Spec.Protocol]; !ok {
			fields = append(fields, "spec.protocol")
		}
	}

	if sp := backend.Spec.SessionPersistence; sp != nil &&
		sp.Type != nil && *sp.Type != apiv1.CookieBasedSessionPersistence {
		fields = append(fields, "spec.sessionPersistence")
	}

	return fields
}

// validateBackendTLS validates the TLS configuration of a Backend and returns the resolved config
// and an error message. When the Backend has no TLS or mode is None, both return values are zero/nil.
// When TLS is configured and valid, the BackendTLSConfig is returned with an empty error message.
// When TLS is configured but invalid, a non-empty error message is returned.
func validateBackendTLS(
	backend *apisx.XBackend,
	resourceResolver resolver.Resolver,
) (*BackendTLSConfig, string) {
	if backend.Spec.TLS == nil || backend.Spec.TLS.Mode == apisx.BackendTLSModeNone {
		return nil, ""
	}

	tls := backend.Spec.TLS

	if tls.Validation == nil {
		return nil, "spec.tls.validation must be set when TLS mode is ServerOnly or ClientAndServer"
	}

	hostname := string(tls.Validation.Hostname)
	if err := validateHostname(hostname); err != nil {
		path := field.NewPath("spec", "tls", "validation", "hostname")
		valErr := field.Invalid(path, tls.Validation.Hostname, err.Error())
		return nil, fmt.Sprintf("Invalid Backend TLS hostname: %s", valErr.Error())
	}

	cfg := &BackendTLSConfig{
		Hostname: hostname,
	}

	if errMsg := validateBackendCACerts(tls.Validation, backend.Namespace, resourceResolver, cfg); errMsg != "" {
		return nil, errMsg
	}

	if errMsg := validateBackendClientCert(tls, backend.Namespace, resourceResolver, cfg); errMsg != "" {
		return nil, errMsg
	}

	return cfg, ""
}

// validateBackendCACerts validates the CA certificate configuration and populates cfg accordingly.
func validateBackendCACerts(
	policyValidation *apiv1.BackendTLSPolicyValidation,
	namespace string,
	resourceResolver resolver.Resolver,
	cfg *BackendTLSConfig,
) string {
	caCertRefs := policyValidation.CACertificateRefs
	wellKnownCerts := policyValidation.WellKnownCACertificates

	switch {
	case len(caCertRefs) > 0:
		return validateCACertificateRefs(caCertRefs, namespace, resourceResolver, cfg)

	case wellKnownCerts != nil:
		if *wellKnownCerts != apiv1.WellKnownCACertificatesSystem {
			path := field.NewPath("spec", "tls", "validation", "wellKnownCACertificates")
			valErr := field.NotSupported(
				path,
				*wellKnownCerts,
				[]string{string(apiv1.WellKnownCACertificatesSystem)},
			)
			return fmt.Sprintf("Invalid Backend TLS config: %s", valErr.Error())
		}
		cfg.WellKnownCACerts = true

	default:
		return "spec.tls.validation: Either CACertificateRefs or WellKnownCACertificates must be specified"
	}

	return ""
}

// validateCACertificateRefs validates the CA certificate references and populates cfg.CaCertRef.
func validateCACertificateRefs(
	caCertRefs []apiv1.LocalObjectReference,
	namespace string,
	resourceResolver resolver.Resolver,
	cfg *BackendTLSConfig,
) string {
	if len(caCertRefs) != 1 {
		path := field.NewPath("spec", "tls", "validation", "caCertificateRefs")
		valErr := field.TooMany(path, len(caCertRefs), 1)
		return fmt.Sprintf("Invalid Backend TLS config: %s", valErr.Error())
	}

	certRef := caCertRefs[0]
	allowedKinds := []apiv1.Kind{"ConfigMap", "Secret"}
	if !slices.Contains(allowedKinds, certRef.Kind) {
		path := field.NewPath("spec", "tls", "validation", "caCertificateRefs[0]", "kind")
		valErr := field.NotSupported(path, certRef.Kind, allowedKinds)
		return fmt.Sprintf("Invalid Backend TLS config: %s", valErr.Error())
	}
	if certRef.Group != "" && certRef.Group != "core" {
		path := field.NewPath("spec", "tls", "validation", "caCertificateRefs[0]", "group")
		valErr := field.NotSupported(path, certRef.Group, []string{"", "core"})
		return fmt.Sprintf("Invalid Backend TLS config: %s", valErr.Error())
	}

	nsName := types.NamespacedName{
		Namespace: namespace,
		Name:      string(certRef.Name),
	}

	var resolveOpts []resolver.ResolveOption
	if certRef.Kind == "Secret" {
		resolveOpts = append(resolveOpts, resolver.WithExpectedSecretKey(secrets.CAKey))
	}

	if err := resourceResolver.Resolve(resolver.ResourceType(certRef.Kind), nsName, resolveOpts...); err != nil {
		path := field.NewPath("spec", "tls", "validation", "caCertificateRefs[0]")
		valErr := field.Invalid(path, certRef, err.Error())
		return fmt.Sprintf("Invalid Backend TLS CA certificate: %s", valErr.Error())
	}

	cfg.CaCertRef = nsName

	return ""
}

// validateBackendClientCert validates the client certificate reference for ClientAndServer mode.
func validateBackendClientCert(
	tls *apisx.BackendTLS,
	namespace string,
	resourceResolver resolver.Resolver,
	cfg *BackendTLSConfig,
) string {
	if tls.Mode != apisx.BackendTLSModeClientAndServer {
		return ""
	}

	if tls.ClientCertificateRef == nil {
		return "spec.tls.clientCertificateRef must be set when TLS mode is ClientAndServer"
	}

	clientCertRef := tls.ClientCertificateRef
	if clientCertRef.Kind != nil && *clientCertRef.Kind != "Secret" {
		path := field.NewPath("spec", "tls", "clientCertificateRef", "kind")
		valErr := field.NotSupported(path, *clientCertRef.Kind, []string{"Secret"})
		return fmt.Sprintf("Invalid Backend TLS client certificate: %s", valErr.Error())
	}
	if clientCertRef.Group != nil && *clientCertRef.Group != "" && *clientCertRef.Group != "core" {
		path := field.NewPath("spec", "tls", "clientCertificateRef", "group")
		valErr := field.NotSupported(path, *clientCertRef.Group, []string{"", "core"})
		return fmt.Sprintf("Invalid Backend TLS client certificate: %s", valErr.Error())
	}
	if clientCertRef.Namespace != nil && string(*clientCertRef.Namespace) != namespace {
		path := field.NewPath("spec", "tls", "clientCertificateRef", "namespace")
		valErr := field.Invalid(path, *clientCertRef.Namespace, "cross-namespace secret references are not supported")
		return fmt.Sprintf("Invalid Backend TLS client certificate: %s", valErr.Error())
	}

	clientNsName := types.NamespacedName{
		Namespace: namespace,
		Name:      string(clientCertRef.Name),
	}

	if err := resourceResolver.Resolve(resolver.ResourceTypeSecret, clientNsName); err != nil {
		path := field.NewPath("spec", "tls", "clientCertificateRef")
		valErr := field.Invalid(path, clientCertRef, err.Error())
		return fmt.Sprintf("Invalid Backend TLS client certificate: %s", valErr.Error())
	}

	cfg.ClientCertRef = clientNsName

	return ""
}

// processBackendsForGateway processes all Backends that belong to the given gateway.
func processBackendsForGateway(
	routes map[RouteKey]*L7Route,
	gw *Gateway,
	referencedBackends map[types.NamespacedName]*ReferencedBackend,
	backends map[types.NamespacedName]*apisx.XBackend,
	listenerSets map[types.NamespacedName]*ListenerSet,
) {
	gwKey := client.ObjectKeyFromObject(gw.Source)

	for _, route := range routes {
		// Invalid routes generate no upstreams, so their Backends get no status or endpoints.
		if !route.Valid || !routeBelongsToGateway(route.ParentRefs, gwKey, listenerSets) {
			continue
		}

		for _, rule := range route.Spec.Rules {
			// Like invalid routes, rules with invalid matches or filters generate no upstreams.
			if !rule.ValidMatches || !rule.Filters.Valid {
				continue
			}

			processRuleBackendRefs(rule, route, gwKey, referencedBackends, backends)
		}
	}
}

// processRuleBackendRefs registers each XBackend-typed ref in the rule against the given gateway.
func processRuleBackendRefs(
	rule RouteRule,
	route *L7Route,
	gwKey types.NamespacedName,
	referencedBackends map[types.NamespacedName]*ReferencedBackend,
	backends map[types.NamespacedName]*apisx.XBackend,
) {
	routeNs := route.Source.GetNamespace()
	for _, ref := range rule.RouteBackendRefs {
		if !refIsBackend(ref.BackendRef) {
			continue
		}

		backendName := backendNsNameFromRef(ref.BackendRef, routeNs)

		// A Route can only reference a Backend in its own namespace; validateRouteBackendRef rejects
		// other references, so they must not affect the status or endpoints of that Backend.
		if backendName.Namespace != routeNs {
			continue
		}

		if _, referenced := referencedBackends[backendName]; !referenced {
			referencedBackends[backendName] = &ReferencedBackend{
				Gateways: make([]BackendAncestor, 0),
				Routes:   make([]*L7Route, 0),
			}
		}

		if backend, exists := backends[backendName]; exists {
			refBackend := referencedBackends[backendName]
			if refBackend.Source == nil {
				refBackend.Source = backend
				refBackend.PodSelector = backendPodSelector(backend)
			}
			refBackend.Gateways = append(refBackend.Gateways, BackendAncestor{NsName: gwKey})
			refBackend.Routes = append(refBackend.Routes, route)
		}
	}
}

// refIsBackend returns true if the backendRef points at a Backend. A missing or empty group is the
// core group, which never selects a Backend.
func refIsBackend(ref apiv1.BackendRef) bool {
	if ref.Kind == nil || *ref.Kind != kinds.Backend {
		return false
	}

	return ref.Group != nil && string(*ref.Group) == apisx.GroupName
}

// backendNsNameFromRef returns the nsname of the Backend that the backendRef points at. Like every
// other backendRef, a reference without a namespace means the Backend in the Route's own namespace.
func backendNsNameFromRef(ref apiv1.BackendRef, routeNs string) types.NamespacedName {
	namespace := routeNs
	if ref.Namespace != nil {
		namespace = string(*ref.Namespace)
	}

	return types.NamespacedName{
		Name:      string(ref.Name),
		Namespace: namespace,
	}
}

// backendPodSelector returns the labels that select the pods of the Backend, or nil if it selects
// none. An empty selector is treated as selecting nothing, not every pod in the namespace.
func backendPodSelector(backend *apisx.XBackend) map[string]string {
	if backend.Spec.Type != apisx.BackendTypeEndpointSelector || backend.Spec.EndpointSelector == nil {
		return nil
	}

	matchLabels := backend.Spec.EndpointSelector.MatchLabels
	if len(matchLabels) == 0 {
		return nil
	}

	selector := make(map[string]string, len(matchLabels))
	for key, value := range matchLabels {
		selector[string(key)] = string(value)
	}

	return selector
}

// matchesPod returns true if the Backend is valid, and the pod is in the Backend's namespace and carries
// all of its selector labels. A Backend selects pods in its own namespace only.
func (r *ReferencedBackend) matchesPod(pod *v1.Pod) bool {
	if !r.Valid || r.Source == nil || r.PodSelector == nil || pod.Namespace != r.Source.GetNamespace() {
		return false
	}

	return labels.SelectorFromSet(r.PodSelector).Matches(labels.Set(pod.Labels))
}

// backendIsReferenced returns true if the Graph references the Backend with the given nsname.
func (g *Graph) backendIsReferenced(nsname types.NamespacedName) bool {
	_, exists := g.ReferencedBackends[nsname]
	return exists
}

// podIsReferenced returns true if a referenced Backend selects, or last selected, the pod.
func (g *Graph) podIsReferenced(nsname types.NamespacedName, pod *v1.Pod) bool {
	for _, refBackend := range g.ReferencedBackends {
		if refBackend.matchesPod(pod) {
			return true
		}
	}

	// A pod carrying no labels (how NGF receives a deletion) or whose labels no longer match cannot be
	// matched by the selector. The ownership recorded while resolving endpoints covers both cases.
	if g.PodOwnership == nil {
		return false
	}

	for _, backendNsName := range g.PodOwnership.Owners(nsname) {
		if _, exists := g.ReferencedBackends[backendNsName]; exists {
			return true
		}
	}

	return false
}

// prunePodOwnership drops ownership records for Backends that are no longer referenced, bounding the
// tracker's growth. Like EndpointSlice pruning, it is hygiene only; podIsReferenced re-checks the owner.
func prunePodOwnership(
	podOwnership *resolver.PodOwnership,
	referencedBackends map[types.NamespacedName]*ReferencedBackend,
) {
	if podOwnership == nil {
		return
	}

	keep := make(map[types.NamespacedName]struct{}, len(referencedBackends))
	for backendNsName := range referencedBackends {
		keep[backendNsName] = struct{}{}
	}

	podOwnership.Prune(keep)
}
