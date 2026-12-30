package cel

import (
	"testing"

	controllerruntime "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	ngfAPIv1alpha1 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	ngfAPIv1alpha2 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha2"
)

type mcpRoutePolicyTest struct {
	name       string
	targetRefs []gatewayv1.LocalPolicyTargetReference
	wantErrors []string
}

// mcpRouteTargetRefTests returns the targetRef cases shared by every policy that can target an MCPRoute.
// MCPRoute is in the gateway.nginx.org group, while the other kinds stay in gateway.networking.k8s.io.
func mcpRouteTargetRefTests() []mcpRoutePolicyTest {
	return []mcpRoutePolicyTest{
		{
			name:       "Validate TargetRef of kind MCPRoute with gateway.nginx.org group is allowed",
			targetRefs: []gatewayv1.LocalPolicyTargetReference{{Kind: mcpRouteKind, Group: ngfGroup}},
		},
		{
			name:       "Validate TargetRef of kind MCPRoute with gateway.networking.k8s.io group is not allowed",
			targetRefs: []gatewayv1.LocalPolicyTargetReference{{Kind: mcpRouteKind, Group: gatewayGroup}},
			wantErrors: []string{expectedTargetRefGroupError},
		},
		{
			name:       "Validate TargetRef of kind HTTPRoute with gateway.nginx.org group is not allowed",
			targetRefs: []gatewayv1.LocalPolicyTargetReference{{Kind: httpRouteKind, Group: ngfGroup}},
			wantErrors: []string{expectedTargetRefGroupError},
		},
	}
}

// mcpRouteMixedTargetRefTests returns the cases for policies that accept a list of targetRefs.
func mcpRouteMixedTargetRefTests() []mcpRoutePolicyTest {
	return []mcpRoutePolicyTest{
		{
			name: "Validate TargetRefs of kinds HTTPRoute and MCPRoute are allowed",
			targetRefs: []gatewayv1.LocalPolicyTargetReference{
				{Kind: httpRouteKind, Group: gatewayGroup},
				{Kind: mcpRouteKind, Group: ngfGroup},
			},
		},
		{
			name: "Validate TargetRefs of kinds Gateway and MCPRoute are not allowed",
			targetRefs: []gatewayv1.LocalPolicyTargetReference{
				{Kind: gatewayKind, Group: gatewayGroup},
				{Kind: mcpRouteKind, Group: ngfGroup},
			},
			wantErrors: []string{expectedTargetRefMixedKindsError},
		},
	}
}

func runMCPRoutePolicyTests(
	t *testing.T,
	tests []mcpRoutePolicyTest,
	newPolicy func(targetRefs []gatewayv1.LocalPolicyTargetReference) client.Object,
) {
	t.Helper()
	k8sClient := getKubernetesClient(t)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			targetRefs := make([]gatewayv1.LocalPolicyTargetReference, len(tt.targetRefs))
			for i, ref := range tt.targetRefs {
				ref.Name = gatewayv1.ObjectName(uniqueResourceName(testTargetRefName))
				targetRefs[i] = ref
			}
			validateCrd(t, tt.wantErrors, newPolicy(targetRefs), k8sClient)
		})
	}
}

func mcpRoutePolicyMeta() controllerruntime.ObjectMeta {
	return controllerruntime.ObjectMeta{
		Name:      uniqueResourceName(testResourceName),
		Namespace: defaultNamespace,
	}
}

func TestAccessPolicyTargetRefsMCPRoute(t *testing.T) {
	t.Parallel()

	tests := append(mcpRouteTargetRefTests(), mcpRouteMixedTargetRefTests()...)
	runMCPRoutePolicyTests(t, tests, func(targetRefs []gatewayv1.LocalPolicyTargetReference) client.Object {
		return &ngfAPIv1alpha1.AccessPolicy{
			ObjectMeta: mcpRoutePolicyMeta(),
			Spec: ngfAPIv1alpha1.AccessPolicySpec{
				Action:     ngfAPIv1alpha1.AccessPolicyActionAllow,
				Rules:      minimalRules(),
				TargetRefs: targetRefs,
			},
		}
	})
}

func TestProxySettingsPolicyTargetRefsMCPRoute(t *testing.T) {
	t.Parallel()

	tests := append(mcpRouteTargetRefTests(), mcpRouteMixedTargetRefTests()...)
	runMCPRoutePolicyTests(t, tests, func(targetRefs []gatewayv1.LocalPolicyTargetReference) client.Object {
		return &ngfAPIv1alpha1.ProxySettingsPolicy{
			ObjectMeta: mcpRoutePolicyMeta(),
			Spec:       ngfAPIv1alpha1.ProxySettingsPolicySpec{TargetRefs: targetRefs},
		}
	})
}

func TestRateLimitPolicyTargetRefsMCPRoute(t *testing.T) {
	t.Parallel()

	tests := append(mcpRouteTargetRefTests(), mcpRouteMixedTargetRefTests()...)
	runMCPRoutePolicyTests(t, tests, func(targetRefs []gatewayv1.LocalPolicyTargetReference) client.Object {
		return &ngfAPIv1alpha1.RateLimitPolicy{
			ObjectMeta: mcpRoutePolicyMeta(),
			Spec:       ngfAPIv1alpha1.RateLimitPolicySpec{TargetRefs: targetRefs},
		}
	})
}

func TestObservabilityPolicyTargetRefsMCPRoute(t *testing.T) {
	t.Parallel()

	tests := append(mcpRouteTargetRefTests(), mcpRoutePolicyTest{
		name: "Validate TargetRefs of kinds HTTPRoute and MCPRoute are allowed",
		targetRefs: []gatewayv1.LocalPolicyTargetReference{
			{Kind: httpRouteKind, Group: gatewayGroup},
			{Kind: mcpRouteKind, Group: ngfGroup},
		},
	})
	runMCPRoutePolicyTests(t, tests, func(targetRefs []gatewayv1.LocalPolicyTargetReference) client.Object {
		return &ngfAPIv1alpha2.ObservabilityPolicy{
			ObjectMeta: mcpRoutePolicyMeta(),
			Spec:       ngfAPIv1alpha2.ObservabilityPolicySpec{TargetRefs: targetRefs},
		}
	})
}

func TestClientSettingsPolicyTargetRefMCPRoute(t *testing.T) {
	t.Parallel()

	tests := mcpRouteTargetRefTests()
	runMCPRoutePolicyTests(t, tests, func(targetRefs []gatewayv1.LocalPolicyTargetReference) client.Object {
		return &ngfAPIv1alpha1.ClientSettingsPolicy{
			ObjectMeta: mcpRoutePolicyMeta(),
			Spec:       ngfAPIv1alpha1.ClientSettingsPolicySpec{TargetRef: targetRefs[0]},
		}
	})
}
