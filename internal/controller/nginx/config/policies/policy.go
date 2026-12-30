package policies

import (
	"slices"

	"k8s.io/apimachinery/pkg/util/validation/field"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
)

//go:generate go tool moq -skip-ensure -pkg policiesfakes -out policiesfakes/fake_policy.go . Policy

// Policy is an extension of client.Object. It adds methods that are common among all NGF Policies.
type Policy interface {
	GetTargetRefs() []gatewayv1.LocalPolicyTargetReference
	GetPolicyStatus() gatewayv1.PolicyStatus
	SetPolicyStatus(status gatewayv1.PolicyStatus)
	client.Object
}

// GlobalSettings contains global settings from the current state of the graph that may be
// needed for policy validation or generation if certain policies rely on those global settings.
type GlobalSettings struct {
	// TelemetryEnabled is whether telemetry is enabled in the NginxProxy resource.
	TelemetryEnabled bool
	// WAFEnabled is whether WAF is enabled in the NginxProxy resource.
	WAFEnabled bool
}

// ValidateTargetRef validates a policy's targetRef for the proper group and kind.
func ValidateTargetRef(
	ref gatewayv1.LocalPolicyTargetReference,
	basePath *field.Path,
	groups []gatewayv1.Group,
	supportedKinds []gatewayv1.Kind,
) error {
	if !slices.Contains(groups, ref.Group) {
		path := basePath.Child("group")

		return field.NotSupported(
			path,
			ref.Group,
			groups,
		)
	}

	if !slices.Contains(supportedKinds, ref.Kind) {
		path := basePath.Child("kind")

		return field.NotSupported(
			path,
			ref.Kind,
			supportedKinds,
		)
	}

	return nil
}

// TargetKind is a kind that a policy can target, with the API group of that kind.
type TargetKind struct {
	Kind  gatewayv1.Kind
	Group gatewayv1.Group
}

// ValidateTargetRefKinds validates a policy's targetRef for a supported kind and the API group of that kind.
// Unlike ValidateTargetRef, the supported kinds can be in different groups, such as MCPRoute (gateway.nginx.org)
// and HTTPRoute (gateway.networking.k8s.io).
func ValidateTargetRefKinds(
	ref gatewayv1.LocalPolicyTargetReference,
	basePath *field.Path,
	supportedKinds []TargetKind,
) error {
	idx := slices.IndexFunc(supportedKinds, func(k TargetKind) bool { return k.Kind == ref.Kind })
	if idx == -1 {
		kindNames := make([]gatewayv1.Kind, 0, len(supportedKinds))
		for _, k := range supportedKinds {
			kindNames = append(kindNames, k.Kind)
		}

		return field.NotSupported(basePath.Child("kind"), ref.Kind, kindNames)
	}

	group := supportedKinds[idx].Group
	if ref.Group != group {
		return field.NotSupported(basePath.Child("group"), ref.Group, []gatewayv1.Group{group})
	}

	return nil
}

// We generate a mock of ObjectKind so that we can create fake policies and set their GVKs.
//go:generate sh -c "go tool moq -skip-ensure -pkg policiesfakes -out policiesfakes/fake_object_kind.go \"$(go list -f '{{.Dir}}' k8s.io/apimachinery/pkg/runtime/schema)\" ObjectKind"
