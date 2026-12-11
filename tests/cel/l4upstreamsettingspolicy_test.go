package cel

import (
	"testing"

	controllerruntime "sigs.k8s.io/controller-runtime"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	ngfAPIv1alpha1 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
)

func TestL4UpstreamSettingsPolicyTargetRefKind(t *testing.T) {
	t.Parallel()
	k8sClient := getKubernetesClient(t)

	tests := []struct {
		spec       ngfAPIv1alpha1.L4UpstreamSettingsPolicySpec
		name       string
		wantErrors []string
	}{
		{
			name: "Validate TargetRef of kind Service is allowed",
			spec: ngfAPIv1alpha1.L4UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{Kind: serviceKind, Group: coreGroup},
				},
			},
		},
		{
			name: "Validate multiple TargetRefs of kind Service are allowed",
			spec: ngfAPIv1alpha1.L4UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{Kind: serviceKind, Group: coreGroup},
					{Kind: serviceKind, Group: coreGroup},
				},
			},
		},
		{
			name:       "Validate TargetRef of kind Gateway is not allowed",
			wantErrors: []string{expectedTargetRefKindServiceError},
			spec: ngfAPIv1alpha1.L4UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{Kind: gatewayKind, Group: coreGroup},
				},
			},
		},
		{
			name:       "Validate TargetRef of kind HTTPRoute is not allowed",
			wantErrors: []string{expectedTargetRefKindServiceError},
			spec: ngfAPIv1alpha1.L4UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{Kind: httpRouteKind, Group: coreGroup},
				},
			},
		},
		{
			name:       "Validate invalid TargetRef Kind is not allowed",
			wantErrors: []string{expectedTargetRefKindServiceError},
			spec: ngfAPIv1alpha1.L4UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{Kind: invalidKind, Group: coreGroup},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			for i := range tt.spec.TargetRefs {
				tt.spec.TargetRefs[i].Name = gatewayv1.ObjectName(uniqueResourceName(testTargetRefName))
			}

			policy := &ngfAPIv1alpha1.L4UpstreamSettingsPolicy{
				ObjectMeta: controllerruntime.ObjectMeta{
					Name:      uniqueResourceName(testResourceName),
					Namespace: defaultNamespace,
				},
				Spec: tt.spec,
			}
			validateCrd(t, tt.wantErrors, policy, k8sClient)
		})
	}
}

func TestL4UpstreamSettingsPolicyTargetRefGroup(t *testing.T) {
	t.Parallel()
	k8sClient := getKubernetesClient(t)

	tests := []struct {
		spec       ngfAPIv1alpha1.L4UpstreamSettingsPolicySpec
		name       string
		wantErrors []string
	}{
		{
			name: "Validate TargetRef with core group is allowed",
			spec: ngfAPIv1alpha1.L4UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{Kind: serviceKind, Group: coreGroup},
				},
			},
		},
		{
			name: "Validate TargetRef with empty group is allowed",
			spec: ngfAPIv1alpha1.L4UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{Kind: serviceKind, Group: emptyGroup},
				},
			},
		},
		{
			name:       "Validate TargetRef with gateway group is not allowed",
			wantErrors: []string{expectedTargetRefGroupCoreError},
			spec: ngfAPIv1alpha1.L4UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{Kind: serviceKind, Group: gatewayGroup},
				},
			},
		},
		{
			name:       "Validate TargetRef with invalid group is not allowed",
			wantErrors: []string{expectedTargetRefGroupCoreError},
			spec: ngfAPIv1alpha1.L4UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{Kind: serviceKind, Group: invalidGroup},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			for i := range tt.spec.TargetRefs {
				tt.spec.TargetRefs[i].Name = gatewayv1.ObjectName(uniqueResourceName(testTargetRefName))
			}

			policy := &ngfAPIv1alpha1.L4UpstreamSettingsPolicy{
				ObjectMeta: controllerruntime.ObjectMeta{
					Name:      uniqueResourceName(testResourceName),
					Namespace: defaultNamespace,
				},
				Spec: tt.spec,
			}
			validateCrd(t, tt.wantErrors, policy, k8sClient)
		})
	}
}


func TestL4UpstreamSettingsPolicyTargetRefNameUniqueness(t *testing.T) {
	t.Parallel()
	k8sClient := getKubernetesClient(t)

	tests := []struct {
		spec       ngfAPIv1alpha1.L4UpstreamSettingsPolicySpec
		name       string
		wantErrors []string
	}{
		{
			name: "Validate unique names are allowed",
			spec: ngfAPIv1alpha1.L4UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{Kind: serviceKind, Group: coreGroup},
					{Kind: serviceKind, Group: coreGroup},
				},
			},
		},
		{
			name:       "Validate duplicate names are not allowed",
			wantErrors: []string{expectedTargetRefNameUniqueError},
			spec: ngfAPIv1alpha1.L4UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{Kind: serviceKind, Group: coreGroup, Name: "dup-svc"},
					{Kind: serviceKind, Group: coreGroup, Name: "dup-svc"},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			for i := range tt.spec.TargetRefs {
				if tt.spec.TargetRefs[i].Name == "" {
					tt.spec.TargetRefs[i].Name = gatewayv1.ObjectName(uniqueResourceName(testTargetRefName))
				}
			}
			policy := &ngfAPIv1alpha1.L4UpstreamSettingsPolicy{
				ObjectMeta: controllerruntime.ObjectMeta{
					Name:      uniqueResourceName(testResourceName),
					Namespace: defaultNamespace,
				},
				Spec: tt.spec,
			}
			validateCrd(t, tt.wantErrors, policy, k8sClient)
		})
	}
}

func TestL4UpstreamSettingsPolicy_LoadBalancing(t *testing.T) {
	t.Parallel()
	k8sClient := getKubernetesClient(t)

	tests := []struct {
		spec       ngfAPIv1alpha1.L4UpstreamSettingsPolicySpec
		name       string
		wantErrors []string
	}{
		{
			name: "hash without hashMethodKey - error expected",
			spec: ngfAPIv1alpha1.L4UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{Kind: serviceKind, Group: coreGroup},
				},
				LoadBalancingMethod: helpers.GetPointer(ngfAPIv1alpha1.StreamLoadBalancingTypeHash),
			},
			wantErrors: []string{expectedHashKeyLoadBalancingTypeError},
		},
		{
			name: "hash consistent without hashMethodKey - error expected",
			spec: ngfAPIv1alpha1.L4UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{Kind: serviceKind, Group: coreGroup},
				},
				LoadBalancingMethod: helpers.GetPointer(ngfAPIv1alpha1.StreamLoadBalancingTypeHashConsistent),
			},
			wantErrors: []string{expectedHashKeyLoadBalancingTypeError},
		},
		{
			name: "hash with hashMethodKey - no error",
			spec: ngfAPIv1alpha1.L4UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{Kind: serviceKind, Group: coreGroup},
				},
				LoadBalancingMethod: helpers.GetPointer(ngfAPIv1alpha1.StreamLoadBalancingTypeHash),
				HashMethodKey:       helpers.GetPointer(ngfAPIv1alpha1.HashMethodKey("$remote_addr")),
			},
		},
		{
			name: "least_conn - no error",
			spec: ngfAPIv1alpha1.L4UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{Kind: serviceKind, Group: coreGroup},
				},
				LoadBalancingMethod: helpers.GetPointer(ngfAPIv1alpha1.StreamLoadBalancingTypeLeastConnection),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			for i := range tt.spec.TargetRefs {
				tt.spec.TargetRefs[i].Name = gatewayv1.ObjectName(uniqueResourceName(testTargetRefName))
			}
			policy := &ngfAPIv1alpha1.L4UpstreamSettingsPolicy{
				ObjectMeta: controllerruntime.ObjectMeta{
					Name:      uniqueResourceName(testResourceName),
					Namespace: defaultNamespace,
				},
				Spec: tt.spec,
			}
			validateCrd(t, tt.wantErrors, policy, k8sClient)
		})
	}
}

func TestL4UpstreamSettingsPolicy_HealthChecks(t *testing.T) {
	t.Parallel()
	k8sClient := getKubernetesClient(t)

	tests := []struct {
		spec       ngfAPIv1alpha1.L4UpstreamSettingsPolicySpec
		name       string
		wantErrors []string
	}{
		{
			name: "persistent without mandatory - error expected",
			spec: ngfAPIv1alpha1.L4UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{Kind: serviceKind, Group: coreGroup},
				},
				HealthCheck: &ngfAPIv1alpha1.L4HealthCheck{
					Active: &ngfAPIv1alpha1.L4ActiveHealthCheck{
						Persistent: helpers.GetPointer(true),
					},
				},
			},
			wantErrors: []string{expectedMandatoryPersistentError},
		},
		{
			name: "persistent with mandatory true - no error",
			spec: ngfAPIv1alpha1.L4UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{Kind: serviceKind, Group: coreGroup},
				},
				HealthCheck: &ngfAPIv1alpha1.L4HealthCheck{
					Active: &ngfAPIv1alpha1.L4ActiveHealthCheck{
						Mandatory:  helpers.GetPointer(true),
						Persistent: helpers.GetPointer(true),
					},
				},
			},
		},
		{
			name: "basic active health check with match - no error",
			spec: ngfAPIv1alpha1.L4UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{Kind: serviceKind, Group: coreGroup},
				},
				HealthCheck: &ngfAPIv1alpha1.L4HealthCheck{
					Active: &ngfAPIv1alpha1.L4ActiveHealthCheck{
						Match: &ngfAPIv1alpha1.L4Match{
							Send:   helpers.GetPointer("PING"),
							Expect: helpers.GetPointer("PONG"),
						},
					},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			for i := range tt.spec.TargetRefs {
				tt.spec.TargetRefs[i].Name = gatewayv1.ObjectName(uniqueResourceName(testTargetRefName))
			}
			policy := &ngfAPIv1alpha1.L4UpstreamSettingsPolicy{
				ObjectMeta: controllerruntime.ObjectMeta{
					Name:      uniqueResourceName(testResourceName),
					Namespace: defaultNamespace,
				},
				Spec: tt.spec,
			}
			validateCrd(t, tt.wantErrors, policy, k8sClient)
		})
	}
}
