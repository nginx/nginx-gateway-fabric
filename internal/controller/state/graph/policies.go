package graph

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	v1 "sigs.k8s.io/gateway-api/apis/v1"

	ngfAPIv1alpha1 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	wafv1 "github.com/nginx/nginx-gateway-fabric/v2/apis/waf/v1"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/ngfsort"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/conditions"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph/shared/secrets"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/validation"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/kinds"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/waf/fetch"
	s3fetch "github.com/nginx/nginx-gateway-fabric/v2/internal/framework/waf/fetch/s3"
)

// Policy represents an NGF Policy.
type Policy struct {
	// Source is the corresponding Policy resource.
	Source policies.Policy
	// InvalidForGateways is a map of Gateways for which this Policy is invalid for. Certain NginxProxy
	// configurations may result in a policy not being valid for some Gateways, but not others.
	// This includes gateways that cannot accept the policy due to ancestor status limits.
	InvalidForGateways map[types.NamespacedName]struct{}
	// WAFState holds WAF-specific state for this policy. Only populated for WAFPolicy resources.
	WAFState *PolicyWAFState
	// PayloadProcessorState holds resolved ExtProcess state for this policy.
	// Only populated for PayloadProcessor resources.
	PayloadProcessorState *PolicyPayloadProcessorState
	// EffectiveAllows holds the CIDR intersection results for this Allow AccessPolicy,
	// one entry per (route, gateway) pair.
	EffectiveAllows []GatewayEffectiveAllow
	// Ancestors is a list of ancestor objects of the Policy. Used in status.
	Ancestors []PolicyAncestor
	// TargetRefs are the resources that the Policy targets.
	TargetRefs []PolicyTargetRef
	// Conditions holds the conditions for the Policy.
	// These conditions apply to the entire Policy.
	// The conditions in the Ancestor apply only to the Policy in regard to the Ancestor.
	Conditions []conditions.Condition
	// Valid indicates whether the Policy is valid.
	Valid bool
}

// GatewayEffectiveAllow records the CIDR intersection of a route-level Allow AccessPolicy
// with a specific parent gateway's Allow policies.
type GatewayEffectiveAllow struct {
	// Route is the targeted route.
	Route types.NamespacedName
	// Gateway is the parent gateway whose Allow range was used as the boundary.
	Gateway types.NamespacedName
	// Addresses are the effective allow addresses after intersection. Empty means deny-all.
	Addresses []string
}

// PolicyWAFState holds WAF-specific state for a Policy.
// This is only populated for WAFPolicy resources.
type PolicyWAFState struct {
	// Bundles contains the fetched WAF bundle data for this policy.
	// This allows each gateway to receive only the bundles for policies that target it.
	Bundles map[WAFBundleKey]*WAFBundleData
	// ResolvedAuth contains the resolved authentication credentials for WAF bundle fetching.
	// Stored so that the WAF polling manager can re-use them without re-resolving secrets.
	ResolvedAuth *fetch.BundleAuth
	// ResolvedTLSCA contains the resolved TLS CA certificate data for WAF bundle fetching.
	ResolvedTLSCA []byte
	// BundlePending is true when the policy's bundle has never been successfully fetched
	// (cold-miss on startup or after all retries are exhausted with no previous bundle).
	// The Gateway config push is withheld until this is resolved to maintain fail-closed posture.
	BundlePending bool
}

// PolicyAncestor represents an ancestor of a Policy.
type PolicyAncestor struct {
	// Ancestor is the ancestor object.
	Ancestor v1.ParentReference
	// Conditions contains the list of conditions of the Policy in relation to the ancestor.
	Conditions []conditions.Condition
}

// PolicyTargetRef represents the object that the Policy is targeting.
type PolicyTargetRef struct {
	SectionName *v1.SectionName
	Nsname      types.NamespacedName
	Kind        v1.Kind
	Group       v1.Group
}

// PolicyKey is a unique identifier for an NGF Policy.
type PolicyKey struct {
	// Nsname is the NamespacedName of the Policy.
	NsName types.NamespacedName
	// GVK is the GroupVersionKind of the Policy.
	GVK schema.GroupVersionKind
}

// WAFBundleKey uniquely identifies a WAF bundle on disk.
// Format: "<namespace>_<policyName>" for policy bundles, or "<namespace>_<policyName>_log_<urlHash>" for log bundles,
// where urlHash is a truncated SHA-256 hex digest of the log source URL.
type WAFBundleKey string

var policyDeterminingCondition = map[string]func() conditions.Condition{
	kinds.AccessPolicy:         conditions.NewAccessPolicyAffected,
	kinds.ObservabilityPolicy:  conditions.NewObservabilityPolicyAffected,
	kinds.ClientSettingsPolicy: conditions.NewClientSettingsPolicyAffected,
	kinds.SnippetsPolicy:       conditions.NewSnippetsPolicyAffected,
	kinds.ProxySettingsPolicy:  conditions.NewProxySettingsPolicyAffected,
	kinds.RateLimitPolicy:      conditions.NewRateLimitPolicyAffected,
	kinds.WAFPolicy:            conditions.NewWAFPolicyAffected,
	kinds.PayloadProcessor:     conditions.NewPayloadProcessorPolicyAffected,
}

// PolicyBundleKey returns the WAFBundleKey for a WAFPolicy's main policy bundle.
// The key is derived from the upstream source identity (URL, policy name/ID, namespace)
// rather than the Kubernetes resource identity. This ensures that two WAFPolicies in
// different K8s namespaces that reference the same upstream policy will share the same
// bundle file on disk, avoiding "Duplicate policy name found" errors from NAP.
//
// For N1C: key = "<urlHash>_<identifierHash>"
// For NIM: key = "<urlHash>_<identifierHash>"
// For HTTP: key = "<urlHash>".
func PolicyBundleKey(wafSpec ngfAPIv1alpha1.WAFPolicySpec) WAFBundleKey {
	if wafSpec.PolicySource == nil {
		return ""
	}

	switch {
	case wafSpec.PolicySource.N1CSource != nil:
		policyIdentifier := ""
		if wafSpec.PolicySource.N1CSource.PolicyObjectID != nil {
			policyIdentifier = *wafSpec.PolicySource.N1CSource.PolicyObjectID
		} else if wafSpec.PolicySource.N1CSource.PolicyName != nil {
			policyIdentifier = *wafSpec.PolicySource.N1CSource.PolicyName
		}
		return WAFBundleKey(fmt.Sprintf(
			"%s_%s",
			helpers.URLHash(wafSpec.PolicySource.N1CSource.URL),
			helpers.URLHash(
				fmt.Sprintf(
					"%s/%s",
					wafSpec.PolicySource.N1CSource.Namespace,
					policyIdentifier,
				),
			),
		))
	case wafSpec.PolicySource.NIMSource != nil:
		policyIdentifier := ""
		if wafSpec.PolicySource.NIMSource.PolicyUID != nil {
			policyIdentifier = *wafSpec.PolicySource.NIMSource.PolicyUID
		} else if wafSpec.PolicySource.NIMSource.PolicyName != nil {
			policyIdentifier = *wafSpec.PolicySource.NIMSource.PolicyName
		}
		return WAFBundleKey(fmt.Sprintf(
			"%s_%s",
			helpers.URLHash(wafSpec.PolicySource.NIMSource.URL),
			helpers.URLHash(policyIdentifier),
		))
	case wafSpec.PolicySource.HTTPSource != nil:
		return WAFBundleKey(helpers.URLHash(wafSpec.PolicySource.HTTPSource.URL))
	}
	return ""
}

// LogBundleKey returns the WAFBundleKey for a SecurityLog entry's bundle.
// The key for NIM is formatted as "log_<nimUrlHash>_<profileHash>".
// The key for N1C is formatted as "log_<n1cUrlHash>_<identifierHash>".
// The key for HTTP is formatted as "log_<httpUrlHash>".
func LogBundleKey(logSource *ngfAPIv1alpha1.LogSource) WAFBundleKey {
	if logSource == nil {
		return ""
	}
	if logSource.NIMSource != nil && logSource.NIMSource.URL != "" {
		return WAFBundleKey(
			fmt.Sprintf(
				"log_%s_%s",
				helpers.URLHash(logSource.NIMSource.URL),
				helpers.URLHash(logSource.NIMSource.ProfileName),
			),
		)
	}

	if logSource.N1CSource != nil {
		profileIdentifier := ""
		if logSource.N1CSource.ProfileObjectID != nil {
			profileIdentifier = *logSource.N1CSource.ProfileObjectID
		} else if logSource.N1CSource.ProfileName != nil {
			profileIdentifier = *logSource.N1CSource.ProfileName
		}
		return WAFBundleKey(
			fmt.Sprintf(
				"log_%s_%s",
				helpers.URLHash(logSource.N1CSource.URL),
				helpers.URLHash(
					fmt.Sprintf(
						"%s/%s",
						logSource.N1CSource.Namespace,
						profileIdentifier,
					),
				),
			),
		)
	}

	if logSource.HTTPSource == nil {
		return ""
	}
	return WAFBundleKey(
		fmt.Sprintf("log_%s", helpers.URLHash(logSource.HTTPSource.URL)),
	)
}

// LogBundleDescription returns a human-readable label for a log profile bundle source.
// Used in status condition messages to identify which bundle is being reported on.
// The switch uses boolean conditions rather than a type switch because LogSource carries
// optional pointer fields — only one of NIMSource, N1CSource, or HTTPSource will be set.
func LogBundleDescription(src *ngfAPIv1alpha1.LogSource) string {
	if src == nil {
		return "security log bundle"
	}
	switch {
	case src.NIMSource != nil:
		return fmt.Sprintf("security log bundle (profile: %s)", src.NIMSource.ProfileName)
	case src.N1CSource != nil:
		if src.N1CSource.ProfileName != nil {
			return fmt.Sprintf("security log bundle (profile: %s)", *src.N1CSource.ProfileName)
		}
		if src.N1CSource.ProfileObjectID != nil {
			return fmt.Sprintf("security log bundle (profile: %s)", *src.N1CSource.ProfileObjectID)
		}
		return "security log bundle"
	case src.HTTPSource != nil:
		return fmt.Sprintf("security log bundle (URL: %s)", src.HTTPSource.URL)
	default:
		return "security log bundle"
	}
}

// WAFBundleData contains the fetched WAF bundle content.
type WAFBundleData struct {
	Checksum string
	Data     []byte
}

// PLMRole identifies the role of a Kubernetes Secret in PLM S3 storage authentication.
type PLMRole string

const (
	// PLMRoleCredentials is the role for the Secret containing S3 access key ID and secret access key.
	PLMRoleCredentials PLMRole = "credentials"
	// PLMRoleCA is the role for the Secret containing the CA certificate for TLS verification.
	PLMRoleCA PLMRole = "ca"
	// PLMRoleClientSSL is the role for the Secret containing the client TLS certificate and key for mTLS.
	PLMRoleClientSSL PLMRole = "clientssl"
)

const (
	gatewayGroupKind     = v1.GroupName + "/" + kinds.Gateway
	hrGroupKind          = v1.GroupName + "/" + kinds.HTTPRoute
	grpcGroupKind        = v1.GroupName + "/" + kinds.GRPCRoute
	listenerSetGroupKind = v1.GroupName + "/" + kinds.ListenerSet
	serviceGroupKind     = "core" + "/" + kinds.Service
	// plmDefaultAccessKeyID is the fixed S3 access key ID configured by the SeaweedFS operator.
	plmDefaultAccessKeyID = "adminKey"
)

// attachPolicies attaches the graph's processed policies to the resources they target. It modifies the graph in place.
// extractExistingNGFGatewayAncestorsForPolicy extracts existing NGF gateway ancestors from policy status.
func extractExistingNGFGatewayAncestorsForPolicy(policy *Policy, ctlrName string) map[types.NamespacedName]struct{} {
	existingNGFGatewayAncestors := make(map[types.NamespacedName]struct{})

	for _, ancestor := range policy.Source.GetPolicyStatus().Ancestors {
		if string(ancestor.ControllerName) != ctlrName {
			continue
		}

		if ancestor.AncestorRef.Kind != nil && *ancestor.AncestorRef.Kind == v1.Kind(kinds.Gateway) &&
			ancestor.AncestorRef.Namespace != nil {
			gatewayNsName := types.NamespacedName{
				Namespace: string(*ancestor.AncestorRef.Namespace),
				Name:      string(ancestor.AncestorRef.Name),
			}
			existingNGFGatewayAncestors[gatewayNsName] = struct{}{}
		}
	}

	return existingNGFGatewayAncestors
}

// collectOrderedGatewaysForService collects gateways for a service with existing gateway prioritization.
func collectOrderedGatewaysForService(
	svc *ReferencedService,
	gateways map[types.NamespacedName]*Gateway,
	existingNGFGatewayAncestors map[types.NamespacedName]struct{},
) []types.NamespacedName {
	existingGateways := make([]types.NamespacedName, 0, len(svc.GatewayNsNames))
	newGateways := make([]types.NamespacedName, 0, len(svc.GatewayNsNames))

	for gwNsName := range svc.GatewayNsNames {
		if _, exists := existingNGFGatewayAncestors[gwNsName]; exists {
			existingGateways = append(existingGateways, gwNsName)
		} else {
			newGateways = append(newGateways, gwNsName)
		}
	}

	sortGatewaysByCreationTime(existingGateways, gateways)
	sortGatewaysByCreationTime(newGateways, gateways)

	return append(existingGateways, newGateways...)
}

func (g *Graph) attachPolicies(validator validation.PolicyValidator, ctlrName string, logger logr.Logger) {
	if len(g.Gateways) == 0 {
		return
	}

	for _, policy := range g.NGFPolicies {
		for _, ref := range policy.TargetRefs {
			switch ref.Kind {
			case kinds.Gateway:
				if ref.SectionName != nil {
					attachPolicyToListener(
						policy, ref, g.Gateways, ctlrName, logger, validator,
					)
				} else {
					attachPolicyToGateway(policy, ref, g.Gateways, g.Routes, ctlrName, logger, validator)
				}
			case kinds.ListenerSet:
				attachPolicyToListenerSet(
					policy, ref, g.Gateways, ctlrName, logger, validator,
				)
			case kinds.HTTPRoute, kinds.GRPCRoute:
				route, exists := g.Routes[routeKeyForKind(ref.Kind, ref.Nsname)]
				if !exists {
					continue
				}

				attachPolicyToRoute(policy, route, validator, ctlrName, logger)
			case kinds.Service:
				svc, exists := g.ReferencedServices[ref.Nsname]
				if !exists {
					continue
				}

				attachPolicyToService(policy, svc, g.Gateways, ctlrName, logger)
			}
		}
	}
}

// resolveEffectivePayloadProcessors computes the effective PayloadProcessor for each Route, per parent
// Gateway.
func resolveEffectivePayloadProcessors(
	gateways map[types.NamespacedName]*Gateway,
	routes map[RouteKey]*L7Route,
) {
	for _, route := range routes {
		if route.RouteType != RouteTypeHTTP {
			continue
		}
		for _, parentRef := range route.ParentRefs {
			// Only inherit for parent Gateways whose attachment succeeded
			if parentRef.Attachment == nil || !parentRef.Attachment.Attached {
				continue
			}

			gwNsName := parentRef.GatewayNsName
			gw, exists := gateways[gwNsName]
			if !exists || gw == nil {
				continue
			}

			// A PayloadProcessor attached directly to the Route wins for each Gateway it is valid
			// for; otherwise fall back to the Gateway's inherited PayloadProcessor. Selecting the
			// route policy per Gateway (rather than once for all Gateways) ensures a route policy
			// marked invalid for a specific Gateway (e.g. an ExternalName backend whose Gateway
			// lacks a DNS resolver) is not emitted for that Gateway.
			policy := firstValidPayloadProcessorForGateway(route.Policies, gwNsName)
			if policy == nil {
				policy = firstValidPayloadProcessorForGateway(gw.Policies, gwNsName)
			}
			if policy == nil {
				continue
			}

			if route.EffectivePayloadProcessors == nil {
				route.EffectivePayloadProcessors = make(map[types.NamespacedName]*Policy)
			}
			route.EffectivePayloadProcessors[gwNsName] = policy
		}
	}
}

// firstValidPayloadProcessorForGateway returns the first valid PayloadProcessor policy in the list that
// is not marked invalid for the given Gateway, or nil.
func firstValidPayloadProcessorForGateway(pols []*Policy, gwNsName types.NamespacedName) *Policy {
	for _, policy := range pols {
		if _, invalid := policy.InvalidForGateways[gwNsName]; invalid {
			continue
		}
		if policy.Valid && getPolicyKind(policy.Source) == kinds.PayloadProcessor {
			return policy
		}
	}
	return nil
}

func attachPolicyToService(
	policy *Policy,
	svc *ReferencedService,
	gws map[types.NamespacedName]*Gateway,
	ctlrName string,
	logger logr.Logger,
) {
	var attachedToAnyGateway bool

	// Extract existing NGF gateway ancestors from policy status
	existingNGFGatewayAncestors := extractExistingNGFGatewayAncestorsForPolicy(policy, ctlrName)

	// Collect and order gateways with existing gateway prioritization
	orderedGateways := collectOrderedGatewaysForService(svc, gws, existingNGFGatewayAncestors)

	for _, gwNsName := range orderedGateways {
		gw := gws[gwNsName]

		if gw == nil || gw.Source == nil {
			continue
		}

		ancestorRef := createParentReference(v1.GroupName, kinds.Gateway, client.ObjectKeyFromObject(gw.Source))
		ancestor := PolicyAncestor{
			Ancestor: ancestorRef,
		}

		if _, ok := policy.InvalidForGateways[gwNsName]; ok {
			continue
		}

		if ancestorsContainsAncestorRef(policy.Ancestors, ancestor.Ancestor) {
			// Ancestor already exists, but we should still consider this gateway as attached
			attachedToAnyGateway = true
			continue
		}

		// Check if this is an existing gateway from policy status
		_, isExistingGateway := existingNGFGatewayAncestors[gwNsName]

		if isExistingGateway {
			// Existing gateway from policy status - mark as attached but don't add to ancestors
			attachedToAnyGateway = true
			continue
		}

		if ngfPolicyAncestorsFull(policy, ctlrName) {
			policyName := getPolicyName(policy.Source)
			policyKind := getPolicyKind(policy.Source)

			gw.Conditions = addPolicyAncestorLimitCondition(gw.Conditions, policyName, policyKind)
			logAncestorLimitReached(logger, policyName, policyKind, gwNsName.String())

			// Mark this gateway as invalid for the policy due to ancestor limits
			policy.InvalidForGateways[gwNsName] = struct{}{}
			continue
		}

		if !gw.Valid {
			policy.InvalidForGateways[gwNsName] = struct{}{}
			ancestor.Conditions = []conditions.Condition{conditions.NewPolicyTargetNotFound("The Parent Gateway is invalid")}
			policy.Ancestors = append(policy.Ancestors, ancestor)
			continue
		}

		// Gateway is valid, add ancestor and mark as attached
		policy.Ancestors = append(policy.Ancestors, ancestor)
		attachedToAnyGateway = true
	}

	// Attach policy to service if effective for at least one gateway
	if attachedToAnyGateway {
		svc.Policies = append(svc.Policies, policy)
	}
}

func attachPolicyToRoute(
	policy *Policy,
	route *L7Route,
	validator validation.PolicyValidator,
	ctlrName string,
	logger logr.Logger,
) {
	var effectiveGateways []types.NamespacedName

	kind := v1.Kind(kinds.HTTPRoute)
	if route.RouteType == RouteTypeGRPC {
		kind = kinds.GRPCRoute
	}

	routeNsName := types.NamespacedName{Namespace: route.Source.GetNamespace(), Name: route.Source.GetName()}
	ancestorRef := createParentReference(v1.GroupName, kind, routeNsName)

	// Check ancestor limit
	isFull := ngfPolicyAncestorsFull(policy, ctlrName)
	if isFull {
		policyName := getPolicyName(policy.Source)
		policyKind := getPolicyKind(policy.Source)
		routeName := getAncestorName(ancestorRef)

		route.Conditions = addPolicyAncestorLimitCondition(route.Conditions, policyName, policyKind)
		logAncestorLimitReached(logger, policyName, policyKind, routeName)

		return
	}

	ancestor := PolicyAncestor{
		Ancestor: ancestorRef,
	}

	if !route.Valid || !route.Attachable || len(route.ParentRefs) == 0 {
		ancestor.Conditions = []conditions.Condition{conditions.NewPolicyTargetNotFound("The TargetRef is invalid")}
		policy.Ancestors = append(policy.Ancestors, ancestor)
		return
	}

	for _, parentRef := range route.ParentRefs {
		if payloadProcessorResolverMissing(policy, parentRef.EffectiveNginxProxy) {
			policy.InvalidForGateways[parentRef.GatewayNsName] = struct{}{}
			ancestor.Conditions = append(
				ancestor.Conditions,
				conditions.NewPolicyInvalid(conditions.PolicyMessagePayloadProcessorResolverMissing),
			)
			continue
		}

		if parentRef.EffectiveNginxProxy != nil {
			globalSettings := &policies.GlobalSettings{
				TelemetryEnabled: TelemetryEnabledForNginxProxy(parentRef.EffectiveNginxProxy),
				WAFEnabled:       WAFEnabledForNginxProxy(parentRef.EffectiveNginxProxy),
			}

			if conds := validator.ValidateGlobalSettings(policy.Source, globalSettings); len(conds) > 0 {
				policy.InvalidForGateways[parentRef.GatewayNsName] = struct{}{}
				ancestor.Conditions = append(ancestor.Conditions, conds...)
			} else {
				// Policy is effective for this gateway (not adding to InvalidForGateways)
				effectiveGateways = append(effectiveGateways, parentRef.GatewayNsName)
			}
		}
	}

	policy.Ancestors = append(policy.Ancestors, ancestor)

	// Only attach policy to route if it's effective for at least one gateway
	if len(effectiveGateways) > 0 || len(policy.InvalidForGateways) < len(route.ParentRefs) {
		route.Policies = append(route.Policies, policy)
	}
}

// payloadProcessorResolverMissing reports whether the policy is a PayloadProcessor whose ExtProcess
// backend is an ExternalName Service, but the given effective NginxProxy has no DNS resolver
// configured. Such a configuration cannot re-resolve the external hostname per request, so the policy
// must be marked invalid for the affected Gateway (mirroring regular ExternalName route handling in
// checkExternalNameValidForGateways).
func payloadProcessorResolverMissing(policy *Policy, effectiveNP *EffectiveNginxProxy) bool {
	if getPolicyKind(policy.Source) != kinds.PayloadProcessor {
		return false
	}
	if policy.PayloadProcessorState == nil || !policy.PayloadProcessorState.BackendIsExternalName {
		return false
	}
	return effectiveNP == nil || effectiveNP.DNSResolver == nil
}

func attachPolicyToGateway(
	policy *Policy,
	ref PolicyTargetRef,
	gateways map[types.NamespacedName]*Gateway,
	routes map[RouteKey]*L7Route,
	ctlrName string,
	logger logr.Logger,
	validator validation.PolicyValidator,
) {
	ancestorRef := createParentReference(v1.GroupName, kinds.Gateway, ref.Nsname)
	gw, exists := gateways[ref.Nsname]

	if _, ok := policy.InvalidForGateways[ref.Nsname]; ok {
		return
	}

	if ancestorsContainsAncestorRef(policy.Ancestors, ancestorRef) {
		// Ancestor already exists, but still attach policy to gateway if it's valid
		if exists && gw != nil && gw.Valid && gw.Source != nil {
			gw.Policies = append(gw.Policies, policy)
			propagateSnippetsPolicyToRoutes(policy, gw, routes)
		}
		return
	}
	isFull := ngfPolicyAncestorsFull(policy, ctlrName)
	if isFull {
		ancestorName := getAncestorName(ancestorRef)
		policyName := getPolicyName(policy.Source)
		policyKind := getPolicyKind(policy.Source)

		if exists {
			gw.Conditions = addPolicyAncestorLimitCondition(gw.Conditions, policyName, policyKind)
		} else {
			// Situation where gateway target is not found and the ancestors slice is full so I cannot add the condition.
			// Log in the controller log.
			logger.Info(
				"Gateway target not found and ancestors slice is full",
				"policy", policyName,
				"ancestor", ancestorName,
			)
		}
		logAncestorLimitReached(logger, policyName, policyKind, ancestorName)

		policy.InvalidForGateways[ref.Nsname] = struct{}{}
		return
	}

	ancestor := PolicyAncestor{
		Ancestor: ancestorRef,
	}

	if !exists || (gw != nil && gw.Source == nil) {
		policy.InvalidForGateways[ref.Nsname] = struct{}{}
		ancestor.Conditions = []conditions.Condition{conditions.NewPolicyTargetNotFound("The TargetRef is not found")}
		policy.Ancestors = append(policy.Ancestors, ancestor)
		return
	}

	if !gw.Valid {
		policy.InvalidForGateways[ref.Nsname] = struct{}{}
		ancestor.Conditions = []conditions.Condition{conditions.NewPolicyTargetNotFound("The TargetRef is invalid")}
		policy.Ancestors = append(policy.Ancestors, ancestor)
		return
	}

	if payloadProcessorResolverMissing(policy, gw.EffectiveNginxProxy) {
		policy.InvalidForGateways[ref.Nsname] = struct{}{}
		ancestor.Conditions = []conditions.Condition{
			conditions.NewPolicyInvalid(conditions.PolicyMessagePayloadProcessorResolverMissing),
		}
		policy.Ancestors = append(policy.Ancestors, ancestor)
		return
	}

	globalSettings := &policies.GlobalSettings{
		TelemetryEnabled: TelemetryEnabledForNginxProxy(gw.EffectiveNginxProxy),
		WAFEnabled:       WAFEnabledForNginxProxy(gw.EffectiveNginxProxy),
	}

	// Policy is effective for this gateway (not adding to InvalidForGateways)
	if conds := validator.ValidateGlobalSettings(policy.Source, globalSettings); len(conds) > 0 {
		ancestor.Conditions = conds
		policy.Ancestors = append(policy.Ancestors, ancestor)
		return
	}

	policy.Ancestors = append(policy.Ancestors, ancestor)
	gw.Policies = append(gw.Policies, policy)
	propagateSnippetsPolicyToRoutes(policy, gw, routes)
}

// buildGlobalSettings constructs a GlobalSettings from a Gateway's effective NginxProxy config.
func buildGlobalSettings(gw *Gateway) *policies.GlobalSettings {
	return &policies.GlobalSettings{
		TelemetryEnabled: TelemetryEnabledForNginxProxy(gw.EffectiveNginxProxy),
		WAFEnabled:       WAFEnabledForNginxProxy(gw.EffectiveNginxProxy),
	}
}

// validateAndAttachToListeners validates global settings and, if valid, records the ancestor
// and attaches the policy to each listener in the provided slice.
// When listenerSectionName is non-nil, the incoming policy is listener-specific: any existing
// same-GVK policy that is ListenerSet-wide is removed before attaching, consistent with how
// mergeGatewayAndListenerPolicies handles Gateway→Listener precedence.
func validateAndAttachToListeners(
	policy *Policy,
	ancestor PolicyAncestor,
	gw *Gateway,
	validator validation.PolicyValidator,
	listeners []*Listener,
	listenerSectionName *v1.SectionName,
) {
	if conds := validator.ValidateGlobalSettings(policy.Source, buildGlobalSettings(gw)); len(conds) > 0 {
		ancestor.Conditions = conds
		policy.Ancestors = append(policy.Ancestors, ancestor)
		return
	}

	policy.Ancestors = append(policy.Ancestors, ancestor)
	for _, l := range listeners {
		if len(l.Policies) > 0 {
			gvk := policy.Source.GetObjectKind().GroupVersionKind()
			if listenerSectionName != nil {
				if !policy.Valid {
					// An invalid listener-specific policy must not displace
					// an existing wide policy and must not be appended.
					continue
				}
				// Incoming policy is listener-specific: displace any existing ListenerSet-wide
				// policy of the same GVK so both do not render duplicate NGINX directives.
				l.Policies = slices.DeleteFunc(l.Policies, func(p *Policy) bool {
					return p.Source.GetObjectKind().GroupVersionKind() == gvk &&
						slices.ContainsFunc(p.TargetRefs, func(ref PolicyTargetRef) bool {
							return ref.Kind == kinds.ListenerSet
						}) &&
						!slices.ContainsFunc(p.TargetRefs, func(ref PolicyTargetRef) bool {
							return ref.SectionName != nil
						})
				})
			} else if slices.ContainsFunc(l.Policies, func(p *Policy) bool {
				// Incoming policy is ListenerSet-wide: skip this listener if a valid
				// listener-specific policy of the same GVK is already attached, the
				// specific policy takes precedence regardless of attachment order.
				return p.Valid &&
					p.Source.GetObjectKind().GroupVersionKind() == gvk &&
					slices.ContainsFunc(p.TargetRefs, func(ref PolicyTargetRef) bool {
						return ref.SectionName != nil
					})
			}) {
				continue
			}
		}
		l.Policies = append(l.Policies, policy)
	}
}

// attachPolicyToListener attaches a policy to a specific Listener on a Gateway, identified by SectionName.
func attachPolicyToListener(
	policy *Policy,
	ref PolicyTargetRef,
	gateways map[types.NamespacedName]*Gateway,
	ctlrName string,
	logger logr.Logger,
	validator validation.PolicyValidator,
) {
	gw, exists := gateways[ref.Nsname]

	if _, ok := policy.InvalidForGateways[ref.Nsname]; ok {
		return
	}

	ancestorRef := createParentReferenceWithSectionName(
		kinds.Gateway, ref.Nsname, ref.SectionName,
	)

	if ancestorsContainsAncestorRef(policy.Ancestors, ancestorRef) {
		return
	}

	if ngfPolicyAncestorsFull(policy, ctlrName) {
		policyName := getPolicyName(policy.Source)
		policyKind := getPolicyKind(policy.Source)

		if exists {
			gw.Conditions = addPolicyAncestorLimitCondition(gw.Conditions, policyName, policyKind)
		}
		logAncestorLimitReached(logger, policyName, policyKind, getAncestorName(ancestorRef))

		policy.InvalidForGateways[ref.Nsname] = struct{}{}
		return
	}

	ancestor := PolicyAncestor{
		Ancestor: ancestorRef,
	}

	if !exists || (gw != nil && gw.Source == nil) {
		policy.InvalidForGateways[ref.Nsname] = struct{}{}
		ancestor.Conditions = []conditions.Condition{conditions.NewPolicyTargetNotFound("The TargetRef is not found")}
		policy.Ancestors = append(policy.Ancestors, ancestor)
		return
	}

	if !gw.Valid {
		policy.InvalidForGateways[ref.Nsname] = struct{}{}
		ancestor.Conditions = []conditions.Condition{conditions.NewPolicyTargetNotFound("The TargetRef is invalid")}
		policy.Ancestors = append(policy.Ancestors, ancestor)
		return
	}

	listener := findListenerByName(gw, *ref.SectionName)
	if listener == nil {
		policy.InvalidForGateways[ref.Nsname] = struct{}{}
		ancestor.Conditions = []conditions.Condition{
			conditions.NewPolicyTargetNotFound(
				fmt.Sprintf("SectionName %q not found on Gateway %s", *ref.SectionName, ref.Nsname),
			),
		}
		policy.Ancestors = append(policy.Ancestors, ancestor)
		return
	}

	validateAndAttachToListeners(policy, ancestor, gw, validator, []*Listener{listener}, ref.SectionName)
}

// attachPolicyToListenerSet attaches a policy to a ListenerSet, optionally targeting a specific Listener
// identified by SectionName. The policy is attached to the Listener(s) on the ListenerSet.
func attachPolicyToListenerSet(
	policy *Policy,
	ref PolicyTargetRef,
	gateways map[types.NamespacedName]*Gateway,
	ctlrName string,
	logger logr.Logger,
	validator validation.PolicyValidator,
) {
	gwNsName, found := listenerSetExistsOnAnyGateway(ref.Nsname, gateways)
	if !found {
		return
	}

	gw := gateways[gwNsName]

	if _, ok := policy.InvalidForGateways[gwNsName]; ok {
		return
	}

	ancestorRef := createParentReferenceWithSectionName(
		kinds.ListenerSet, ref.Nsname, ref.SectionName,
	)

	if ancestorsContainsAncestorRef(policy.Ancestors, ancestorRef) {
		return
	}

	if ngfPolicyAncestorsFull(policy, ctlrName) {
		policyName := getPolicyName(policy.Source)
		policyKind := getPolicyKind(policy.Source)

		gw.Conditions = addPolicyAncestorLimitCondition(gw.Conditions, policyName, policyKind)
		logAncestorLimitReached(logger, policyName, policyKind, getAncestorName(ancestorRef))

		policy.InvalidForGateways[gwNsName] = struct{}{}
		return
	}

	ancestor := PolicyAncestor{
		Ancestor: ancestorRef,
	}

	if !gw.Valid {
		policy.InvalidForGateways[gwNsName] = struct{}{}
		ancestor.Conditions = []conditions.Condition{conditions.NewPolicyTargetNotFound("The Parent Gateway is invalid")}
		policy.Ancestors = append(policy.Ancestors, ancestor)
		return
	}

	ls := gw.AttachedListenerSets[ref.Nsname]
	if ls == nil {
		ancestor.Conditions = []conditions.Condition{
			conditions.NewPolicyTargetNotFound(
				fmt.Sprintf("ListenerSet %s is not attached to any Gateway", ref.Nsname),
			),
		}
		policy.Ancestors = append(policy.Ancestors, ancestor)
		return
	}

	if ref.SectionName != nil {
		listener := findListenerByNameOnListenerSet(ls, *ref.SectionName)
		if listener == nil {
			ancestor.Conditions = []conditions.Condition{
				conditions.NewPolicyTargetNotFound(
					fmt.Sprintf("SectionName %q not found on ListenerSet %s", *ref.SectionName, ref.Nsname),
				),
			}
			policy.Ancestors = append(policy.Ancestors, ancestor)
			return
		}

		// Pass the SectionName so validateAndAttachToListeners can displace any existing
		// ListenerSet-wide policy of the same GVK on this listener.
		validateAndAttachToListeners(policy, ancestor, gw, validator, []*Listener{listener}, ref.SectionName)
		return
	}

	// No SectionName: attach to all listeners on the ListenerSet; no displacement.
	validateAndAttachToListeners(policy, ancestor, gw, validator, ls.Listeners, nil)
}

func propagateSnippetsPolicyToRoutes(
	policy *Policy,
	gw *Gateway,
	routes map[RouteKey]*L7Route,
) {
	// Only SnippetsPolicy supports propagation from Gateway to Routes
	if getPolicyKind(policy.Source) != kinds.SnippetsPolicy {
		return
	}

	gwNsName := client.ObjectKeyFromObject(gw.Source)

	for _, route := range routes {
		for _, parentRef := range route.ParentRefs {
			// Check if the route is attached to this specific gateway, either directly
			// or via a ListenerSet (GatewayNsName resolves to the parent Gateway for both).
			if parentRef.GatewayNsName == gwNsName {
				// Avoid duplicate attachment if logic runs multiple times (though graph build is single pass)
				// or if policy targets both.
				alreadyAttached := slices.Contains(route.Policies, policy)
				if !alreadyAttached {
					route.Policies = append(route.Policies, policy)
				}
			}
		}
	}
}

// PLMResolvedSecrets holds S3 credentials and TLS config resolved from CLI-configured Kubernetes Secrets.
// Populated once per BuildGraph call so PLM fetch functions can use current secret data.
type PLMResolvedSecrets struct {
	// Credentials holds the S3 access key ID and secret access key for PLM storage.
	// Nil if no credentials secret was configured or if the secret is not yet available.
	Credentials *s3fetch.Credentials
	// TLS holds TLS CA cert and optional client cert/key.
	// Nil if no TLS secrets were configured or available.
	TLS *s3fetch.TLSConfig
	// ResolutionError captures any configured-secret resolution failures.
	// When non-nil, PLM fetches must fail closed instead of falling back to anonymous or default TLS behavior.
	ResolutionError error
}

// WAFProcessingInput contains the input needed for WAF policy processing.
type WAFProcessingInput struct {
	// Fetcher fetches bundle files from HTTP/HTTPS URLs.
	Fetcher fetch.Fetcher
	// PLMFetcher fetches bundle files from PLM's S3-compatible storage.
	// Nil if PLM is not configured.
	PLMFetcher *s3fetch.Fetcher
	// Secrets contains the Secrets from the cluster, used to resolve bundle auth credentials.
	Secrets map[types.NamespacedName]*corev1.Secret
	// PreviousBundles contains the bundles successfully fetched in the previous processing cycle.
	// Used to keep the last-known-good bundle active when a re-fetch fails.
	PreviousBundles map[WAFBundleKey]*WAFBundleData
	// APPolicies contains the APPolicy resources from the cluster (appprotect.f5.com/v1).
	// Nil if PLM CRDs are not installed.
	APPolicies map[types.NamespacedName]*unstructured.Unstructured
	// APLogConfs contains the APLogConf resources from the cluster (appprotect.f5.com/v1).
	// Nil if PLM CRDs are not installed.
	APLogConfs map[types.NamespacedName]*unstructured.Unstructured
	// RefGrantResolver resolves ReferenceGrant permissions for cross-namespace references.
	RefGrantResolver *referenceGrantResolver
	// PLMResolvedSecrets holds resolved S3 credentials and TLS config for PLM bundle fetching.
	// Nil if PLM is not configured.
	PLMResolvedSecrets *PLMResolvedSecrets
}

// WAFProcessingOutput contains the output from WAF policy processing.
type WAFProcessingOutput struct {
	// Bundles contains the fetched WAF bundles keyed by bundle key.
	Bundles map[WAFBundleKey]*WAFBundleData
	// ReferencedAPPolicies contains APPolicy resources referenced by WAFPolicy resources.
	ReferencedAPPolicies map[types.NamespacedName]*unstructured.Unstructured
	// ReferencedAPLogConfs contains APLogConf resources referenced by WAFPolicy resources.
	ReferencedAPLogConfs map[types.NamespacedName]*unstructured.Unstructured
	// ReferencedWAFSecrets contains the Secrets referenced by WAFPolicy (auth and TLS CA).
	// These must be watched by the change tracker.
	ReferencedWAFSecrets map[types.NamespacedName]*corev1.Secret
}

func processPolicies(
	ctx context.Context,
	logger logr.Logger,
	pols map[PolicyKey]policies.Policy,
	validator validation.PolicyValidator,
	routes map[RouteKey]*L7Route,
	services map[types.NamespacedName]*ReferencedService,
	gws map[types.NamespacedName]*Gateway,
	wafInput *WAFProcessingInput,
	refGrantResolver *referenceGrantResolver,
) (map[PolicyKey]*Policy, *WAFProcessingOutput) {
	if len(pols) == 0 || len(gws) == 0 {
		return nil, nil
	}

	processedPolicies := make(map[PolicyKey]*Policy)

	for key, policy := range pols {
		var conds []conditions.Condition

		refsWithSN := policy.GetTargetRefsWithSectionName()
		targetRefs := make([]PolicyTargetRef, 0, len(refsWithSN))
		targetedRoutes := make(map[types.NamespacedName]*L7Route)

		for _, ref := range refsWithSN {
			refNsName := types.NamespacedName{Name: string(ref.Name), Namespace: policy.GetNamespace()}

			switch refGroupKind(ref.Group, ref.Kind) {
			case gatewayGroupKind:
				if !gatewayExists(refNsName, gws) {
					continue
				}
			case listenerSetGroupKind:
				if _, found := listenerSetExistsOnAnyGateway(refNsName, gws); !found {
					continue
				}
			case hrGroupKind, grpcGroupKind:
				if route, exists := routes[routeKeyForKind(ref.Kind, refNsName)]; exists {
					targetedRoutes[client.ObjectKeyFromObject(route.Source)] = route
				} else {
					continue
				}
			case serviceGroupKind:
				if _, exists := services[refNsName]; !exists {
					continue
				}
			default:
				continue
			}

			targetRefs = append(targetRefs,
				PolicyTargetRef{
					Kind:        ref.Kind,
					Group:       ref.Group,
					Nsname:      refNsName,
					SectionName: ref.SectionName,
				})
		}

		if len(targetRefs) == 0 {
			continue
		}

		overlapConds := checkTargetRoutesForOverlap(targetedRoutes, routes)
		conds = append(conds, overlapConds...)

		conds = append(conds, validator.Validate(policy)...)

		processedPolicies[key] = &Policy{
			Source:             policy,
			Valid:              len(conds) == 0,
			Conditions:         conds,
			TargetRefs:         targetRefs,
			Ancestors:          make([]PolicyAncestor, 0, len(targetRefs)),
			InvalidForGateways: make(map[types.NamespacedName]struct{}),
		}
	}

	markConflictedPolicies(processedPolicies, validator)

	validatePayloadProcessorRefs(processedPolicies, refGrantResolver)

	wafOutput := processWAFPolicies(ctx, logger, processedPolicies, wafInput)

	return processedPolicies, wafOutput
}

// validatePayloadProcessorRefs validates cross-namespace ExtProcess backendRefs on PayloadProcessor policies.
// A backendRef targeting a Service in a namespace different from the PayloadProcessor's own namespace
// requires a ReferenceGrant permitting the reference. Policies that are already invalid are skipped.
func validatePayloadProcessorRefs(
	processedPolicies map[PolicyKey]*Policy,
	refGrantResolver *referenceGrantResolver,
) {
	for _, policy := range processedPolicies {
		if !policy.Valid || getPolicyKind(policy.Source) != kinds.PayloadProcessor {
			continue
		}

		pp, ok := policy.Source.(*ngfAPIv1alpha1.PayloadProcessor)
		if !ok {
			continue
		}

		for _, processor := range pp.Spec.Processors {
			if processor.ExtProcess == nil || processor.ExtProcess.BackendRef.Namespace == nil {
				continue
			}

			refNs := string(*processor.ExtProcess.BackendRef.Namespace)
			if refNs == pp.Namespace {
				continue
			}

			refNsName := types.NamespacedName{Namespace: refNs, Name: string(processor.ExtProcess.BackendRef.Name)}
			if refGrantResolver != nil &&
				refGrantResolver.refAllowed(toService(refNsName), fromPayloadProcessor(pp.Namespace)) {
				continue
			}

			policy.Conditions = append(policy.Conditions, conditions.NewPolicyRefNotPermitted(
				fmt.Sprintf("cross-namespace reference to Service %q not permitted by any ReferenceGrant", refNsName.String()),
			))
			policy.Valid = false

			break
		}
	}
}

func checkTargetRoutesForOverlap(
	targetedRoutes map[types.NamespacedName]*L7Route,
	graphRoutes map[RouteKey]*L7Route,
) []conditions.Condition {
	var conds []conditions.Condition

	for _, targetedRoute := range targetedRoutes {
		// We need to check if this route referenced in the policy has an overlapping
		// namespace/gateway-name:hostname:port/path with any other route that isn't referenced by this policy.
		// If so, deny the policy.
		gatewayHostPortPaths := buildGatewayHostPortPaths(targetedRoute)

		for _, route := range graphRoutes {
			if _, ok := targetedRoutes[client.ObjectKeyFromObject(route.Source)]; ok {
				continue
			}

			if cond := checkForRouteOverlap(route, gatewayHostPortPaths); cond != nil {
				conds = append(conds, *cond)
			}
		}
	}

	return conds
}

// checkForRouteOverlap checks if a non-targeted route references the same
// namespace/gateway-name:hostname:port/path combination as a targeted route in the policy.
// It only reads from the gatewayHostPortPaths map — it does not mutate it.
// This prevents two unrelated non-targeted routes from triggering a false-positive conflict.
func checkForRouteOverlap(route *L7Route, gatewayHostPortPaths gatewayHostPortPathIndex) *conditions.Condition {
	currentRouteName := fmt.Sprintf("%s/%s", route.Source.GetNamespace(), route.Source.GetName())

	for _, parentRef := range route.ParentRefs {
		if parentRef.Attachment != nil {
			for _, listenerAttachment := range parentRef.Attachment.Listeners {
				for _, hostname := range listenerAttachment.AcceptedHostnames {
					for _, rule := range route.Spec.Rules {
						for _, match := range rule.Matches {
							if match.Path != nil && match.Path.Value != nil {
								// Use GatewayNsName to ensure overlap detection works across routes
								// attached directly to a Gateway and those attached via ListenerSet.
								if val, ok := findOverlappingGatewayHostPortPath(
									gatewayHostPortPaths,
									route.Source.GetNamespace(),
									parentRef.GatewayNsName,
									hostname,
									listenerAttachment.Port,
									*match.Path.Value,
								); ok {
									msg := fmt.Sprintf(
										"Policy cannot be applied to target %q since another "+
											"Route %q shares a namespace/gateway-name:hostname:port/path combination with this target",
										val, currentRouteName,
									)
									cond := conditions.NewPolicyNotAcceptedTargetConflict(msg)

									return &cond
								}
							}
						}
					}
				}
			}
		}
	}

	return nil
}

type gatewayHostPortPathKey struct {
	routeNamespace string
	gatewayNsName  types.NamespacedName
	path           string
	port           v1.PortNumber
}

type gatewayHostPortPathEntry struct {
	hostname  string
	routeName string
}

type gatewayHostPortPathIndex map[gatewayHostPortPathKey][]gatewayHostPortPathEntry

// findOverlappingGatewayHostPortPath reports whether the given gateway/port/path tuple
// overlaps with any entry in the index whose hostname matches the provided hostname.
// Hostnames are considered overlapping when they match directly or when either hostname
// is a wildcard. It returns the first conflicting route name and true when a match is found.
func findOverlappingGatewayHostPortPath(
	gatewayHostPortPaths gatewayHostPortPathIndex,
	routeNamespace string,
	gatewayNsName types.NamespacedName,
	hostname string,
	port v1.PortNumber,
	path string,
) (string, bool) {
	entries := gatewayHostPortPaths[gatewayHostPortPathKey{
		routeNamespace: routeNamespace,
		gatewayNsName:  gatewayNsName,
		port:           port,
		path:           path,
	}]

	for _, entry := range entries {
		if hostnamesOverlap(hostname, entry.hostname) {
			return entry.routeName, true
		}
	}

	return "", false
}

func hostnamesOverlap(hostname1, hostname2 string) bool {
	if hostname1 == wildcardHostname || hostname2 == wildcardHostname {
		return true
	}

	return match(hostname1, hostname2)
}

// buildGatewayHostPortPaths builds a map of namespace/gateway-name:hostname:port/path keys
// for a route that is targeted by the policy.
func buildGatewayHostPortPaths(route *L7Route) gatewayHostPortPathIndex {
	gatewayHostPortPaths := make(gatewayHostPortPathIndex)
	routeName := fmt.Sprintf("%s/%s", route.Source.GetNamespace(), route.Source.GetName())

	for _, parentRef := range route.ParentRefs {
		if parentRef.Attachment != nil {
			for _, listenerAttachment := range parentRef.Attachment.Listeners {
				for _, hostname := range listenerAttachment.AcceptedHostnames {
					for _, rule := range route.Spec.Rules {
						for _, match := range rule.Matches {
							if match.Path != nil && match.Path.Value != nil {
								key := gatewayHostPortPathKey{
									routeNamespace: route.Source.GetNamespace(),
									gatewayNsName:  parentRef.GatewayNsName,
									port:           listenerAttachment.Port,
									path:           *match.Path.Value,
								}
								gatewayHostPortPaths[key] = append(gatewayHostPortPaths[key], gatewayHostPortPathEntry{
									hostname:  hostname,
									routeName: routeName,
								})
							}
						}
					}
				}
			}
		}
	}

	return gatewayHostPortPaths
}

// markConflictedPolicies marks policies that conflict with a policy of greater precedence as invalid.
// Policies are sorted by timestamp and then alphabetically.
func markConflictedPolicies(pols map[PolicyKey]*Policy, validator validation.PolicyValidator) {
	// Policies can only conflict if they are the same policy type (gvk) and they target the same resource(s).
	type key struct {
		Kind        v1.Kind
		Group       v1.Group
		Nsname      types.NamespacedName
		SectionName v1.SectionName // value, not pointer: pointer equality would miss equal names.
		policyGVK   schema.GroupVersionKind
	}

	sectionNameVal := func(sn *v1.SectionName) v1.SectionName {
		if sn == nil {
			return ""
		}
		return *sn
	}

	possibles := make(map[key][]*Policy)

	for policyKey, policy := range pols {
		// If a policy is invalid, it cannot conflict with another policy.
		if policy.Valid {
			for _, ref := range policy.TargetRefs {
				ak := key{
					Kind:        ref.Kind,
					Group:       ref.Group,
					Nsname:      ref.Nsname,
					SectionName: sectionNameVal(ref.SectionName),
					policyGVK:   policyKey.GVK,
				}
				if possibles[ak] == nil {
					possibles[ak] = make([]*Policy, 0)
				}
				possibles[ak] = append(possibles[ak], policy)
			}
		}
	}

	for _, policyList := range possibles {
		if len(policyList) == 1 {
			// if the policyList only has one entry, then we don't need to check for conflicts.
			continue
		}

		// First, we sort the policyList according to the rules in the spec.
		// This will put them in priority-order.
		sort.Slice(
			policyList, func(i, j int) bool {
				return ngfsort.LessClientObject(policyList[i].Source, policyList[j].Source)
			},
		)

		// Second, we range over the policyList, starting with the highest priority policy.
		for i := range policyList {
			if !policyList[i].Valid {
				// Ignore policy that has already been marked as invalid.
				continue
			}

			// Next, we compare the ith policy (policyList[i]) to the rest of the policies in the list.
			// The ith policy takes precedence over polices that follow it, so if there is a conflict between
			// it and a subsequent policy, the ith policy wins, and we mark the subsequent policy as invalid.
			// Example: policyList = [A, B, C] where B conflicts with A.
			// i=A, j=B => conflict, B's marked as invalid.
			// i=A, j=C => no conflict.
			// i=B, j=C => B's already invalid, so we hit the continue.
			// i=C => j loop terminates.
			// Results: A, and C are valid. B is invalid.
			for j := i + 1; j < len(policyList); j++ {
				if !policyList[j].Valid {
					// Ignore policy that has already been marked as invalid.
					continue
				}

				if validator.Conflicts(policyList[i].Source, policyList[j].Source) {
					conflicted := policyList[j]
					conflicted.Valid = false
					conflicted.Conditions = append(conflicted.Conditions, conditions.NewPolicyConflicted(
						fmt.Sprintf(
							"Conflicts with another %s",
							conflicted.Source.GetObjectKind().GroupVersionKind().Kind,
						),
					))
				}
			}
		}
	}
}

// refGroupKind formats the group and kind as a string.
func refGroupKind(group v1.Group, kind v1.Kind) string {
	if group == "" {
		return fmt.Sprintf("core/%s", kind)
	}

	return fmt.Sprintf("%s/%s", group, kind)
}

// findListenerByName returns the Listener with the given name from the Gateway's own listeners.
// Listeners originating from an attached ListenerSet are excluded.
// Use findListenerByNameOnListenerSet for ListenerSet listeners.
// Returns nil if not found.
func findListenerByName(gw *Gateway, name v1.SectionName) *Listener {
	for _, l := range gw.Listeners {
		if l.ListenerSetName.Name == "" && v1.SectionName(l.Name) == name {
			return l
		}
	}

	return nil
}

// findListenerByNameOnListenerSet returns the Listener with the given name from a specific
// ListenerSet. Returns nil if not found.
func findListenerByNameOnListenerSet(ls *ListenerSet, name v1.SectionName) *Listener {
	for _, l := range ls.Listeners {
		if v1.SectionName(l.Name) == name {
			return l
		}
	}

	return nil
}

// listenerSetExistsOnAnyGateway returns true and the owning Gateway's NsName if the given
// ListenerSet is attached to any Gateway in the graph.
func listenerSetExistsOnAnyGateway(
	lsNsName types.NamespacedName,
	gws map[types.NamespacedName]*Gateway,
) (types.NamespacedName, bool) {
	for gwNsName, gw := range gws {
		if gw == nil {
			continue
		}
		if _, exists := gw.AttachedListenerSets[lsNsName]; exists {
			return gwNsName, true
		}
	}

	return types.NamespacedName{}, false
}

// addPolicyAffectedStatusToTargetRefs adds the policyAffected status to the target references
// of ClientSettingsPolicies and ObservabilityPolicies.
func addPolicyAffectedStatusToTargetRefs(
	processedPolicies map[PolicyKey]*Policy,
	routes map[RouteKey]*L7Route,
	gws map[types.NamespacedName]*Gateway,
	listenerSets map[types.NamespacedName]*ListenerSet,
) {
	for policyKey, policy := range processedPolicies {
		if !policy.Valid {
			continue
		}
		for _, ref := range policy.TargetRefs {
			switch ref.Kind {
			case kinds.Gateway:
				if !gatewayExists(ref.Nsname, gws) {
					continue
				}
				gw := gws[ref.Nsname]
				if gw == nil {
					continue
				}

				// set the policy status on the Gateway.
				policyKind := policyKey.GVK.Kind
				addStatusToTargetRefs(policyKind, &gw.Conditions)
			case kinds.ListenerSet:
				ls, exists := listenerSets[ref.Nsname]
				if !exists || ls == nil {
					continue
				}

				// set the policy status on the ListenerSet.
				policyKind := policyKey.GVK.Kind
				addStatusToTargetRefs(policyKind, &ls.Conditions)
			case kinds.HTTPRoute, kinds.GRPCRoute:
				routeKey := routeKeyForKind(ref.Kind, ref.Nsname)
				l7route, exists := routes[routeKey]
				if !exists {
					continue
				}

				// set the policy status on L7 routes.
				policyKind := policyKey.GVK.Kind
				addStatusToTargetRefs(policyKind, &l7route.Conditions)
			default:
				continue
			}
		}
	}
}

func addStatusToTargetRefs(policyKind string, conditionsList *[]conditions.Condition) {
	if conditionsList == nil {
		return
	}

	condition, ok := policyDeterminingCondition[policyKind]
	if !ok {
		return
	}

	if conditions.HasMatchingCondition(*conditionsList, condition()) {
		return
	}
	*conditionsList = append(*conditionsList, condition())
}

// processWAFPolicies processes WAFPolicy resources and fetches their bundles.
func processWAFPolicies(
	ctx context.Context,
	logger logr.Logger,
	processedPolicies map[PolicyKey]*Policy,
	wafInput *WAFProcessingInput,
) *WAFProcessingOutput {
	if wafInput == nil {
		return nil
	}

	// Invalidate WAF policies that share the same upstream bundle but differ in polling config.
	validateWAFPollingConsistency(processedPolicies)

	output := &WAFProcessingOutput{
		Bundles:              make(map[WAFBundleKey]*WAFBundleData),
		ReferencedAPPolicies: make(map[types.NamespacedName]*unstructured.Unstructured),
		ReferencedAPLogConfs: make(map[types.NamespacedName]*unstructured.Unstructured),
		ReferencedWAFSecrets: make(map[types.NamespacedName]*corev1.Secret),
	}

	// Collect and sort WAFPolicy keys so that iteration order is deterministic.
	// When multiple WAFPolicies share a bundleKey the first one processed determines
	// the effective fetch configuration (auth/TLS/skipVerify/etc.). Sorting by creation
	// timestamp then namespace/name (via LessClientObject) ensures the oldest policy wins,
	// consistent with the conflict-resolution semantics used elsewhere.
	wafKeys := make([]PolicyKey, 0, len(processedPolicies))
	for key := range processedPolicies {
		if key.GVK.Kind != kinds.WAFPolicy {
			continue
		}
		wafKeys = append(wafKeys, key)
	}
	sort.Slice(wafKeys, func(i, j int) bool {
		return ngfsort.LessClientObject(
			processedPolicies[wafKeys[i]].Source,
			processedPolicies[wafKeys[j]].Source,
		)
	})

	for _, key := range wafKeys {
		policy := processedPolicies[key]

		if !policy.Valid {
			continue
		}

		wgbPolicy, ok := policy.Source.(*ngfAPIv1alpha1.WAFPolicy)
		if !ok {
			continue
		}

		// Initialize the WAFBundles map on the policy to store fetched bundles.
		// This allows each gateway to receive only the bundles for policies that target it.
		policy.WAFState = &PolicyWAFState{
			Bundles: make(map[WAFBundleKey]*WAFBundleData),
		}

		if wgbPolicy.Spec.Type == ngfAPIv1alpha1.PolicySourceTypePLM {
			fetchPLMPolicyBundle(ctx, logger, wgbPolicy, policy, wafInput, output)
			fetchPLMSecurityLogBundles(ctx, logger, wgbPolicy, policy, wafInput, output)
		} else {
			fetchPolicyBundle(ctx, logger, wgbPolicy, policy, wafInput, output)
			fetchSecurityLogBundles(ctx, logger, wgbPolicy, policy, wafInput, output)
		}
	}

	return output
}

// BuildPolicyFetchRequest constructs a fetch.Request from a PolicySource, resolved auth, and TLS CA data.
//
//nolint:gocyclo // complexity is inherent to handling HTTP/NIM/N1C source types with different field structures
func BuildPolicyFetchRequest(
	policySource *ngfAPIv1alpha1.PolicySource,
	policyType ngfAPIv1alpha1.PolicySourceType,
	auth *fetch.BundleAuth,
	tlsCA []byte,
) fetch.Request {
	if policySource == nil {
		return fetch.Request{}
	}
	req := fetch.Request{
		Auth:               auth,
		TLSCAData:          tlsCA,
		InsecureSkipVerify: policySource.InsecureSkipVerify,
		VerifyChecksum:     policySource.Validation != nil && policySource.Validation.VerifyChecksum,
		ExpectedChecksum:   expectedChecksum(policySource.Validation),
		Timeout:            policySource.Timeout,
		RetryAttempts:      retryAttempts(policySource.RetryAttempts),
	}

	switch policyType {
	case ngfAPIv1alpha1.PolicySourceTypeHTTP:
		if policySource.HTTPSource != nil {
			req.URL = policySource.HTTPSource.URL
		}
	case ngfAPIv1alpha1.PolicySourceTypeNIM:
		if policySource.NIMSource != nil {
			req.URL = policySource.NIMSource.URL
			if policySource.NIMSource.PolicyUID != nil {
				req.NIM.PolicyUID = *policySource.NIMSource.PolicyUID
			} else if policySource.NIMSource.PolicyName != nil {
				req.PolicyName = *policySource.NIMSource.PolicyName
			}
		}
	case ngfAPIv1alpha1.PolicySourceTypeN1C:
		if policySource.N1CSource != nil {
			req.URL = policySource.N1CSource.URL
			req.N1C.Namespace = policySource.N1CSource.Namespace
			if policySource.N1CSource.PolicyObjectID != nil {
				req.N1C.PolicyObjectID = *policySource.N1CSource.PolicyObjectID
			}
			if policySource.N1CSource.PolicyName != nil {
				req.PolicyName = *policySource.N1CSource.PolicyName
			}
			if policySource.N1CSource.PolicyVersionID != nil {
				req.N1C.PolicyVersionID = *policySource.N1CSource.PolicyVersionID
			}
			// N1C uses the APIToken auth scheme rather than Bearer.
			// Move the token value from BearerToken to APIToken.
			if auth != nil && auth.BearerToken != "" {
				req.Auth = &fetch.BundleAuth{APIToken: auth.BearerToken}
			}
		}
	}

	return req
}

// BuildLogFetchRequest constructs a fetch.Request from a LogSource, resolved auth, and TLS CA data.
func BuildLogFetchRequest(
	logSource *ngfAPIv1alpha1.LogSource,
	auth *fetch.BundleAuth,
	tlsCA []byte,
) fetch.Request {
	if logSource == nil {
		return fetch.Request{}
	}
	req := fetch.Request{
		Auth:               auth,
		TLSCAData:          tlsCA,
		InsecureSkipVerify: logSource.InsecureSkipVerify,
		VerifyChecksum:     logSource.Validation != nil && logSource.Validation.VerifyChecksum,
		ExpectedChecksum:   expectedChecksum(logSource.Validation),
		Timeout:            logSource.Timeout,
		RetryAttempts:      retryAttempts(logSource.RetryAttempts),
	}

	switch {
	case logSource.NIMSource != nil:
		if logSource.NIMSource.URL != "" {
			req.URL = logSource.NIMSource.URL
		}
		if logSource.NIMSource.ProfileName != "" {
			req.LogProfileName = logSource.NIMSource.ProfileName
		}
	case logSource.N1CSource != nil:
		req.URL = logSource.N1CSource.URL
		req.N1C.Namespace = logSource.N1CSource.Namespace
		if logSource.N1CSource.ProfileObjectID != nil {
			req.N1C.LogProfileObjectID = *logSource.N1CSource.ProfileObjectID
		}
		if logSource.N1CSource.ProfileName != nil {
			req.LogProfileName = *logSource.N1CSource.ProfileName
		}
		// N1C uses the APIToken auth scheme rather than Bearer.
		// Move the token value from BearerToken to APIToken.
		if auth != nil && auth.BearerToken != "" {
			req.Auth = &fetch.BundleAuth{APIToken: auth.BearerToken}
		}
	case logSource.HTTPSource != nil:
		if logSource.HTTPSource.URL != "" {
			req.URL = logSource.HTTPSource.URL
		}
	}

	return req
}

// retryAttempts dereferences a retry attempts pointer, returning the default of 3 when nil.
func retryAttempts(attempts *int32) int32 {
	if attempts == nil {
		return 3
	}
	return *attempts
}

// fetchPolicyBundle fetches the policy bundle for a WAFPolicy.
func fetchPolicyBundle(
	ctx context.Context,
	logger logr.Logger,
	wafPolicy *ngfAPIv1alpha1.WAFPolicy,
	policy *Policy,
	wafInput *WAFProcessingInput,
	output *WAFProcessingOutput,
) {
	policySource := wafPolicy.Spec.PolicySource
	if policySource == nil {
		return
	}

	var auth *fetch.BundleAuth
	if policySource.Auth != nil {
		var cond *conditions.Condition
		auth, cond = resolveBundleAuth(policySource.Auth, wafPolicy.Namespace, wafInput, output)
		if cond != nil {
			policy.Conditions = append(policy.Conditions, *cond)
			policy.Valid = false
			return
		}
	}

	var tlsCA []byte
	if policySource.TLSSecretRef != nil {
		var cond *conditions.Condition
		tlsCA, cond = resolveTLSCA(policySource.TLSSecretRef, wafPolicy.Namespace, wafInput, output)
		if cond != nil {
			policy.Conditions = append(policy.Conditions, *cond)
			policy.Valid = false
			return
		}
	}

	// Store resolved auth/TLS for use by the WAF polling manager.
	policy.WAFState.ResolvedAuth = auth
	policy.WAFState.ResolvedTLSCA = tlsCA

	bundleKey := PolicyBundleKey(wafPolicy.Spec)
	if bundleKey == "" {
		return
	}

	// Multiple WAFPolicies may reference the same upstream source and therefore produce the same
	// bundleKey. Once the bundle has been fetched, skip subsequent policies with the same key
	// to avoid redundant network calls and to prevent a failed fetch (e.g. due to different
	// auth settings on the duplicate policy) from overwriting a successful fetch's data.
	if existing, alreadyFetched := output.Bundles[bundleKey]; alreadyFetched {
		policy.WAFState.Bundles[bundleKey] = existing
		return
	}

	req := BuildPolicyFetchRequest(policySource, wafPolicy.Spec.Type, auth, tlsCA)

	result, err := wafInput.Fetcher.FetchPolicyBundle(ctx, req)
	if err != nil {
		logger.Error(
			err, "Failed to fetch WAF policy bundle",
			"resource", wafPolicy.Name,
		)
		if prev, ok := wafInput.PreviousBundles[bundleKey]; ok {
			cond := conditions.NewPolicyProgrammedStaleBundleWarning("policy bundle", err.Error())
			policy.Conditions = append(policy.Conditions, cond)
			output.Bundles[bundleKey] = prev
			policy.WAFState.Bundles[bundleKey] = prev
			return
		}
		cond := conditions.NewPolicyNotProgrammedBundlePending(err.Error())
		policy.Conditions = append(policy.Conditions, cond)
		policy.WAFState.BundlePending = true
		return
	}

	bundleData := &WAFBundleData{Data: result.Data, Checksum: result.Checksum}
	output.Bundles[bundleKey] = bundleData
	policy.WAFState.Bundles[bundleKey] = bundleData
}

// fetchSecurityLogBundles fetches log profile bundles for each SecurityLog entry.
func fetchSecurityLogBundles(
	ctx context.Context,
	logger logr.Logger,
	wafPolicy *ngfAPIv1alpha1.WAFPolicy,
	policy *Policy,
	wafInput *WAFProcessingInput,
	output *WAFProcessingOutput,
) {
	for _, secLog := range wafPolicy.Spec.SecurityLogs {
		if secLog.LogSource == nil {
			continue
		}

		if secLog.LogSource.HTTPSource == nil && secLog.LogSource.NIMSource == nil && secLog.LogSource.N1CSource == nil {
			// DefaultProfile is used; no bundle to fetch.
			continue
		}

		var auth *fetch.BundleAuth
		if secLog.LogSource.Auth != nil {
			var cond *conditions.Condition
			auth, cond = resolveBundleAuth(secLog.LogSource.Auth, wafPolicy.Namespace, wafInput, output)
			if cond != nil {
				policy.Conditions = append(policy.Conditions, *cond)
				policy.Valid = false
				continue
			}
		}

		var tlsCA []byte
		if secLog.LogSource.TLSSecretRef != nil {
			var cond *conditions.Condition
			tlsCA, cond = resolveTLSCA(secLog.LogSource.TLSSecretRef, wafPolicy.Namespace, wafInput, output)
			if cond != nil {
				policy.Conditions = append(policy.Conditions, *cond)
				policy.Valid = false
				continue
			}
		}

		bundleKey := LogBundleKey(secLog.LogSource)

		// Multiple SecurityLog entries may reference the same URL and therefore produce the same
		// bundleKey. Once the bundle has been fetched, skip subsequent entries with the same key
		// to avoid redundant network calls and to prevent a failed fetch (e.g. due to different
		// auth settings on the duplicate entry) from invalidating the policy. We still record the
		// existing bundle on this policy's WAFState so that this policy's gateway(s) include the
		// bundle even if the policy that originally fetched it does not target the same gateway.
		if existing, alreadyFetched := output.Bundles[bundleKey]; alreadyFetched {
			policy.WAFState.Bundles[bundleKey] = existing
			continue
		}

		req := BuildLogFetchRequest(secLog.LogSource, auth, tlsCA)

		result, err := wafInput.Fetcher.FetchLogProfileBundle(ctx, req)
		if err != nil {
			logger.Error(
				err, "Failed to fetch WAF security log bundle",
				"resource", wafPolicy.Name,
			)
			if prev, ok := wafInput.PreviousBundles[bundleKey]; ok {
				cond := conditions.NewPolicyProgrammedStaleBundleWarning(LogBundleDescription(secLog.LogSource), err.Error())
				policy.Conditions = append(policy.Conditions, cond)
				output.Bundles[bundleKey] = prev
				policy.WAFState.Bundles[bundleKey] = prev
				continue
			}
			cond := conditions.NewPolicyNotProgrammedBundlePending(err.Error())
			policy.Conditions = append(policy.Conditions, cond)
			policy.WAFState.BundlePending = true
			continue
		}

		bundleData := &WAFBundleData{Data: result.Data, Checksum: result.Checksum}
		output.Bundles[bundleKey] = bundleData
		policy.WAFState.Bundles[bundleKey] = bundleData
	}
}

// expectedChecksum returns the ExpectedChecksum value from a BundleValidation, or empty string if nil.
func expectedChecksum(v *ngfAPIv1alpha1.BundleValidation) string {
	if v == nil || v.ExpectedChecksum == nil {
		return ""
	}
	return *v.ExpectedChecksum
}

// resolveBundleAuth resolves a BundleAuth reference into fetch.BundleAuth credentials.
// It looks up the referenced Secret from wafInput.Secrets and adds it to output.ReferencedWAFSecrets.
// bundleAuth must not be nil.
// Returns a non-nil *conditions.Condition on failure so callers can append it directly;
// uses NotFound for a missing Secret and Invalid for wrong/empty credential keys.
func resolveBundleAuth(
	bundleAuth *ngfAPIv1alpha1.BundleAuth,
	policyNamespace string,
	wafInput *WAFProcessingInput,
	output *WAFProcessingOutput,
) (*fetch.BundleAuth, *conditions.Condition) {
	secretNsName := types.NamespacedName{
		Namespace: policyNamespace,
		Name:      bundleAuth.SecretRef.Name,
	}

	secret, exists := wafInput.Secrets[secretNsName]
	if !exists {
		// Still track the secret so that a rebuild is triggered when the Secret appears.
		output.ReferencedWAFSecrets[secretNsName] = secret
		cond := conditions.NewPolicyRefsNotResolved(
			fmt.Sprintf("auth secret %q not found", secretNsName),
		)
		return nil, &cond
	}

	output.ReferencedWAFSecrets[secretNsName] = secret

	auth := &fetch.BundleAuth{}
	if token, ok := secret.Data[secrets.BundleTokenKey]; ok {
		auth.BearerToken = strings.TrimSpace(string(token))
		if auth.BearerToken == "" {
			cond := conditions.NewPolicyRefsNotResolved(
				fmt.Sprintf("auth secret %q has empty %q key", secretNsName, secrets.BundleTokenKey),
			)
			return nil, &cond
		}
	} else {
		auth.Username = strings.TrimSpace(string(secret.Data[secrets.BundleUsernameKey]))
		auth.Password = strings.TrimSpace(string(secret.Data[secrets.BundlePasswordKey]))
		if auth.Username == "" || auth.Password == "" {
			cond := conditions.NewPolicyRefsNotResolved(fmt.Sprintf(
				"auth secret %q must contain either %q or both %q and %q",
				secretNsName, secrets.BundleTokenKey, secrets.BundleUsernameKey, secrets.BundlePasswordKey,
			))
			return nil, &cond
		}
	}

	return auth, nil
}

// resolveTLSCA resolves a TLS CA secret reference into a PEM-encoded CA certificate byte slice.
// It looks up the referenced Secret from wafInput.Secrets and adds it to output.ReferencedWAFSecrets.
// tlsSecret must not be nil.
// Returns a non-nil *conditions.Condition on failure so callers can append it directly;
// uses NotFound for a missing Secret and Invalid for a missing ca.crt key.
func resolveTLSCA(
	tlsSecret *ngfAPIv1alpha1.LocalObjectReference,
	policyNamespace string,
	wafInput *WAFProcessingInput,
	output *WAFProcessingOutput,
) ([]byte, *conditions.Condition) {
	secretNsName := types.NamespacedName{
		Namespace: policyNamespace,
		Name:      tlsSecret.Name,
	}

	secret, exists := wafInput.Secrets[secretNsName]
	if !exists {
		// Still track the secret so that a rebuild is triggered when the Secret appears.
		output.ReferencedWAFSecrets[secretNsName] = secret
		cond := conditions.NewPolicyRefsNotResolved(
			fmt.Sprintf("TLS CA secret %q not found", secretNsName),
		)
		return nil, &cond
	}

	caData, ok := secret.Data[secrets.CAKey]
	if !ok {
		cond := conditions.NewPolicyRefsNotResolved(
			fmt.Sprintf("TLS CA secret %q missing %q key", secretNsName, secrets.CAKey),
		)
		return nil, &cond
	}

	if len(bytes.TrimSpace(caData)) == 0 {
		cond := conditions.NewPolicyRefsNotResolved(
			fmt.Sprintf("TLS CA secret %q has empty %q key", secretNsName, secrets.CAKey),
		)
		return nil, &cond
	}

	output.ReferencedWAFSecrets[secretNsName] = secret

	return caData, nil
}

// PLMPolicyBundleKey returns the WAFBundleKey for a PLM WAFPolicy's main policy bundle.
// The key is derived from the referenced APPolicy's namespace/name so that multiple WAFPolicies
// referencing the same APPolicy produce a single bundle key.
func PLMPolicyBundleKey(apPolicyNsName types.NamespacedName) WAFBundleKey {
	return WAFBundleKey(fmt.Sprintf("%s_%s", apPolicyNsName.Namespace, apPolicyNsName.Name))
}

// PLMLogBundleKey returns the WAFBundleKey for a PLM WAFPolicy's log profile bundle.
// The key is derived from the referenced APLogConf's namespace/name so that multiple WAFPolicies
// referencing the same APLogConf produce a single log bundle key.
func PLMLogBundleKey(
	policyNamespace string,
	ref *ngfAPIv1alpha1.APLogConfReference,
) WAFBundleKey {
	nsName := APLogConfRefNamespacedName(policyNamespace, ref)
	return WAFBundleKey(fmt.Sprintf(
		"log_%s_%s",
		nsName.Namespace,
		nsName.Name,
	))
}

// fetchPLMPolicyBundle fetches the policy bundle for a PLM-type WAFPolicy by reading the
// referenced APPolicy's status and downloading the bundle from S3.
func fetchPLMPolicyBundle(
	ctx context.Context,
	logger logr.Logger,
	wafPolicy *ngfAPIv1alpha1.WAFPolicy,
	policy *Policy,
	wafInput *WAFProcessingInput,
	output *WAFProcessingOutput,
) {
	if wafInput.PLMFetcher == nil {
		cond := conditions.NewPolicyNotAcceptedPLMNotConfigured()
		policy.Conditions = append(policy.Conditions, cond)
		policy.Valid = false
		return
	}

	if wafPolicy.Spec.PolicyRef == nil || wafPolicy.Spec.PolicyRef.APPolicyRef == nil {
		return
	}

	nsName := APPolicyRefNamespacedName(wafPolicy.Namespace, wafPolicy.Spec.PolicyRef.APPolicyRef)

	// Check cross-namespace reference permission.
	if !validatePLMAPolicyReference(wafPolicy, policy, wafInput, nsName) {
		return
	}

	apPolicy, status, ok := getPLMAPPolicyStatus(policy, wafInput, nsName)
	if apPolicy != nil {
		output.ReferencedAPPolicies[nsName] = apPolicy
	}
	if !ok {
		return
	}

	bundleKey := PLMPolicyBundleKey(nsName)

	// Multiple WAFPolicies may reference the same APPolicy and therefore produce the same
	// bundleKey. Once the bundle has been fetched, skip subsequent policies with the same key
	// to avoid redundant S3 calls and to prevent a failed fetch from overwriting a successful one.
	if existing, alreadyFetched := output.Bundles[bundleKey]; alreadyFetched {
		policy.WAFState.Bundles[bundleKey] = existing
		return
	}

	creds, tlsCfg, err := plmFetchCredentials(wafInput)
	if err != nil {
		if prev, ok := handlePLMBundleFetchError(policy, wafInput.PreviousBundles, bundleKey, "policy bundle", err); ok {
			output.Bundles[bundleKey] = prev
		}
		return
	}

	data, err := wafInput.PLMFetcher.FetchBundle(
		ctx,
		status.Bundle.Location,
		status.Bundle.SHA256,
		creds,
		tlsCfg,
	)
	if err != nil {
		logger.Error(
			err, "Failed to fetch PLM policy bundle",
			"resource", wafPolicy.Name,
			"apPolicy", nsName,
		)
		if prev, ok := handlePLMBundleFetchError(policy, wafInput.PreviousBundles, bundleKey, "policy bundle", err); ok {
			output.Bundles[bundleKey] = prev
		}
		return
	}

	bundleData := &WAFBundleData{Data: data, Checksum: status.Bundle.SHA256}
	output.Bundles[bundleKey] = bundleData
	policy.WAFState.Bundles[bundleKey] = bundleData
}

func validatePLMAPolicyReference(
	wafPolicy *ngfAPIv1alpha1.WAFPolicy,
	policy *Policy,
	wafInput *WAFProcessingInput,
	nsName types.NamespacedName,
) bool {
	if nsName.Namespace == wafPolicy.Namespace || wafInput.RefGrantResolver == nil {
		return true
	}

	if wafInput.RefGrantResolver.refAllowed(toAPPolicy(nsName), fromWAFPolicy(wafPolicy.Namespace)) {
		return true
	}

	cond := conditions.NewPolicyRefsNotPermitted(
		fmt.Sprintf("cross-namespace reference to APPolicy %q not permitted by ReferenceGrant", nsName),
	)
	policy.Conditions = append(policy.Conditions, cond)
	policy.Valid = false

	return false
}

func getPLMAPPolicyStatus(
	policy *Policy,
	wafInput *WAFProcessingInput,
	nsName types.NamespacedName,
) (*unstructured.Unstructured, *wafv1.APPolicyStatus, bool) {
	apPolicy, exists := wafInput.APPolicies[nsName]
	if !exists {
		cond := conditions.NewPolicyRefsNotResolved(
			fmt.Sprintf("APPolicy %q not found", nsName),
		)
		policy.Conditions = append(policy.Conditions, cond)
		policy.Valid = false

		return nil, nil, false
	}

	status, err := wafv1.ParseAPPolicyStatus(apPolicy)
	if err != nil {
		cond := conditions.NewPolicyRefsNotResolved(
			fmt.Sprintf("failed to parse APPolicy %q status: %v", nsName, err),
		)
		policy.Conditions = append(policy.Conditions, cond)
		policy.WAFState.BundlePending = true

		return apPolicy, nil, false
	}

	if status.Bundle == nil {
		cond := conditions.NewPolicyRefsNotResolved(
			fmt.Sprintf("APPolicy %q bundle is not ready (state: unknown)", nsName),
		)
		policy.Conditions = append(policy.Conditions, cond)
		policy.WAFState.BundlePending = true

		return apPolicy, nil, false
	}

	if status.Bundle.State == wafv1.BundleStateInvalid {
		cond := conditions.NewPolicyRefsNotResolved(
			fmt.Sprintf("APPolicy %q bundle is invalid (state: %s)", nsName, status.Bundle.State),
		)
		policy.Conditions = append(policy.Conditions, cond)
		policy.Valid = false

		return apPolicy, nil, false
	}

	if status.Bundle.State != wafv1.BundleStateReady {
		cond := conditions.NewPolicyRefsNotResolved(
			fmt.Sprintf("APPolicy %q bundle is not ready (state: %s)", nsName, status.Bundle.State),
		)
		policy.Conditions = append(policy.Conditions, cond)
		policy.WAFState.BundlePending = true

		return apPolicy, nil, false
	}

	return apPolicy, status, true
}

// fetchPLMSecurityLogBundles fetches log profile bundles for PLM-type WAFPolicy SecurityLog entries
// that reference APLogConf CRDs.
func fetchPLMSecurityLogBundles(
	ctx context.Context,
	logger logr.Logger,
	wafPolicy *ngfAPIv1alpha1.WAFPolicy,
	policy *Policy,
	wafInput *WAFProcessingInput,
	output *WAFProcessingOutput,
) {
	for _, secLog := range wafPolicy.Spec.SecurityLogs {
		if secLog.LogRef == nil || secLog.LogRef.APLogConfRef == nil {
			// DefaultProfile or other source — no PLM bundle to fetch.
			continue
		}
		ref := secLog.LogRef.APLogConfRef

		if wafInput.PLMFetcher == nil {
			// PLM not configured but we have an APLogConfRef — should not happen due to CEL,
			// but guard against it.
			logger.V(1).Info(
				"APLogConfRef set but PLM is not configured, skipping PLM log bundle fetch",
				"resource", wafPolicy.Name,
				"apLogConfRef", ref.Name,
			)
			continue
		}

		fetchPLMSecurityLogBundle(
			ctx,
			logger,
			wafPolicy,
			policy,
			wafInput,
			output,
			ref,
		)
	}
}

func fetchPLMSecurityLogBundle(
	ctx context.Context,
	logger logr.Logger,
	wafPolicy *ngfAPIv1alpha1.WAFPolicy,
	policy *Policy,
	wafInput *WAFProcessingInput,
	output *WAFProcessingOutput,
	ref *ngfAPIv1alpha1.APLogConfReference,
) {
	nsName := APLogConfRefNamespacedName(wafPolicy.Namespace, ref)
	if !validatePLMAPLogConfReference(wafPolicy, policy, wafInput, nsName) {
		return
	}

	if apLogConf, exists := wafInput.APLogConfs[nsName]; exists {
		output.ReferencedAPLogConfs[nsName] = apLogConf
	}

	bundleKey := PLMLogBundleKey(wafPolicy.Namespace, ref)
	// Multiple WAFPolicies may reference the same APLogConf and therefore produce the same
	// bundleKey. Once the bundle has been fetched, skip subsequent policies with the same key
	// to avoid redundant S3 calls. We still record the existing bundle on this policy's WAFState
	// so that this policy's gateway(s) include the bundle even if the policy that originally
	// fetched it does not target the same gateway.
	if existing, alreadyFetched := output.Bundles[bundleKey]; alreadyFetched {
		policy.WAFState.Bundles[bundleKey] = existing
		return
	}

	status, ok := getPLMAPLogConfStatus(policy, wafInput, nsName)
	if !ok {
		return
	}

	bundleData, ok := fetchPLMLogBundleData(
		ctx,
		logger,
		wafPolicy,
		policy,
		wafInput,
		nsName,
		bundleKey,
		status,
	)
	if !ok {
		return
	}

	output.Bundles[bundleKey] = bundleData
	policy.WAFState.Bundles[bundleKey] = bundleData
}

// APLogConfRefNamespacedName returns the namespaced name for an APLogConf reference,
// defaulting to defaultNamespace when the reference does not specify one.
func APLogConfRefNamespacedName(
	defaultNamespace string,
	ref *ngfAPIv1alpha1.APLogConfReference,
) types.NamespacedName {
	targetNs := defaultNamespace
	if ref.Namespace != nil {
		targetNs = *ref.Namespace
	}

	return types.NamespacedName{Namespace: targetNs, Name: ref.Name}
}

// APPolicyRefNamespacedName returns the namespaced name for an APPolicy reference,
// defaulting to defaultNamespace when the reference does not specify one.
func APPolicyRefNamespacedName(
	defaultNamespace string,
	ref *ngfAPIv1alpha1.APPolicyReference,
) types.NamespacedName {
	targetNs := defaultNamespace
	if ref.Namespace != nil {
		targetNs = *ref.Namespace
	}

	return types.NamespacedName{Namespace: targetNs, Name: ref.Name}
}

func validatePLMAPLogConfReference(
	wafPolicy *ngfAPIv1alpha1.WAFPolicy,
	policy *Policy,
	wafInput *WAFProcessingInput,
	nsName types.NamespacedName,
) bool {
	if nsName.Namespace == wafPolicy.Namespace || wafInput.RefGrantResolver == nil {
		return true
	}

	if wafInput.RefGrantResolver.refAllowed(toAPLogConf(nsName), fromWAFPolicy(wafPolicy.Namespace)) {
		return true
	}

	cond := conditions.NewPolicyRefsNotPermitted(
		fmt.Sprintf("cross-namespace reference to APLogConf %q not permitted by ReferenceGrant", nsName),
	)
	policy.Conditions = append(policy.Conditions, cond)
	policy.Valid = false

	return false
}

func getPLMAPLogConfStatus(
	policy *Policy,
	wafInput *WAFProcessingInput,
	nsName types.NamespacedName,
) (*wafv1.APLogConfStatus, bool) {
	apLogConf, exists := wafInput.APLogConfs[nsName]
	if !exists {
		cond := conditions.NewPolicyRefsNotResolved(
			fmt.Sprintf("APLogConf %q not found", nsName),
		)
		policy.Conditions = append(policy.Conditions, cond)
		policy.Valid = false

		return nil, false
	}

	status, err := wafv1.ParseAPLogConfStatus(apLogConf)
	if err != nil {
		cond := conditions.NewPolicyRefsNotResolved(
			fmt.Sprintf("failed to parse APLogConf %q status: %v", nsName, err),
		)
		policy.Conditions = append(policy.Conditions, cond)
		policy.WAFState.BundlePending = true

		return nil, false
	}

	if status.Bundle != nil && status.Bundle.State == wafv1.BundleStateReady {
		return status, true
	}

	if status.Bundle != nil && status.Bundle.State == wafv1.BundleStateInvalid {
		cond := conditions.NewPolicyRefsNotResolved(
			fmt.Sprintf("APLogConf %q bundle is invalid (state: %s)", nsName, status.Bundle.State),
		)
		policy.Conditions = append(policy.Conditions, cond)
		policy.Valid = false

		return nil, false
	}

	state := "unknown"
	if status.Bundle != nil {
		state = status.Bundle.State
	}

	cond := conditions.NewPolicyRefsNotResolved(
		fmt.Sprintf("APLogConf %q bundle is not ready (state: %s)", nsName, state),
	)
	policy.Conditions = append(policy.Conditions, cond)
	policy.WAFState.BundlePending = true

	return nil, false
}

func fetchPLMLogBundleData(
	ctx context.Context,
	logger logr.Logger,
	wafPolicy *ngfAPIv1alpha1.WAFPolicy,
	policy *Policy,
	wafInput *WAFProcessingInput,
	nsName types.NamespacedName,
	bundleKey WAFBundleKey,
	status *wafv1.APLogConfStatus,
) (*WAFBundleData, bool) {
	creds, tlsCfg, err := plmFetchCredentials(wafInput)
	if err != nil {
		return handlePLMBundleFetchError(
			policy,
			wafInput.PreviousBundles,
			bundleKey,
			fmt.Sprintf("log bundle (APLogConf %s)", nsName),
			err,
		)
	}

	data, err := wafInput.PLMFetcher.FetchBundle(
		ctx,
		status.Bundle.Location,
		status.Bundle.SHA256,
		creds,
		tlsCfg,
	)
	if err == nil {
		return &WAFBundleData{Data: data, Checksum: status.Bundle.SHA256}, true
	}

	logger.Error(
		err, "Failed to fetch PLM log bundle",
		"resource", wafPolicy.Name,
		"apLogConf", nsName,
	)
	return handlePLMBundleFetchError(
		policy,
		wafInput.PreviousBundles,
		bundleKey,
		fmt.Sprintf("log bundle (APLogConf %s)", nsName),
		err,
	)
}

func plmFetchCredentials(wafInput *WAFProcessingInput) (*s3fetch.Credentials, *s3fetch.TLSConfig, error) {
	if wafInput.PLMResolvedSecrets == nil {
		return nil, nil, nil
	}

	return wafInput.PLMResolvedSecrets.Credentials,
		wafInput.PLMResolvedSecrets.TLS,
		wafInput.PLMResolvedSecrets.ResolutionError
}

// handlePLMBundleFetchError handles a failed PLM bundle fetch by falling back to a previously fetched bundle
// if one exists (stale-bundle warning), or marking the policy as pending if no previous bundle is available
// (fail-closed). Returns the fallback bundle data and true if a previous bundle was used.
func handlePLMBundleFetchError(
	policy *Policy,
	previousBundles map[WAFBundleKey]*WAFBundleData,
	bundleKey WAFBundleKey,
	bundleDescription string,
	err error,
) (*WAFBundleData, bool) {
	if prev, ok := previousBundles[bundleKey]; ok {
		cond := conditions.NewPolicyProgrammedStaleBundleWarning(bundleDescription, err.Error())
		policy.Conditions = append(policy.Conditions, cond)
		policy.WAFState.Bundles[bundleKey] = prev

		return prev, true
	}

	cond := conditions.NewPolicyNotProgrammedBundlePending(err.Error())
	policy.Conditions = append(policy.Conditions, cond)
	policy.WAFState.BundlePending = true

	return nil, false
}

// resolvePLMSecrets resolves PLM S3 credentials and TLS config from cluster Secrets.
// plmSecretNames maps each secret NamespacedName to its PLMRole(s).
func resolvePLMSecrets(
	logger logr.Logger,
	clusterSecrets map[types.NamespacedName]*corev1.Secret,
	plmSecretNames map[types.NamespacedName][]PLMRole,
) *PLMResolvedSecrets {
	if len(plmSecretNames) == 0 {
		return nil
	}

	result := &PLMResolvedSecrets{}
	resolutionErrors := make([]error, 0)

	for nsName, roles := range plmSecretNames {
		secret, ok := clusterSecrets[nsName]
		if !ok {
			err := fmt.Errorf("configured secret %q not found", nsName)
			logger.Error(
				err, "PLM secret is not available",
				"secret", nsName,
				"roles", roles,
			)
			resolutionErrors = append(resolutionErrors, err)
			continue
		}

		for _, role := range roles {
			switch role {
			case PLMRoleCredentials:
				accessKeyID, secretAccessKey, err := resolvePLMCredentials(secret)
				if err != nil {
					logger.Error(
						err, "PLM secret is invalid",
						"secret", nsName,
						"role", role,
					)
					resolutionErrors = append(
						resolutionErrors,
						fmt.Errorf("configured %s secret %q is invalid: %w", role, nsName, err),
					)
					continue
				}

				result.Credentials = &s3fetch.Credentials{
					AccessKeyID:     accessKeyID,
					SecretAccessKey: secretAccessKey,
				}
			case PLMRoleCA:
				caData, err := resolvePLMCA(secret)
				if err != nil {
					logger.Error(
						err, "PLM secret is invalid",
						"secret", nsName,
						"role", role,
					)
					resolutionErrors = append(
						resolutionErrors,
						fmt.Errorf("configured %s secret %q is invalid: %w", role, nsName, err),
					)
					continue
				}

				if result.TLS == nil {
					result.TLS = &s3fetch.TLSConfig{}
				}
				result.TLS.CAData = caData
			case PLMRoleClientSSL:
				certData, keyData, err := resolvePLMClientSSL(secret)
				if err != nil {
					logger.Error(
						err, "PLM secret is invalid",
						"secret", nsName,
						"role", role,
					)
					resolutionErrors = append(
						resolutionErrors,
						fmt.Errorf("configured %s secret %q is invalid: %w", role, nsName, err),
					)
					continue
				}

				if result.TLS == nil {
					result.TLS = &s3fetch.TLSConfig{}
				}
				result.TLS.CertData = certData
				result.TLS.KeyData = keyData
			}
		}
	}

	if len(resolutionErrors) > 0 {
		result.ResolutionError = errors.Join(resolutionErrors...)
	}

	return result
}

func resolvePLMCredentials(secret *corev1.Secret) (string, string, error) {
	secretAccessKey, ok := secret.Data[secrets.PLMS3Secret]
	if !ok {
		return "", "", fmt.Errorf("missing expected key %q", secrets.PLMS3Secret)
	}

	trimmedSecretAccessKey := strings.TrimSpace(string(secretAccessKey))
	if trimmedSecretAccessKey == "" {
		return "", "", fmt.Errorf("key %q must not be empty", secrets.PLMS3Secret)
	}

	return plmDefaultAccessKeyID, trimmedSecretAccessKey, nil
}

func resolvePLMCA(secret *corev1.Secret) ([]byte, error) {
	// Only validate Secret shape here so we can log which Kubernetes Secret is misconfigured.
	// TLS content validation happens later in the S3 fetcher when the assembled TLSConfig is used.
	caData, ok := secret.Data[secrets.CAKey]
	if !ok {
		return nil, fmt.Errorf("missing expected key %q", secrets.CAKey)
	}

	return caData, nil
}

func resolvePLMClientSSL(secret *corev1.Secret) ([]byte, []byte, error) {
	// Only validate Secret shape here so we can log which Kubernetes Secret is misconfigured.
	// TLS content validation happens later in the S3 fetcher when the assembled TLSConfig is used.
	certData, ok := secret.Data[secrets.TLSCertKey]
	if !ok {
		return nil, nil, fmt.Errorf("missing expected key %q", secrets.TLSCertKey)
	}

	keyData, ok := secret.Data[secrets.TLSKeyKey]
	if !ok {
		return nil, nil, fmt.Errorf("missing expected key %q", secrets.TLSKeyKey)
	}

	return certData, keyData, nil
}

// policySourceHasPolling returns true when the WAFPolicy's PolicySource has polling enabled.
func policySourceHasPolling(spec ngfAPIv1alpha1.WAFPolicySpec) bool {
	return spec.PolicySource != nil &&
		spec.PolicySource.Polling != nil &&
		spec.PolicySource.Polling.Enabled
}

// logSourceHasPolling returns true when a SecurityLog's LogSource has polling enabled.
func logSourceHasPolling(ls *ngfAPIv1alpha1.LogSource) bool {
	return ls != nil &&
		ls.Polling != nil &&
		ls.Polling.Enabled
}

// pollingGroupEntry pairs a graph Policy with its underlying WAFPolicy source and
// a flag indicating whether polling is enabled for this particular bundle reference.
type pollingGroupEntry struct {
	policy     *Policy
	source     *ngfAPIv1alpha1.WAFPolicy
	hasPolling bool
}

// validateWAFPollingConsistency invalidates WAF policies that share the same upstream
// bundle (PolicyBundleKey or LogBundleKey) but differ in polling settings (enabled vs. disabled).
//
// Two policies that flatten to the same file on disk must agree on polling; otherwise the
// polled policy will eventually receive a new bundle version while the non-polled policy
// expects the file to remain unchanged.
//
// When a conflict is detected the oldest policy (by creation timestamp, then namespace/name)
// wins and all others are marked invalid with a Conflicted condition.
func validateWAFPollingConsistency(processedPolicies map[PolicyKey]*Policy) {
	validatePolicyBundlePolling(processedPolicies)
	validateLogBundlePolling(processedPolicies)
}

// validatePolicyBundlePolling checks policy-bundle polling consistency.
func validatePolicyBundlePolling(processedPolicies map[PolicyKey]*Policy) {
	groups := make(map[WAFBundleKey][]pollingGroupEntry)

	for key, policy := range processedPolicies {
		if key.GVK.Kind != kinds.WAFPolicy || !policy.Valid {
			continue
		}
		wp, ok := policy.Source.(*ngfAPIv1alpha1.WAFPolicy)
		if !ok || wp.Spec.PolicySource == nil {
			continue
		}
		polBundleKey := PolicyBundleKey(wp.Spec)
		if polBundleKey == "" {
			continue
		}
		groups[polBundleKey] = append(groups[polBundleKey], pollingGroupEntry{
			policy:     policy,
			source:     wp,
			hasPolling: policySourceHasPolling(wp.Spec),
		})
	}

	invalidatePollingConflicts(groups, "policy bundles")
}

// validateLogBundlePolling checks security-log-bundle polling consistency.
func validateLogBundlePolling(processedPolicies map[PolicyKey]*Policy) {
	groups := make(map[WAFBundleKey][]pollingGroupEntry)

	for key, policy := range processedPolicies {
		if key.GVK.Kind != kinds.WAFPolicy || !policy.Valid {
			continue
		}
		wp, ok := policy.Source.(*ngfAPIv1alpha1.WAFPolicy)
		if !ok {
			continue
		}
		for _, sl := range wp.Spec.SecurityLogs {
			if sl.LogSource == nil {
				continue
			}
			logBundleKey := LogBundleKey(sl.LogSource)
			if logBundleKey == "" {
				continue
			}
			groups[logBundleKey] = append(groups[logBundleKey], pollingGroupEntry{
				policy:     policy,
				source:     wp,
				hasPolling: logSourceHasPolling(sl.LogSource),
			})
		}
	}

	invalidatePollingConflicts(groups, "security log bundles")
}

// invalidatePollingConflicts detects groups of WAFPolicies that share the same upstream bundle
// but differ in polling configuration. Within each conflicting group the oldest policy wins
// (by creation timestamp, then namespace/name) and all others are marked invalid.
// bundleKind is a human-readable label (e.g. "policy bundles" or "security log bundles") used
// in the conflict condition message.
func invalidatePollingConflicts(groups map[WAFBundleKey][]pollingGroupEntry, bundleKind string) {
	for _, entries := range groups {
		if len(entries) < 2 {
			continue
		}

		// Determine if there is a mix of entries with and without polling.
		somePolling, someNoPolling := false, false
		for _, e := range entries {
			if e.hasPolling {
				somePolling = true
			} else {
				someNoPolling = true
			}
		}
		// No conflict if all entries either have polling or none have polling.
		if !somePolling || !someNoPolling {
			continue
		}

		// Sort the entries so that the oldest policy comes first.
		// Ordered by creation timestamp, then namespace/name.
		sort.Slice(entries, func(i, j int) bool {
			return ngfsort.LessClientObject(entries[i].source, entries[j].source)
		})

		winner := entries[0]
		for _, e := range entries[1:] {
			if e.policy.Valid {
				e.policy.Valid = false
				e.policy.Conditions = append(
					e.policy.Conditions,
					conditions.NewPolicyConflicted(fmt.Sprintf(
						"Conflicts with WAFPolicy %s/%s: %s share the same"+
							" upstream identity but differ in polling configuration",
						winner.source.Namespace, winner.source.Name, bundleKind,
					)),
				)
			}
		}
	}
}
