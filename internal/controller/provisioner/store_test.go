package provisioner

import (
	"fmt"
	"strings"
	"testing"

	. "github.com/onsi/gomega"
	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	ngfAPIv1alpha2 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha2"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/controller"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/kinds"
)

func TestNewStore(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	store := newStore(
		[]string{"docker-secret"},
		"agent-tls-secret",
		"jwt-secret",
		"ca-secret",
		"client-ssl-secret",
		"dataplane-key",
		"nginx",
	)

	g.Expect(store).NotTo(BeNil())
	g.Expect(store.dockerSecretNames).To(HaveKey("docker-secret"))
	g.Expect(store.agentTLSSecretName).To(Equal("agent-tls-secret"))
	g.Expect(store.jwtSecretName).To(Equal("jwt-secret"))
	g.Expect(store.caSecretName).To(Equal("ca-secret"))
	g.Expect(store.clientSSLSecretName).To(Equal("client-ssl-secret"))
	g.Expect(store.dataplaneKeySecretName).To(Equal("dataplane-key"))
}

func TestUpdateGateway(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	store := newStore(nil, "", "", "", "", "", "nginx")
	gateway := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-gateway",
			Namespace: "default",
		},
	}
	nsName := client.ObjectKeyFromObject(gateway)

	store.updateGateway(gateway)

	g.Expect(store.gateways).To(HaveKey(nsName))
	g.Expect(store.getGateway(nsName)).To(Equal(gateway))
}

func TestDeleteGateway(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	store := newStore(nil, "", "", "", "", "", "nginx")
	nsName := types.NamespacedName{Name: "test-gateway", Namespace: "default"}
	store.gateways[nsName] = &gatewayv1.Gateway{}

	store.deleteGateway(nsName)

	g.Expect(store.gateways).NotTo(HaveKey(nsName))
	g.Expect(store.getGateway(nsName)).To(BeNil())
}

func TestGetGateways(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	store := newStore(nil, "", "", "", "", "", "nginx")
	gateway1 := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-gateway-1",
			Namespace: "default",
		},
	}
	gateway2 := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-gateway-2",
			Namespace: "default",
		},
	}
	nsName1 := client.ObjectKeyFromObject(gateway1)
	nsName2 := client.ObjectKeyFromObject(gateway2)

	store.updateGateway(gateway1)
	store.updateGateway(gateway2)

	gateways := store.getGateways()

	g.Expect(gateways).To(HaveKey(nsName1))
	g.Expect(gateways).To(HaveKey(nsName2))
	g.Expect(gateways[nsName1]).To(Equal(gateway1))
	g.Expect(gateways[nsName2]).To(Equal(gateway2))
}

func TestRegisterResourceInGatewayConfig(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	store := newStore(
		[]string{"docker-secret"},
		"agent-tls-secret",
		"jwt-secret",
		"ca-secret",
		"client-ssl-secret",
		"dataplane-key",
		"nginx",
	)
	nsName := types.NamespacedName{Name: "test-gateway", Namespace: "default"}

	registerAndGetResources := func(obj any) *NginxResources {
		changed := store.registerResourceInGatewayConfig(nsName, obj)
		g.Expect(changed).To(BeTrue(), fmt.Sprintf("failed: %T", obj))
		g.Expect(store.nginxResources).To(HaveKey(nsName), fmt.Sprintf("failed: %T", obj))

		return store.getNginxResourcesForGateway(nsName)
	}

	// Gateway, new config
	gw := &graph.Gateway{}
	resources := registerAndGetResources(gw)
	g.Expect(resources.Gateway).To(Equal(gw))

	// Gateway, updated config
	gw = &graph.Gateway{
		Valid: true,
	}
	resources = registerAndGetResources(gw)
	g.Expect(resources.Gateway).To(Equal(gw))

	defaultMeta := metav1.ObjectMeta{
		Name:      "test-resource",
		Namespace: "default",
	}

	// clear out resources before next test
	store.deleteResourcesForGateway(nsName)

	// Deployment
	dep := &appsv1.Deployment{ObjectMeta: defaultMeta}
	resources = registerAndGetResources(dep)
	g.Expect(resources.Deployment).To(Equal(defaultMeta))

	// Deployment again, already exists
	resources = registerAndGetResources(dep)
	g.Expect(resources.Deployment).To(Equal(defaultMeta))

	// clear out resources before next test
	store.deleteResourcesForGateway(nsName)

	// DaemonSet
	ds := &appsv1.DaemonSet{ObjectMeta: defaultMeta}
	resources = registerAndGetResources(ds)
	g.Expect(resources.DaemonSet).To(Equal(defaultMeta))

	// DaemonSet again, already exists
	resources = registerAndGetResources(ds)
	g.Expect(resources.DaemonSet).To(Equal(defaultMeta))

	// clear out resources before next test
	store.deleteResourcesForGateway(nsName)

	// Service
	svc := &corev1.Service{ObjectMeta: defaultMeta}
	resources = registerAndGetResources(svc)
	g.Expect(resources.Service).To(Equal(defaultMeta))

	// Service again, already exists
	resources = registerAndGetResources(svc)
	g.Expect(resources.Service).To(Equal(defaultMeta))

	// Metrics Service is tracked separately and does not replace the traffic Service or its LB class
	lbClass := "lb-class"
	svc.Spec.LoadBalancerClass = &lbClass
	resources = registerAndGetResources(svc)
	g.Expect(resources.ServiceLBClass).To(Equal(&lbClass))

	// The metrics Service is identified by its generated name for this Gateway and GatewayClass.
	metricsMeta := metav1.ObjectMeta{
		Name:      "test-gateway-nginx-metrics",
		Namespace: "default",
	}
	resources = registerAndGetResources(&corev1.Service{ObjectMeta: metricsMeta})
	g.Expect(resources.MetricsService).To(Equal(metricsMeta))
	g.Expect(resources.Service).To(Equal(defaultMeta))
	g.Expect(resources.ServiceLBClass).To(Equal(&lbClass))

	// clear out resources before next test
	store.deleteResourcesForGateway(nsName)

	// ServiceAccount
	svcAcct := &corev1.ServiceAccount{ObjectMeta: defaultMeta}
	resources = registerAndGetResources(svcAcct)
	g.Expect(resources.ServiceAccount).To(Equal(defaultMeta))

	// ServiceAccount again, already exists
	resources = registerAndGetResources(svcAcct)
	g.Expect(resources.ServiceAccount).To(Equal(defaultMeta))

	// clear out resources before next test
	store.deleteResourcesForGateway(nsName)

	// HPA
	hpa := &autoscalingv2.HorizontalPodAutoscaler{ObjectMeta: defaultMeta}
	resources = registerAndGetResources(hpa)
	g.Expect(resources.HPA).To(Equal(defaultMeta))

	// HPA again, already exists
	resources = registerAndGetResources(hpa)
	g.Expect(resources.HPA).To(Equal(defaultMeta))

	// clear out resources before next test
	store.deleteResourcesForGateway(nsName)

	// PDB
	pdb := &policyv1.PodDisruptionBudget{ObjectMeta: defaultMeta}
	resources = registerAndGetResources(pdb)
	g.Expect(resources.PDB).To(Equal(defaultMeta))

	// PDB again, already exists
	resources = registerAndGetResources(pdb)
	g.Expect(resources.PDB).To(Equal(defaultMeta))

	// clear out resources before next test
	store.deleteResourcesForGateway(nsName)

	resources = registerAndGetResources(svc)
	g.Expect(resources.Service).To(Equal(defaultMeta))

	// clear out resources before next test
	store.deleteResourcesForGateway(nsName)

	// Role
	role := &rbacv1.Role{ObjectMeta: defaultMeta}
	resources = registerAndGetResources(role)
	g.Expect(resources.Role).To(Equal(defaultMeta))

	// Role again, already exists
	resources = registerAndGetResources(role)
	g.Expect(resources.Role).To(Equal(defaultMeta))

	// clear out resources before next test
	store.deleteResourcesForGateway(nsName)

	// RoleBinding
	roleBinding := &rbacv1.RoleBinding{ObjectMeta: defaultMeta}
	resources = registerAndGetResources(roleBinding)
	g.Expect(resources.RoleBinding).To(Equal(defaultMeta))

	// RoleBinding again, already exists
	resources = registerAndGetResources(roleBinding)
	g.Expect(resources.RoleBinding).To(Equal(defaultMeta))

	// clear out resources before next test
	store.deleteResourcesForGateway(nsName)

	// ConfigMap
	bootstrapCMMeta := metav1.ObjectMeta{
		Name:      controller.CreateNginxResourceName(defaultMeta.Name, nginxIncludesConfigMapNameSuffix),
		Namespace: defaultMeta.Namespace,
	}
	bootstrapCM := &corev1.ConfigMap{ObjectMeta: bootstrapCMMeta}
	resources = registerAndGetResources(bootstrapCM)
	g.Expect(resources.BootstrapConfigMap).To(Equal(bootstrapCMMeta))

	// ConfigMap again, already exists
	resources = registerAndGetResources(bootstrapCM)
	g.Expect(resources.BootstrapConfigMap).To(Equal(bootstrapCMMeta))

	// clear out resources before next test
	store.deleteResourcesForGateway(nsName)

	// ConfigMap
	agentCMMeta := metav1.ObjectMeta{
		Name:      controller.CreateNginxResourceName(defaultMeta.Name, nginxAgentConfigMapNameSuffix),
		Namespace: defaultMeta.Namespace,
	}
	agentCM := &corev1.ConfigMap{ObjectMeta: agentCMMeta}
	resources = registerAndGetResources(agentCM)
	g.Expect(resources.AgentConfigMap).To(Equal(agentCMMeta))

	// ConfigMap again, already exists
	resources = registerAndGetResources(agentCM)
	g.Expect(resources.AgentConfigMap).To(Equal(agentCMMeta))

	// clear out resources before next test
	store.deleteResourcesForGateway(nsName)

	// Secret
	agentTLSSecretMeta := metav1.ObjectMeta{
		Name:      controller.CreateNginxResourceName(defaultMeta.Name, store.agentTLSSecretName),
		Namespace: defaultMeta.Namespace,
	}
	agentTLSSecret := &corev1.Secret{ObjectMeta: agentTLSSecretMeta}
	resources = registerAndGetResources(agentTLSSecret)
	g.Expect(resources.AgentTLSSecret).To(Equal(agentTLSSecretMeta))

	// Secret again, already exists
	resources = registerAndGetResources(agentTLSSecret)
	g.Expect(resources.AgentTLSSecret).To(Equal(agentTLSSecretMeta))

	// clear out resources before next test
	store.deleteResourcesForGateway(nsName)

	// Secret
	jwtSecretMeta := metav1.ObjectMeta{
		Name:      controller.CreateNginxResourceName(defaultMeta.Name, store.jwtSecretName),
		Namespace: defaultMeta.Namespace,
	}
	jwtSecret := &corev1.Secret{ObjectMeta: jwtSecretMeta}
	resources = registerAndGetResources(jwtSecret)
	g.Expect(resources.PlusJWTSecret).To(Equal(jwtSecretMeta))

	// Secret again, already exists
	resources = registerAndGetResources(jwtSecret)
	g.Expect(resources.PlusJWTSecret).To(Equal(jwtSecretMeta))

	// clear out resources before next test
	store.deleteResourcesForGateway(nsName)

	// Secret
	caSecretMeta := metav1.ObjectMeta{
		Name:      controller.CreateNginxResourceName(defaultMeta.Name, store.caSecretName),
		Namespace: defaultMeta.Namespace,
	}
	caSecret := &corev1.Secret{ObjectMeta: caSecretMeta}
	resources = registerAndGetResources(caSecret)
	g.Expect(resources.PlusCASecret).To(Equal(caSecretMeta))

	// Secret again, already exists
	resources = registerAndGetResources(caSecret)
	g.Expect(resources.PlusCASecret).To(Equal(caSecretMeta))

	// clear out resources before next test
	store.deleteResourcesForGateway(nsName)

	// Secret
	clientSSLSecretMeta := metav1.ObjectMeta{
		Name:      controller.CreateNginxResourceName(defaultMeta.Name, store.clientSSLSecretName),
		Namespace: defaultMeta.Namespace,
	}
	clientSSLSecret := &corev1.Secret{ObjectMeta: clientSSLSecretMeta}
	resources = registerAndGetResources(clientSSLSecret)
	g.Expect(resources.PlusClientSSLSecret).To(Equal(clientSSLSecretMeta))

	// Secret again, already exists
	resources = registerAndGetResources(clientSSLSecret)
	g.Expect(resources.PlusClientSSLSecret).To(Equal(clientSSLSecretMeta))

	// clear out resources before next test
	store.deleteResourcesForGateway(nsName)

	// Docker Secret
	dockerSecretMeta := metav1.ObjectMeta{
		Name:      controller.CreateNginxResourceName(defaultMeta.Name, "docker-secret"),
		Namespace: defaultMeta.Namespace,
	}
	dockerSecret := &corev1.Secret{ObjectMeta: dockerSecretMeta}
	resources = registerAndGetResources(dockerSecret)
	g.Expect(resources.DockerSecrets).To(ContainElements(dockerSecretMeta))

	// Docker Secret again, already exists
	resources = registerAndGetResources(dockerSecret)
	g.Expect(resources.DockerSecrets).To(ContainElement(dockerSecretMeta))

	// clear out resources before next test
	store.deleteResourcesForGateway(nsName)

	// Dataplane Key Secret
	dataplaneKeySecretMeta := metav1.ObjectMeta{
		Name:      controller.CreateNginxResourceName(defaultMeta.Name, store.dataplaneKeySecretName),
		Namespace: defaultMeta.Namespace,
	}
	dataplaneKeySecret := &corev1.Secret{ObjectMeta: dataplaneKeySecretMeta}
	resources = registerAndGetResources(dataplaneKeySecret)
	g.Expect(resources.DataplaneKeySecret).To(Equal(dataplaneKeySecretMeta))

	// Dataplane Key Secret again, already exists
	resources = registerAndGetResources(dataplaneKeySecret)
	g.Expect(resources.DataplaneKeySecret).To(Equal(dataplaneKeySecretMeta))

	// clear out resources before next test
	store.deleteResourcesForGateway(nsName)

	// Mgmt Bootstrap Secret — matched by fixed suffix NginxMgmtBootstrapSecretNameSuffix,
	// no cfg.Gateway needed (eliminates the startup race condition).
	mgmtBootstrapSecretMeta := metav1.ObjectMeta{
		Name:      "gw-" + NginxMgmtBootstrapSecretNameSuffix,
		Namespace: defaultMeta.Namespace,
	}
	mgmtBootstrapSecret := &corev1.Secret{ObjectMeta: mgmtBootstrapSecretMeta}
	resources = registerAndGetResources(mgmtBootstrapSecret)
	g.Expect(resources.MgmtBootstrapSecret).To(Equal(mgmtBootstrapSecretMeta))

	// Mgmt Bootstrap Secret again, already exists
	resources = registerAndGetResources(mgmtBootstrapSecret)
	g.Expect(resources.MgmtBootstrapSecret).To(Equal(mgmtBootstrapSecretMeta))

	// clear out resources before next test
	store.deleteResourcesForGateway(nsName)

	// IngressLink (external load balancer)
	il := &unstructured.Unstructured{}
	il.SetGroupVersionKind(kinds.IngressLinkGVK)
	il.SetName(defaultMeta.Name)
	il.SetNamespace(defaultMeta.Namespace)
	resources = registerAndGetResources(il)
	g.Expect(resources.ExternalLoadBalancer).To(Equal(defaultMeta))

	// clear out resources before next test
	store.deleteResourcesForGateway(nsName)

	// ServiceMonitor
	serviceMonitor := &monitoringv1.ServiceMonitor{ObjectMeta: defaultMeta}
	resources = registerAndGetResources(serviceMonitor)
	g.Expect(resources.ServiceMonitor).To(Equal(defaultMeta))

	// ServiceMonitor again, already exists
	resources = registerAndGetResources(serviceMonitor)
	g.Expect(resources.ServiceMonitor).To(Equal(defaultMeta))

	// clear out resources before next test
	store.deleteResourcesForGateway(nsName)

	// An unstructured object of a different kind is ignored: it creates no resources entry.
	other := &unstructured.Unstructured{}
	other.SetGroupVersionKind(kinds.APPolicyGVK)
	other.SetName("other")
	other.SetNamespace(defaultMeta.Namespace)
	store.registerResourceInGatewayConfig(nsName, other)
	g.Expect(store.getNginxResourcesForGateway(nsName)).To(BeNil())
}

func TestGatewayChanged(t *testing.T) {
	t.Parallel()

	tests := []struct {
		original *graph.Gateway
		updated  *graph.Gateway
		name     string
		changed  bool
	}{
		{
			name:     "nil gateway",
			original: nil,
			changed:  true,
		},
		{
			name:     "valid field changes",
			original: &graph.Gateway{Valid: true},
			updated:  &graph.Gateway{Valid: false},
			changed:  true,
		},
		{
			name: "source changes",
			original: &graph.Gateway{Source: &gatewayv1.Gateway{
				Spec: gatewayv1.GatewaySpec{
					Listeners: []gatewayv1.Listener{
						{
							Port: 80,
						},
					},
				},
			}},
			updated: &graph.Gateway{Source: &gatewayv1.Gateway{
				Spec: gatewayv1.GatewaySpec{
					Listeners: []gatewayv1.Listener{
						{
							Port: 81,
						},
					},
				},
			}},
			changed: true,
		},
		{
			name: "effective nginx proxy config changes",
			original: &graph.Gateway{
				EffectiveNginxProxy: &graph.EffectiveNginxProxy{
					Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
						Deployment: &ngfAPIv1alpha2.DeploymentSpec{
							Replicas: helpers.GetPointer[int32](1),
						},
					},
				},
			},
			updated: &graph.Gateway{
				EffectiveNginxProxy: &graph.EffectiveNginxProxy{
					Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
						Deployment: &ngfAPIv1alpha2.DeploymentSpec{
							Replicas: helpers.GetPointer[int32](2),
						},
					},
				},
			},
			changed: true,
		},
		{
			name: "no changes",
			original: &graph.Gateway{Source: &gatewayv1.Gateway{
				Spec: gatewayv1.GatewaySpec{
					Listeners: []gatewayv1.Listener{
						{
							Port: 80,
						},
					},
				},
			}},
			updated: &graph.Gateway{Source: &gatewayv1.Gateway{
				Spec: gatewayv1.GatewaySpec{
					Listeners: []gatewayv1.Listener{
						{
							Port: 80,
						},
					},
				},
			}},
		},
		{
			name: "listener added via ListenerSet",
			original: &graph.Gateway{
				Listeners: []*graph.Listener{
					{
						Name:   "http",
						Source: gatewayv1.Listener{Port: 80, Protocol: gatewayv1.HTTPProtocolType},
					},
				},
			},
			updated: &graph.Gateway{
				Listeners: []*graph.Listener{
					{
						Name:   "http",
						Source: gatewayv1.Listener{Port: 80, Protocol: gatewayv1.HTTPProtocolType},
					},
					{
						Name:   "https",
						Source: gatewayv1.Listener{Port: 443, Protocol: gatewayv1.HTTPSProtocolType},
					},
				},
			},
			changed: true,
		},
		{
			name: "listener removed from ListenerSet",
			original: &graph.Gateway{
				Listeners: []*graph.Listener{
					{
						Name:   "http",
						Source: gatewayv1.Listener{Port: 80, Protocol: gatewayv1.HTTPProtocolType},
					},
					{
						Name:   "https",
						Source: gatewayv1.Listener{Port: 443, Protocol: gatewayv1.HTTPSProtocolType},
					},
				},
			},
			updated: &graph.Gateway{
				Listeners: []*graph.Listener{
					{
						Name:   "http",
						Source: gatewayv1.Listener{Port: 80, Protocol: gatewayv1.HTTPProtocolType},
					},
				},
			},
			changed: true,
		},
		{
			name: "same listeners including ListenerSet - no changes",
			original: &graph.Gateway{
				Listeners: []*graph.Listener{
					{
						Name:   "http",
						Source: gatewayv1.Listener{Port: 80, Protocol: gatewayv1.HTTPProtocolType},
					},
					{
						Name:   "https",
						Source: gatewayv1.Listener{Port: 443, Protocol: gatewayv1.HTTPSProtocolType},
					},
				},
			},
			updated: &graph.Gateway{
				Listeners: []*graph.Listener{
					{
						Name:   "http",
						Source: gatewayv1.Listener{Port: 80, Protocol: gatewayv1.HTTPProtocolType},
					},
					{
						Name:   "https",
						Source: gatewayv1.Listener{Port: 443, Protocol: gatewayv1.HTTPSProtocolType},
					},
				},
			},
			changed: false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			g.Expect(gatewayChanged(test.original, test.updated)).To(Equal(test.changed))
		})
	}
}

func TestDeleteResourcesForGateway(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	store := newStore(nil, "", "", "", "", "", "nginx")
	nsName := types.NamespacedName{Name: "test-gateway", Namespace: "default"}
	store.nginxResources[nsName] = &NginxResources{}

	store.deleteResourcesForGateway(nsName)

	g.Expect(store.nginxResources).NotTo(HaveKey(nsName))
}

func TestAssignNamedSecretMgmtBootstrap(t *testing.T) {
	t.Parallel()

	// Verify that assignNamedSecret assigns MgmtBootstrapSecret via fixed suffix without
	// requiring cfg.Gateway to be set, eliminating the startup race condition where the
	// mgmt-bootstrap Secret event arrives before RegisterGateway is called.
	s := newStore(nil, "agent-tls", "nplus-license", "ca", "client-ssl", "", "nginx")
	cfg := &NginxResources{} // Gateway is nil — simulates pre-RegisterGateway state

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:            "gw-" + NginxMgmtBootstrapSecretNameSuffix,
			Namespace:       "default",
			ResourceVersion: "42",
		},
	}

	g := NewWithT(t)
	matched := s.assignNamedSecret(cfg, secret)
	g.Expect(matched).To(BeTrue())
	g.Expect(cfg.MgmtBootstrapSecret.Name).To(Equal("gw-" + NginxMgmtBootstrapSecretNameSuffix))
	g.Expect(cfg.MgmtBootstrapSecret.ResourceVersion).To(Equal("42"))
}

func TestGatewayExistsForResource(t *testing.T) {
	t.Parallel()

	store := newStore(nil, "", "", "", "", "", "nginx")
	gateway := &graph.Gateway{}
	store.nginxResources[types.NamespacedName{Name: "test-gateway", Namespace: "default"}] = &NginxResources{
		Gateway: gateway,
		Deployment: metav1.ObjectMeta{
			Name:      "test-deployment",
			Namespace: "default",
		},
		DaemonSet: metav1.ObjectMeta{
			Name:      "test-daemonset",
			Namespace: "default",
		},
		Service: metav1.ObjectMeta{
			Name:      "test-service",
			Namespace: "default",
		},
		ServiceAccount: metav1.ObjectMeta{
			Name:      "test-serviceaccount",
			Namespace: "default",
		},
		HPA: metav1.ObjectMeta{
			Name:      "test-hpa",
			Namespace: "default",
		},
		PDB: metav1.ObjectMeta{
			Name:      "test-pdb",
			Namespace: "default",
		},
		Role: metav1.ObjectMeta{
			Name:      "test-role",
			Namespace: "default",
		},
		RoleBinding: metav1.ObjectMeta{
			Name:      "test-rolebinding",
			Namespace: "default",
		},
		BootstrapConfigMap: metav1.ObjectMeta{
			Name:      "test-bootstrap-configmap",
			Namespace: "default",
		},
		AgentConfigMap: metav1.ObjectMeta{
			Name:      "test-agent-configmap",
			Namespace: "default",
		},
		AgentTLSSecret: metav1.ObjectMeta{
			Name:      "test-agent-tls-secret",
			Namespace: "default",
		},
		PlusJWTSecret: metav1.ObjectMeta{
			Name:      "test-jwt-secret",
			Namespace: "default",
		},
		PlusCASecret: metav1.ObjectMeta{
			Name:      "test-ca-secret",
			Namespace: "default",
		},
		PlusClientSSLSecret: metav1.ObjectMeta{
			Name:      "test-client-ssl-secret",
			Namespace: "default",
		},
		DockerSecrets: []metav1.ObjectMeta{
			{
				Name:      "test-docker-secret",
				Namespace: "default",
			},
		},
		DataplaneKeySecret: metav1.ObjectMeta{
			Name:      "test-dataplane-key-secret",
			Namespace: "default",
		},
		MgmtBootstrapSecret: metav1.ObjectMeta{
			Name:      "gw-" + NginxMgmtBootstrapSecretNameSuffix,
			Namespace: "default",
		},
		ExternalLoadBalancer: metav1.ObjectMeta{
			Name:      "test-ingresslink",
			Namespace: "default",
		},
		ServiceMonitor: metav1.ObjectMeta{
			Name:      "test-servicemonitor",
			Namespace: "default",
		},
		MetricsService: metav1.ObjectMeta{
			Name:      "test-service-metrics",
			Namespace: "default",
		},
	}

	ingressLink := &unstructured.Unstructured{}
	ingressLink.SetGroupVersionKind(kinds.IngressLinkGVK)
	ingressLink.SetName("test-ingresslink")
	ingressLink.SetNamespace("default")

	tests := []struct {
		expected *graph.Gateway
		object   client.Object
		name     string
	}{
		{
			name: "Deployment exists",
			object: &appsv1.Deployment{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-deployment",
					Namespace: "default",
				},
			},
			expected: gateway,
		},
		{
			name: "DaemonSet exists",
			object: &appsv1.DaemonSet{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-daemonset",
					Namespace: "default",
				},
			},
			expected: gateway,
		},
		{
			name: "Service exists",
			object: &corev1.Service{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-service",
					Namespace: "default",
				},
			},
			expected: gateway,
		},
		{
			name: "ServiceAccount exists",
			object: &corev1.ServiceAccount{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-serviceaccount",
					Namespace: "default",
				},
			},
			expected: gateway,
		},
		{
			name: "HPA exists",
			object: &autoscalingv2.HorizontalPodAutoscaler{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-hpa",
					Namespace: "default",
				},
			},
			expected: gateway,
		},
		{
			name: "PDB exists",
			object: &policyv1.PodDisruptionBudget{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-pdb",
					Namespace: "default",
				},
			},
			expected: gateway,
		},
		{
			name: "Role exists",
			object: &rbacv1.Role{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-role",
					Namespace: "default",
				},
			},
			expected: gateway,
		},
		{
			name: "RoleBinding exists",
			object: &rbacv1.RoleBinding{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-rolebinding",
					Namespace: "default",
				},
			},
			expected: gateway,
		},
		{
			name: "Bootstrap ConfigMap exists",
			object: &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-bootstrap-configmap",
					Namespace: "default",
				},
			},
			expected: gateway,
		},
		{
			name: "Agent ConfigMap exists",
			object: &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-agent-configmap",
					Namespace: "default",
				},
			},
			expected: gateway,
		},
		{
			name: "Agent TLS Secret exists",
			object: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-agent-tls-secret",
					Namespace: "default",
				},
			},
			expected: gateway,
		},
		{
			name: "JWT Secret exists",
			object: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-jwt-secret",
					Namespace: "default",
				},
			},
			expected: gateway,
		},
		{
			name: "CA Secret exists",
			object: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-ca-secret",
					Namespace: "default",
				},
			},
			expected: gateway,
		},
		{
			name: "Client SSL Secret exists",
			object: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-client-ssl-secret",
					Namespace: "default",
				},
			},
			expected: gateway,
		},
		{
			name: "Docker Secret exists",
			object: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-docker-secret",
					Namespace: "default",
				},
			},
			expected: gateway,
		},
		{
			name: "Dataplane Key Secret exists",
			object: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-dataplane-key-secret",
					Namespace: "default",
				},
			},
			expected: gateway,
		},
		{
			name: "Mgmt Bootstrap Secret exists",
			object: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "gw-" + NginxMgmtBootstrapSecretNameSuffix,
					Namespace: "default",
				},
			},
			expected: gateway,
		},
		{
			name:     "IngressLink exists",
			object:   ingressLink,
			expected: gateway,
		},
		{
			name: "ServiceMonitor exists",
			object: &monitoringv1.ServiceMonitor{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-servicemonitor",
					Namespace: "default",
				},
			},
			expected: gateway,
		},
		{
			name: "Metrics Service exists",
			object: &corev1.Service{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-service-metrics",
					Namespace: "default",
				},
			},
			expected: gateway,
		},
		{
			name: "Resource does not exist",
			object: &corev1.Service{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "non-existent-service",
					Namespace: "default",
				},
			},
			expected: nil,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			result := store.gatewayExistsForResource(test.object, client.ObjectKeyFromObject(test.object))
			g.Expect(result).To(Equal(test.expected))
		})
	}
}

func TestGetResourceVersionForObject(t *testing.T) {
	t.Parallel()

	store := newStore(nil, "", "", "", "", "", "nginx")
	nsName := types.NamespacedName{Name: "test-gateway", Namespace: "default"}
	store.nginxResources[nsName] = &NginxResources{
		Deployment: metav1.ObjectMeta{
			Name:            "test-deployment",
			Namespace:       "default",
			ResourceVersion: "1",
		},
		DaemonSet: metav1.ObjectMeta{
			Name:            "test-daemonset",
			Namespace:       "default",
			ResourceVersion: "2",
		},
		Service: metav1.ObjectMeta{
			Name:            "test-service",
			Namespace:       "default",
			ResourceVersion: "3",
		},
		ServiceAccount: metav1.ObjectMeta{
			Name:            "test-serviceaccount",
			Namespace:       "default",
			ResourceVersion: "4",
		},
		HPA: metav1.ObjectMeta{
			Name:            "test-hpa",
			Namespace:       "default",
			ResourceVersion: "5",
		},
		PDB: metav1.ObjectMeta{
			Name:            "test-pdb",
			Namespace:       "default",
			ResourceVersion: "5a",
		},
		Role: metav1.ObjectMeta{
			Name:            "test-role",
			Namespace:       "default",
			ResourceVersion: "6",
		},
		RoleBinding: metav1.ObjectMeta{
			Name:            "test-rolebinding",
			Namespace:       "default",
			ResourceVersion: "7",
		},
		BootstrapConfigMap: metav1.ObjectMeta{
			Name:            "test-bootstrap-configmap",
			Namespace:       "default",
			ResourceVersion: "8",
		},
		AgentConfigMap: metav1.ObjectMeta{
			Name:            "test-agent-configmap",
			Namespace:       "default",
			ResourceVersion: "9",
		},
		AgentTLSSecret: metav1.ObjectMeta{
			Name:            "test-agent-tls-secret",
			Namespace:       "default",
			ResourceVersion: "10",
		},
		PlusJWTSecret: metav1.ObjectMeta{
			Name:            "test-jwt-secret",
			Namespace:       "default",
			ResourceVersion: "11",
		},
		PlusCASecret: metav1.ObjectMeta{
			Name:            "test-ca-secret",
			Namespace:       "default",
			ResourceVersion: "12",
		},
		PlusClientSSLSecret: metav1.ObjectMeta{
			Name:            "test-client-ssl-secret",
			Namespace:       "default",
			ResourceVersion: "13",
		},
		DockerSecrets: []metav1.ObjectMeta{
			{
				Name:            "test-docker-secret",
				Namespace:       "default",
				ResourceVersion: "14",
			},
		},
		DataplaneKeySecret: metav1.ObjectMeta{
			Name:            "test-dataplane-key-secret",
			Namespace:       "default",
			ResourceVersion: "15",
		},
		MgmtBootstrapSecret: metav1.ObjectMeta{
			Name:            "gw-" + NginxMgmtBootstrapSecretNameSuffix,
			Namespace:       "default",
			ResourceVersion: "18",
		},
		ServiceMonitor: metav1.ObjectMeta{
			Name:            "test-servicemonitor",
			Namespace:       "default",
			ResourceVersion: "16",
		},
		MetricsService: metav1.ObjectMeta{
			Name:            "test-service-metrics",
			Namespace:       "default",
			ResourceVersion: "17",
		},
	}

	tests := []struct {
		name           string
		object         client.Object
		expectedResult string
	}{
		{
			name: "Deployment resource version",
			object: &appsv1.Deployment{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-deployment",
					Namespace: "default",
				},
			},
			expectedResult: "1",
		},
		{
			name: "DaemonSet resource version",
			object: &appsv1.DaemonSet{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-daemonset",
					Namespace: "default",
				},
			},
			expectedResult: "2",
		},
		{
			name: "Service resource version",
			object: &corev1.Service{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-service",
					Namespace: "default",
				},
			},
			expectedResult: "3",
		},
		{
			name: "ServiceAccount resource version",
			object: &corev1.ServiceAccount{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-serviceaccount",
					Namespace: "default",
				},
			},
			expectedResult: "4",
		},
		{
			name: "HPA resource version",
			object: &autoscalingv2.HorizontalPodAutoscaler{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-hpa",
					Namespace: "default",
				},
			},
			expectedResult: "5",
		},
		{
			name: "PDB resource version",
			object: &policyv1.PodDisruptionBudget{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-pdb",
					Namespace: "default",
				},
			},
			expectedResult: "5a",
		},
		{
			name: "Role resource version",
			object: &rbacv1.Role{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-role",
					Namespace: "default",
				},
			},
			expectedResult: "6",
		},
		{
			name: "RoleBinding resource version",
			object: &rbacv1.RoleBinding{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-rolebinding",
					Namespace: "default",
				},
			},
			expectedResult: "7",
		},
		{
			name: "Bootstrap ConfigMap resource version",
			object: &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-bootstrap-configmap",
					Namespace: "default",
				},
			},
			expectedResult: "8",
		},
		{
			name: "Agent ConfigMap resource version",
			object: &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-agent-configmap",
					Namespace: "default",
				},
			},
			expectedResult: "9",
		},
		{
			name: "Agent TLS Secret resource version",
			object: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-agent-tls-secret",
					Namespace: "default",
				},
			},
			expectedResult: "10",
		},
		{
			name: "JWT Secret resource version",
			object: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-jwt-secret",
					Namespace: "default",
				},
			},
			expectedResult: "11",
		},
		{
			name: "CA Secret resource version",
			object: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-ca-secret",
					Namespace: "default",
				},
			},
			expectedResult: "12",
		},
		{
			name: "Client SSL Secret resource version",
			object: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-client-ssl-secret",
					Namespace: "default",
				},
			},
			expectedResult: "13",
		},
		{
			name: "Docker Secret resource version",
			object: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-docker-secret",
					Namespace: "default",
				},
			},
			expectedResult: "14",
		},
		{
			name: "Dataplane Key Secret resource version",
			object: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-dataplane-key-secret",
					Namespace: "default",
				},
			},
			expectedResult: "15",
		},
		{
			name: "Mgmt Bootstrap Secret resource version",
			object: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "gw-" + NginxMgmtBootstrapSecretNameSuffix,
					Namespace: "default",
				},
			},
			expectedResult: "18",
		},
		{
			name: "Service Monitor resource version",
			object: &monitoringv1.ServiceMonitor{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-servicemonitor",
					Namespace: "default",
				},
			},
			expectedResult: "16",
		},
		{
			name: "Metrics Service resource version",
			object: &corev1.Service{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-service-metrics",
					Namespace: "default",
				},
			},
			expectedResult: "17",
		},
		{
			name: "Non-existent resource",
			object: &corev1.Service{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "non-existent-service",
					Namespace: "default",
				},
			},
			expectedResult: "",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			result := store.getResourceVersionForObject(nsName, test.object)
			g.Expect(result).To(Equal(test.expectedResult))
		})
	}
}

func TestIsMetricsService(t *testing.T) {
	t.Parallel()

	longGateway := strings.Repeat("g", 70)
	longResource := controller.CreateNginxResourceName(longGateway, "nginx")

	tests := []struct {
		name        string
		svcName     string
		gatewayName string
		expected    bool
	}{
		{name: "metrics Service", svcName: "gw-nginx-metrics", gatewayName: "gw", expected: true},
		{name: "traffic Service", svcName: "gw-nginx", gatewayName: "gw", expected: false},
		{name: "metrics Service of another Gateway", svcName: "other-nginx-metrics", gatewayName: "gw"},
		{
			name:        "metrics Service with a hashed long name",
			svcName:     controller.CreateNginxResourceName(longResource, metricsServiceName),
			gatewayName: longGateway,
			expected:    true,
		},
		{name: "traffic Service with a hashed long name", svcName: longResource, gatewayName: longGateway},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			svc := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: test.svcName}}
			g.Expect(isMetricsService(svc, test.gatewayName, "nginx")).To(Equal(test.expected))
		})
	}
}
