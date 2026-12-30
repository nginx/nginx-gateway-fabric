package telemetry_test

import (
	"context"
	"errors"
	"reflect"
	"runtime"

	tel "github.com/nginx/telemetry-exporter/pkg/telemetry"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	ngfAPI "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	"github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha2"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/config"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/dataplane"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph/shared/secrets"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/resolver"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/telemetry"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/telemetry/telemetryfakes"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/kinds"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/kubernetes/kubernetesfakes"
)

type listCallsFunc = func(
	context.Context,
	client.ObjectList,
	...client.ListOption,
) error

func createListCallsFunc(objects ...client.ObjectList) listCallsFunc {
	return func(_ context.Context, object client.ObjectList, option ...client.ListOption) error {
		Expect(option).To(BeEmpty())

		for _, obj := range objects {
			if reflect.TypeOf(obj) == reflect.TypeOf(object) {
				reflect.ValueOf(object).Elem().Set(reflect.ValueOf(obj).Elem())
				return nil
			}
		}

		return nil
	}
}

type getCallsFunc = func(
	context.Context,
	types.NamespacedName,
	client.Object,
	...client.GetOption,
) error

func createGetCallsFunc(objects ...client.Object) getCallsFunc {
	return func(_ context.Context, _ types.NamespacedName, object client.Object, _ ...client.GetOption) error {
		for _, obj := range objects {
			if reflect.TypeOf(obj) == reflect.TypeOf(object) {
				reflect.ValueOf(object).Elem().Set(reflect.ValueOf(obj).Elem())
				return nil
			}
		}

		return nil
	}
}

var _ = Describe("Collector", Ordered, func() {
	var (
		k8sClientReader         *kubernetesfakes.ReaderMock
		fakeGraphGetter         *telemetryfakes.GraphGetterMock
		fakeConfigurationGetter *telemetryfakes.ConfigurationGetterMock
		dataCollector           telemetry.DataCollector
		version                 string
		expData                 telemetry.Data
		podNSName               types.NamespacedName
		ngfPod                  *v1.Pod
		ngfReplicaSet           *appsv1.ReplicaSet
		kubeNamespace           *v1.Namespace
		baseGetCalls            getCallsFunc
		baseListCalls           listCallsFunc
		flags                   config.Flags
		nodeList                *v1.NodeList
	)

	BeforeAll(func() {
		version = "1.1"

		ngfPod = &v1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name: "pod1",
				OwnerReferences: []metav1.OwnerReference{
					{
						Kind: "ReplicaSet",
						Name: "replicaset1",
					},
				},
			},
		}

		replicas := int32(1)
		ngfReplicaSet = &appsv1.ReplicaSet{
			Spec: appsv1.ReplicaSetSpec{
				Replicas: &replicas,
			},
			ObjectMeta: metav1.ObjectMeta{
				Name: "replica",
				OwnerReferences: []metav1.OwnerReference{
					{
						Kind: "Deployment",
						Name: "Deployment1",
						UID:  "test-uid-replicaSet",
					},
				},
			},
		}

		podNSName = types.NamespacedName{
			Namespace: "nginx-gateway",
			Name:      "ngf-pod",
		}

		kubeNamespace = &v1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name: metav1.NamespaceSystem,
				UID:  "test-uid",
			},
		}

		flags = config.Flags{
			Names:  []string{"boolFlag", "intFlag", "stringFlag"},
			Values: []string{"false", "default", "user-defined"},
		}

		nodeList = &v1.NodeList{
			Items: []v1.Node{
				{
					ObjectMeta: metav1.ObjectMeta{
						Name: "node1",
					},
					Spec: v1.NodeSpec{
						ProviderID: "k3s://ip-172-16-0-210",
					},
					Status: v1.NodeStatus{
						NodeInfo: v1.NodeSystemInfo{
							KubeletVersion: "v1.28.6+k3s2",
						},
					},
				},
			},
		}
	})

	BeforeEach(func() {
		expData = telemetry.Data{
			Data: tel.Data{
				ProjectName:         "NGF",
				ProjectVersion:      version,
				ProjectArchitecture: runtime.GOARCH,
				ClusterID:           string(kubeNamespace.GetUID()),
				ClusterVersion:      "1.28.6",
				ClusterPlatform:     "k3s",
				InstallationID:      string(ngfReplicaSet.ObjectMeta.OwnerReferences[0].UID),
				ClusterNodeCount:    1,
			},
			NGFResourceCounts:               telemetry.NGFResourceCounts{},
			ControlPlanePodCount:            1,
			ImageSource:                     "local",
			BuildOS:                         "alpine",
			FlagNames:                       flags.Names,
			FlagValues:                      flags.Values,
			SnippetsFiltersDirectives:       []string{},
			SnippetsFiltersDirectivesCount:  []int64{},
			SnippetsPoliciesDirectives:      []string{},
			SnippetsPoliciesDirectivesCount: []int64{},
			NginxOneConnectionEnabled:       true,
		}

		k8sClientReader = &kubernetesfakes.ReaderMock{}
		fakeGraphGetter = &telemetryfakes.GraphGetterMock{}
		fakeConfigurationGetter = &telemetryfakes.ConfigurationGetterMock{}

		fakeGraphGetter.GetLatestGraphFunc = func() *graph.Graph {
			return &graph.Graph{}
		}
		fakeConfigurationGetter.GetLatestConfigurationFunc = func() []*dataplane.Configuration {
			return nil
		}

		dataCollector = telemetry.NewDataCollectorImpl(telemetry.DataCollectorConfig{
			K8sClientReader:           k8sClientReader,
			GraphGetter:               fakeGraphGetter,
			ConfigurationGetter:       fakeConfigurationGetter,
			Version:                   version,
			PodNSName:                 podNSName,
			ImageSource:               "local",
			BuildOS:                   "alpine",
			Flags:                     flags,
			NginxOneConsoleConnection: true,
		})

		baseGetCalls = createGetCallsFunc(ngfPod, ngfReplicaSet, kubeNamespace)
		k8sClientReader.GetFunc = baseGetCalls

		baseListCalls = createListCallsFunc(nodeList)
		k8sClientReader.ListFunc = baseListCalls
	})

	mergeGetCallsWithBase := func(f getCallsFunc) getCallsFunc {
		return func(
			ctx context.Context,
			nsName types.NamespacedName,
			object client.Object,
			option ...client.GetOption,
		) error {
			err := baseGetCalls(ctx, nsName, object, option...)
			Expect(err).ToNot(HaveOccurred())

			return f(ctx, nsName, object, option...)
		}
	}

	mergeListCallsWithBase := func(f listCallsFunc) listCallsFunc {
		return func(
			ctx context.Context,
			object client.ObjectList,
			option ...client.ListOption,
		) error {
			err := baseListCalls(ctx, object, option...)
			Expect(err).ToNot(HaveOccurred())

			return f(ctx, object, option...)
		}
	}

	Describe("Normal case", func() {
		When("collecting telemetry data", func() {
			It("collects all fields", func(ctx SpecContext) {
				nodes := &v1.NodeList{
					Items: []v1.Node{
						{
							ObjectMeta: metav1.ObjectMeta{
								Name: "node1",
							},
							Spec: v1.NodeSpec{
								ProviderID: "kind://docker/kind/kind-control-plane",
							},
							Status: v1.NodeStatus{
								NodeInfo: v1.NodeSystemInfo{
									KubeletVersion: "v1.29.2",
								},
							},
						},
						{
							ObjectMeta: metav1.ObjectMeta{
								Name: "node2",
							},
						},
						{
							ObjectMeta: metav1.ObjectMeta{
								Name: "node3",
							},
						},
					},
				}

				k8sClientReader.ListFunc = createListCallsFunc(nodes)

				k8sClientReader.GetFunc = mergeGetCallsWithBase(createGetCallsFunc(
					&appsv1.ReplicaSet{
						Spec: appsv1.ReplicaSetSpec{
							Replicas: helpers.GetPointer(int32(2)),
						},
						ObjectMeta: metav1.ObjectMeta{
							Name: "replica",
							OwnerReferences: []metav1.OwnerReference{
								{
									Kind: "Deployment",
									Name: "Deployment1",
									UID:  "test-uid-replicaSet",
								},
							},
						},
					},
				))

				secret1 := &v1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "secret1"}}
				secret2 := &v1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "secret2"}}
				nilsecret := &v1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "nilsecret"}}

				svc1 := &v1.Service{ObjectMeta: metav1.ObjectMeta{Name: "svc1"}}
				svc2 := &v1.Service{ObjectMeta: metav1.ObjectMeta{Name: "svc2"}}
				nilsvc := &v1.Service{ObjectMeta: metav1.ObjectMeta{Name: "nilsvc"}}

				gcNP := graph.NginxProxy{
					Source:  nil,
					ErrMsgs: nil,
					Valid:   false,
				}

				testGraph := &graph.Graph{
					GatewayClass: &graph.GatewayClass{NginxProxy: &gcNP},
					Gateways: map[types.NamespacedName]*graph.Gateway{
						{Name: "gateway1"}: {
							EffectiveNginxProxy: &graph.EffectiveNginxProxy{
								Kubernetes: &v1alpha2.KubernetesSpec{
									Deployment: &v1alpha2.DeploymentSpec{
										Replicas: helpers.GetPointer(int32(1)),
									},
								},
							},
						},
						{Name: "gateway2"}: {
							EffectiveNginxProxy: &graph.EffectiveNginxProxy{
								Kubernetes: &v1alpha2.KubernetesSpec{
									Deployment: &v1alpha2.DeploymentSpec{
										Replicas: helpers.GetPointer(int32(3)),
									},
								},
							},
						},
						{Name: "gateway3"}: {},
						{Name: "gateway4"}: {
							EffectiveNginxProxy: &graph.EffectiveNginxProxy{
								Kubernetes: &v1alpha2.KubernetesSpec{
									DaemonSet: &v1alpha2.DaemonSetSpec{},
								},
							},
						},
						{Name: "WAFGateway"}: {
							EffectiveNginxProxy: &graph.EffectiveNginxProxy{
								WAF: &v1alpha2.WAFSpec{Enable: helpers.GetPointer(true)},
							},
						},
					},
					IgnoredGatewayClasses: map[types.NamespacedName]*gatewayv1.GatewayClass{
						{Name: "ignoredGC1"}: {},
						{Name: "ignoredGC2"}: {},
					},
					Routes: map[graph.RouteKey]*graph.L7Route{
						{NamespacedName: types.NamespacedName{Namespace: "test", Name: "hr-1"}}: {RouteType: graph.RouteTypeHTTP},
						{NamespacedName: types.NamespacedName{Namespace: "test", Name: "hr-2"}}: {RouteType: graph.RouteTypeHTTP},
						{NamespacedName: types.NamespacedName{Namespace: "test", Name: "hr-3"}}: {RouteType: graph.RouteTypeHTTP},
						{NamespacedName: types.NamespacedName{Namespace: "test", Name: "gr-1"}}: {RouteType: graph.RouteTypeGRPC},
						{NamespacedName: types.NamespacedName{Namespace: "test", Name: "gr-2"}}: {RouteType: graph.RouteTypeGRPC},
					},
					L4Routes: map[graph.L4RouteKey]*graph.L4Route{
						{NamespacedName: types.NamespacedName{Namespace: "test", Name: "tls-1"}}: {RouteType: graph.RouteTypeTLS},
						{NamespacedName: types.NamespacedName{Namespace: "test", Name: "tls-2"}}: {RouteType: graph.RouteTypeTLS},
						{NamespacedName: types.NamespacedName{Namespace: "test", Name: "tls-3"}}: {RouteType: graph.RouteTypeTLS},
						{NamespacedName: types.NamespacedName{Namespace: "test", Name: "tcp-1"}}: {RouteType: graph.RouteTypeTCP},
						{NamespacedName: types.NamespacedName{Namespace: "test", Name: "tcp-2"}}: {RouteType: graph.RouteTypeTCP},
						{NamespacedName: types.NamespacedName{Namespace: "test", Name: "udp-1"}}: {RouteType: graph.RouteTypeUDP},
						{NamespacedName: types.NamespacedName{Namespace: "test", Name: "udp-2"}}: {RouteType: graph.RouteTypeUDP},
					},
					ReferencedSecrets: map[types.NamespacedName]*secrets.Secret{
						client.ObjectKeyFromObject(secret1): {
							Source: secret1,
						},
						client.ObjectKeyFromObject(secret2): {
							Source: secret2,
						},
						client.ObjectKeyFromObject(nilsecret): nil,
					},
					ReferencedServices: map[types.NamespacedName]*graph.ReferencedService{
						client.ObjectKeyFromObject(svc1):   {},
						client.ObjectKeyFromObject(svc2):   {},
						client.ObjectKeyFromObject(nilsvc): {},
					},
					BackendTLSPolicies: map[types.NamespacedName]*graph.BackendTLSPolicy{
						{Namespace: "test", Name: "backendTLSPolicy-1"}: {},
						{Namespace: "test", Name: "backendTLSPolicy-2"}: {},
						{Namespace: "test", Name: "backendTLSPolicy-3"}: {},
					},
					NGFPolicies: map[graph.PolicyKey]*graph.Policy{
						{
							NsName: types.NamespacedName{Namespace: "test", Name: "ClientSettingsPolicy-1"},
							GVK:    schema.GroupVersionKind{Kind: kinds.ClientSettingsPolicy},
						}: {TargetRefs: []graph.PolicyTargetRef{{Kind: kinds.Gateway}}},
						{
							NsName: types.NamespacedName{Namespace: "test", Name: "ClientSettingsPolicy-2"},
							GVK:    schema.GroupVersionKind{Kind: kinds.ClientSettingsPolicy},
						}: {TargetRefs: []graph.PolicyTargetRef{{Kind: kinds.HTTPRoute}}},
						{
							NsName: types.NamespacedName{Namespace: "test", Name: "ClientSettingsPolicy-3"},
							GVK:    schema.GroupVersionKind{Kind: kinds.ClientSettingsPolicy},
						}: {TargetRefs: []graph.PolicyTargetRef{{Kind: kinds.GRPCRoute}}},
						{
							NsName: types.NamespacedName{Namespace: "test", Name: "ObservabilityPolicy-1"},
							GVK:    schema.GroupVersionKind{Kind: kinds.ObservabilityPolicy},
						}: {},
						{
							NsName: types.NamespacedName{Namespace: "test", Name: "UpstreamSettingsPolicy-1"},
							GVK:    schema.GroupVersionKind{Kind: kinds.UpstreamSettingsPolicy},
						}: {},
						{
							NsName: types.NamespacedName{Namespace: "test", Name: "ProxySettingsPolicy-1"},
							GVK:    schema.GroupVersionKind{Kind: kinds.ProxySettingsPolicy},
						}: {TargetRefs: []graph.PolicyTargetRef{{Kind: kinds.Gateway}}},
						{
							NsName: types.NamespacedName{Namespace: "test", Name: "ProxySettingsPolicy-2"},
							GVK:    schema.GroupVersionKind{Kind: kinds.ProxySettingsPolicy},
						}: {TargetRefs: []graph.PolicyTargetRef{{Kind: kinds.HTTPRoute}}},
						{
							NsName: types.NamespacedName{Namespace: "test", Name: "ProxySettingsPolicy-3"},
							GVK:    schema.GroupVersionKind{Kind: kinds.ProxySettingsPolicy},
						}: {TargetRefs: []graph.PolicyTargetRef{{Kind: kinds.GRPCRoute}}},
						{
							NsName: types.NamespacedName{Namespace: "test", Name: "ProxySettingsPolicy-4"},
							GVK:    schema.GroupVersionKind{Kind: kinds.ProxySettingsPolicy},
						}: {TargetRefs: []graph.PolicyTargetRef{{Kind: kinds.Gateway}, {Kind: kinds.HTTPRoute}, {Kind: kinds.GRPCRoute}}},
						{
							NsName: types.NamespacedName{Namespace: "test", Name: "PayloadProcessor-1"},
							GVK:    schema.GroupVersionKind{Kind: kinds.PayloadProcessor},
						}: {TargetRefs: []graph.PolicyTargetRef{{Kind: kinds.Gateway}}},
						{
							NsName: types.NamespacedName{Namespace: "test", Name: "PayloadProcessor-2"},
							GVK:    schema.GroupVersionKind{Kind: kinds.PayloadProcessor},
						}: {TargetRefs: []graph.PolicyTargetRef{{Kind: kinds.HTTPRoute}}},
						{
							NsName: types.NamespacedName{Namespace: "test", Name: "PayloadProcessor-3"},
							GVK:    schema.GroupVersionKind{Kind: kinds.PayloadProcessor},
						}: {TargetRefs: []graph.PolicyTargetRef{{Kind: kinds.GRPCRoute}}},
						{
							NsName: types.NamespacedName{Namespace: "test", Name: "SnippetsPolicy-1"},
							GVK:    schema.GroupVersionKind{Kind: kinds.SnippetsPolicy},
						}: {
							TargetRefs: []graph.PolicyTargetRef{
								{
									Kind: kinds.Gateway,
									Nsname: types.NamespacedName{
										Name: "gateway1",
									},
								},
							},
							Source: &ngfAPI.SnippetsPolicy{
								Spec: ngfAPI.SnippetsPolicySpec{
									Snippets: []ngfAPI.Snippet{
										{
											Context: ngfAPI.NginxContextMain,
											Value:   "worker_priority 0;",
										},
										{
											Context: ngfAPI.NginxContextHTTP,
											Value:   "aio on;",
										},
									},
								},
							},
						},
						{
							NsName: types.NamespacedName{Namespace: "test", Name: "SnippetsPolicy-2"},
							GVK:    schema.GroupVersionKind{Kind: kinds.SnippetsPolicy},
						}: {
							TargetRefs: []graph.PolicyTargetRef{
								{
									Kind: kinds.Gateway,
									Nsname: types.NamespacedName{
										Name: "gateway2",
									},
								},
							},
							Source: &ngfAPI.SnippetsPolicy{
								Spec: ngfAPI.SnippetsPolicySpec{
									Snippets: []ngfAPI.Snippet{
										{
											Context: ngfAPI.NginxContextMain,
											// String representation of NGINX values on same line
											Value: "worker_priority 0; worker_rlimit_nofile 100;",
										},
										{
											Context: ngfAPI.NginxContextHTTP,
											// String representation of multi-line yaml value using | character
											Value: "aio on;\nclient_body_timeout 70s;\n",
										},
									},
								},
							},
						},
						{
							NsName: types.NamespacedName{Namespace: "test", Name: "SnippetsPolicy-3"},
							GVK:    schema.GroupVersionKind{Kind: kinds.SnippetsPolicy},
						}: {
							TargetRefs: []graph.PolicyTargetRef{
								{
									Kind: kinds.Gateway,
									Nsname: types.NamespacedName{
										Name: "gateway3",
									},
								},
							},
							Source: &ngfAPI.SnippetsPolicy{
								Spec: ngfAPI.SnippetsPolicySpec{
									Snippets: []ngfAPI.Snippet{
										{
											Context: ngfAPI.NginxContextMain,
											// String representation of multi-line yaml value using > character
											Value: "worker_priority 0; worker_rlimit_nofile 100;\n",
										},
										{
											Context: ngfAPI.NginxContextHTTP,
											// String representation of multi-line yaml using no special character
											// besides a new line
											Value: "aio on; client_body_timeout 70s;",
										},
									},
								},
							},
						},
						{
							NsName: types.NamespacedName{Namespace: "test", Name: "SnippetsPolicy-4"},
							GVK:    schema.GroupVersionKind{Kind: kinds.SnippetsPolicy},
						}: {
							TargetRefs: []graph.PolicyTargetRef{
								{
									Kind: kinds.Gateway,
									Nsname: types.NamespacedName{
										Name: "gateway4",
									},
								},
							},
							Source: &ngfAPI.SnippetsPolicy{
								Spec: ngfAPI.SnippetsPolicySpec{
									Snippets: []ngfAPI.Snippet{
										{
											Context: ngfAPI.NginxContextMain,
											Value:   "worker_priority 0;",
										},
										{
											Context: ngfAPI.NginxContextMain,
											Value:   "worker_rlimit_nofile 100;",
										},
										{
											Context: ngfAPI.NginxContextHTTP,
											Value:   "aio on;",
										},
										{
											Context: ngfAPI.NginxContextHTTP,
											Value:   "client_body_timeout 70s;",
										},
									},
								},
							},
						},
						{
							NsName: types.NamespacedName{Namespace: "test", Name: "RateLimitPolicy-1"},
							GVK:    schema.GroupVersionKind{Kind: kinds.RateLimitPolicy},
						}: {TargetRefs: []graph.PolicyTargetRef{{Kind: kinds.HTTPRoute}, {Kind: kinds.GRPCRoute}}},
						{
							NsName: types.NamespacedName{Namespace: "test", Name: "RateLimitPolicy-2"},
							GVK:    schema.GroupVersionKind{Kind: kinds.RateLimitPolicy},
						}: {TargetRefs: []graph.PolicyTargetRef{{Kind: kinds.Gateway}}},
						{
							NsName: types.NamespacedName{Namespace: "test", Name: "WAFPolicy-1"},
							GVK:    schema.GroupVersionKind{Kind: kinds.WAFPolicy},
						}: {
							Source: &ngfAPI.WAFPolicy{
								Spec: ngfAPI.WAFPolicySpec{
									Type: ngfAPI.PolicySourceTypeHTTP,
								},
							},
							TargetRefs: []graph.PolicyTargetRef{
								{Kind: kinds.HTTPRoute},
								{Kind: kinds.GRPCRoute},
							},
						},
						{
							NsName: types.NamespacedName{Namespace: "test", Name: "WAFPolicy-2"},
							GVK:    schema.GroupVersionKind{Kind: kinds.WAFPolicy},
						}: {
							Source: &ngfAPI.WAFPolicy{
								Spec: ngfAPI.WAFPolicySpec{
									Type: ngfAPI.PolicySourceTypeNIM,
								},
							},
							TargetRefs: []graph.PolicyTargetRef{
								{Kind: kinds.Gateway},
							},
						},
						{
							NsName: types.NamespacedName{Namespace: "test", Name: "AccessPolicy-1"},
							GVK:    schema.GroupVersionKind{Kind: kinds.AccessPolicy},
						}: {
							TargetRefs: []graph.PolicyTargetRef{
								{Kind: kinds.HTTPRoute},
								{Kind: kinds.GRPCRoute},
								{Kind: kinds.MCPRoute},
							},
						},
						{
							NsName: types.NamespacedName{Namespace: "test", Name: "AccessPolicy-2"},
							GVK:    schema.GroupVersionKind{Kind: kinds.AccessPolicy},
						}: {TargetRefs: []graph.PolicyTargetRef{{Kind: kinds.Gateway}}},
					},
					ReferencedNginxProxies: map[types.NamespacedName]*graph.NginxProxy{
						{Namespace: "test", Name: "NginxProxy-1"}: &gcNP,
						{Namespace: "test", Name: "NginxProxy-2"}: {Valid: true},
						{Namespace: "test", Name: "NginxProxy-3"}: {Valid: true},
					},
					SnippetsFilters: map[types.NamespacedName]*graph.SnippetsFilter{
						{Namespace: "test", Name: "sf-1"}: {
							Snippets: map[ngfAPI.NginxContext]string{
								ngfAPI.NginxContextMain:               "worker_priority 0;",
								ngfAPI.NginxContextHTTP:               "aio on;",
								ngfAPI.NginxContextHTTPServer:         "auth_delay 10s;",
								ngfAPI.NginxContextHTTPServerLocation: "keepalive_time 10s;",
							},
						},
						{Namespace: "test", Name: "sf-2"}: {
							Snippets: map[ngfAPI.NginxContext]string{
								// String representation of multi-line yaml value using > character
								ngfAPI.NginxContextMain: "worker_priority 1; worker_rlimit_nofile 50;\n",
								// String representation of NGINX values on same line
								ngfAPI.NginxContextHTTP: "aio off; client_body_timeout 70s;",
								// String representation of multi-line yaml using no special character besides a new line
								ngfAPI.NginxContextHTTPServer: "auth_delay 100s; ignore_invalid_headers off;",
								// String representation of multi-line yaml value using | character
								ngfAPI.NginxContextHTTPServerLocation: "keepalive_time 100s;\nallow 10.0.0.0/8;\n",
							},
						},
						{Namespace: "test", Name: "sf-3"}: {
							Snippets: map[ngfAPI.NginxContext]string{
								// Tests lexicographical ordering when count and context is the same
								ngfAPI.NginxContextMain:       "worker_rlimit_core 1m;",
								ngfAPI.NginxContextHTTPServer: "auth_delay 10s;",
							},
						},
					},
					AuthenticationFilters: map[types.NamespacedName]*graph.AuthenticationFilter{
						{Namespace: "test", Name: "af-1"}: {
							Source: &ngfAPI.AuthenticationFilter{
								Spec: ngfAPI.AuthenticationFilterSpec{
									Basic: &ngfAPI.BasicAuth{
										SecretRef: ngfAPI.LocalObjectReference{
											Name: "basic-auth-secret",
										},
										Realm: "Restricted Area",
									},
									Type: ngfAPI.AuthTypeBasic,
								},
							},
						},
					},
					ReferencedInferencePools: map[types.NamespacedName]*graph.ReferencedInferencePool{
						{Namespace: "test", Name: "inferencePool-1"}: {},
						{Namespace: "test", Name: "inferencePool-2"}: {},
						{Namespace: "test", Name: "inferencePool-3"}: {},
					},
					ListenerSets: map[types.NamespacedName]*graph.ListenerSet{
						{Namespace: "test", Name: "listenerSet-1"}: {},
						{Namespace: "test", Name: "listenerSet-2"}: {},
						{Namespace: "test", Name: "listenerSet-3"}: {},
					},
					ExternalLoadBalancers: map[types.NamespacedName]*graph.ExternalLoadBalancer{
						{Namespace: "test", Name: "elb-1"}: {},
						{Namespace: "test", Name: "elb-2"}: {},
					},
				}

				configs := []*dataplane.Configuration{
					{
						Upstreams: []dataplane.Upstream{
							{
								Name:     "upstream1",
								ErrorMsg: "",
								Endpoints: []resolver.Endpoint{
									{
										Address: "endpoint1",
										Port:    80,
									}, {
										Address: "endpoint2",
										Port:    80,
									}, {
										Address: "endpoint3",
										Port:    80,
									},
								},
							},
							{
								Name:     "upstream2",
								ErrorMsg: "",
								Endpoints: []resolver.Endpoint{
									{
										Address: "endpoint1",
										Port:    80,
									},
								},
							},
						},
					},
					{
						Upstreams: []dataplane.Upstream{
							{
								Name:     "upstream3",
								ErrorMsg: "",
								Endpoints: []resolver.Endpoint{
									{
										Address: "endpoint4",
										Port:    80,
									},
								},
							},
						},
					},
				}

				fakeGraphGetter.GetLatestGraphFunc = func() *graph.Graph {
					return testGraph
				}
				fakeConfigurationGetter.GetLatestConfigurationFunc = func() []*dataplane.Configuration {
					return configs
				}

				expData.ClusterNodeCount = 3
				expData.NGFResourceCounts = telemetry.NGFResourceCounts{
					GatewayCount:                               5,
					GatewayClassCount:                          3,
					HTTPRouteCount:                             3,
					TLSRouteCount:                              3,
					TCPRouteCount:                              2,
					UDPRouteCount:                              2,
					RouteAttachedRateLimitPolicyCount:          2,
					GatewayAttachedRateLimitPolicyCount:        1,
					AuthenticationFilterCount:                  1,
					SnippetsPolicyCount:                        4,
					SecretCount:                                3,
					ServiceCount:                               3,
					EndpointCount:                              5,
					GRPCRouteCount:                             2,
					BackendTLSPolicyCount:                      3,
					GatewayAttachedClientSettingsPolicyCount:   1,
					RouteAttachedClientSettingsPolicyCount:     2,
					ObservabilityPolicyCount:                   1,
					NginxProxyCount:                            3,
					SnippetsFilterCount:                        3,
					UpstreamSettingsPolicyCount:                1,
					GatewayAttachedNpCount:                     2,
					InferencePoolCount:                         3,
					GatewayAttachedProxySettingsPolicyCount:    2,
					RouteAttachedProxySettingsPolicyCount:      4,
					GatewayAttachedPayloadProcessorPolicyCount: 1,
					RouteAttachedPayloadProcessorPolicyCount:   2,
					GatewayAttachedWAFPolicyCount:              1,
					RouteAttachedWAFPolicyCount:                2,
					WAFEnabledGatewayCount:                     1,
					HTTPWAFPolicyCount:                         1,
					NIMWAFPolicyCount:                          1,
					ListenerSetCount:                           3,
					ExternalLoadBalancerCount:                  2,
					GatewayAttachedAccessPolicyCount:           1,
					RouteAttachedAccessPolicyCount:             3,
				}
				expData.ClusterVersion = "1.29.2"
				expData.ClusterPlatform = "kind"

				expData.SnippetsFiltersDirectives = []string{
					"auth_delay-server",
					"aio-http",
					"keepalive_time-location",
					"worker_priority-main",
					"client_body_timeout-http",
					"allow-location",
					"worker_rlimit_core-main",
					"worker_rlimit_nofile-main",
					"ignore_invalid_headers-server",
				}
				expData.SnippetsFiltersDirectivesCount = []int64{
					3,
					2,
					2,
					2,
					1,
					1,
					1,
					1,
					1,
				}
				expData.SnippetsPoliciesDirectives = []string{
					"aio-http",
					"worker_priority-main",
					"client_body_timeout-http",
					"worker_rlimit_nofile-main",
				}
				expData.SnippetsPoliciesDirectivesCount = []int64{
					4,
					4,
					3,
					3,
				}

				// one gateway with one replica + one gateway with three replicas + one gateway with replica field
				// empty + one gateway using daemonset + one gateway with WAF enabled which is counted as having one replica
				expData.NginxPodCount = int64(9)
				expData.ControlPlanePodCount = int64(2)
				expData.NginxOneConnectionEnabled = true
				expData.BuildOS = "alpine"

				data, err := dataCollector.Collect(ctx)
				Expect(err).ToNot(HaveOccurred())

				Expect(data).To(Equal(expData))
			})
		})
	})

	Describe("cluster information collector", func() {
		When("collecting cluster platform", func() {
			When("it encounters an error while collecting data", func() {
				It("should error if the kubernetes client errored when getting the NamespaceList", func(ctx SpecContext) {
					expectedError := errors.New("failed to get NamespaceList")
					k8sClientReader.ListFunc = mergeListCallsWithBase(
						func(_ context.Context, object client.ObjectList, _ ...client.ListOption) error {
							switch object.(type) {
							case *v1.NamespaceList:
								return expectedError
							default:
								return nil
							}
						})

					_, err := dataCollector.Collect(ctx)
					Expect(err).To(MatchError(expectedError))
				})
			})
		})

		When("collecting clusterID data", func() {
			When("it encounters an error while collecting data", func() {
				It("should error if the kubernetes client errored when getting the namespace", func(ctx SpecContext) {
					expectedError := errors.New("there was an error getting clusterID")
					k8sClientReader.GetFunc = mergeGetCallsWithBase(
						func(_ context.Context, _ types.NamespacedName, object client.Object, _ ...client.GetOption) error {
							switch object.(type) {
							case *v1.Namespace:
								return expectedError
							default:
								return nil
							}
						})

					_, err := dataCollector.Collect(ctx)
					Expect(err).To(MatchError(expectedError))
				})
			})
		})

		When("collecting cluster version data", func() {
			When("the kubelet version is missing", func() {
				It("should be report 'unknown'", func(ctx SpecContext) {
					nodes := &v1.NodeList{
						Items: []v1.Node{
							{
								ObjectMeta: metav1.ObjectMeta{
									Name: "node1",
								},
								Spec: v1.NodeSpec{
									ProviderID: "k3s://ip-172-16-0-210",
								},
							},
						},
					}

					k8sClientReader.ListFunc = createListCallsFunc(nodes)
					expData.ClusterVersion = "unknown"
					expData.ClusterPlatform = "k3s"

					data, err := dataCollector.Collect(ctx)

					Expect(err).ToNot(HaveOccurred())
					Expect(expData).To(Equal(data))
				})
			})
		})
	})

	Describe("node count collector", func() {
		When("collecting node count data", func() {
			It("collects correct data for one node", func(ctx SpecContext) {
				k8sClientReader.ListFunc = createListCallsFunc(nodeList)

				expData.ClusterNodeCount = 1

				data, err := dataCollector.Collect(ctx)

				Expect(err).ToNot(HaveOccurred())
				Expect(expData).To(Equal(data))
			})

			When("it encounters an error while collecting data", func() {
				It("should error when there are no nodes", func(ctx SpecContext) {
					expectedError := errors.New("failed to collect cluster information: NodeList length is zero")
					k8sClientReader.ListFunc = createListCallsFunc(nil)

					_, err := dataCollector.Collect(ctx)

					Expect(err).To(MatchError(expectedError))
				})

				It("should error on kubernetes client api errors", func(ctx SpecContext) {
					expectedError := errors.New("failed to get NodeList")
					k8sClientReader.ListFunc = func(_ context.Context, object client.ObjectList, _ ...client.ListOption) error {
						switch object.(type) {
						case *v1.NodeList:
							return expectedError
						default:
							return nil
						}
					}

					_, err := dataCollector.Collect(ctx)
					Expect(err).To(MatchError(expectedError))
				})
			})
		})
	})

	Describe("NGF resource count collector", func() {
		var (
			graph1                          *graph.Graph
			config1, invalidUpstreamsConfig []*dataplane.Configuration
		)

		BeforeAll(func() {
			secret := &v1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "secret1"}}
			svc := &v1.Service{ObjectMeta: metav1.ObjectMeta{Name: "svc1"}}

			graph1 = &graph.Graph{
				GatewayClass: &graph.GatewayClass{NginxProxy: &graph.NginxProxy{Valid: true}},
				Gateways: map[types.NamespacedName]*graph.Gateway{
					{Name: "gateway1"}: {EffectiveNginxProxy: &graph.EffectiveNginxProxy{
						WAF: &v1alpha2.WAFSpec{Enable: helpers.GetPointer(true)},
					}},
				},
				Routes: map[graph.RouteKey]*graph.L7Route{
					{NamespacedName: types.NamespacedName{Namespace: "test", Name: "hr-1"}}: {RouteType: graph.RouteTypeHTTP},
					{NamespacedName: types.NamespacedName{Namespace: "test", Name: "gr-1"}}: {RouteType: graph.RouteTypeGRPC},
				},
				L4Routes: map[graph.L4RouteKey]*graph.L4Route{
					{NamespacedName: types.NamespacedName{Namespace: "test", Name: "tls-1"}}: {RouteType: graph.RouteTypeTLS},
					{NamespacedName: types.NamespacedName{Namespace: "test", Name: "tcp-1"}}: {RouteType: graph.RouteTypeTCP},
					{NamespacedName: types.NamespacedName{Namespace: "test", Name: "udp-1"}}: {RouteType: graph.RouteTypeUDP},
				},
				ReferencedSecrets: map[types.NamespacedName]*secrets.Secret{
					client.ObjectKeyFromObject(secret): {
						Source: secret,
					},
				},
				ReferencedServices: map[types.NamespacedName]*graph.ReferencedService{
					client.ObjectKeyFromObject(svc): {},
				},
				NGFPolicies: map[graph.PolicyKey]*graph.Policy{
					{
						NsName: types.NamespacedName{Namespace: "test", Name: "ClientSettingsPolicy-1"},
						GVK:    schema.GroupVersionKind{Kind: kinds.ClientSettingsPolicy},
					}: {TargetRefs: []graph.PolicyTargetRef{{Kind: kinds.Gateway}}},
					{
						NsName: types.NamespacedName{Namespace: "test", Name: "ClientSettingsPolicy-2"},
						GVK:    schema.GroupVersionKind{Kind: kinds.ClientSettingsPolicy},
					}: {TargetRefs: []graph.PolicyTargetRef{{Kind: kinds.HTTPRoute}}},
					{
						NsName: types.NamespacedName{Namespace: "test", Name: "ClientSettingsPolicy-empty"},
						GVK:    schema.GroupVersionKind{Kind: kinds.ClientSettingsPolicy},
					}: {},
					{
						NsName: types.NamespacedName{Namespace: "test", Name: "ObservabilityPolicy-1"},
						GVK:    schema.GroupVersionKind{Kind: kinds.ObservabilityPolicy},
					}: {},
					{
						NsName: types.NamespacedName{Namespace: "test", Name: "UpstreamSettingsPolicy-1"},
						GVK:    schema.GroupVersionKind{Kind: kinds.UpstreamSettingsPolicy},
					}: {},
					{
						NsName: types.NamespacedName{Namespace: "test", Name: "ProxySettingsPolicy-1"},
						GVK:    schema.GroupVersionKind{Kind: kinds.ProxySettingsPolicy},
					}: {TargetRefs: []graph.PolicyTargetRef{{Kind: kinds.Gateway}}},
					{
						NsName: types.NamespacedName{Namespace: "test", Name: "ProxySettingsPolicy-2"},
						GVK:    schema.GroupVersionKind{Kind: kinds.ProxySettingsPolicy},
					}: {TargetRefs: []graph.PolicyTargetRef{{Kind: kinds.HTTPRoute}}},
					{
						NsName: types.NamespacedName{Namespace: "test", Name: "ProxySettingsPolicy-plural"},
						GVK:    schema.GroupVersionKind{Kind: kinds.ProxySettingsPolicy},
					}: {TargetRefs: []graph.PolicyTargetRef{{Kind: kinds.Gateway}, {Kind: kinds.HTTPRoute}, {Kind: kinds.GRPCRoute}}},
					{
						NsName: types.NamespacedName{Namespace: "test", Name: "ProxySettingsPolicy-empty"},
						GVK:    schema.GroupVersionKind{Kind: kinds.ProxySettingsPolicy},
					}: {},
					{
						NsName: types.NamespacedName{Namespace: "test", Name: "PayloadProcessor-1"},
						GVK:    schema.GroupVersionKind{Kind: kinds.PayloadProcessor},
					}: {TargetRefs: []graph.PolicyTargetRef{{Kind: kinds.Gateway}}},
					{
						NsName: types.NamespacedName{Namespace: "test", Name: "PayloadProcessor-2"},
						GVK:    schema.GroupVersionKind{Kind: kinds.PayloadProcessor},
					}: {TargetRefs: []graph.PolicyTargetRef{{Kind: kinds.HTTPRoute}}},
					{
						NsName: types.NamespacedName{Namespace: "test", Name: "SnippetsPolicy-1"},
						GVK:    schema.GroupVersionKind{Kind: kinds.SnippetsPolicy},
					}: {TargetRefs: []graph.PolicyTargetRef{{Kind: kinds.Gateway}}},
					{
						NsName: types.NamespacedName{Namespace: "test", Name: "RateLimitPolicy-1"},
						GVK:    schema.GroupVersionKind{Kind: kinds.RateLimitPolicy},
					}: {TargetRefs: []graph.PolicyTargetRef{{Kind: kinds.HTTPRoute}, {Kind: kinds.GRPCRoute}}},
					{
						NsName: types.NamespacedName{Namespace: "test", Name: "RateLimitPolicy-2"},
						GVK:    schema.GroupVersionKind{Kind: kinds.RateLimitPolicy},
					}: {TargetRefs: []graph.PolicyTargetRef{{Kind: kinds.Gateway}}},
					{
						NsName: types.NamespacedName{Namespace: "test", Name: "WAFPolicy-1"},
						GVK:    schema.GroupVersionKind{Kind: kinds.WAFPolicy},
					}: {
						Source: &ngfAPI.WAFPolicy{
							Spec: ngfAPI.WAFPolicySpec{
								Type: ngfAPI.PolicySourceTypeN1C,
							},
						},
						TargetRefs: []graph.PolicyTargetRef{
							{Kind: kinds.HTTPRoute},
							{Kind: kinds.GRPCRoute},
						},
					},
					{
						NsName: types.NamespacedName{Namespace: "test", Name: "WAFPolicy-2"},
						GVK:    schema.GroupVersionKind{Kind: kinds.WAFPolicy},
					}: {
						Source: &ngfAPI.WAFPolicy{
							Spec: ngfAPI.WAFPolicySpec{
								Type: ngfAPI.PolicySourceTypePLM,
							},
						},
						TargetRefs: []graph.PolicyTargetRef{
							{Kind: kinds.Gateway},
						},
					},
					{
						NsName: types.NamespacedName{Namespace: "test", Name: "WAFPolicy-3"},
						GVK:    schema.GroupVersionKind{Kind: kinds.WAFPolicy},
					}: {
						Source: &ngfAPI.WAFPolicy{
							Spec: ngfAPI.WAFPolicySpec{
								Type: ngfAPI.PolicySourceTypeHTTP,
							},
						},
						TargetRefs: []graph.PolicyTargetRef{
							{Kind: kinds.HTTPRoute},
						},
					},
					{
						NsName: types.NamespacedName{Namespace: "test", Name: "WAFPolicy-4"},
						GVK:    schema.GroupVersionKind{Kind: kinds.WAFPolicy},
					}: {
						Source: &ngfAPI.WAFPolicy{
							Spec: ngfAPI.WAFPolicySpec{
								Type: ngfAPI.PolicySourceTypeNIM,
							},
						},
						TargetRefs: []graph.PolicyTargetRef{
							{Kind: kinds.Gateway},
						},
					},
					{
						NsName: types.NamespacedName{Namespace: "test", Name: "AccessPolicy-1"},
						GVK:    schema.GroupVersionKind{Kind: kinds.AccessPolicy},
					}: {TargetRefs: []graph.PolicyTargetRef{{Kind: kinds.HTTPRoute}, {Kind: kinds.GRPCRoute}}},
					{
						NsName: types.NamespacedName{Namespace: "test", Name: "AccessPolicy-2"},
						GVK:    schema.GroupVersionKind{Kind: kinds.AccessPolicy},
					}: {TargetRefs: []graph.PolicyTargetRef{{Kind: kinds.Gateway}}},
				},
				ReferencedNginxProxies: map[types.NamespacedName]*graph.NginxProxy{
					{Namespace: "test", Name: "NginxProxy-1"}: {Valid: true},
				},
				SnippetsFilters: map[types.NamespacedName]*graph.SnippetsFilter{
					{Namespace: "test", Name: "sf-1"}: {},
				},
				AuthenticationFilters: map[types.NamespacedName]*graph.AuthenticationFilter{
					{Namespace: "test", Name: "af-1"}: {},
				},
				BackendTLSPolicies: map[types.NamespacedName]*graph.BackendTLSPolicy{
					{Namespace: "test", Name: "BackendTLSPolicy-1"}: {},
				},
				ReferencedInferencePools: map[types.NamespacedName]*graph.ReferencedInferencePool{
					{Namespace: "test", Name: "inferencePool-1"}: {},
				},
				ListenerSets: map[types.NamespacedName]*graph.ListenerSet{
					{Namespace: "test", Name: "listenerSet-1"}: {},
				},
				ExternalLoadBalancers: map[types.NamespacedName]*graph.ExternalLoadBalancer{
					{Namespace: "test", Name: "elb-1"}: {},
				},
			}

			config1 = []*dataplane.Configuration{
				{
					Upstreams: []dataplane.Upstream{
						{
							Name:     "upstream1",
							ErrorMsg: "",
							Endpoints: []resolver.Endpoint{
								{
									Address: "endpoint1",
									Port:    80,
								},
							},
						},
					},
				},
			}

			invalidUpstreamsConfig = []*dataplane.Configuration{
				{
					Upstreams: []dataplane.Upstream{
						{
							Name:     "invalidUpstream",
							ErrorMsg: "there is an error here",
							Endpoints: []resolver.Endpoint{
								{
									Address: "endpoint1",
									Port:    80,
								}, {
									Address: "endpoint2",
									Port:    80,
								}, {
									Address: "endpoint3",
									Port:    80,
								},
							},
						},
						{
							Name:      "emptyUpstream",
							ErrorMsg:  "",
							Endpoints: []resolver.Endpoint{},
						},
					},
				},
			}
		})

		When("collecting NGF resource counts", func() {
			It("collects correct data for graph with no resources", func(ctx SpecContext) {
				fakeGraphGetter.GetLatestGraphFunc = func() *graph.Graph { return &graph.Graph{} }
				fakeConfigurationGetter.GetLatestConfigurationFunc = func() []*dataplane.Configuration { return nil }

				expData.NGFResourceCounts = telemetry.NGFResourceCounts{}

				data, err := dataCollector.Collect(ctx)

				Expect(err).ToNot(HaveOccurred())
				Expect(expData).To(Equal(data))
			})

			It("collects correct data for graph with one of each resource", func(ctx SpecContext) {
				fakeGraphGetter.GetLatestGraphFunc = func() *graph.Graph { return graph1 }
				fakeConfigurationGetter.GetLatestConfigurationFunc = func() []*dataplane.Configuration { return config1 }

				expData.NGFResourceCounts = telemetry.NGFResourceCounts{
					GatewayCount:                               1,
					GatewayClassCount:                          1,
					HTTPRouteCount:                             1,
					TLSRouteCount:                              1,
					TCPRouteCount:                              1,
					UDPRouteCount:                              1,
					RouteAttachedRateLimitPolicyCount:          2,
					GatewayAttachedRateLimitPolicyCount:        1,
					AuthenticationFilterCount:                  1,
					SnippetsPolicyCount:                        1,
					GRPCRouteCount:                             1,
					SecretCount:                                1,
					ServiceCount:                               1,
					EndpointCount:                              1,
					GatewayAttachedClientSettingsPolicyCount:   1,
					RouteAttachedClientSettingsPolicyCount:     1,
					ObservabilityPolicyCount:                   1,
					NginxProxyCount:                            1,
					SnippetsFilterCount:                        1,
					UpstreamSettingsPolicyCount:                1,
					GatewayAttachedNpCount:                     1,
					BackendTLSPolicyCount:                      1,
					InferencePoolCount:                         1,
					GatewayAttachedProxySettingsPolicyCount:    2,
					RouteAttachedProxySettingsPolicyCount:      3,
					GatewayAttachedPayloadProcessorPolicyCount: 1,
					RouteAttachedPayloadProcessorPolicyCount:   1,
					GatewayAttachedWAFPolicyCount:              2,
					RouteAttachedWAFPolicyCount:                3,
					WAFEnabledGatewayCount:                     1,
					HTTPWAFPolicyCount:                         1,
					NIMWAFPolicyCount:                          1,
					N1CWAFPolicyCount:                          1,
					PLMWAFPolicyCount:                          1,
					ListenerSetCount:                           1,
					ExternalLoadBalancerCount:                  1,
					GatewayAttachedAccessPolicyCount:           1,
					RouteAttachedAccessPolicyCount:             2,
				}
				expData.NginxPodCount = 1

				data, err := dataCollector.Collect(ctx)

				Expect(err).ToNot(HaveOccurred())
				Expect(expData).To(Equal(data))
			})

			It("ignores invalid and empty upstreams", func(ctx SpecContext) {
				fakeGraphGetter.GetLatestGraphFunc = func() *graph.Graph { return &graph.Graph{} }
				fakeConfigurationGetter.GetLatestConfigurationFunc = func() []*dataplane.Configuration {
					return invalidUpstreamsConfig
				}
				expData.NGFResourceCounts = telemetry.NGFResourceCounts{}

				data, err := dataCollector.Collect(ctx)

				Expect(err).ToNot(HaveOccurred())
				Expect(expData).To(Equal(data))
			})

			When("it encounters an error while collecting data", func() {
				BeforeEach(func() {
					fakeGraphGetter.GetLatestGraphFunc = func() *graph.Graph { return &graph.Graph{} }
					fakeConfigurationGetter.GetLatestConfigurationFunc = func() []*dataplane.Configuration { return nil }
				})
				It("should error on nil latest graph", func(ctx SpecContext) {
					expectedError := errors.New("failed to collect telemetry data: latest graph cannot be nil")
					fakeGraphGetter.GetLatestGraphFunc = func() *graph.Graph { return nil }

					_, err := dataCollector.Collect(ctx)
					Expect(err).To(MatchError(expectedError))
				})
			})
		})
	})

	Describe("NGF replica count collector", func() {
		When("collecting NGF replica count", func() {
			When("it encounters an error while collecting data", func() {
				It("should error if the kubernetes client errored when getting the Pod", func(ctx SpecContext) {
					expectedErr := errors.New("there was an error getting the Pod")
					k8sClientReader.GetFunc = mergeGetCallsWithBase(
						func(_ context.Context, _ client.ObjectKey, object client.Object, _ ...client.GetOption) error {
							switch object.(type) {
							case *v1.Pod:
								return expectedErr
							default:
								return nil
							}
						},
					)

					_, err := dataCollector.Collect(ctx)
					Expect(err).To(MatchError(expectedErr))
				})

				It("should error if the Pod's owner reference is nil", func(ctx SpecContext) {
					expectedErr := errors.New("expected one owner reference of the NGF Pod, got 0")
					k8sClientReader.GetFunc = mergeGetCallsWithBase(createGetCallsFunc(
						&v1.Pod{
							ObjectMeta: metav1.ObjectMeta{
								Name:            "pod1",
								OwnerReferences: nil,
							},
						},
					))

					_, err := dataCollector.Collect(ctx)
					Expect(err).To(MatchError(expectedErr))
				})

				It("should error if the Pod has multiple owner references", func(ctx SpecContext) {
					expectedErr := errors.New("expected one owner reference of the NGF Pod, got 2")
					k8sClientReader.GetFunc = mergeGetCallsWithBase(createGetCallsFunc(
						&v1.Pod{
							ObjectMeta: metav1.ObjectMeta{
								Name: "pod1",
								OwnerReferences: []metav1.OwnerReference{
									{
										Kind: "ReplicaSet",
										Name: "replicaset1",
									},
									{
										Kind: "ReplicaSet",
										Name: "replicaset2",
									},
								},
							},
						},
					))

					_, err := dataCollector.Collect(ctx)
					Expect(err).To(MatchError(expectedErr))
				})

				It("should error if the Pod's owner reference is not a ReplicaSet", func(ctx SpecContext) {
					expectedErr := errors.New("expected pod owner reference to be ReplicaSet, got Deployment")
					k8sClientReader.GetFunc = mergeGetCallsWithBase(createGetCallsFunc(
						&v1.Pod{
							ObjectMeta: metav1.ObjectMeta{
								Name: "pod1",
								OwnerReferences: []metav1.OwnerReference{
									{
										Kind: "Deployment",
										Name: "deployment1",
										UID:  "replica-uid",
									},
								},
							},
						},
					))

					_, err := dataCollector.Collect(ctx)
					Expect(err).To(MatchError(expectedErr))
				})

				It("should error if the replica set's replicas is nil", func(ctx SpecContext) {
					expectedErr := errors.New("replica set replicas was nil")
					k8sClientReader.GetFunc = mergeGetCallsWithBase(createGetCallsFunc(
						&appsv1.ReplicaSet{
							Spec: appsv1.ReplicaSetSpec{
								Replicas: nil,
							},
						},
					))

					_, err := dataCollector.Collect(ctx)
					Expect(err).To(MatchError(expectedErr))
				})

				It("should error if the kubernetes client errored when getting the ReplicaSet", func(ctx SpecContext) {
					expectedErr := errors.New("there was an error getting the ReplicaSet")
					k8sClientReader.GetFunc = mergeGetCallsWithBase(
						func(_ context.Context, _ client.ObjectKey, object client.Object, _ ...client.GetOption) error {
							switch object.(type) {
							case *appsv1.ReplicaSet:
								return expectedErr
							default:
								return nil
							}
						})

					_, err := dataCollector.Collect(ctx)
					Expect(err).To(MatchError(expectedErr))
				})
			})
		})
	})

	Describe("DeploymentID collector", func() {
		When("collecting deploymentID", func() {
			When("it encounters an error while collecting data", func() {
				It("should error if the replicaSet's owner reference is nil", func(ctx SpecContext) {
					replicas := int32(1)
					k8sClientReader.GetFunc = mergeGetCallsWithBase(createGetCallsFunc(
						&appsv1.ReplicaSet{
							Spec: appsv1.ReplicaSetSpec{
								Replicas: &replicas,
							},
						},
					))

					expectedErr := errors.New("expected one owner reference of the NGF ReplicaSet, got 0")
					_, err := dataCollector.Collect(ctx)
					Expect(err).To(MatchError(expectedErr))
				})

				It("should error if the replicaSet's owner reference kind is not deployment", func(ctx SpecContext) {
					replicas := int32(1)
					k8sClientReader.GetFunc = mergeGetCallsWithBase(createGetCallsFunc(
						&appsv1.ReplicaSet{
							Spec: appsv1.ReplicaSetSpec{
								Replicas: &replicas,
							},
							ObjectMeta: metav1.ObjectMeta{
								OwnerReferences: []metav1.OwnerReference{
									{
										Name: "replica",
										Kind: "ReplicaSet",
									},
								},
							},
						},
					))

					expectedErr := errors.New("expected replicaSet owner reference to be Deployment, got ReplicaSet")
					_, err := dataCollector.Collect(ctx)
					Expect(err).To(MatchError(expectedErr))
				})
				It("should error if the replicaSet's owner reference has empty UID", func(ctx SpecContext) {
					replicas := int32(1)
					k8sClientReader.GetFunc = mergeGetCallsWithBase(createGetCallsFunc(
						&appsv1.ReplicaSet{
							Spec: appsv1.ReplicaSetSpec{
								Replicas: &replicas,
							},
							ObjectMeta: metav1.ObjectMeta{
								OwnerReferences: []metav1.OwnerReference{
									{
										Name: "replica",
										Kind: "Deployment",
									},
								},
							},
						},
					))

					expectedErr := errors.New("expected replicaSet owner reference to have a UID")
					_, err := dataCollector.Collect(ctx)
					Expect(err).To(MatchError(expectedErr))
				})
			})
		})
	})

	Describe("snippetsFilters collector", func() {
		When("collecting snippetsFilters data", func() {
			It("collects correct data for nil snippetsFilters", func(ctx SpecContext) {
				fakeGraphGetter.GetLatestGraphFunc = func() *graph.Graph {
					return &graph.Graph{
						SnippetsFilters: map[types.NamespacedName]*graph.SnippetsFilter{
							{Namespace: "test", Name: "sf-1"}: nil,
						},
					}
				}

				expData.SnippetsFilterCount = 1

				data, err := dataCollector.Collect(ctx)

				Expect(err).ToNot(HaveOccurred())
				Expect(data).To(Equal(expData))
			})

			It("collects correct data when snippetsFilters context is not supported", func(ctx SpecContext) {
				fakeGraphGetter.GetLatestGraphFunc = func() *graph.Graph {
					return &graph.Graph{
						SnippetsFilters: map[types.NamespacedName]*graph.SnippetsFilter{
							{Namespace: "test", Name: "sf-1"}: {
								Snippets: map[ngfAPI.NginxContext]string{
									"unsupportedContext": "worker_priority 0;",
								},
							},
						},
					}
				}

				expData.SnippetsFilterCount = 1
				expData.SnippetsFiltersDirectives = []string{"worker_priority-unknown"}
				expData.SnippetsFiltersDirectivesCount = []int64{1}

				data, err := dataCollector.Collect(ctx)

				Expect(err).ToNot(HaveOccurred())
				Expect(data).To(Equal(expData))
			})
		})
	})
})
