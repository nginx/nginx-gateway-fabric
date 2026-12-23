package cel

import (
	"testing"

	controllerruntime "sigs.k8s.io/controller-runtime"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	ngfAPIv1alpha1 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
)

func TestUpstreamSettingsPolicyTargetRefKind(t *testing.T) {
	t.Parallel()
	k8sClient := getKubernetesClient(t)

	tests := []struct {
		spec       ngfAPIv1alpha1.UpstreamSettingsPolicySpec
		name       string
		wantErrors []string
	}{
		{
			name: "Validate TargetRef of kind Service is allowed",
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  serviceKind,
						Group: coreGroup,
					},
				},
			},
		},
		{
			name: "Validate multiple TargetRefs of kind Service are allowed",
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  serviceKind,
						Group: coreGroup,
					},
					{
						Kind:  serviceKind,
						Group: coreGroup,
					},
				},
			},
		},
		{
			name: "Validate TargetRefs of kind Service and InferencePool are allowed with keepAlive and zoneSize",
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  serviceKind,
						Group: coreGroup,
					},
					{
						Kind:  infPoolKind,
						Group: inferenceGroup,
					},
				},
				ZoneSize: helpers.GetPointer[ngfAPIv1alpha1.ZoneSize]("1m"),
				KeepAlive: &ngfAPIv1alpha1.UpstreamKeepAlive{
					Connections: helpers.GetPointer[int32](512),
				},
			},
		},
		{
			name:       "Validate TargetRef of kind InferencePool with useClusterIP is not allowed",
			wantErrors: []string{expectedInferencePoolUnsupportedFieldsError},
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  infPoolKind,
						Group: inferenceGroup,
					},
				},
				UseClusterIP: helpers.GetPointer(true),
			},
		},
		{
			name:       "Validate TargetRef of kind Gateway is not allowed",
			wantErrors: []string{expectedTargetRefKindServiceError},
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  gatewayKind,
						Group: coreGroup,
					},
				},
			},
		},
		{
			name:       "Validate TargetRef of kind HTTPRoute is not allowed",
			wantErrors: []string{expectedTargetRefKindServiceError},
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  httpRouteKind,
						Group: coreGroup,
					},
				},
			},
		},
		{
			name:       "Validate invalid TargetRef Kind is not allowed",
			wantErrors: []string{expectedTargetRefKindServiceError},
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  invalidKind,
						Group: coreGroup,
					},
				},
			},
		},
		{
			name:       "Validate mixed TargetRef kinds - one valid, one invalid",
			wantErrors: []string{expectedTargetRefKindServiceError},
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  serviceKind,
						Group: coreGroup,
					},
					{
						Kind:  grpcRouteKind,
						Group: coreGroup,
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

			upstreamSettingsPolicy := &ngfAPIv1alpha1.UpstreamSettingsPolicy{
				ObjectMeta: controllerruntime.ObjectMeta{
					Name:      uniqueResourceName(testResourceName),
					Namespace: defaultNamespace,
				},
				Spec: tt.spec,
			}
			validateCrd(t, tt.wantErrors, upstreamSettingsPolicy, k8sClient)
		})
	}
}

func TestUpstreamSettingsPolicyTargetRefGroup(t *testing.T) {
	t.Parallel()
	k8sClient := getKubernetesClient(t)

	tests := []struct {
		spec       ngfAPIv1alpha1.UpstreamSettingsPolicySpec
		name       string
		wantErrors []string
	}{
		{
			name: "Validate TargetRef with core group is allowed",
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  serviceKind,
						Group: coreGroup,
					},
				},
			},
		},
		{
			name: "Validate TargetRef with empty group is allowed",
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  serviceKind,
						Group: emptyGroup,
					},
				},
			},
		},
		{
			name: "Validate multiple TargetRefs with valid groups are allowed",
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  serviceKind,
						Group: coreGroup,
					},
					{
						Kind:  serviceKind,
						Group: emptyGroup,
					},
				},
			},
		},
		{
			name:       "Validate TargetRef with gateway group is not allowed",
			wantErrors: []string{expectedTargetRefGroupCoreError},
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  serviceKind,
						Group: gatewayGroup,
					},
				},
			},
		},
		{
			name:       "Validate TargetRef with invalid group is not allowed",
			wantErrors: []string{expectedTargetRefGroupCoreError},
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  serviceKind,
						Group: invalidGroup,
					},
				},
			},
		},
		{
			name:       "Validate mixed TargetRef groups with one invalid group is not allowed",
			wantErrors: []string{expectedTargetRefGroupCoreError},
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  serviceKind,
						Group: coreGroup,
					},
					{
						Kind:  serviceKind,
						Group: gatewayGroup,
					},
				},
			},
		},
		{
			name: "Validate InferencePool TargetRef with inference group is allowed",
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  infPoolKind,
						Group: inferenceGroup,
					},
				},
			},
		},
		{
			name:       "Validate InferencePool TargetRef with core group is not allowed",
			wantErrors: []string{expectedTargetRefGroupCoreError},
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  infPoolKind,
						Group: coreGroup,
					},
				},
			},
		},
		{
			name:       "Validate Service TargetRef with inference group is not allowed",
			wantErrors: []string{expectedTargetRefGroupCoreError},
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  serviceKind,
						Group: inferenceGroup,
					},
				},
			},
		},
		{
			name:       "Validate all TargetRef groups are invalid",
			wantErrors: []string{expectedTargetRefGroupCoreError},
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  serviceKind,
						Group: gatewayGroup,
					},
					{
						Kind:  serviceKind,
						Group: invalidGroup,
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

			upstreamSettingsPolicy := &ngfAPIv1alpha1.UpstreamSettingsPolicy{
				ObjectMeta: controllerruntime.ObjectMeta{
					Name:      uniqueResourceName(testResourceName),
					Namespace: defaultNamespace,
				},
				Spec: tt.spec,
			}
			validateCrd(t, tt.wantErrors, upstreamSettingsPolicy, k8sClient)
		})
	}
}

func TestUpstreamSettingsPolicyTargetRefNameUniqueness(t *testing.T) {
	t.Parallel()
	k8sClient := getKubernetesClient(t)

	tests := []struct {
		spec       ngfAPIv1alpha1.UpstreamSettingsPolicySpec
		name       string
		wantErrors []string
	}{
		{
			name: "Validate single TargetRef with unique name is allowed",
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  serviceKind,
						Group: coreGroup,
					},
				},
			},
		},
		{
			name: "Validate multiple TargetRefs with unique names are allowed",
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  serviceKind,
						Group: coreGroup,
					},
					{
						Kind:  serviceKind,
						Group: coreGroup,
					},
					{
						Kind:  serviceKind,
						Group: emptyGroup,
					},
				},
			},
		},
		{
			name: "Validate a Service and an InferencePool with the same name are allowed",
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  serviceKind,
						Group: coreGroup,
						Name:  "shared-name",
					},
					{
						Kind:  infPoolKind,
						Group: inferenceGroup,
						Name:  "shared-name",
					},
				},
			},
		},
		{
			name:       "Validate duplicate TargetRef names are not allowed",
			wantErrors: []string{expectedTargetRefNameUniqueError},
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  serviceKind,
						Group: coreGroup,
						Name:  "duplicate-service-name",
					},
					{
						Kind:  serviceKind,
						Group: coreGroup,
						Name:  "duplicate-service-name", // Same name as above
					},
				},
			},
		},
		{
			name:       "Validate three TargetRefs with one duplicate name are not allowed",
			wantErrors: []string{expectedTargetRefNameUniqueError},
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  serviceKind,
						Group: coreGroup,
						Name:  "unique-service-1",
					},
					{
						Kind:  serviceKind,
						Group: coreGroup,
						Name:  "duplicate-service-name",
					},
					{
						Kind:  serviceKind,
						Group: emptyGroup,
						Name:  "duplicate-service-name", // Same name as above
					},
				},
			},
		},
		{
			name:       "Validate multiple duplicates are not allowed",
			wantErrors: []string{expectedTargetRefNameUniqueError},
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  serviceKind,
						Group: coreGroup,
						Name:  "service-a",
					},
					{
						Kind:  serviceKind,
						Group: coreGroup,
						Name:  "service-a", // Duplicate of first
					},
					{
						Kind:  serviceKind,
						Group: coreGroup,
						Name:  "service-b",
					},
					{
						Kind:  serviceKind,
						Group: emptyGroup,
						Name:  "service-b", // Duplicate of third
					},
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

			upstreamSettingsPolicy := &ngfAPIv1alpha1.UpstreamSettingsPolicy{
				ObjectMeta: controllerruntime.ObjectMeta{
					Name:      uniqueResourceName(testResourceName),
					Namespace: defaultNamespace,
				},
				Spec: tt.spec,
			}
			validateCrd(t, tt.wantErrors, upstreamSettingsPolicy, k8sClient)
		})
	}
}

func TestUpstreamSettingsPolicy_LoadBalancing(t *testing.T) {
	t.Parallel()
	k8sClient := getKubernetesClient(t)

	tests := []struct {
		spec       ngfAPIv1alpha1.UpstreamSettingsPolicySpec
		name       string
		wantErrors []string
	}{
		{
			name: "when load balancing method is hash, hash key is required, error expected",
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  serviceKind,
						Group: coreGroup,
					},
				},
				LoadBalancingMethod: helpers.GetPointer(ngfAPIv1alpha1.LoadBalancingTypeHash),
			},
			wantErrors: []string{expectedHashKeyLoadBalancingTypeError},
		},
		{
			name: "when load balancing method is hash consistent, hash key is required, error expected",
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  serviceKind,
						Group: coreGroup,
					},
				},
				LoadBalancingMethod: helpers.GetPointer(ngfAPIv1alpha1.LoadBalancingTypeHashConsistent),
			},
			wantErrors: []string{expectedHashKeyLoadBalancingTypeError},
		},
		{
			name: "specify load balancing method as hash and set the hash key, no error expected",
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  serviceKind,
						Group: coreGroup,
					},
				},
				LoadBalancingMethod: helpers.GetPointer(ngfAPIv1alpha1.LoadBalancingTypeHash),
				HashMethodKey:       helpers.GetPointer(ngfAPIv1alpha1.HashMethodKey("$upstream_connect_time")),
			},
		},
		{
			name: "specify load balancing method as hash consistent and set the hash key, no error expected",
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  serviceKind,
						Group: coreGroup,
					},
				},
				LoadBalancingMethod: helpers.GetPointer(ngfAPIv1alpha1.LoadBalancingTypeHashConsistent),
				HashMethodKey:       helpers.GetPointer(ngfAPIv1alpha1.HashMethodKey("$upstream_bytes_sent")),
			},
		},
		{
			name: "load balancing method with an InferencePool target, error expected",
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  infPoolKind,
						Group: inferenceGroup,
					},
				},
				LoadBalancingMethod: helpers.GetPointer(ngfAPIv1alpha1.LoadBalancingTypeRoundRobin),
			},
			wantErrors: []string{expectedInferencePoolUnsupportedFieldsError},
		},
		{
			name: "hash key with an InferencePool target, error expected",
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  infPoolKind,
						Group: inferenceGroup,
					},
				},
				HashMethodKey: helpers.GetPointer(ngfAPIv1alpha1.HashMethodKey("$upstream_addr")),
			},
			wantErrors: []string{expectedInferencePoolUnsupportedFieldsError},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			for i := range tt.spec.TargetRefs {
				tt.spec.TargetRefs[i].Name = gatewayv1.ObjectName(uniqueResourceName(testTargetRefName))
			}

			upstreamSettingsPolicy := &ngfAPIv1alpha1.UpstreamSettingsPolicy{
				ObjectMeta: controllerruntime.ObjectMeta{
					Name:      uniqueResourceName(testResourceName),
					Namespace: defaultNamespace,
				},
				Spec: tt.spec,
			}
			validateCrd(t, tt.wantErrors, upstreamSettingsPolicy, k8sClient)
		})
	}
}

func TestUpstreamSettingsPolicy_HealthChecks(t *testing.T) {
	t.Parallel()
	k8sClient := getKubernetesClient(t)

	tests := []struct {
		spec       ngfAPIv1alpha1.UpstreamSettingsPolicySpec
		name       string
		wantErrors []string
	}{
		{
			name: "path is set, grpc is not set, no error expected",
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  serviceKind,
						Group: coreGroup,
					},
				},
				HealthCheck: &ngfAPIv1alpha1.HealthCheck{
					Active: &ngfAPIv1alpha1.ActiveHealthCheck{
						Path: helpers.GetPointer(""),
					},
				},
			},
		},
		{
			name: "path is set, grpc is set, error expected",
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  serviceKind,
						Group: coreGroup,
					},
				},
				HealthCheck: &ngfAPIv1alpha1.HealthCheck{
					Active: &ngfAPIv1alpha1.ActiveHealthCheck{
						Path: helpers.GetPointer(""),
						GRPC: &ngfAPIv1alpha1.GRPCHealthCheck{},
					},
				},
			},
			wantErrors: []string{expectedPathNotSetError},
		},
		{
			name: "match is set, grpc is not set, no error expected",
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  serviceKind,
						Group: coreGroup,
					},
				},
				HealthCheck: &ngfAPIv1alpha1.HealthCheck{
					Active: &ngfAPIv1alpha1.ActiveHealthCheck{
						Match: &ngfAPIv1alpha1.Match{},
					},
				},
			},
		},
		{
			name: "match is set, grpc is set, error expected",
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  serviceKind,
						Group: coreGroup,
					},
				},
				HealthCheck: &ngfAPIv1alpha1.HealthCheck{
					Active: &ngfAPIv1alpha1.ActiveHealthCheck{
						Match: &ngfAPIv1alpha1.Match{},
						GRPC:  &ngfAPIv1alpha1.GRPCHealthCheck{},
					},
				},
			},
			wantErrors: []string{expectedMatchNotSetError},
		},
		{
			name: "mandatory is set and true, persistent is set and true, no error expected",
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  serviceKind,
						Group: coreGroup,
					},
				},
				HealthCheck: &ngfAPIv1alpha1.HealthCheck{
					Active: &ngfAPIv1alpha1.ActiveHealthCheck{
						Mandatory:  helpers.GetPointer(true),
						Persistent: helpers.GetPointer(true),
					},
				},
			},
		},
		{
			name: "mandatory is set and false, persistent is set and true, error expected",
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  serviceKind,
						Group: coreGroup,
					},
				},
				HealthCheck: &ngfAPIv1alpha1.HealthCheck{
					Active: &ngfAPIv1alpha1.ActiveHealthCheck{
						Mandatory:  helpers.GetPointer(false),
						Persistent: helpers.GetPointer(true),
					},
				},
			},
			wantErrors: []string{expectedMandatoryPersistentError},
		},
		{
			name: "mandatory is not set, persistent is set and true, error expected",
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  serviceKind,
						Group: coreGroup,
					},
				},
				HealthCheck: &ngfAPIv1alpha1.HealthCheck{
					Active: &ngfAPIv1alpha1.ActiveHealthCheck{
						Persistent: helpers.GetPointer(true),
					},
				},
			},
			wantErrors: []string{expectedMandatoryPersistentError},
		},
		{
			name: "health check with an InferencePool target, error expected",
			spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{
					{
						Kind:  infPoolKind,
						Group: inferenceGroup,
					},
				},
				HealthCheck: &ngfAPIv1alpha1.HealthCheck{},
			},
			wantErrors: []string{expectedInferencePoolUnsupportedFieldsError},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			for i := range tt.spec.TargetRefs {
				tt.spec.TargetRefs[i].Name = gatewayv1.ObjectName(uniqueResourceName(testTargetRefName))
			}

			upstreamSettingsPolicy := &ngfAPIv1alpha1.UpstreamSettingsPolicy{
				ObjectMeta: controllerruntime.ObjectMeta{
					Name:      uniqueResourceName(testResourceName),
					Namespace: defaultNamespace,
				},
				Spec: tt.spec,
			}
			validateCrd(t, tt.wantErrors, upstreamSettingsPolicy, k8sClient)
		})
	}
}
