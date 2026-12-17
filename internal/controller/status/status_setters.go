package status

import (
	"fmt"
	"slices"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	inference "sigs.k8s.io/gateway-api-inference-extension/api/v1"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	ngfAPI "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/conditions"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
)

func newNginxGatewayStatusSetter(status ngfAPI.NginxGatewayStatus) Setter {
	return func(obj client.Object) (wasSet bool) {
		ng := helpers.MustCastObject[*ngfAPI.NginxGateway](obj)

		if ConditionsEqual(ng.Status.Conditions, status.Conditions) {
			return false
		}

		ng.Status = status
		return true
	}
}

// gatewayConditionTypes are the Gateway condition types NGF writes. Conditions of any other type
// are owned by other controllers and must be preserved.
var gatewayConditionTypes = map[string]struct{}{
	string(gatewayv1.GatewayConditionAccepted):                       {},
	string(gatewayv1.GatewayConditionProgrammed):                     {},
	string(gatewayv1.GatewayConditionInsecureFrontendValidationMode): {},
	string(conditions.GatewayResolvedRefs):                           {},
	string(conditions.AccessPolicyAffected):                          {},
	string(conditions.ClientSettingsPolicyAffected):                  {},
	string(conditions.ObservabilityPolicyAffected):                   {},
	string(conditions.PayloadProcessorPolicyAffected):                {},
	string(conditions.ProxySettingsPolicyAffected):                   {},
	string(conditions.RateLimitPolicyAffected):                       {},
	string(conditions.SnippetsPolicyAffected):                        {},
	string(conditions.WAFPolicyAffected):                             {},
}

// listenerConditionTypes are the Listener condition types NGF writes.
var listenerConditionTypes = map[string]struct{}{
	string(gatewayv1.ListenerConditionAccepted):             {},
	string(gatewayv1.ListenerConditionProgrammed):           {},
	string(gatewayv1.ListenerConditionResolvedRefs):         {},
	string(gatewayv1.ListenerConditionConflicted):           {},
	string(gatewayv1.ListenerConditionOverlappingTLSConfig): {},
}

// withForeignConditions returns newConds followed by every condition in liveConds whose type is not in ownedTypes.
func withForeignConditions(newConds, liveConds []metav1.Condition, ownedTypes map[string]struct{}) []metav1.Condition {
	var foreign []metav1.Condition
	for _, c := range liveConds {
		if _, owned := ownedTypes[c.Type]; !owned {
			foreign = append(foreign, c)
		}
	}

	if len(foreign) == 0 {
		return newConds
	}

	return append(slices.Clone(newConds), foreign...)
}

func newGatewayStatusSetter(status gatewayv1.GatewayStatus) Setter {
	return func(obj client.Object) (wasSet bool) {
		gw := helpers.MustCastObject[*gatewayv1.Gateway](obj)

		// The closure is retried on conflict, so build the merged status on a copy instead of mutating status.
		fullStatus := status
		fullStatus.Conditions = withForeignConditions(status.Conditions, gw.Status.Conditions, gatewayConditionTypes)
		fullStatus.Listeners = slices.Clone(status.Listeners)

		for i, ls := range fullStatus.Listeners {
			for _, liveLS := range gw.Status.Listeners {
				if liveLS.Name == ls.Name {
					fullStatus.Listeners[i].Conditions = withForeignConditions(
						ls.Conditions,
						liveLS.Conditions,
						listenerConditionTypes,
					)
					break
				}
			}
		}

		if gwStatusEqual(gw.Status, fullStatus) {
			return false
		}

		gw.Status = fullStatus
		return true
	}
}

func gwStatusEqual(prev, cur gatewayv1.GatewayStatus) bool {
	addressesEqual := slices.EqualFunc(prev.Addresses, cur.Addresses, func(a1, a2 gatewayv1.GatewayStatusAddress) bool {
		if !helpers.EqualPointers(a1.Type, a2.Type) {
			return false
		}

		return a1.Value == a2.Value
	})

	if !addressesEqual {
		return false
	}

	if !ConditionsEqual(prev.Conditions, cur.Conditions) {
		return false
	}

	if !helpers.EqualPointers(prev.AttachedListenerSets, cur.AttachedListenerSets) {
		return false
	}

	return slices.EqualFunc(prev.Listeners, cur.Listeners, func(s1, s2 gatewayv1.ListenerStatus) bool {
		if s1.Name != s2.Name {
			return false
		}

		if s1.AttachedRoutes != s2.AttachedRoutes {
			return false
		}

		if !ConditionsEqual(s1.Conditions, s2.Conditions) {
			return false
		}

		return slices.EqualFunc(s1.SupportedKinds, s2.SupportedKinds, supportedKindEqual)
	})
}

// routeStatusOf returns the RouteStatus of a Route. Every Route kind NGF writes status for must have a case here.
func routeStatusOf(route client.Object) *gatewayv1.RouteStatus {
	switch r := route.(type) {
	case *gatewayv1.HTTPRoute:
		return &r.Status.RouteStatus
	case *gatewayv1.GRPCRoute:
		return &r.Status.RouteStatus
	case *gatewayv1.TLSRoute:
		return &r.Status.RouteStatus
	case *gatewayv1.TCPRoute:
		return &r.Status.RouteStatus
	case *gatewayv1.UDPRoute:
		return &r.Status.RouteStatus
	case *ngfAPI.MCPRoute:
		return &r.Status.RouteStatus
	default:
		panic(fmt.Sprintf("unsupported route type %T", route))
	}
}

// newRouteStatusSetter creates a Setter that sets the status of any Route kind supported by routeStatusOf.
func newRouteStatusSetter(status gatewayv1.RouteStatus, gatewayCtlrName string) Setter {
	return func(object client.Object) (wasSet bool) {
		liveStatus := routeStatusOf(object)

		// keep all the parent statuses that belong to other controllers
		fullStatus := status
		fullStatus.Parents = append(
			slices.Clone(status.Parents),
			entriesNotOwnedBy(liveStatus.Parents, routeParentOwnedBy(gatewayCtlrName))...,
		)

		if routeStatusEqual(gatewayCtlrName, liveStatus.Parents, fullStatus.Parents) {
			return false
		}

		*liveStatus = fullStatus

		return true
	}
}

// entriesNotOwnedBy returns the entries for which owned returns false. These are the entries written by
// other controllers, which must be preserved when NGF writes its own entries.
func entriesNotOwnedBy[T any](entries []T, owned func(T) bool) []T {
	var others []T

	for _, entry := range entries {
		if !owned(entry) {
			others = append(others, entry)
		}
	}

	return others
}

func routeParentOwnedBy(gatewayCtlrName string) func(gatewayv1.RouteParentStatus) bool {
	return func(p gatewayv1.RouteParentStatus) bool {
		return p.ControllerName == gatewayv1.GatewayController(gatewayCtlrName)
	}
}

func policyAncestorOwnedBy(gatewayCtlrName string) func(gatewayv1.PolicyAncestorStatus) bool {
	return func(a gatewayv1.PolicyAncestorStatus) bool {
		return a.ControllerName == gatewayv1.GatewayController(gatewayCtlrName)
	}
}

func controllerStatusOwnedBy(gatewayCtlrName string) func(ngfAPI.ControllerStatus) bool {
	return func(s ngfAPI.ControllerStatus) bool {
		return s.ControllerName == gatewayv1.GatewayController(gatewayCtlrName)
	}
}

// statusEntriesEqual reports whether prev and cur contain the same entries, ignoring their order.
// Since other controllers may update a status we can't assume anything about the order of its entries,
// and we have to ignore entries written by other controllers when checking for equality.
// Therefore, we can't use slices.EqualFunc here because it cares about the order.
//
// An entry of prev is only required to be in cur if ours returns true for it. Every entry of cur is required to be
// in prev.
func statusEntriesEqual[T any](prev, cur []T, ours func(T) bool, equal func(a, b T) bool) bool {
	// First, we check if the prev status has any of our entries that are no longer present in the cur status.
	for _, prevEntry := range prev {
		if !ours(prevEntry) {
			continue
		}

		exists := slices.ContainsFunc(cur, func(curEntry T) bool {
			return equal(prevEntry, curEntry)
		})

		if !exists {
			return false
		}
	}

	// Then, we check if the cur status has any entries that are no longer present in the prev status.
	for _, curEntry := range cur {
		exists := slices.ContainsFunc(prev, func(prevEntry T) bool {
			return equal(curEntry, prevEntry)
		})

		if !exists {
			return false
		}
	}

	return true
}

func routeStatusEqual(gatewayCtlrName string, prevParents, curParents []gatewayv1.RouteParentStatus) bool {
	return statusEntriesEqual(prevParents, curParents, routeParentOwnedBy(gatewayCtlrName), routeParentStatusEqual)
}

func routeParentStatusEqual(p1, p2 gatewayv1.RouteParentStatus) bool {
	if p1.ControllerName != p2.ControllerName {
		return false
	}

	if p1.ParentRef.Name != p2.ParentRef.Name {
		return false
	}

	if !helpers.EqualPointers(p1.ParentRef.Namespace, p2.ParentRef.Namespace) {
		return false
	}

	if !helpers.EqualPointers(p1.ParentRef.SectionName, p2.ParentRef.SectionName) {
		return false
	}

	if !helpers.EqualPointers(p1.ParentRef.Kind, p2.ParentRef.Kind) {
		return false
	}

	return ConditionsEqual(p1.Conditions, p2.Conditions)
}

func newGatewayClassStatusSetter(status gatewayv1.GatewayClassStatus) Setter {
	return func(obj client.Object) (wasSet bool) {
		gc := helpers.MustCastObject[*gatewayv1.GatewayClass](obj)

		if gcStatusEqual(gc.Status, status) {
			return false
		}

		gc.Status = status
		return true
	}
}

func gcStatusEqual(prev, cur gatewayv1.GatewayClassStatus) bool {
	if !ConditionsEqual(prev.Conditions, cur.Conditions) {
		return false
	}

	return slices.EqualFunc(prev.SupportedFeatures, cur.SupportedFeatures, func(f1, f2 gatewayv1.SupportedFeature) bool {
		return f1.Name == f2.Name
	})
}

// newPolicyStatusSetter creates a Setter that sets the status of a BackendTLSPolicy or an NGF Policy.
func newPolicyStatusSetter(status gatewayv1.PolicyStatus, gatewayCtlrName string) Setter {
	return func(object client.Object) (wasSet bool) {
		var (
			prevStatus gatewayv1.PolicyStatus
			setStatus  func(gatewayv1.PolicyStatus)
		)

		switch policy := object.(type) {
		case *gatewayv1.BackendTLSPolicy:
			prevStatus = policy.Status
			setStatus = func(s gatewayv1.PolicyStatus) { policy.Status = s }
		case policies.Policy:
			prevStatus = policy.GetPolicyStatus()
			setStatus = policy.SetPolicyStatus
		default:
			panic(fmt.Sprintf("unsupported policy type %T", object))
		}

		// keep all the ancestor statuses that belong to other controllers
		fullStatus := status
		fullStatus.Ancestors = append(
			entriesNotOwnedBy(prevStatus.Ancestors, policyAncestorOwnedBy(gatewayCtlrName)),
			status.Ancestors...,
		)

		if policyStatusEqual(gatewayCtlrName, prevStatus, fullStatus) {
			return false
		}

		setStatus(fullStatus)
		return true
	}
}

func policyStatusEqual(gatewayCtlrName string, prev, cur gatewayv1.PolicyStatus) bool {
	return statusEntriesEqual(prev.Ancestors, cur.Ancestors, policyAncestorOwnedBy(gatewayCtlrName), ancestorStatusEqual)
}

// groupsEqual returns whether two API group pointers refer to the same API group.
// Groups are considered equal if EqualPointers would consider them equal, or if they are
// different representations of the Kubernetes core API group: nil, "", and "core" are all
// treated as equivalent.
func groupsEqual[T ~string](g1, g2 *T) bool {
	normalize := func(g *T) T {
		if g == nil {
			return ""
		}
		if string(*g) == "core" {
			return ""
		}

		return *g
	}

	return normalize(g1) == normalize(g2)
}

func ancestorStatusEqual(p1, p2 gatewayv1.PolicyAncestorStatus) bool {
	if p1.ControllerName != p2.ControllerName {
		return false
	}

	if p1.AncestorRef.Name != p2.AncestorRef.Name {
		return false
	}

	if !helpers.EqualPointers(p1.AncestorRef.Namespace, p2.AncestorRef.Namespace) {
		return false
	}

	if !groupsEqual(p1.AncestorRef.Group, p2.AncestorRef.Group) {
		return false
	}

	if !helpers.EqualPointers(p1.AncestorRef.Kind, p2.AncestorRef.Kind) {
		return false
	}
	// we ignore the rest of the AncestorRef fields because we do not set them

	return ConditionsEqual(p1.Conditions, p2.Conditions)
}

// controllerStatusesOf returns the controller statuses of a resource that reports status per controller.
// Every such resource kind NGF writes status for must have a case here.
func controllerStatusesOf(obj client.Object) *[]ngfAPI.ControllerStatus {
	switch o := obj.(type) {
	case *ngfAPI.SnippetsFilter:
		return &o.Status.Controllers
	case *ngfAPI.AuthenticationFilter:
		return &o.Status.Controllers
	case *ngfAPI.ExternalLoadBalancer:
		return &o.Status.Controllers
	default:
		panic(fmt.Sprintf("unsupported resource type %T", obj))
	}
}

// newControllerStatusSetter creates a Setter that sets the controller statuses of a SnippetsFilter,
// an AuthenticationFilter or an ExternalLoadBalancer.
func newControllerStatusSetter(controllers []ngfAPI.ControllerStatus, gatewayCtlrName string) Setter {
	return func(obj client.Object) (wasSet bool) {
		liveControllers := controllerStatusesOf(obj)

		// keep all the controller statuses that belong to other controllers
		fullControllers := append(
			entriesNotOwnedBy(*liveControllers, controllerStatusOwnedBy(gatewayCtlrName)),
			controllers...,
		)

		if controllerStatusesEqual(gatewayCtlrName, *liveControllers, fullControllers) {
			return false
		}

		*liveControllers = fullControllers
		return true
	}
}

func controllerStatusesEqual(gatewayCtlrName string, prevStatus, curStatus []ngfAPI.ControllerStatus) bool {
	return statusEntriesEqual(prevStatus, curStatus, controllerStatusOwnedBy(gatewayCtlrName), controllerStatusEqual)
}

func controllerStatusEqual(status1, status2 ngfAPI.ControllerStatus) bool {
	if status1.ControllerName != status2.ControllerName {
		return false
	}

	return ConditionsEqual(status1.Conditions, status2.Conditions)
}

func newListenerSetStatusSetter(lsStatus gatewayv1.ListenerSetStatus) Setter {
	return func(obj client.Object) (wasSet bool) {
		ls := helpers.MustCastObject[*gatewayv1.ListenerSet](obj)

		if listenerSetStatusEqual(lsStatus, ls.Status) {
			return false
		}

		ls.Status = lsStatus
		return true
	}
}

func listenerSetStatusEqual(status1, status2 gatewayv1.ListenerSetStatus) bool {
	if !ConditionsEqual(status1.Conditions, status2.Conditions) {
		return false
	}

	return slices.EqualFunc(status1.Listeners, status2.Listeners, listenerStatusEqual)
}

func listenerStatusEqual(listener1, listener2 gatewayv1.ListenerEntryStatus) bool {
	if listener1.Name != listener2.Name {
		return false
	}
	if listener1.AttachedRoutes != listener2.AttachedRoutes {
		return false
	}
	if !slices.EqualFunc(listener1.SupportedKinds, listener2.SupportedKinds, supportedKindEqual) {
		return false
	}
	return ConditionsEqual(listener1.Conditions, listener2.Conditions)
}

func supportedKindEqual(kind1, kind2 gatewayv1.RouteGroupKind) bool {
	return kind1.Kind == kind2.Kind && helpers.EqualPointers(kind1.Group, kind2.Group)
}

func newInferencePoolStatusSetter(status inference.InferencePoolStatus) Setter {
	return func(obj client.Object) (wasSet bool) {
		ip := helpers.MustCastObject[*inference.InferencePool](obj)

		// we build all the parent statuses at once so we can directly
		// compare the previous and current statuses
		if inferencePoolStatusEqual(ip.Status.Parents, status.Parents) {
			return false
		}

		ip.Status = status
		return true
	}
}

func inferencePoolStatusEqual(prevParents, curParents []inference.ParentStatus) bool {
	// NGF owns every parent status of an InferencePool, so none of them are skipped.
	return statusEntriesEqual(
		prevParents,
		curParents,
		func(inference.ParentStatus) bool { return true },
		parentStatusEqual,
	)
}

func parentStatusEqual(p1, p2 inference.ParentStatus) bool {
	if p1.ParentRef.Name != p2.ParentRef.Name {
		return false
	}

	if !helpers.EqualPointers(&p1.ParentRef.Namespace, &p2.ParentRef.Namespace) {
		return false
	}

	if !helpers.EqualPointers(&p1.ParentRef.Kind, &p2.ParentRef.Kind) {
		return false
	}

	if !groupsEqual(p1.ParentRef.Group, p2.ParentRef.Group) {
		return false
	}

	return ConditionsEqual(p1.Conditions, p2.Conditions)
}
