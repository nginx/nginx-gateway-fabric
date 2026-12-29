package provisioner

import (
	"context"
	"fmt"
	"maps"
	"path"
	"strings"
	"testing"

	"github.com/go-logr/logr"
	. "github.com/onsi/gomega"
	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apiextv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	k8slabels "k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	k8sEvents "k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	ngfAPIv1alpha1 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	ngfAPIv1alpha2 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha2"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/config"
	nginxTypes "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/types"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/dataplane"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph/shared/configmaps"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph/shared/secrets"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/controller"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/file"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/kinds"
)

// testGatewayUID is a fixed Gateway UID used in tests that set Gateway.ObjectMeta.UID.
const testGatewayUID = "11111111-2222-3333-4444-555555555555"

// graphListenersFromGateway converts raw Gateway spec listeners to graph Listeners for testing.
func graphListenersFromGateway(gw *gatewayv1.Gateway) []*graph.Listener {
	listeners := make([]*graph.Listener, 0, len(gw.Spec.Listeners))
	for _, l := range gw.Spec.Listeners {
		listeners = append(listeners, &graph.Listener{
			Name:   string(l.Name),
			Source: l,
		})
	}
	return listeners
}

func findDaemonSet(objects []client.Object) *appsv1.DaemonSet {
	for _, obj := range objects {
		if ds, ok := obj.(*appsv1.DaemonSet); ok {
			return ds
		}
	}
	return nil
}

func findDeployment(objects []client.Object) *appsv1.Deployment {
	for _, obj := range objects {
		if dep, ok := obj.(*appsv1.Deployment); ok {
			return dep
		}
	}
	return nil
}

func findAgentConfigMap(objects []client.Object) *corev1.ConfigMap {
	for _, obj := range objects {
		if cm, ok := obj.(*corev1.ConfigMap); ok {
			if _, hasAgentKey := cm.Data[configmaps.AgentConfKey]; hasAgentKey {
				return cm
			}
		}
	}
	return nil
}

func TestBuildNginxResourceObjects(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	agentTLSSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      agentTLSTestSecretName,
			Namespace: ngfNamespace,
		},
		Data: map[string][]byte{secrets.TLSCertKey: []byte("tls")},
	}
	fakeClient := createFakeClientWithScheme(agentTLSSecret)

	provisioner := &NginxProvisioner{
		cfg: Config{
			GatewayPodConfig: &config.GatewayPodConfig{
				Namespace: ngfNamespace,
				Version:   "1.0.0",
				Image:     "ngf-image",
			},
			AgentTLSSecretName: agentTLSTestSecretName,
			AgentLabels:        make(map[string]string),
			GatewayCtlrName:    "nginx-gateway-controller",
		},
		baseLabelSelector: metav1.LabelSelector{
			MatchLabels: map[string]string{
				"app": "nginx",
			},
		},
		k8sClient: fakeClient,
	}

	gateway := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "gw",
			Namespace: "default",
		},
		Spec: gatewayv1.GatewaySpec{
			Infrastructure: &gatewayv1.GatewayInfrastructure{
				Labels: map[gatewayv1.LabelKey]gatewayv1.LabelValue{
					"label": "value",
				},
				Annotations: map[gatewayv1.AnnotationKey]gatewayv1.AnnotationValue{
					"annotation": "value",
				},
			},
			Listeners: []gatewayv1.Listener{
				{
					Port: 80,
				},
				{
					Port: 8888,
				},
				{
					Port: 9999,
				},
			},
			Addresses: []gatewayv1.GatewaySpecAddress{
				{
					Type:  helpers.GetPointer(gatewayv1.IPAddressType),
					Value: "192.0.0.2",
				},
			},
		},
	}

	expLabels := map[string]string{
		"label":                                  "value",
		"app":                                    "nginx",
		"gateway.networking.k8s.io/gateway-name": "gw",
		"app.kubernetes.io/name":                 "gw-nginx",
	}
	expAnnotations := map[string]string{
		"annotation": "value",
	}

	resourceName := "gw-nginx"
	nProxyCfg := &graph.EffectiveNginxProxy{
		Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
			Service: &ngfAPIv1alpha2.ServiceSpec{
				NodePorts: []ngfAPIv1alpha2.NodePort{
					{
						Port:         30000,
						ListenerPort: 80,
					},
					{ // ignored
						Port:         31000,
						ListenerPort: 789,
					},
				},
			},
		},
	}
	objects, err := provisioner.buildNginxResourceObjects(
		resourceName,
		gateway,
		nProxyCfg,
		graphListenersFromGateway(gateway),
		nil,
	)
	g.Expect(err).ToNot(HaveOccurred())

	g.Expect(objects).To(HaveLen(6))

	validateLabelsAndAnnotations := func(obj client.Object) {
		g.Expect(obj.GetLabels()).To(Equal(expLabels))
		g.Expect(obj.GetAnnotations()).To(Equal(expAnnotations))
	}

	validateMeta := func(obj client.Object) {
		g.Expect(obj.GetName()).To(Equal(resourceName))
		validateLabelsAndAnnotations(obj)
	}

	secretObj := objects[0]
	secret, ok := secretObj.(*corev1.Secret)
	g.Expect(ok).To(BeTrue())
	g.Expect(secret.GetName()).To(Equal(controller.CreateNginxResourceName(resourceName, agentTLSTestSecretName)))
	g.Expect(secret.GetLabels()).To(Equal(expLabels))
	g.Expect(secret.GetAnnotations()).To(Equal(expAnnotations))
	g.Expect(secret.Data).To(HaveKey(secrets.TLSCertKey))
	g.Expect(secret.Data[secrets.TLSCertKey]).To(Equal([]byte("tls")))

	cmObj := objects[1]
	cm, ok := cmObj.(*corev1.ConfigMap)
	g.Expect(ok).To(BeTrue())
	g.Expect(cm.GetName()).To(Equal(controller.CreateNginxResourceName(resourceName, nginxIncludesConfigMapNameSuffix)))
	validateLabelsAndAnnotations(cm)
	g.Expect(cm.Data).To(HaveKey(configmaps.MainConfKey))
	g.Expect(cm.Data[configmaps.MainConfKey]).To(ContainSubstring("info"))

	cmObj = objects[2]
	cm, ok = cmObj.(*corev1.ConfigMap)
	g.Expect(ok).To(BeTrue())
	g.Expect(cm.GetName()).To(Equal(controller.CreateNginxResourceName(resourceName, nginxAgentConfigMapNameSuffix)))
	validateLabelsAndAnnotations(cm)
	g.Expect(cm.Data).To(HaveKey(configmaps.AgentConfKey))
	g.Expect(cm.Data[configmaps.AgentConfKey]).To(ContainSubstring("command:"))
	// Verify base agent features (metrics enabled by default)
	g.Expect(cm.Data[configmaps.AgentConfKey]).To(ContainSubstring("- configuration"))
	g.Expect(cm.Data[configmaps.AgentConfKey]).To(ContainSubstring("- certificates"))
	g.Expect(cm.Data[configmaps.AgentConfKey]).To(ContainSubstring("- metrics"))
	// Should not have WAF or Plus features
	g.Expect(cm.Data[configmaps.AgentConfKey]).ToNot(ContainSubstring("- logs-nap"))
	g.Expect(cm.Data[configmaps.AgentConfKey]).ToNot(ContainSubstring("- api-action"))

	svcAcctObj := objects[3]
	svcAcct, ok := svcAcctObj.(*corev1.ServiceAccount)
	g.Expect(ok).To(BeTrue())
	validateMeta(svcAcct)

	svcObj := objects[4]
	svc, ok := svcObj.(*corev1.Service)
	g.Expect(ok).To(BeTrue())
	// The traffic Service also carries the traffic role label.
	g.Expect(svc.GetName()).To(Equal(resourceName))
	g.Expect(svc.GetLabels()).To(Equal(addLabel(expLabels, trafficServiceLabel, "true")))
	g.Expect(svc.GetAnnotations()).To(Equal(expAnnotations))
	g.Expect(svc.Spec.Type).To(Equal(defaultServiceType))
	g.Expect(svc.Spec.ExternalTrafficPolicy).To(Equal(defaultServicePolicy))
	g.Expect(*svc.Spec.IPFamilyPolicy).To(Equal(corev1.IPFamilyPolicyPreferDualStack))

	// service ports is sorted in ascending order by port number when we make the nginx object
	g.Expect(svc.Spec.Ports).To(Equal([]corev1.ServicePort{
		{
			Port:       80,
			Name:       "port-80",
			Protocol:   corev1.ProtocolTCP,
			TargetPort: intstr.FromInt(80),
			NodePort:   30000,
		},
		{
			Port:       8888,
			Name:       "port-8888",
			Protocol:   corev1.ProtocolTCP,
			TargetPort: intstr.FromInt(8888),
		},
		{
			Port:       9999,
			Name:       "port-9999",
			Protocol:   corev1.ProtocolTCP,
			TargetPort: intstr.FromInt(9999),
		},
	}))
	g.Expect(svc.Spec.ExternalIPs).To(Equal([]string{"192.0.0.2"}))
	g.Expect(svc.Spec.LoadBalancerClass).To(BeNil())

	depObj := objects[5]
	dep, ok := depObj.(*appsv1.Deployment)
	g.Expect(ok).To(BeTrue())
	validateMeta(dep)

	template := dep.Spec.Template
	g.Expect(template.GetAnnotations()).To(HaveKey("prometheus.io/scrape"))
	g.Expect(template.Spec.PriorityClassName).To(BeEmpty())
	g.Expect(template.Spec.Containers).To(HaveLen(1))
	container := template.Spec.Containers[0]
	g.Expect(template.GetAnnotations()).To(HaveKeyWithValue(nginxTypes.NginxImageAnnotation, container.Image))

	g.Expect(container.Ports).To(Equal([]corev1.ContainerPort{
		{
			ContainerPort: config.DefaultNginxMetricsPort,
			Name:          "metrics",
		},
	}))

	gatewayWithExtraListener := gateway.DeepCopy()
	gatewayWithExtraListener.Spec.Listeners = append(gatewayWithExtraListener.Spec.Listeners, gatewayv1.Listener{
		Name:     "extra-https",
		Port:     9443,
		Protocol: gatewayv1.HTTPSProtocolType,
	})
	updatedObjects, err := provisioner.buildNginxResourceObjects(
		resourceName,
		gatewayWithExtraListener,
		nProxyCfg,
		graphListenersFromGateway(gatewayWithExtraListener),
		nil,
	)
	g.Expect(err).ToNot(HaveOccurred())
	updatedDeployment := findDeployment(updatedObjects)
	g.Expect(updatedDeployment).ToNot(BeNil())
	g.Expect(updatedDeployment.Spec.Template).To(Equal(template))

	g.Expect(container.Image).To(Equal(fmt.Sprintf("%s:1.0.0", defaultNginxImagePath)))
	g.Expect(container.ImagePullPolicy).To(Equal(defaultImagePullPolicy))

	g.Expect(template.Spec.InitContainers).To(HaveLen(1))
	initContainer := template.Spec.InitContainers[0]

	g.Expect(initContainer.Image).To(Equal("ngf-image"))
	g.Expect(initContainer.ImagePullPolicy).To(Equal(defaultImagePullPolicy))
}

func TestBuildLabelsAndAnnotations_ReservedKeysNotOverwritten(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	provisioner := &NginxProvisioner{
		baseLabelSelector: metav1.LabelSelector{
			MatchLabels: map[string]string{
				controller.AppInstanceLabel:  "my-gateway",
				controller.AppManagedByLabel: "nginx-gateway-fabric",
			},
		},
	}

	gateway := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "gw",
			Namespace: "default",
		},
		Spec: gatewayv1.GatewaySpec{
			Infrastructure: &gatewayv1.GatewayInfrastructure{
				Labels: map[gatewayv1.LabelKey]gatewayv1.LabelValue{
					gatewayv1.LabelKey(controller.AppNameLabel):      "attacker-value",
					gatewayv1.LabelKey(controller.GatewayLabel):      "attacker-value",
					gatewayv1.LabelKey(controller.AppInstanceLabel):  "attacker-value",
					gatewayv1.LabelKey(controller.AppManagedByLabel): "attacker-value",
					metricsServiceLabel:                              "attacker-value",
					trafficServiceLabel:                              "attacker-value",
					"custom-label":                                   "keep-me",
				},
				Annotations: map[gatewayv1.AnnotationKey]gatewayv1.AnnotationValue{
					gatewayv1.AnnotationKey(controller.AppManagedByLabel): "attacker-value",
					"custom-annotation": "keep-me",
				},
			},
		},
	}

	_, labels, annotations := provisioner.buildLabelsAndAnnotations("gw-nginx", gateway)

	// Reserved keys retain their NGF-managed values.
	g.Expect(labels).To(HaveKeyWithValue(controller.AppNameLabel, "gw-nginx"))
	g.Expect(labels).To(HaveKeyWithValue(controller.GatewayLabel, "gw"))
	g.Expect(labels).To(HaveKeyWithValue(controller.AppInstanceLabel, "my-gateway"))
	g.Expect(labels).To(HaveKeyWithValue(controller.AppManagedByLabel, "nginx-gateway-fabric"))
	g.Expect(annotations).ToNot(HaveKey(controller.AppManagedByLabel))
	g.Expect(labels).ToNot(HaveKey(metricsServiceLabel))
	g.Expect(labels).ToNot(HaveKey(trafficServiceLabel))

	// Non-colliding user-supplied keys are still applied.
	g.Expect(labels).To(HaveKeyWithValue("custom-label", "keep-me"))
	g.Expect(annotations).To(HaveKeyWithValue("custom-annotation", "keep-me"))
}

// TestBuildNginxResourceObjects_ListenerSetPorts verifies that listeners from ListenerSets
// are included in the Service and container ports. This is a regression test for a bug where
// a ListenerSet adding an HTTPS listener on port 443 would not create a LB rule for that port.
func TestBuildNginxResourceObjects_ListenerSetPorts(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	agentTLSSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      agentTLSTestSecretName,
			Namespace: ngfNamespace,
		},
		Data: map[string][]byte{secrets.TLSCertKey: []byte("tls")},
	}
	fakeClient := createFakeClientWithScheme(agentTLSSecret)

	provisioner := &NginxProvisioner{
		cfg: Config{
			GatewayPodConfig: &config.GatewayPodConfig{
				Namespace: ngfNamespace,
				Version:   "1.0.0",
				Image:     "ngf-image",
			},
			AgentTLSSecretName: agentTLSTestSecretName,
			AgentLabels:        make(map[string]string),
		},
		baseLabelSelector: metav1.LabelSelector{
			MatchLabels: map[string]string{
				"app": "nginx",
			},
		},
		k8sClient: fakeClient,
	}

	// Gateway only defines port 80
	gateway := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "gw",
			Namespace: "default",
		},
		Spec: gatewayv1.GatewaySpec{
			Listeners: []gatewayv1.Listener{
				{
					Name:     "http",
					Port:     80,
					Protocol: gatewayv1.HTTPProtocolType,
				},
			},
		},
	}

	// The graph has merged listeners from both the Gateway (port 80) and a ListenerSet (port 443)
	hostname := gatewayv1.Hostname("example.org")
	allListeners := []*graph.Listener{
		{
			Name:   "http",
			Source: gatewayv1.Listener{Name: "http", Port: 80, Protocol: gatewayv1.HTTPProtocolType},
		},
		{
			Name:   "https",
			Source: gatewayv1.Listener{Name: "https", Port: 443, Protocol: gatewayv1.HTTPSProtocolType, Hostname: &hostname},
		},
	}

	resourceName := "gw-nginx"
	objects, err := provisioner.buildNginxResourceObjects(
		resourceName,
		gateway,
		&graph.EffectiveNginxProxy{},
		allListeners,
		nil,
	)
	g.Expect(err).ToNot(HaveOccurred())

	// Find the Service and verify it has both port 80 and port 443
	var svc *corev1.Service
	for _, obj := range objects {
		if s, ok := obj.(*corev1.Service); ok {
			svc = s
			break
		}
	}
	g.Expect(svc).ToNot(BeNil(), "Service should be created")

	var hasPort80, hasPort443 bool
	for _, port := range svc.Spec.Ports {
		if port.Port == 80 {
			hasPort80 = true
		}
		if port.Port == 443 {
			hasPort443 = true
			g.Expect(port.TargetPort).To(Equal(intstr.FromInt(443)))
		}
	}
	g.Expect(hasPort80).To(BeTrue(), "Service should have port 80 from Gateway listener")
	g.Expect(hasPort443).To(BeTrue(), "Service should have port 443 from ListenerSet listener")

	dep := findDeployment(objects)
	g.Expect(dep).ToNot(BeNil(), "Deployment should be created")
	g.Expect(dep.Spec.Template.Spec.Containers[0].Ports).NotTo(ContainElement(HaveField("ContainerPort", int32(443))))
}

func TestBuildNginxResourceObjects_NginxProxyConfig(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	agentTLSSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      agentTLSTestSecretName,
			Namespace: ngfNamespace,
		},
		Data: map[string][]byte{secrets.TLSCertKey: []byte("tls")},
	}
	fakeClient := createFakeClientWithScheme(agentTLSSecret)

	provisioner := &NginxProvisioner{
		serviceMonitorInstalled: true,
		cfg: Config{
			GatewayPodConfig: &config.GatewayPodConfig{
				Namespace: ngfNamespace,
				Version:   "1.0.0",
			},
			AgentTLSSecretName: agentTLSTestSecretName,
			AgentLabels:        make(map[string]string),
		},
		baseLabelSelector: metav1.LabelSelector{
			MatchLabels: map[string]string{
				"app": "nginx",
			},
		},
		k8sClient: fakeClient,
	}

	gateway := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "gw",
			Namespace: "default",
		},
		Spec: gatewayv1.GatewaySpec{
			Listeners: []gatewayv1.Listener{
				{Name: "port-8443", Port: 8443, Protocol: "tcp"},
			},
		},
	}

	resourceName := "gw-nginx"
	nProxyCfg := &graph.EffectiveNginxProxy{
		IPFamily: helpers.GetPointer(ngfAPIv1alpha2.IPv4),
		Logging: &ngfAPIv1alpha2.NginxLogging{
			ErrorLevel: helpers.GetPointer(ngfAPIv1alpha2.NginxLogLevelDebug),
			AgentLevel: helpers.GetPointer(ngfAPIv1alpha2.AgentLogLevelDebug),
		},
		Metrics: &ngfAPIv1alpha2.Metrics{
			Port: helpers.GetPointer[int32](8080),
		},
		Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
			Service: &ngfAPIv1alpha2.ServiceSpec{
				ServiceType:              helpers.GetPointer(ngfAPIv1alpha2.ServiceTypeNodePort),
				ExternalTrafficPolicy:    helpers.GetPointer(ngfAPIv1alpha2.ExternalTrafficPolicyCluster),
				LoadBalancerIP:           helpers.GetPointer("1.2.3.4"),
				LoadBalancerClass:        helpers.GetPointer("myLoadBalancerClass"),
				LoadBalancerSourceRanges: []string{"5.6.7.8"},
			},
			Deployment: &ngfAPIv1alpha2.DeploymentSpec{
				Replicas: helpers.GetPointer[int32](3),
				Autoscaling: &ngfAPIv1alpha2.AutoscalingSpec{
					Enable:                            true,
					MinReplicas:                       helpers.GetPointer[int32](1),
					MaxReplicas:                       5,
					TargetMemoryUtilizationPercentage: helpers.GetPointer[int32](60),
				},
				ServiceMonitor: &ngfAPIv1alpha2.ServiceMonitorSpec{
					Enable: true,
					Selector: &metav1.LabelSelector{
						MatchLabels: map[string]string{
							"app.kubernetes.io/instance": "gw",
						},
					},
					NamespaceSelector: &ngfAPIv1alpha2.NamespaceSelector{
						MatchNames: []string{"default"},
					},
					Endpoints: []ngfAPIv1alpha2.Endpoint{
						{
							Port: helpers.GetPointer("metrics"),
						},
					},
				},
				Pod: ngfAPIv1alpha2.PodSpec{
					TerminationGracePeriodSeconds: helpers.GetPointer[int64](25),
					PriorityClassName:             helpers.GetPointer("gateway-critical"),
				},
				Container: ngfAPIv1alpha2.ContainerSpec{
					Image: &ngfAPIv1alpha2.Image{
						Repository: helpers.GetPointer("nginx-repo"),
						Tag:        helpers.GetPointer("1.1.1"),
						PullPolicy: helpers.GetPointer(ngfAPIv1alpha2.PullAlways),
					},
					Resources: &corev1.ResourceRequirements{
						Limits: corev1.ResourceList{
							corev1.ResourceCPU: resource.Quantity{Format: "100m"},
						},
					},
					ReadinessProbe: &ngfAPIv1alpha2.ReadinessProbeSpec{
						Port:                helpers.GetPointer[int32](9091),
						InitialDelaySeconds: helpers.GetPointer[int32](5),
					},
					HostPorts: []ngfAPIv1alpha2.HostPort{{ContainerPort: int32(8443), Port: int32(8443)}},
				},
			},
		},
	}

	objects, err := provisioner.buildNginxResourceObjects(
		resourceName,
		gateway,
		nProxyCfg,
		graphListenersFromGateway(gateway),
		nil,
	)
	g.Expect(err).ToNot(HaveOccurred())

	g.Expect(objects).To(HaveLen(9))

	cmObj := objects[1]
	cm, ok := cmObj.(*corev1.ConfigMap)
	g.Expect(ok).To(BeTrue())
	g.Expect(cm.Data).To(HaveKey(configmaps.MainConfKey))
	g.Expect(cm.Data[configmaps.MainConfKey]).To(ContainSubstring("debug"))

	cmObj = objects[2]
	cm, ok = cmObj.(*corev1.ConfigMap)
	g.Expect(ok).To(BeTrue())
	g.Expect(cm.Data[configmaps.AgentConfKey]).To(ContainSubstring("level: debug"))
	g.Expect(cm.Data[configmaps.AgentConfKey]).To(ContainSubstring("port: 8080"))
	// Verify agent features - should have base + metrics
	g.Expect(cm.Data[configmaps.AgentConfKey]).To(ContainSubstring("- configuration"))
	g.Expect(cm.Data[configmaps.AgentConfKey]).To(ContainSubstring("- certificates"))
	g.Expect(cm.Data[configmaps.AgentConfKey]).To(ContainSubstring("- metrics"))

	smObj := objects[4]
	sm, ok := smObj.(*monitoringv1.ServiceMonitor)
	g.Expect(ok).To(BeTrue())
	// A custom selector keeps its labels and always gets the metrics label, so it can never select the
	// traffic Service.
	g.Expect(sm.Spec.Selector.MatchLabels).To(Equal(map[string]string{
		"app.kubernetes.io/instance": "gw",
		metricsServiceLabel:          "true",
	}))
	// The NginxProxy's own selector is not modified.
	g.Expect(nProxyCfg.Kubernetes.Deployment.ServiceMonitor.Selector.MatchLabels).To(Equal(map[string]string{
		"app.kubernetes.io/instance": "gw",
	}))
	g.Expect(sm.Spec.NamespaceSelector.MatchNames).To(Equal([]string{
		"default",
	}))
	g.Expect(sm.Spec.Endpoints).ToNot(BeNil())

	svcObj := objects[5]
	svc, ok := svcObj.(*corev1.Service)
	g.Expect(ok).To(BeTrue())
	g.Expect(svc.Spec.Type).To(Equal(corev1.ServiceTypeNodePort))
	g.Expect(svc.Spec.ExternalTrafficPolicy).To(Equal(corev1.ServiceExternalTrafficPolicyCluster))
	g.Expect(svc.Spec.LoadBalancerIP).To(Equal("1.2.3.4"))
	g.Expect(*svc.Spec.LoadBalancerClass).To(Equal("myLoadBalancerClass"))
	g.Expect(svc.Spec.LoadBalancerSourceRanges).To(Equal([]string{"5.6.7.8"}))
	g.Expect(*svc.Spec.IPFamilyPolicy).To(Equal(corev1.IPFamilyPolicySingleStack))
	g.Expect(svc.Spec.IPFamilies).To(Equal([]corev1.IPFamily{corev1.IPv4Protocol}))
	g.Expect(svc.Spec.Ports).ToNot(ContainElement(HaveField("Name", "metrics")))

	// The metrics Service ignores the traffic Service config, but follows the IP family.
	metricsSvc, ok := objects[6].(*corev1.Service)
	g.Expect(ok).To(BeTrue())
	g.Expect(metricsSvc.GetName()).To(Equal("gw-nginx-metrics"))
	g.Expect(metricsSvc.Spec.Type).To(Equal(corev1.ServiceTypeClusterIP))
	g.Expect(metricsSvc.Spec.ClusterIP).To(Equal(corev1.ClusterIPNone))
	g.Expect(metricsSvc.Spec.ExternalTrafficPolicy).To(BeEmpty())
	g.Expect(metricsSvc.Spec.LoadBalancerClass).To(BeNil())
	g.Expect(metricsSvc.Spec.LoadBalancerSourceRanges).To(BeEmpty())
	g.Expect(*metricsSvc.Spec.IPFamilyPolicy).To(Equal(corev1.IPFamilyPolicySingleStack))
	g.Expect(metricsSvc.Spec.IPFamilies).To(Equal([]corev1.IPFamily{corev1.IPv4Protocol}))
	g.Expect(metricsSvc.Spec.Ports).To(ConsistOf(corev1.ServicePort{
		Name:       "metrics",
		Port:       8080,
		TargetPort: intstr.FromInt32(8080),
		Protocol:   corev1.ProtocolTCP,
	}))

	depObj := objects[7]
	dep, ok := depObj.(*appsv1.Deployment)
	g.Expect(ok).To(BeTrue())

	template := dep.Spec.Template
	g.Expect(*template.Spec.TerminationGracePeriodSeconds).To(Equal(int64(25)))
	g.Expect(template.Spec.PriorityClassName).To(Equal("gateway-critical"))

	container := template.Spec.Containers[0]

	g.Expect(container.Ports).To(ContainElement(corev1.ContainerPort{
		ContainerPort: 8080,
		Name:          "metrics",
	}))

	g.Expect(container.Image).To(Equal("nginx-repo:1.1.1"))
	g.Expect(container.ImagePullPolicy).To(Equal(corev1.PullAlways))
	g.Expect(container.Resources.Limits).To(HaveKey(corev1.ResourceCPU))
	g.Expect(container.Resources.Limits[corev1.ResourceCPU].Format).To(Equal(resource.Format("100m")))

	g.Expect(container.Ports).To(ContainElement(corev1.ContainerPort{
		ContainerPort: 8443,
		Name:          "port-8443",
		Protocol:      corev1.ProtocolTCP,
		HostPort:      8443,
	}))

	g.Expect(container.ReadinessProbe).ToNot(BeNil())
	g.Expect(container.ReadinessProbe.HTTPGet.Path).To(Equal("/readyz"))
	g.Expect(container.ReadinessProbe.HTTPGet.Port).To(Equal(intstr.FromInt(9091)))
	g.Expect(container.ReadinessProbe.InitialDelaySeconds).To(Equal(int32(5)))

	hpaObj := objects[8]
	hpa, ok := hpaObj.(*autoscalingv2.HorizontalPodAutoscaler)
	g.Expect(ok).To(BeTrue())
	g.Expect(hpa.Spec.MinReplicas).ToNot(BeNil())
	g.Expect(*hpa.Spec.MinReplicas).To(Equal(int32(1)))
	g.Expect(hpa.Spec.MaxReplicas).To(Equal(int32(5)))
}

func TestBuildNginxResourceObjects_ExposeHealthcheck(t *testing.T) {
	t.Parallel()

	gateway := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "gw",
			Namespace: "default",
		},
		Spec: gatewayv1.GatewaySpec{
			Listeners: []gatewayv1.Listener{
				{Name: "http", Port: 80, Protocol: gatewayv1.HTTPProtocolType},
			},
		},
	}

	resourceName := "gw-nginx"

	tests := []struct {
		nProxyCfg                  *graph.EffectiveNginxProxy
		name                       string
		expectHealthcheckPortInSvc bool
	}{
		{
			name: "expose is true - healthcheck port should be in service",
			nProxyCfg: &graph.EffectiveNginxProxy{
				Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
					Deployment: &ngfAPIv1alpha2.DeploymentSpec{
						Container: ngfAPIv1alpha2.ContainerSpec{
							ReadinessProbe: &ngfAPIv1alpha2.ReadinessProbeSpec{
								Port:   helpers.GetPointer[int32](9091),
								Expose: helpers.GetPointer(true),
							},
						},
					},
				},
			},
			expectHealthcheckPortInSvc: true,
		},
		{
			name: "expose is false - healthcheck port should not be in service",
			nProxyCfg: &graph.EffectiveNginxProxy{
				Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
					Deployment: &ngfAPIv1alpha2.DeploymentSpec{
						Container: ngfAPIv1alpha2.ContainerSpec{
							ReadinessProbe: &ngfAPIv1alpha2.ReadinessProbeSpec{
								Port:   helpers.GetPointer[int32](9091),
								Expose: helpers.GetPointer(false),
							},
						},
					},
				},
			},
			expectHealthcheckPortInSvc: false,
		},
		{
			name: "expose is not set - healthcheck port should not be in service",
			nProxyCfg: &graph.EffectiveNginxProxy{
				Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
					Deployment: &ngfAPIv1alpha2.DeploymentSpec{
						Container: ngfAPIv1alpha2.ContainerSpec{
							ReadinessProbe: &ngfAPIv1alpha2.ReadinessProbeSpec{
								Port: helpers.GetPointer[int32](9091),
							},
						},
					},
				},
			},
			expectHealthcheckPortInSvc: false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			agentTLSSecret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      agentTLSTestSecretName,
					Namespace: ngfNamespace,
				},
				Data: map[string][]byte{"tls.crt": []byte("tls")},
			}
			fakeClient := createFakeClientWithScheme(agentTLSSecret)
			provisioner := &NginxProvisioner{
				cfg: Config{
					GatewayPodConfig: &config.GatewayPodConfig{
						Namespace: ngfNamespace,
						Version:   "1.0.0",
					},
					AgentTLSSecretName: agentTLSTestSecretName,
					AgentLabels:        make(map[string]string),
				},
				baseLabelSelector: metav1.LabelSelector{
					MatchLabels: map[string]string{
						"app": "nginx",
					},
				},
				k8sClient: fakeClient,
			}

			objects, err := provisioner.buildNginxResourceObjects(
				resourceName,
				gateway,
				test.nProxyCfg,
				graphListenersFromGateway(gateway),
				nil,
			)
			g.Expect(err).ToNot(HaveOccurred())

			// Find the service object
			var svc *corev1.Service
			for _, obj := range objects {
				if s, ok := obj.(*corev1.Service); ok {
					svc = s
					break
				}
			}
			g.Expect(svc).ToNot(BeNil())

			// Verify listener port is always present
			g.Expect(svc.Spec.Ports).To(ContainElement(corev1.ServicePort{
				Port:       80,
				Name:       "port-80",
				Protocol:   corev1.ProtocolTCP,
				TargetPort: intstr.FromInt(80),
			}))

			healthcheckPort := corev1.ServicePort{
				Port:       9091,
				Name:       "health",
				Protocol:   corev1.ProtocolTCP,
				TargetPort: intstr.FromInt(9091),
			}

			dep := findDeployment(objects)
			g.Expect(dep).ToNot(BeNil())
			containerPorts := dep.Spec.Template.Spec.Containers[0].Ports

			readinessContainerPort := corev1.ContainerPort{
				Name:          "port-9091",
				ContainerPort: 9091,
				Protocol:      corev1.ProtocolTCP,
			}

			if test.expectHealthcheckPortInSvc {
				g.Expect(svc.Spec.Ports).To(ContainElement(healthcheckPort))
				g.Expect(containerPorts).To(ContainElement(readinessContainerPort))
				g.Expect(containerPorts).ToNot(ContainElement(HaveField("ContainerPort", int32(80))))

				gatewayWithExtraListeners := gateway.DeepCopy()
				gatewayWithExtraListeners.Spec.Listeners = append(
					gatewayWithExtraListeners.Spec.Listeners,
					gatewayv1.Listener{Name: "https", Port: 443, Protocol: gatewayv1.HTTPSProtocolType},
					gatewayv1.Listener{Name: "udp-same-port", Port: 9091, Protocol: gatewayv1.UDPProtocolType},
				)
				updatedObjects, err := provisioner.buildNginxResourceObjects(
					resourceName,
					gatewayWithExtraListeners,
					test.nProxyCfg,
					graphListenersFromGateway(gatewayWithExtraListeners),
					nil,
				)
				g.Expect(err).ToNot(HaveOccurred())
				updatedDep := findDeployment(updatedObjects)
				g.Expect(updatedDep).ToNot(BeNil())
				g.Expect(updatedDep.Spec.Template).To(Equal(dep.Spec.Template))
			} else {
				g.Expect(svc.Spec.Ports).ToNot(ContainElement(healthcheckPort))
				g.Expect(containerPorts).ToNot(ContainElement(HaveField("ContainerPort", int32(9091))))
			}
		})
	}
}

// findServices splits the built Services into the Gateway's traffic Service and its metrics Service.
func findServices(objects []client.Object) (main, metrics *corev1.Service) {
	for _, obj := range objects {
		svc, ok := obj.(*corev1.Service)
		if !ok {
			continue
		}
		if strings.HasSuffix(svc.GetName(), "-"+metricsServiceName) {
			metrics = svc
		} else {
			main = svc
		}
	}
	return main, metrics
}

// addLabel returns a copy of labels with key set to value.
func addLabel(labels map[string]string, key, value string) map[string]string {
	out := maps.Clone(labels)
	out[key] = value
	return out
}

func findServiceMonitor(objects []client.Object) *monitoringv1.ServiceMonitor {
	for _, obj := range objects {
		if sm, ok := obj.(*monitoringv1.ServiceMonitor); ok {
			return sm
		}
	}
	return nil
}

func TestBuildNginxResourceObjects_MetricsService(t *testing.T) {
	t.Parallel()

	gateway := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "gw",
			Namespace: "default",
		},
		Spec: gatewayv1.GatewaySpec{
			Listeners: []gatewayv1.Listener{
				{Name: "http", Port: 80, Protocol: gatewayv1.HTTPProtocolType},
			},
			Infrastructure: &gatewayv1.GatewayInfrastructure{
				Labels: map[gatewayv1.LabelKey]gatewayv1.LabelValue{"team": "a"},
			},
		},
	}

	enabledSM := &ngfAPIv1alpha2.ServiceMonitorSpec{Enable: true}

	tests := []struct {
		nProxyCfg               *graph.EffectiveNginxProxy
		name                    string
		expectedSvcMetricsPort  int32
		expectedContainerPort   int32
		serviceMonitorInstalled bool
		expectServiceMonitor    bool
	}{
		{
			name:                    "no NginxProxy config: no metrics Service",
			nProxyCfg:               nil,
			serviceMonitorInstalled: true,
			expectedContainerPort:   config.DefaultNginxMetricsPort,
		},
		{
			name: "LoadBalancer Service without ServiceMonitor: no metrics Service",
			nProxyCfg: &graph.EffectiveNginxProxy{
				Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
					Service: &ngfAPIv1alpha2.ServiceSpec{
						ServiceType: helpers.GetPointer(ngfAPIv1alpha2.ServiceTypeLoadBalancer),
					},
				},
			},
			serviceMonitorInstalled: true,
			expectedContainerPort:   config.DefaultNginxMetricsPort,
		},
		{
			name: "ServiceMonitor explicitly disabled: no metrics Service",
			nProxyCfg: &graph.EffectiveNginxProxy{
				Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
					Deployment: &ngfAPIv1alpha2.DeploymentSpec{
						ServiceMonitor: &ngfAPIv1alpha2.ServiceMonitorSpec{Enable: false},
					},
				},
			},
			serviceMonitorInstalled: true,
			expectedContainerPort:   config.DefaultNginxMetricsPort,
		},
		{
			name: "ServiceMonitor enabled but CRD not installed: no metrics Service",
			nProxyCfg: &graph.EffectiveNginxProxy{
				Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
					Deployment: &ngfAPIv1alpha2.DeploymentSpec{ServiceMonitor: enabledSM},
				},
			},
			serviceMonitorInstalled: false,
			expectedContainerPort:   config.DefaultNginxMetricsPort,
		},
		{
			name: "ServiceMonitor enabled but metrics disabled: no metrics Service",
			nProxyCfg: &graph.EffectiveNginxProxy{
				Metrics: &ngfAPIv1alpha2.Metrics{Disable: helpers.GetPointer(true)},
				Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
					Deployment: &ngfAPIv1alpha2.DeploymentSpec{ServiceMonitor: enabledSM},
				},
			},
			serviceMonitorInstalled: true,
			expectServiceMonitor:    true,
		},
		{
			name: "ServiceMonitor enabled on Deployment: default port on metrics Service",
			nProxyCfg: &graph.EffectiveNginxProxy{
				Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
					Deployment: &ngfAPIv1alpha2.DeploymentSpec{ServiceMonitor: enabledSM},
				},
			},
			serviceMonitorInstalled: true,
			expectServiceMonitor:    true,
			expectedSvcMetricsPort:  config.DefaultNginxMetricsPort,
			expectedContainerPort:   config.DefaultNginxMetricsPort,
		},
		{
			name: "ServiceMonitor enabled on DaemonSet: default port on metrics Service",
			nProxyCfg: &graph.EffectiveNginxProxy{
				Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
					DaemonSet: &ngfAPIv1alpha2.DaemonSetSpec{ServiceMonitor: enabledSM},
				},
			},
			serviceMonitorInstalled: true,
			expectServiceMonitor:    true,
			expectedSvcMetricsPort:  config.DefaultNginxMetricsPort,
			expectedContainerPort:   config.DefaultNginxMetricsPort,
		},
		{
			name: "ServiceMonitor enabled with custom metrics port: custom port on metrics Service",
			nProxyCfg: &graph.EffectiveNginxProxy{
				Metrics: &ngfAPIv1alpha2.Metrics{Port: helpers.GetPointer[int32](9200)},
				Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
					Deployment: &ngfAPIv1alpha2.DeploymentSpec{ServiceMonitor: enabledSM},
				},
			},
			serviceMonitorInstalled: true,
			expectServiceMonitor:    true,
			expectedSvcMetricsPort:  9200,
			expectedContainerPort:   9200,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			agentTLSSecret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      agentTLSTestSecretName,
					Namespace: ngfNamespace,
				},
				Data: map[string][]byte{secrets.TLSCertKey: []byte("tls")},
			}
			provisioner := &NginxProvisioner{
				serviceMonitorInstalled: test.serviceMonitorInstalled,
				cfg: Config{
					GatewayPodConfig: &config.GatewayPodConfig{
						Namespace: ngfNamespace,
						Version:   "1.0.0",
					},
					AgentTLSSecretName: agentTLSTestSecretName,
					AgentLabels:        make(map[string]string),
				},
				baseLabelSelector: metav1.LabelSelector{
					MatchLabels: map[string]string{"app": "nginx"},
				},
				k8sClient: createFakeClientWithScheme(agentTLSSecret),
			}

			objects, err := provisioner.buildNginxResourceObjects(
				"gw-nginx",
				gateway,
				test.nProxyCfg,
				graphListenersFromGateway(gateway),
				nil,
			)
			g.Expect(err).ToNot(HaveOccurred())

			svc, metricsSvc := findServices(objects)
			g.Expect(svc).ToNot(BeNil())

			// The Gateway's traffic Service never carries the metrics port.
			g.Expect(svc.Spec.Ports).ToNot(ContainElement(HaveField("Name", "metrics")))

			sm := findServiceMonitor(objects)
			g.Expect(sm != nil).To(Equal(test.expectServiceMonitor))

			if test.expectedSvcMetricsPort == 0 {
				g.Expect(metricsSvc).To(BeNil())
			} else {
				g.Expect(metricsSvc).ToNot(BeNil())
				g.Expect(metricsSvc.GetName()).To(Equal("gw-nginx-metrics"))
				g.Expect(metricsSvc.GetNamespace()).To(Equal("default"))
				g.Expect(metricsSvc.GetOwnerReferences()).To(HaveLen(1))

				// Headless, so it is only reachable from inside the cluster, whatever the main Service type.
				g.Expect(metricsSvc.Spec.Type).To(Equal(corev1.ServiceTypeClusterIP))
				g.Expect(metricsSvc.Spec.ClusterIP).To(Equal(corev1.ClusterIPNone))
				g.Expect(metricsSvc.Spec.Ports).To(ConsistOf(corev1.ServicePort{
					Name:       "metrics",
					Port:       test.expectedSvcMetricsPort,
					TargetPort: intstr.FromInt32(test.expectedSvcMetricsPort),
					Protocol:   corev1.ProtocolTCP,
				}))
				g.Expect(metricsSvc.Spec.Selector).To(Equal(svc.Spec.Selector))

				// Only the metrics Service carries the metrics label, and the ServiceMonitor selects on it,
				// so it can never select the traffic Service.
				g.Expect(metricsSvc.GetLabels()).To(HaveKeyWithValue(metricsServiceLabel, "true"))
				g.Expect(metricsSvc.GetLabels()).To(HaveKeyWithValue("team", "a"))
				g.Expect(svc.GetLabels()).ToNot(HaveKey(metricsServiceLabel))

				g.Expect(sm).ToNot(BeNil())
				selector, err := metav1.LabelSelectorAsSelector(&sm.Spec.Selector)
				g.Expect(err).ToNot(HaveOccurred())
				g.Expect(selector.Matches(k8slabels.Set(metricsSvc.GetLabels()))).To(BeTrue())
				g.Expect(selector.Matches(k8slabels.Set(svc.GetLabels()))).To(BeFalse())
			}

			// The container port is unaffected, so annotation-based scraping keeps working.
			dep := findDeployment(objects)
			podSpec := corev1.PodTemplateSpec{}
			if dep != nil {
				podSpec = dep.Spec.Template
			} else if ds := findDaemonSet(objects); ds != nil {
				podSpec = ds.Spec.Template
			}
			g.Expect(podSpec.Spec.Containers).ToNot(BeEmpty())

			containerPorts := podSpec.Spec.Containers[0].Ports
			if test.expectedContainerPort == 0 {
				g.Expect(containerPorts).ToNot(ContainElement(HaveField("Name", "metrics")))
			} else {
				g.Expect(containerPorts).To(ContainElement(corev1.ContainerPort{
					Name:          "metrics",
					ContainerPort: test.expectedContainerPort,
				}))
			}
		})
	}
}

func TestBuildNginxResourceObjects_DeploymentReplicasFromHPA(t *testing.T) {
	t.Parallel()

	tests := []struct {
		currentReplicas  *int32
		configReplicas   *int32
		name             string
		description      string
		expectedValue    int32
		hpaExists        bool
		deploymentExists bool
		expectedNil      bool
	}{
		{
			name:             "HPA exists - use current deployment replicas",
			hpaExists:        true,
			deploymentExists: true,
			currentReplicas:  helpers.GetPointer(int32(8)),
			configReplicas:   helpers.GetPointer(int32(5)),
			expectedNil:      false,
			expectedValue:    8,
			description:      "When HPA exists, read current deployment replicas (set by HPA)",
		},
		{
			name:             "HPA does not exist - use configured replicas",
			hpaExists:        false,
			deploymentExists: false,
			configReplicas:   helpers.GetPointer(int32(3)),
			expectedNil:      false,
			expectedValue:    3,
			description:      "When HPA doesn't exist yet (initial creation), use configured replicas",
		},
		{
			name:             "HPA enabled but doesn't exist, no configured replicas",
			hpaExists:        false,
			deploymentExists: false,
			configReplicas:   nil,
			expectedNil:      true,
			description:      "When HPA enabled but doesn't exist and no replicas configured, don't set replicas",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			agentTLSSecret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      agentTLSTestSecretName,
					Namespace: ngfNamespace,
				},
				Data: map[string][]byte{secrets.TLSCertKey: []byte("tls")},
			}

			var fakeClient client.Client
			switch {
			case tc.hpaExists && tc.deploymentExists:
				// Create a fake HPA and existing deployment
				hpa := &autoscalingv2.HorizontalPodAutoscaler{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "gw-nginx",
						Namespace: "default",
					},
					Status: autoscalingv2.HorizontalPodAutoscalerStatus{
						DesiredReplicas: 7,
					},
				}
				existingDeployment := &appsv1.Deployment{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "gw-nginx",
						Namespace: "default",
					},
					Spec: appsv1.DeploymentSpec{
						Replicas: tc.currentReplicas,
						Selector: &metav1.LabelSelector{
							MatchLabels: map[string]string{"app": "nginx"},
						},
					},
				}
				fakeClient = createFakeClientWithScheme(agentTLSSecret, hpa, existingDeployment)
			case tc.hpaExists:
				hpa := &autoscalingv2.HorizontalPodAutoscaler{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "gw-nginx",
						Namespace: "default",
					},
					Status: autoscalingv2.HorizontalPodAutoscalerStatus{
						DesiredReplicas: 7,
					},
				}
				fakeClient = createFakeClientWithScheme(agentTLSSecret, hpa)
			default:
				fakeClient = createFakeClientWithScheme(agentTLSSecret)
			}

			provisioner := &NginxProvisioner{
				cfg: Config{
					GatewayPodConfig: &config.GatewayPodConfig{
						Namespace: ngfNamespace,
						Version:   "1.0.0",
						Image:     "ngf-image",
					},
					AgentTLSSecretName: agentTLSTestSecretName,
					AgentLabels:        make(map[string]string),
				},
				baseLabelSelector: metav1.LabelSelector{
					MatchLabels: map[string]string{"app": "nginx"},
				},
				k8sClient: fakeClient,
			}

			gateway := &gatewayv1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "gw",
					Namespace: "default",
				},
				Spec: gatewayv1.GatewaySpec{
					Listeners: []gatewayv1.Listener{{Port: 80}},
				},
			}

			resourceName := "gw-nginx"
			nProxyCfg := &graph.EffectiveNginxProxy{
				Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
					Deployment: &ngfAPIv1alpha2.DeploymentSpec{
						Replicas:    tc.configReplicas,
						Autoscaling: &ngfAPIv1alpha2.AutoscalingSpec{Enable: true},
					},
				},
			}

			objects, err := provisioner.buildNginxResourceObjects(
				resourceName,
				gateway,
				nProxyCfg,
				graphListenersFromGateway(gateway),
				nil,
			)
			g.Expect(err).ToNot(HaveOccurred())

			// Find the deployment object
			deployment := findDeployment(objects)
			g.Expect(deployment).ToNot(BeNil())

			if tc.expectedNil {
				g.Expect(deployment.Spec.Replicas).To(BeNil(), tc.description)
			} else {
				g.Expect(deployment.Spec.Replicas).ToNot(BeNil(), tc.description)
				g.Expect(*deployment.Spec.Replicas).To(Equal(tc.expectedValue), tc.description)
			}
		})
	}
}

func TestBuildNginxResourceObjects_Plus(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	agentTLSSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      agentTLSTestSecretName,
			Namespace: ngfNamespace,
		},
		Data: map[string][]byte{secrets.TLSCertKey: []byte("tls")},
	}
	jwtSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      jwtTestSecretName,
			Namespace: ngfNamespace,
		},
		Data: map[string][]byte{secrets.LicenseJWTKey: []byte("jwt")},
	}
	caSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      caTestSecretName,
			Namespace: ngfNamespace,
		},
		Data: map[string][]byte{secrets.CAKey: []byte("ca")},
	}
	clientSSLSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      clientTestSecretName,
			Namespace: ngfNamespace,
		},
		Data: map[string][]byte{secrets.TLSCertKey: []byte("tls")},
	}

	fakeClient := createFakeClientWithScheme(agentTLSSecret, jwtSecret, caSecret, clientSSLSecret)

	provisioner := &NginxProvisioner{
		cfg: Config{
			GatewayPodConfig: &config.GatewayPodConfig{
				Namespace: ngfNamespace,
				Version:   "1.0.0",
			},
			Plus: true,
			PlusUsageConfig: &config.UsageReportConfig{
				SecretName:          jwtTestSecretName,
				CASecretName:        caTestSecretName,
				ClientSSLSecretName: clientTestSecretName,
				Endpoint:            "test.com",
				SkipVerify:          true,
			},
			AgentTLSSecretName: agentTLSTestSecretName,
			AgentLabels:        make(map[string]string),
		},
		k8sClient: fakeClient,
		baseLabelSelector: metav1.LabelSelector{
			MatchLabels: map[string]string{
				"app": "nginx",
			},
		},
	}

	gateway := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "gw",
			Namespace: "default",
			UID:       testGatewayUID,
		},
		Spec: gatewayv1.GatewaySpec{
			Infrastructure: &gatewayv1.GatewayInfrastructure{
				Labels: map[gatewayv1.LabelKey]gatewayv1.LabelValue{
					"label": "value",
				},
				Annotations: map[gatewayv1.AnnotationKey]gatewayv1.AnnotationValue{
					"annotation": "value",
				},
			},
			Listeners: []gatewayv1.Listener{{Port: 80}},
		},
	}

	resourceName := "gw-nginx"
	objects, err := provisioner.buildNginxResourceObjects(
		resourceName,
		gateway,
		&graph.EffectiveNginxProxy{},
		graphListenersFromGateway(gateway),
		nil,
	)
	g.Expect(err).ToNot(HaveOccurred())

	// 1 agentTLS + 1 jwt + 1 ca + 1 clientSSL + 1 mgmt-bootstrap (secrets)
	// + 2 configmaps + serviceaccount + service + deployment
	// Order: [agentTLS, jwt, ca, clientSSL, mgmt-bootstrap, bootstrapCM, agentCM, serviceAccount, service, deployment]
	g.Expect(objects).To(HaveLen(10))

	expLabels := map[string]string{
		"label":                                  "value",
		"app":                                    "nginx",
		"gateway.networking.k8s.io/gateway-name": "gw",
		"app.kubernetes.io/name":                 "gw-nginx",
	}
	expAnnotations := map[string]string{
		"annotation": "value",
	}

	secretObj := objects[1]
	secret, ok := secretObj.(*corev1.Secret)
	g.Expect(ok).To(BeTrue())
	g.Expect(secret.GetName()).To(Equal(controller.CreateNginxResourceName(resourceName, jwtTestSecretName)))
	g.Expect(secret.GetLabels()).To(Equal(expLabels))
	g.Expect(secret.GetAnnotations()).To(Equal(expAnnotations))
	g.Expect(secret.Data).To(HaveKey(secrets.LicenseJWTKey))
	g.Expect(secret.Data[secrets.LicenseJWTKey]).To(Equal([]byte("jwt")))

	secretObj = objects[2]
	secret, ok = secretObj.(*corev1.Secret)
	g.Expect(ok).To(BeTrue())
	g.Expect(secret.GetName()).To(Equal(controller.CreateNginxResourceName(resourceName, caTestSecretName)))
	g.Expect(secret.GetLabels()).To(Equal(expLabels))
	g.Expect(secret.GetAnnotations()).To(Equal(expAnnotations))
	g.Expect(secret.Data).To(HaveKey(secrets.CAKey))
	g.Expect(secret.Data[secrets.CAKey]).To(Equal([]byte("ca")))

	secretObj = objects[3]
	secret, ok = secretObj.(*corev1.Secret)
	g.Expect(ok).To(BeTrue())
	g.Expect(secret.GetName()).To(Equal(controller.CreateNginxResourceName(resourceName, clientTestSecretName)))
	g.Expect(secret.GetLabels()).To(Equal(expLabels))
	g.Expect(secret.GetAnnotations()).To(Equal(expAnnotations))
	g.Expect(secret.Data).To(HaveKey(secrets.TLSCertKey))
	g.Expect(secret.Data[secrets.TLSCertKey]).To(Equal([]byte("tls")))

	// mgmt.conf lives in the mgmt-bootstrap Secret (objects[4]).
	mgmtSecretObj := objects[4]
	mgmtSecret, ok := mgmtSecretObj.(*corev1.Secret)
	g.Expect(ok).To(BeTrue())
	mgmtConf := string(mgmtSecret.Data[configmaps.MgmtConfKey])
	g.Expect(mgmtConf).To(ContainSubstring("usage_report endpoint=test.com;"))
	g.Expect(mgmtConf).To(ContainSubstring("ssl_verify off;"))
	g.Expect(mgmtConf).To(ContainSubstring("ssl_trusted_certificate"))
	g.Expect(mgmtConf).To(ContainSubstring("ssl_certificate"))
	g.Expect(mgmtConf).To(ContainSubstring("ssl_certificate_key"))
	g.Expect(mgmtConf).To(ContainSubstring("enforce_initial_report off"))

	cmObj := objects[6]
	cm, ok := cmObj.(*corev1.ConfigMap)
	g.Expect(ok).To(BeTrue())
	g.Expect(cm.Data).To(HaveKey(configmaps.AgentConfKey))
	g.Expect(cm.Data[configmaps.AgentConfKey]).To(ContainSubstring("- configuration"))
	g.Expect(cm.Data[configmaps.AgentConfKey]).To(ContainSubstring("- certificates"))
	g.Expect(cm.Data[configmaps.AgentConfKey]).To(ContainSubstring("- api-action"))

	depObj := objects[9]
	dep, ok := depObj.(*appsv1.Deployment)
	g.Expect(ok).To(BeTrue())

	template := dep.Spec.Template
	container := template.Spec.Containers[0]
	initContainer := template.Spec.InitContainers[0]

	g.Expect(initContainer.Command).To(ContainElement(path.Join(mgmtBootstrapMountPath, configmaps.MgmtConfKey)))
	g.Expect(initContainer.Command).To(ContainElement(file.SecretFileMode))
	g.Expect(container.VolumeMounts).To(ContainElement(corev1.VolumeMount{
		Name:      "nginx-plus-license",
		MountPath: "/etc/nginx/" + secrets.LicenseJWTKey,
		SubPath:   secrets.LicenseJWTKey,
	}))
	g.Expect(initContainer.VolumeMounts).To(ContainElement(corev1.VolumeMount{
		Name:      "nginx-plus-usage-certs",
		MountPath: usageCertsSourceMountPath,
		ReadOnly:  true,
	}))
	g.Expect(initContainer.VolumeMounts).To(ContainElement(corev1.VolumeMount{
		Name:      "nginx-secrets",
		MountPath: "/etc/nginx/secrets",
	}))
	g.Expect(initContainer.Command).To(ContainElement(path.Join(usageCertsSourceMountPath, "mgmt-ca.crt")))
	g.Expect(initContainer.Command).To(ContainElement(path.Join(usageCertsSourceMountPath, "mgmt-tls.crt")))
	g.Expect(initContainer.Command).To(ContainElement(path.Join(usageCertsSourceMountPath, "mgmt-tls.key")))
	g.Expect(container.Image).To(Equal(fmt.Sprintf("%s:1.0.0", defaultNginxPlusImagePath)))
}

func TestBuildNginxResourceObjects_DockerSecrets(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	agentTLSSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      agentTLSTestSecretName,
			Namespace: ngfNamespace,
		},
		Data: map[string][]byte{secrets.TLSCertKey: []byte("tls")},
	}

	dockerSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      dockerTestSecretName,
			Namespace: ngfNamespace,
		},
		Data: map[string][]byte{"data": []byte("docker")},
	}

	dockerSecretRegistry1Name := dockerTestSecretName + "-registry1"
	dockerSecretRegistry1 := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      dockerSecretRegistry1Name,
			Namespace: ngfNamespace,
		},
		Data: map[string][]byte{"data": []byte("docker-registry1")},
	}

	dockerSecretRegistry2Name := dockerTestSecretName + "-registry2"
	dockerSecretRegistry2 := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      dockerSecretRegistry2Name,
			Namespace: ngfNamespace,
		},
		Data: map[string][]byte{"data": []byte("docker-registry2")},
	}
	fakeClient := createFakeClientWithScheme(agentTLSSecret, dockerSecret, dockerSecretRegistry1, dockerSecretRegistry2)

	provisioner := &NginxProvisioner{
		cfg: Config{
			GatewayPodConfig: &config.GatewayPodConfig{
				Namespace: ngfNamespace,
			},
			NginxDockerSecretNames: []string{dockerTestSecretName, dockerSecretRegistry1Name, dockerSecretRegistry2Name},
			AgentTLSSecretName:     agentTLSTestSecretName,
			AgentLabels:            make(map[string]string),
		},
		k8sClient: fakeClient,
		baseLabelSelector: metav1.LabelSelector{
			MatchLabels: map[string]string{
				"app": "nginx",
			},
		},
	}

	gateway := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "gw",
			Namespace: "default",
		},
		Spec: gatewayv1.GatewaySpec{
			Listeners: []gatewayv1.Listener{{Port: 80}},
		},
	}

	resourceName := "gw-nginx"
	objects, err := provisioner.buildNginxResourceObjects(
		resourceName,
		gateway,
		&graph.EffectiveNginxProxy{},
		graphListenersFromGateway(gateway),
		nil,
	)
	g.Expect(err).ToNot(HaveOccurred())

	g.Expect(objects).To(HaveLen(9))

	expLabels := map[string]string{
		"app":                                    "nginx",
		"gateway.networking.k8s.io/gateway-name": "gw",
		"app.kubernetes.io/name":                 "gw-nginx",
	}

	secretObj := objects[0]
	secret, ok := secretObj.(*corev1.Secret)
	g.Expect(ok).To(BeTrue())
	g.Expect(secret.GetName()).To(Equal(controller.CreateNginxResourceName(resourceName, agentTLSTestSecretName)))
	g.Expect(secret.GetLabels()).To(Equal(expLabels))

	// the (docker-only) secret order in the object list is sorted by secret name

	secretObj = objects[1]
	secret, ok = secretObj.(*corev1.Secret)
	g.Expect(ok).To(BeTrue())
	g.Expect(secret.GetName()).To(Equal(controller.CreateNginxResourceName(resourceName, dockerTestSecretName)))
	g.Expect(secret.GetLabels()).To(Equal(expLabels))

	registry1SecretObj := objects[2]
	secret, ok = registry1SecretObj.(*corev1.Secret)
	g.Expect(ok).To(BeTrue())
	g.Expect(secret.GetName()).To(Equal(controller.CreateNginxResourceName(resourceName, dockerSecretRegistry1Name)))
	g.Expect(secret.GetLabels()).To(Equal(expLabels))

	registry2SecretObj := objects[3]
	secret, ok = registry2SecretObj.(*corev1.Secret)
	g.Expect(ok).To(BeTrue())
	g.Expect(secret.GetName()).To(Equal(controller.CreateNginxResourceName(resourceName, dockerSecretRegistry2Name)))
	g.Expect(secret.GetLabels()).To(Equal(expLabels))

	depObj := objects[8]
	dep, ok := depObj.(*appsv1.Deployment)
	g.Expect(ok).To(BeTrue())

	// imagePullSecrets is sorted by name when we make the nginx object
	g.Expect(dep.Spec.Template.Spec.ImagePullSecrets).To(Equal([]corev1.LocalObjectReference{
		{
			Name: controller.CreateNginxResourceName(resourceName, dockerTestSecretName),
		},
		{
			Name: controller.CreateNginxResourceName(resourceName, dockerSecretRegistry1Name),
		},
		{
			Name: controller.CreateNginxResourceName(resourceName, dockerSecretRegistry2Name),
		},
	}))
}

func TestBuildNginxResourceObjects_DaemonSet(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	agentTLSSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      agentTLSTestSecretName,
			Namespace: ngfNamespace,
		},
		Data: map[string][]byte{secrets.TLSCertKey: []byte("tls")},
	}
	jwtSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      jwtTestSecretName,
			Namespace: ngfNamespace,
		},
		Data: map[string][]byte{secrets.LicenseJWTKey: []byte("jwt")},
	}
	fakeClient := createFakeClientWithScheme(agentTLSSecret, jwtSecret)

	provisioner := &NginxProvisioner{
		cfg: Config{
			Plus: true,
			PlusUsageConfig: &config.UsageReportConfig{
				SecretName: jwtTestSecretName,
			},
			GatewayPodConfig: &config.GatewayPodConfig{
				Namespace: ngfNamespace,
			},
			AgentTLSSecretName: agentTLSTestSecretName,
			AgentLabels:        make(map[string]string),
		},
		k8sClient: fakeClient,
		baseLabelSelector: metav1.LabelSelector{
			MatchLabels: map[string]string{
				"app": "nginx",
			},
		},
	}

	gateway := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "gw",
			Namespace: "default",
		},
		Spec: gatewayv1.GatewaySpec{
			Listeners: []gatewayv1.Listener{{Port: 80}},
		},
	}

	nProxyCfg := &graph.EffectiveNginxProxy{
		WAF: &ngfAPIv1alpha2.WAFSpec{Enable: helpers.GetPointer(true)},
		Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
			DaemonSet: &ngfAPIv1alpha2.DaemonSetSpec{
				Pod: ngfAPIv1alpha2.PodSpec{
					TerminationGracePeriodSeconds: helpers.GetPointer[int64](25),
					PriorityClassName:             helpers.GetPointer("gateway-critical"),
				},
				Container: ngfAPIv1alpha2.ContainerSpec{
					Image: &ngfAPIv1alpha2.Image{
						Repository: helpers.GetPointer("nginx-repo"),
						Tag:        helpers.GetPointer("1.1.1"),
						PullPolicy: helpers.GetPointer(ngfAPIv1alpha2.PullAlways),
					},
					Resources: &corev1.ResourceRequirements{
						Limits: corev1.ResourceList{
							corev1.ResourceCPU: resource.Quantity{Format: "100m"},
						},
					},
				},
			},
		},
	}

	resourceName := "gw-nginx"
	objects, err := provisioner.buildNginxResourceObjects(
		resourceName,
		gateway,
		nProxyCfg,
		graphListenersFromGateway(gateway),
		nil,
	)
	g.Expect(err).ToNot(HaveOccurred())

	// 2 secrets (agentTLS, JWT) + 1 mgmt-bootstrap secret + 2 configmaps + serviceaccount + service + daemonset
	g.Expect(objects).To(HaveLen(8))

	expLabels := map[string]string{
		"app":                                    "nginx",
		"gateway.networking.k8s.io/gateway-name": "gw",
		"app.kubernetes.io/name":                 "gw-nginx",
	}

	// Verify agent ConfigMap contains WAF logs-nap feature
	agentCM := findAgentConfigMap(objects)
	g.Expect(agentCM).ToNot(BeNil())
	// Verify agent features - should have base + logs-nap (WAF)
	g.Expect(agentCM.Data[configmaps.AgentConfKey]).To(ContainSubstring("- configuration"))
	g.Expect(agentCM.Data[configmaps.AgentConfKey]).To(ContainSubstring("- certificates"))
	g.Expect(agentCM.Data[configmaps.AgentConfKey]).To(ContainSubstring("- logs-nap"))

	ds := findDaemonSet(objects)
	g.Expect(ds).ToNot(BeNil())
	g.Expect(ds.GetLabels()).To(Equal(expLabels))

	template := ds.Spec.Template
	g.Expect(template.GetAnnotations()).To(HaveKey("prometheus.io/scrape"))
	g.Expect(*template.Spec.TerminationGracePeriodSeconds).To(Equal(int64(25)))
	g.Expect(template.Spec.PriorityClassName).To(Equal("gateway-critical"))

	container := template.Spec.Containers[0]
	g.Expect(container.Image).To(Equal("nginx-repo:1.1.1"))
	g.Expect(template.GetAnnotations()).To(HaveKeyWithValue(nginxTypes.NginxImageAnnotation, "nginx-repo:1.1.1"))
	g.Expect(container.ImagePullPolicy).To(Equal(corev1.PullAlways))
	g.Expect(container.Resources.Limits).To(HaveKey(corev1.ResourceCPU))
	g.Expect(container.Resources.Limits[corev1.ResourceCPU].Format).To(Equal(resource.Format("100m")))

	// verify WAF container is present - we can assume the rest of the WAF configuration is correct
	// as it is tested elsewhere
	wafContainer := template.Spec.Containers[1]
	g.Expect(wafContainer.Image).To(ContainSubstring("private-registry.nginx.com/nap/waf-enforcer"))
}

func TestBuildNginxResourceObjects_OpenShift(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	agentTLSSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      agentTLSTestSecretName,
			Namespace: ngfNamespace,
		},
		Data: map[string][]byte{secrets.TLSCertKey: []byte("tls")},
	}
	fakeClient := createFakeClientWithScheme(agentTLSSecret)

	provisioner := &NginxProvisioner{
		isOpenshift: true,
		cfg: Config{
			GatewayPodConfig: &config.GatewayPodConfig{
				Namespace: ngfNamespace,
			},
			AgentTLSSecretName: agentTLSTestSecretName,
			AgentLabels:        make(map[string]string),
		},
		k8sClient: fakeClient,
		baseLabelSelector: metav1.LabelSelector{
			MatchLabels: map[string]string{
				"app": "nginx",
			},
		},
	}

	gateway := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "gw",
			Namespace: "default",
		},
		Spec: gatewayv1.GatewaySpec{
			Listeners: []gatewayv1.Listener{{Port: 80}},
		},
	}

	resourceName := "gw-nginx"
	objects, err := provisioner.buildNginxResourceObjects(
		resourceName,
		gateway,
		&graph.EffectiveNginxProxy{},
		graphListenersFromGateway(gateway),
		nil,
	)
	g.Expect(err).ToNot(HaveOccurred())

	g.Expect(objects).To(HaveLen(8))

	expLabels := map[string]string{
		"app":                                    "nginx",
		"gateway.networking.k8s.io/gateway-name": "gw",
		"app.kubernetes.io/name":                 "gw-nginx",
	}

	roleObj := objects[4]
	role, ok := roleObj.(*rbacv1.Role)
	g.Expect(ok).To(BeTrue())
	g.Expect(role.GetLabels()).To(Equal(expLabels))

	roleBindingObj := objects[5]
	roleBinding, ok := roleBindingObj.(*rbacv1.RoleBinding)
	g.Expect(ok).To(BeTrue())
	g.Expect(roleBinding.GetLabels()).To(Equal(expLabels))
}

func TestBuildNginxResourceObjects_ServiceMonitor(t *testing.T) {
	t.Parallel()

	agentTLSSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      agentTLSTestSecretName,
			Namespace: ngfNamespace,
		},
		Data: map[string][]byte{secrets.TLSCertKey: []byte("tls")},
	}
	fakeClient := createFakeClientWithScheme(agentTLSSecret)

	provisioner := &NginxProvisioner{
		serviceMonitorInstalled: true,
		cfg: Config{
			GatewayPodConfig: &config.GatewayPodConfig{
				Namespace: ngfNamespace,
			},
			AgentTLSSecretName: agentTLSTestSecretName,
			AgentLabels:        make(map[string]string),
		},
		k8sClient: fakeClient,
		baseLabelSelector: metav1.LabelSelector{
			MatchLabels: map[string]string{
				"app": "nginx",
			},
		},
	}

	gateway := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "gw",
			Namespace: "default",
		},
		Spec: gatewayv1.GatewaySpec{
			Listeners: []gatewayv1.Listener{{Port: 80}},
		},
	}

	tests := []struct {
		proxy          *graph.EffectiveNginxProxy
		expLabels      map[string]string
		expAnnotations map[string]string
		name           string
	}{
		{
			name: "test deployment",
			proxy: &graph.EffectiveNginxProxy{
				Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
					Deployment: &ngfAPIv1alpha2.DeploymentSpec{
						ServiceMonitor: &ngfAPIv1alpha2.ServiceMonitorSpec{
							Enable: true,
							Labels: map[string]string{
								"prometheus":                 "kube-prometheus",
								controller.GatewayLabel:      "other-gateway",
								controller.AppManagedByLabel: "other-controller",
							},
							Annotations: map[string]string{
								"monitoring.example.com/scrape": "true",
								controller.GatewayLabel:         "other-gateway",
							},
						},
					},
				},
			},
			expLabels: map[string]string{
				"app":                                    "nginx",
				"gateway.networking.k8s.io/gateway-name": "gw",
				"app.kubernetes.io/name":                 "gw-nginx",
				"prometheus":                             "kube-prometheus",
			},
			expAnnotations: map[string]string{
				"monitoring.example.com/scrape": "true",
			},
		},
		{
			name: "test daemonset",
			proxy: &graph.EffectiveNginxProxy{
				Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
					DaemonSet: &ngfAPIv1alpha2.DaemonSetSpec{
						ServiceMonitor: &ngfAPIv1alpha2.ServiceMonitorSpec{
							Enable: true,
							Labels: map[string]string{
								"prometheus":                 "kube-prometheus",
								controller.GatewayLabel:      "other-gateway",
								controller.AppManagedByLabel: "other-controller",
							},
							Annotations: map[string]string{
								"monitoring.example.com/scrape": "true",
								controller.GatewayLabel:         "other-gateway",
							},
						},
					},
				},
			},
			expLabels: map[string]string{
				"app":                                    "nginx",
				"gateway.networking.k8s.io/gateway-name": "gw",
				"app.kubernetes.io/name":                 "gw-nginx",
				"prometheus":                             "kube-prometheus",
			},
			expAnnotations: map[string]string{
				"monitoring.example.com/scrape": "true",
			},
		},
		{
			name: "test deployment with no labels or annotations",
			proxy: &graph.EffectiveNginxProxy{
				Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
					DaemonSet: &ngfAPIv1alpha2.DaemonSetSpec{
						ServiceMonitor: &ngfAPIv1alpha2.ServiceMonitorSpec{
							Enable: true,
						},
					},
				},
			},
			expLabels: map[string]string{
				"app":                                    "nginx",
				"gateway.networking.k8s.io/gateway-name": "gw",
				"app.kubernetes.io/name":                 "gw-nginx",
			},
			expAnnotations: map[string]string{},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			resourceName := "gw-nginx"
			objects, err := provisioner.buildNginxResourceObjects(
				resourceName,
				gateway,
				test.proxy,
				graphListenersFromGateway(gateway),
				nil,
			)

			g.Expect(err).ToNot(HaveOccurred())
			g.Expect(objects).To(HaveLen(8))

			smObj := objects[4]
			serviceMonitor, ok := smObj.(*monitoringv1.ServiceMonitor)
			g.Expect(ok).To(BeTrue())
			g.Expect(serviceMonitor.GetLabels()).To(Equal(test.expLabels))
			g.Expect(serviceMonitor.GetAnnotations()).To(Equal(test.expAnnotations))

			expSelector := maps.Clone(test.expLabels)
			delete(expSelector, "prometheus")
			expSelector[metricsServiceLabel] = "true"
			g.Expect(serviceMonitor.Spec.Selector.MatchLabels).To(Equal(expSelector))
			g.Expect(serviceMonitor.Spec.NamespaceSelector.MatchNames).To(Equal([]string{"default"}))

			metricsSvc, ok := objects[6].(*corev1.Service)
			g.Expect(ok).To(BeTrue())
			g.Expect(metricsSvc.GetName()).To(Equal("gw-nginx-metrics"))
		})
	}
}

func TestBuildNginxResourceObjects_DataplaneKeySecret(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	agentTLSSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      agentTLSTestSecretName,
			Namespace: ngfNamespace,
		},
		Data: map[string][]byte{secrets.TLSCertKey: []byte("tls")},
	}
	dataplaneKeySecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "dataplane-key-secret",
			Namespace: ngfNamespace,
		},
		Data: map[string][]byte{secrets.DataplaneSecretKey: []byte("keydata")},
	}
	nimJwtSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "nginx-plus-license",
			Namespace: ngfNamespace,
		},
		Data: map[string][]byte{secrets.LicenseJWTKey: []byte("nginx-plus-license")},
	}
	fakeClient := createFakeClientWithScheme(agentTLSSecret, dataplaneKeySecret, nimJwtSecret)

	dataplaneKeySecretName := "dataplane-key-secret" //nolint:gosec // not credentials
	// For NIM, we use the same JWT key secret as the Plus license.
	nimJwtKeySecretName := "nginx-plus-license" //nolint:gosec // not credentials

	provisioner := &NginxProvisioner{
		cfg: Config{
			GatewayPodConfig: &config.GatewayPodConfig{
				Namespace: ngfNamespace,
			},
			AgentTLSSecretName: agentTLSTestSecretName,
			NginxOneConsoleTelemetryConfig: config.ManagementPlaneTelemetryConfig{
				DataplaneKeySecretName: dataplaneKeySecretName,
				EndpointHost:           "my.endpoint.com",
				EndpointPort:           443,
				EndpointTLSSkipVerify:  false,
			},
			NginxInstanceManagerTelemetryConfig: config.ManagementPlaneTelemetryConfig{
				EndpointHost: "my.endpoint.com",
				EndpointPort: 4317,
			},
			AgentLabels: make(map[string]string),
			Plus:        true,
			PlusUsageConfig: &config.UsageReportConfig{
				SecretName: nimJwtKeySecretName,
			},
		},
		k8sClient: fakeClient,
		baseLabelSelector: metav1.LabelSelector{
			MatchLabels: map[string]string{
				"app": "nginx",
			},
		},
	}

	gateway := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "gw",
			Namespace: "default",
		},
		Spec: gatewayv1.GatewaySpec{
			Listeners: []gatewayv1.Listener{{Port: 80}},
		},
	}

	resourceName := "gw-nginx"
	objects, err := provisioner.buildNginxResourceObjects(
		resourceName,
		gateway,
		&graph.EffectiveNginxProxy{},
		graphListenersFromGateway(gateway),
		nil,
	)
	g.Expect(err).ToNot(HaveOccurred())
	// 3 secrets (agentTLS, n1c dataplane key, nim dataplane key) + 1 mgmt-bootstrap secret
	// + 2 configmaps + serviceaccount + service + deployment
	g.Expect(objects).To(HaveLen(9))

	// Find the dataplane key secrets
	var foundN1C bool
	var foundNIM bool
	for _, obj := range objects {
		if s, ok := obj.(*corev1.Secret); ok {
			if s.GetName() == controller.CreateNginxResourceName(resourceName, dataplaneKeySecretName) {
				foundN1C = true
				g.Expect(s.Data).To(HaveKey(secrets.DataplaneSecretKey))
				g.Expect(s.Data[secrets.DataplaneSecretKey]).To(Equal([]byte("keydata")))
			}
			if s.GetName() == controller.CreateNginxResourceName(resourceName, nimJwtKeySecretName) {
				foundNIM = true
				g.Expect(s.Data).To(HaveKey(secrets.LicenseJWTKey))
				g.Expect(s.Data[secrets.LicenseJWTKey]).To(Equal([]byte("nginx-plus-license")))
			}
		}
	}
	g.Expect(foundN1C).To(BeTrue())
	g.Expect(foundNIM).To(BeTrue())

	// Check deployment mounts secrets
	dep, ok := objects[8].(*appsv1.Deployment)
	g.Expect(ok).To(BeTrue())
	g.Expect(dep).ToNot(BeNil())
	container := dep.Spec.Template.Spec.Containers[0]
	g.Expect(container.VolumeMounts).To(ContainElement(corev1.VolumeMount{
		Name:      agentNICVolumeName,
		MountPath: fmt.Sprintf("%s/%s", agentVolumeMountPath, agentNICDataplaneKeyFile),
		SubPath:   secrets.DataplaneSecretKey,
	}))

	// Check agent config contains NIM reporting fields
	agentCM := findAgentConfigMap(objects)
	g.Expect(agentCM).ToNot(BeNil())
	agentData := agentCM.Data[configmaps.AgentConfKey]
	g.Expect(agentData).To(ContainSubstring("my.endpoint.com"))
	g.Expect(agentData).To(ContainSubstring("4317"))
}

func TestGetAndUpdateSecret_NotFound(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	fakeClient := createFakeClientWithScheme()

	provisioner := &NginxProvisioner{
		cfg: Config{
			GatewayPodConfig: &config.GatewayPodConfig{
				Namespace: "default",
			},
		},
		k8sClient: fakeClient,
	}

	_, err := provisioner.getAndUpdateSecret(
		"non-existent-secret",
		metav1.ObjectMeta{
			Name:      "new-secret",
			Namespace: "default",
		},
		corev1.SecretTypeOpaque,
	)

	g.Expect(err).To(HaveOccurred())
	g.Expect(err.Error()).To(ContainSubstring("error getting secret"))
}

func TestGetAndUpdateSecret_DropsEmptyValuedKeys(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	sourceSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "source-secret",
			Namespace: "default",
		},
		Data: map[string][]byte{
			"tls.crt":          []byte("cert"),
			"tls.key":          []byte("key"),
			"http-custom.conf": {},
			"other":            {},
		},
	}

	fakeClient := createFakeClientWithScheme(sourceSecret)

	provisioner := &NginxProvisioner{
		cfg: Config{
			GatewayPodConfig: &config.GatewayPodConfig{
				Namespace: "default",
			},
		},
		k8sClient: fakeClient,
	}

	newSecret, err := provisioner.getAndUpdateSecret(
		"source-secret",
		metav1.ObjectMeta{
			Name:      "new-secret",
			Namespace: "default",
		},
		corev1.SecretTypeTLS,
	)

	g.Expect(err).ToNot(HaveOccurred())
	g.Expect(newSecret.Data).To(HaveKeyWithValue("tls.crt", []byte("cert")))
	g.Expect(newSecret.Data).To(HaveKeyWithValue("tls.key", []byte("key")))
	g.Expect(newSecret.Data).ToNot(HaveKey("http-custom.conf"))
	g.Expect(newSecret.Data).ToNot(HaveKey("other"))
}

func TestBuildResourcesForInvalidGatewayCleanup(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	provisioner := &NginxProvisioner{}

	deploymentNSName := types.NamespacedName{
		Name:      "gw-nginx",
		Namespace: "default",
	}

	objects := provisioner.buildResourcesForInvalidGatewayCleanup(deploymentNSName)

	g.Expect(objects).To(HaveLen(10))

	validateMeta := func(obj client.Object, name string) {
		g.Expect(obj.GetName()).To(Equal(name))
		g.Expect(obj.GetNamespace()).To(Equal(deploymentNSName.Namespace))
	}

	depObj := objects[0]
	dep, ok := depObj.(*appsv1.Deployment)
	g.Expect(ok).To(BeTrue())
	validateMeta(dep, deploymentNSName.Name)

	dsObj := objects[1]
	ds, ok := dsObj.(*appsv1.DaemonSet)
	g.Expect(ok).To(BeTrue())
	validateMeta(ds, deploymentNSName.Name)

	svcObj := objects[2]
	svc, ok := svcObj.(*corev1.Service)
	g.Expect(ok).To(BeTrue())
	validateMeta(svc, deploymentNSName.Name)

	// The metrics Service is always cleaned up, even if the ServiceMonitor CRD has since been removed.
	metricsSvc, ok := objects[3].(*corev1.Service)
	g.Expect(ok).To(BeTrue())
	validateMeta(metricsSvc, "gw-nginx-metrics")

	hpaObj := objects[4]
	hpa, ok := hpaObj.(*autoscalingv2.HorizontalPodAutoscaler)
	g.Expect(ok).To(BeTrue())
	validateMeta(hpa, deploymentNSName.Name)

	pdbObj := objects[5]
	pdb, ok := pdbObj.(*policyv1.PodDisruptionBudget)
	g.Expect(ok).To(BeTrue())
	validateMeta(pdb, deploymentNSName.Name)

	svcAcctObj := objects[6]
	svcAcct, ok := svcAcctObj.(*corev1.ServiceAccount)
	g.Expect(ok).To(BeTrue())
	validateMeta(svcAcct, deploymentNSName.Name)

	cmObj := objects[7]
	cm, ok := cmObj.(*corev1.ConfigMap)
	g.Expect(ok).To(BeTrue())
	validateMeta(cm, controller.CreateNginxResourceName(deploymentNSName.Name, nginxIncludesConfigMapNameSuffix))

	cmObj = objects[8]
	cm, ok = cmObj.(*corev1.ConfigMap)
	g.Expect(ok).To(BeTrue())
	validateMeta(cm, controller.CreateNginxResourceName(deploymentNSName.Name, nginxAgentConfigMapNameSuffix))
}

func TestBuildResourcesForInvalidGatewayCleanup_ExternalLoadBalancer(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	provisioner := &NginxProvisioner{cfg: Config{ExternalLoadBalancer: true}}

	deploymentNSName := types.NamespacedName{
		Name:      "gw-nginx",
		Namespace: "default",
	}

	objects := provisioner.buildResourcesForInvalidGatewayCleanup(deploymentNSName)

	// The IngressLink is prepended to the default 10 resources so it is deleted first.
	g.Expect(objects).To(HaveLen(11))

	il, ok := objects[0].(*unstructured.Unstructured)
	g.Expect(ok).To(BeTrue())
	g.Expect(il.GroupVersionKind()).To(Equal(kinds.IngressLinkGVK))
	g.Expect(il.GetName()).To(Equal(deploymentNSName.Name))
	g.Expect(il.GetNamespace()).To(Equal(deploymentNSName.Namespace))
}

func TestBuildResourcesForInvalidGatewayCleanup_Plus(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	provisioner := &NginxProvisioner{
		cfg: Config{
			Plus: true,
			PlusUsageConfig: &config.UsageReportConfig{
				SecretName:          jwtTestSecretName,
				CASecretName:        caTestSecretName,
				ClientSSLSecretName: clientTestSecretName,
			},
			NginxDockerSecretNames: []string{dockerTestSecretName},
			AgentTLSSecretName:     agentTLSTestSecretName,
		},
	}

	deploymentNSName := types.NamespacedName{
		Name:      "gw-nginx",
		Namespace: "default",
	}

	objects := provisioner.buildResourcesForInvalidGatewayCleanup(deploymentNSName)

	g.Expect(objects).To(HaveLen(15))

	validateMeta := func(obj client.Object, name string) {
		g.Expect(obj.GetName()).To(Equal(name))
		g.Expect(obj.GetNamespace()).To(Equal(deploymentNSName.Namespace))
	}

	depObj := objects[0]
	dep, ok := depObj.(*appsv1.Deployment)
	g.Expect(ok).To(BeTrue())
	validateMeta(dep, deploymentNSName.Name)

	dsObj := objects[1]
	ds, ok := dsObj.(*appsv1.DaemonSet)
	g.Expect(ok).To(BeTrue())
	validateMeta(ds, deploymentNSName.Name)

	svcObj := objects[2]
	svc, ok := svcObj.(*corev1.Service)
	g.Expect(ok).To(BeTrue())
	validateMeta(svc, deploymentNSName.Name)

	hpaObj := objects[4]
	hpa, ok := hpaObj.(*autoscalingv2.HorizontalPodAutoscaler)
	g.Expect(ok).To(BeTrue())
	validateMeta(hpa, deploymentNSName.Name)

	pdbObj := objects[5]
	pdb, ok := pdbObj.(*policyv1.PodDisruptionBudget)
	g.Expect(ok).To(BeTrue())
	validateMeta(pdb, deploymentNSName.Name)

	svcAcctObj := objects[6]
	svcAcct, ok := svcAcctObj.(*corev1.ServiceAccount)
	g.Expect(ok).To(BeTrue())
	validateMeta(svcAcct, deploymentNSName.Name)

	cmObj := objects[7]
	cm, ok := cmObj.(*corev1.ConfigMap)
	g.Expect(ok).To(BeTrue())
	validateMeta(cm, controller.CreateNginxResourceName(deploymentNSName.Name, nginxIncludesConfigMapNameSuffix))

	cmObj = objects[8]
	cm, ok = cmObj.(*corev1.ConfigMap)
	g.Expect(ok).To(BeTrue())
	validateMeta(cm, controller.CreateNginxResourceName(deploymentNSName.Name, nginxAgentConfigMapNameSuffix))

	secretObj := objects[9]
	secret, ok := secretObj.(*corev1.Secret)
	g.Expect(ok).To(BeTrue())
	validateMeta(secret, controller.CreateNginxResourceName(deploymentNSName.Name, provisioner.cfg.AgentTLSSecretName))

	secretObj = objects[10]
	secret, ok = secretObj.(*corev1.Secret)
	g.Expect(ok).To(BeTrue())
	validateMeta(secret, controller.CreateNginxResourceName(
		deploymentNSName.Name, provisioner.cfg.NginxDockerSecretNames[0]))

	secretObj = objects[11]
	secret, ok = secretObj.(*corev1.Secret)
	g.Expect(ok).To(BeTrue())
	validateMeta(secret, controller.CreateNginxResourceName(
		deploymentNSName.Name, provisioner.cfg.PlusUsageConfig.CASecretName))

	secretObj = objects[12]
	secret, ok = secretObj.(*corev1.Secret)
	g.Expect(ok).To(BeTrue())
	validateMeta(secret, controller.CreateNginxResourceName(
		deploymentNSName.Name, provisioner.cfg.PlusUsageConfig.ClientSSLSecretName))

	secretObj = objects[13]
	secret, ok = secretObj.(*corev1.Secret)
	g.Expect(ok).To(BeTrue())
	validateMeta(secret, controller.CreateNginxResourceName(
		deploymentNSName.Name, provisioner.cfg.PlusUsageConfig.SecretName))

	secretObj = objects[14]
	secret, ok = secretObj.(*corev1.Secret)
	g.Expect(ok).To(BeTrue())
	validateMeta(secret, controller.CreateNginxResourceName(deploymentNSName.Name, NginxMgmtBootstrapSecretNameSuffix))
}

func TestBuildResourcesForInvalidGatewayCleanup_OpenShift(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	provisioner := &NginxProvisioner{isOpenshift: true}

	deploymentNSName := types.NamespacedName{
		Name:      "gw-nginx",
		Namespace: "default",
	}

	objects := provisioner.buildResourcesForInvalidGatewayCleanup(deploymentNSName)

	g.Expect(objects).To(HaveLen(12))

	validateMeta := func(obj client.Object, name string) {
		g.Expect(obj.GetName()).To(Equal(name))
		g.Expect(obj.GetNamespace()).To(Equal(deploymentNSName.Namespace))
	}

	hpaObj := objects[4]
	hpa, ok := hpaObj.(*autoscalingv2.HorizontalPodAutoscaler)
	g.Expect(ok).To(BeTrue())
	validateMeta(hpa, deploymentNSName.Name)

	pdbObj := objects[5]
	pdb, ok := pdbObj.(*policyv1.PodDisruptionBudget)
	g.Expect(ok).To(BeTrue())
	validateMeta(pdb, deploymentNSName.Name)

	roleObj := objects[6]
	role, ok := roleObj.(*rbacv1.Role)
	g.Expect(ok).To(BeTrue())
	validateMeta(role, deploymentNSName.Name)

	roleBindingObj := objects[7]
	roleBinding, ok := roleBindingObj.(*rbacv1.RoleBinding)
	g.Expect(ok).To(BeTrue())
	validateMeta(roleBinding, deploymentNSName.Name)
}

func TestBuildResourcesForInvalidGatewayCleanup_ServiceMonitor(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	provisioner := &NginxProvisioner{serviceMonitorInstalled: true}

	deploymentNSName := types.NamespacedName{
		Name:      "gw-nginx",
		Namespace: "default",
	}

	objects := provisioner.buildResourcesForInvalidGatewayCleanup(deploymentNSName)
	g.Expect(objects).To(HaveLen(11))

	smObj := objects[6]
	sm, ok := smObj.(*monitoringv1.ServiceMonitor)
	g.Expect(ok).To(BeTrue())

	g.Expect(sm.GetName()).To(Equal("gw-nginx-metrics"))
	g.Expect(sm.GetNamespace()).To(Equal(deploymentNSName.Namespace))
}

func TestBuildResourcesForInvalidGatewayCleanup_DataplaneKeySecret(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	dataplaneKeySecretName := "dataplane-key-secret" //nolint:gosec // not credentials
	nimJwtSecretName := "nginx-plus-license"         //nolint:gosec // not credentials

	provisioner := &NginxProvisioner{
		cfg: Config{
			NginxOneConsoleTelemetryConfig: config.ManagementPlaneTelemetryConfig{
				DataplaneKeySecretName: dataplaneKeySecretName,
			},
			AgentTLSSecretName: agentTLSTestSecretName,
			Plus:               true,
			PlusUsageConfig: &config.UsageReportConfig{
				SecretName: nimJwtSecretName,
			},
		},
	}

	deploymentNSName := types.NamespacedName{
		Name:      "gw-nginx",
		Namespace: "default",
	}

	objects := provisioner.buildResourcesForInvalidGatewayCleanup(deploymentNSName)

	// deployment, daemonset, service, metrics service, hpa, pdb, serviceaccount,
	//  2 configmaps, agentTLSSecret, dataplaneKeySecret, nimJwtSecret, mgmtBootstrapSecret
	g.Expect(objects).To(HaveLen(13))

	validateMeta := func(obj client.Object, name string) {
		g.Expect(obj.GetName()).To(Equal(name))
		g.Expect(obj.GetNamespace()).To(Equal(deploymentNSName.Namespace))
	}

	// Validate the dataplane key secrets are present
	foundN1C := false
	foundNIM := false
	for _, obj := range objects {
		if s, ok := obj.(*corev1.Secret); ok {
			if s.GetName() == controller.CreateNginxResourceName(deploymentNSName.Name, dataplaneKeySecretName) {
				validateMeta(s, controller.CreateNginxResourceName(deploymentNSName.Name, dataplaneKeySecretName))
				foundN1C = true
			}
			if s.GetName() == controller.CreateNginxResourceName(deploymentNSName.Name, nimJwtSecretName) {
				validateMeta(s, controller.CreateNginxResourceName(deploymentNSName.Name, nimJwtSecretName))
				foundNIM = true
			}
		}
	}
	g.Expect(foundN1C).To(BeTrue())
	g.Expect(foundNIM).To(BeTrue())
}

func TestBuildNginxDeploymentPDB(t *testing.T) {
	t.Parallel()

	provisioner := &NginxProvisioner{}

	selectorLabels := map[string]string{
		"app":     "nginx",
		"gateway": "gw",
	}
	objectMeta := metav1.ObjectMeta{
		Name:      "gw-nginx",
		Namespace: "default",
		Labels:    map[string]string{"app": "nginx"},
	}

	tests := []struct {
		pdbSpec                        *ngfAPIv1alpha2.PodDisruptionBudgetSpec
		wantMinAvail                   *intstr.IntOrString
		wantMaxUnavail                 *intstr.IntOrString
		wantUnhealthyPodEvictionPolicy *policyv1.UnhealthyPodEvictionPolicyType
		name                           string
	}{
		{
			name: "minAvailable set as absolute number",
			pdbSpec: &ngfAPIv1alpha2.PodDisruptionBudgetSpec{
				MinAvailable: func() *intstr.IntOrString { v := intstr.FromInt32(1); return &v }(),
			},
			wantMinAvail: func() *intstr.IntOrString { v := intstr.FromInt32(1); return &v }(),
		},
		{
			name: "minAvailable set as percentage",
			pdbSpec: &ngfAPIv1alpha2.PodDisruptionBudgetSpec{
				MinAvailable: func() *intstr.IntOrString { v := intstr.FromString("50%"); return &v }(),
			},
			wantMinAvail: func() *intstr.IntOrString { v := intstr.FromString("50%"); return &v }(),
		},
		{
			name: "maxUnavailable set as absolute number",
			pdbSpec: &ngfAPIv1alpha2.PodDisruptionBudgetSpec{
				MaxUnavailable: func() *intstr.IntOrString { v := intstr.FromInt32(1); return &v }(),
			},
			wantMaxUnavail: func() *intstr.IntOrString { v := intstr.FromInt32(1); return &v }(),
		},
		{
			name: "maxUnavailable set as percentage",
			pdbSpec: &ngfAPIv1alpha2.PodDisruptionBudgetSpec{
				MaxUnavailable: func() *intstr.IntOrString { v := intstr.FromString("20%"); return &v }(),
			},
			wantMaxUnavail: func() *intstr.IntOrString { v := intstr.FromString("20%"); return &v }(),
		},
		{
			name: "unhealthyPodEvictionPolicy set to AlwaysAllow",
			pdbSpec: &ngfAPIv1alpha2.PodDisruptionBudgetSpec{
				MinAvailable:               func() *intstr.IntOrString { v := intstr.FromInt32(1); return &v }(),
				UnhealthyPodEvictionPolicy: helpers.GetPointer(policyv1.AlwaysAllow),
			},
			wantMinAvail:                   func() *intstr.IntOrString { v := intstr.FromInt32(1); return &v }(),
			wantUnhealthyPodEvictionPolicy: helpers.GetPointer(policyv1.AlwaysAllow),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			nProxyCfg := &graph.EffectiveNginxProxy{
				Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
					Deployment: &ngfAPIv1alpha2.DeploymentSpec{
						PodDisruptionBudget: tt.pdbSpec,
					},
				},
			}

			obj := provisioner.buildPDB(objectMeta, nProxyCfg, selectorLabels)
			pdb, ok := obj.(*policyv1.PodDisruptionBudget)
			g.Expect(ok).To(BeTrue())

			g.Expect(pdb.Name).To(Equal(objectMeta.Name))
			g.Expect(pdb.Namespace).To(Equal(objectMeta.Namespace))
			g.Expect(pdb.Spec.Selector).ToNot(BeNil())
			g.Expect(pdb.Spec.Selector.MatchLabels).To(Equal(selectorLabels))
			g.Expect(pdb.Spec.MinAvailable).To(Equal(tt.wantMinAvail))
			g.Expect(pdb.Spec.MaxUnavailable).To(Equal(tt.wantMaxUnavail))
			g.Expect(pdb.Spec.UnhealthyPodEvictionPolicy).To(Equal(tt.wantUnhealthyPodEvictionPolicy))
		})
	}
}

func TestSetIPFamily(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	newSvc := func() *corev1.Service {
		return &corev1.Service{
			Spec: corev1.ServiceSpec{},
		}
	}

	provisioner := &NginxProvisioner{}

	// nProxyCfg is nil, should not set anything
	svc := newSvc()
	provisioner.setIPFamily(nil, svc)
	g.Expect(svc.Spec.IPFamilyPolicy).To(BeNil())
	g.Expect(svc.Spec.IPFamilies).To(BeNil())

	// nProxyCfg.IPFamily is nil, should not set anything
	svc = newSvc()
	provisioner.setIPFamily(&graph.EffectiveNginxProxy{}, svc)
	g.Expect(svc.Spec.IPFamilyPolicy).To(BeNil())
	g.Expect(svc.Spec.IPFamilies).To(BeNil())

	// nProxyCfg.IPFamily is IPv4, should set SingleStack and IPFamilies to IPv4
	svc = newSvc()
	ipFamily := ngfAPIv1alpha2.IPv4
	provisioner.setIPFamily(&graph.EffectiveNginxProxy{IPFamily: &ipFamily}, svc)
	g.Expect(svc.Spec.IPFamilyPolicy).To(Equal(helpers.GetPointer(corev1.IPFamilyPolicySingleStack)))
	g.Expect(svc.Spec.IPFamilies).To(Equal([]corev1.IPFamily{corev1.IPv4Protocol}))

	// nProxyCfg.IPFamily is IPv6, should set SingleStack and IPFamilies to IPv6
	svc = newSvc()
	ipFamily = ngfAPIv1alpha2.IPv6
	provisioner.setIPFamily(&graph.EffectiveNginxProxy{IPFamily: &ipFamily}, svc)
	g.Expect(svc.Spec.IPFamilyPolicy).To(Equal(helpers.GetPointer(corev1.IPFamilyPolicySingleStack)))
	g.Expect(svc.Spec.IPFamilies).To(Equal([]corev1.IPFamily{corev1.IPv6Protocol}))

	// nProxyCfg.IPFamily is nil, should use clusterIPFamily (IPv4-only cluster detected)
	svc = newSvc()
	provisioner.clusterIPFamily = ngfAPIv1alpha2.IPv4
	provisioner.setIPFamily(&graph.EffectiveNginxProxy{}, svc)
	g.Expect(svc.Spec.IPFamilyPolicy).To(Equal(helpers.GetPointer(corev1.IPFamilyPolicySingleStack)))
	g.Expect(svc.Spec.IPFamilies).To(Equal([]corev1.IPFamily{corev1.IPv4Protocol}))

	// nProxyCfg.IPFamily is nil, should use clusterIPFamily (dual-stack cluster detected)
	svc = newSvc()
	provisioner.clusterIPFamily = ngfAPIv1alpha2.Dual
	provisioner.setIPFamily(&graph.EffectiveNginxProxy{}, svc)
	g.Expect(svc.Spec.IPFamilyPolicy).To(BeNil())
	g.Expect(svc.Spec.IPFamilies).To(BeNil())
}

func TestDetectClusterIPFamily(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		kubeService    *corev1.Service
		expectedFamily ngfAPIv1alpha2.IPFamilyType
	}{
		{
			name: "IPv4-only cluster",
			kubeService: &corev1.Service{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "kubernetes",
					Namespace: corev1.NamespaceDefault,
				},
				Spec: corev1.ServiceSpec{
					IPFamilies: []corev1.IPFamily{corev1.IPv4Protocol},
				},
			},
			expectedFamily: ngfAPIv1alpha2.IPv4,
		},
		{
			name: "IPv6-only cluster",
			kubeService: &corev1.Service{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "kubernetes",
					Namespace: corev1.NamespaceDefault,
				},
				Spec: corev1.ServiceSpec{
					IPFamilies: []corev1.IPFamily{corev1.IPv6Protocol},
				},
			},
			expectedFamily: ngfAPIv1alpha2.IPv6,
		},
		{
			name: "dual-stack cluster",
			kubeService: &corev1.Service{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "kubernetes",
					Namespace: corev1.NamespaceDefault,
				},
				Spec: corev1.ServiceSpec{
					IPFamilies: []corev1.IPFamily{corev1.IPv4Protocol, corev1.IPv6Protocol},
				},
			},
			expectedFamily: ngfAPIv1alpha2.Dual,
		},
		{
			name:           "kubernetes Service not found, fallback to dual",
			kubeService:    nil,
			expectedFamily: ngfAPIv1alpha2.Dual,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			var fakeClient client.Client
			if tt.kubeService != nil {
				fakeClient = createFakeClientWithScheme(tt.kubeService)
			} else {
				fakeClient = createFakeClientWithScheme()
			}

			result := detectClusterIPFamily(context.Background(), fakeClient)
			g.Expect(result).To(Equal(tt.expectedFamily))
		})
	}
}

func TestBuildNginxConfigMaps_WorkerSettings(t *testing.T) {
	t.Parallel()

	// worker_connections is rendered in the events config, while worker_processes and
	// worker_rlimit_nofile are rendered in the main config. Each test case sets a single
	// NginxProxy config and asserts the resulting directives across both files, so the
	// default (nil/empty) cases show every worker directive in one place.
	type confAssertion struct {
		confKey          string
		expSubStrings    []string
		notExpSubStrings []string
	}

	tests := []struct {
		nProxyCfg  *graph.EffectiveNginxProxy
		name       string
		assertions []confAssertion
		plus       bool
	}{
		{
			name:      "defaults (nil config)",
			nProxyCfg: nil,
			assertions: []confAssertion{
				{confKey: configmaps.EventsConfKey, expSubStrings: []string{"worker_connections 1024;"}},
				{
					confKey:          configmaps.MainConfKey,
					expSubStrings:    []string{"worker_processes auto;"},
					notExpSubStrings: []string{"worker_rlimit_nofile"},
				},
			},
		},
		{
			name:      "defaults (empty config)",
			nProxyCfg: &graph.EffectiveNginxProxy{},
			assertions: []confAssertion{
				{confKey: configmaps.EventsConfKey, expSubStrings: []string{"worker_connections 1024;"}},
				{
					confKey:          configmaps.MainConfKey,
					expSubStrings:    []string{"worker_processes auto;"},
					notExpSubStrings: []string{"worker_rlimit_nofile"},
				},
			},
		},
		{
			name: "custom worker settings",
			nProxyCfg: &graph.EffectiveNginxProxy{
				WorkerConnections:  helpers.GetPointer[int32](2048),
				WorkerProcesses:    helpers.GetPointer[int32](4),
				WorkerRlimitNofile: helpers.GetPointer[int32](3124),
			},
			assertions: []confAssertion{
				{confKey: configmaps.EventsConfKey, expSubStrings: []string{"worker_connections 2048;"}},
				{
					confKey:       configmaps.MainConfKey,
					expSubStrings: []string{"worker_processes 4;", "worker_rlimit_nofile 3124;"},
				},
			},
		},
		{
			name: "custom worker settings render the same way with NGINX Plus",
			nProxyCfg: &graph.EffectiveNginxProxy{
				WorkerConnections:  helpers.GetPointer[int32](2048),
				WorkerProcesses:    helpers.GetPointer[int32](4),
				WorkerRlimitNofile: helpers.GetPointer[int32](3124),
			},
			plus: true,
			assertions: []confAssertion{
				{confKey: configmaps.EventsConfKey, expSubStrings: []string{"worker_connections 2048;"}},
				{
					confKey:       configmaps.MainConfKey,
					expSubStrings: []string{"worker_processes 4;", "worker_rlimit_nofile 3124;"},
				},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			provisioner := &NginxProvisioner{
				k8sClient: createFakeClientWithScheme(),
				cfg: Config{
					GatewayPodConfig: &config.GatewayPodConfig{
						Namespace:   "default",
						ServiceName: "test-service",
					},
					AgentLabels: make(map[string]string),
				},
			}
			if test.plus {
				provisioner.cfg.Plus = true
				provisioner.cfg.PlusUsageConfig = &config.UsageReportConfig{SecretName: jwtTestSecretName}
			}

			objectMeta := metav1.ObjectMeta{Name: "test", Namespace: "default"}
			gateway := &gatewayv1.Gateway{
				ObjectMeta: metav1.ObjectMeta{Name: "gw", Namespace: "default"},
			}
			names := provisioner.buildResourceNames("gw-nginx")

			configMaps, errs := provisioner.buildNginxConfigMaps(objectMeta, test.nProxyCfg, names, gateway)
			g.Expect(errs).To(BeNil())

			bootstrapCM, ok := configMaps[0].(*corev1.ConfigMap)
			g.Expect(ok).To(BeTrue())

			for _, assertion := range test.assertions {
				conf := bootstrapCM.Data[assertion.confKey]
				for _, sub := range assertion.expSubStrings {
					g.Expect(conf).To(ContainSubstring(sub))
				}
				for _, sub := range assertion.notExpSubStrings {
					g.Expect(conf).ToNot(ContainSubstring(sub))
				}
			}
		})
	}
}

func TestBuildNginxConfigMaps_ModuleLoading(t *testing.T) {
	t.Parallel()

	type confAssertion struct {
		confKey          string
		expSubStrings    []string
		notExpSubStrings []string
	}

	tests := []struct {
		nProxyCfg  *graph.EffectiveNginxProxy
		name       string
		assertions []confAssertion
		plus       bool
	}{
		{
			name:      "defaults (nil config) loads no optional modules",
			nProxyCfg: nil,
			assertions: []confAssertion{
				{
					confKey: configmaps.MainConfKey,
					notExpSubStrings: []string{
						"load_module modules/ngx_otel_module.so;",
						"load_module modules/ngx_http_app_protect_module.so;",
					},
				},
			},
		},
		{
			name:      "defaults (empty config) loads no optional modules",
			nProxyCfg: &graph.EffectiveNginxProxy{},
			assertions: []confAssertion{
				{
					confKey: configmaps.MainConfKey,
					notExpSubStrings: []string{
						"load_module modules/ngx_otel_module.so;",
						"load_module modules/ngx_http_app_protect_module.so;",
					},
				},
			},
		},
		{
			name: "telemetry enabled loads ngx_otel_module",
			nProxyCfg: &graph.EffectiveNginxProxy{
				Telemetry: &ngfAPIv1alpha2.Telemetry{
					Exporter: &ngfAPIv1alpha2.TelemetryExporter{
						Endpoint: helpers.GetPointer("otel-collector:4317"),
					},
				},
			},
			assertions: []confAssertion{
				{
					confKey: configmaps.MainConfKey,
					expSubStrings: []string{
						"load_module modules/ngx_otel_module.so;",
					},
					notExpSubStrings: []string{
						"load_module modules/ngx_http_app_protect_module.so;",
					},
				},
			},
		},
		{
			name: "WAF enabled loads ngx_http_app_protect_module",
			nProxyCfg: &graph.EffectiveNginxProxy{
				WAF: &ngfAPIv1alpha2.WAFSpec{
					Enable: helpers.GetPointer(true),
				},
			},
			plus: true,
			assertions: []confAssertion{
				{
					confKey: configmaps.MainConfKey,
					expSubStrings: []string{
						"load_module modules/ngx_http_app_protect_module.so;",
					},
					notExpSubStrings: []string{
						"load_module modules/ngx_otel_module.so;",
					},
				},
			},
		},
		{
			name: "both Telemetry and WAF enabled loads both modules",
			nProxyCfg: &graph.EffectiveNginxProxy{
				Telemetry: &ngfAPIv1alpha2.Telemetry{
					Exporter: &ngfAPIv1alpha2.TelemetryExporter{
						Endpoint: helpers.GetPointer("otel-collector:4317"),
					},
				},
				WAF: &ngfAPIv1alpha2.WAFSpec{
					Enable: helpers.GetPointer(true),
				},
			},
			plus: true,
			assertions: []confAssertion{
				{
					confKey: configmaps.MainConfKey,
					expSubStrings: []string{
						"load_module modules/ngx_otel_module.so;\nload_module modules/ngx_http_app_protect_module.so;",
					},
				},
			},
		},
		{
			name: "telemetry disabled feature DisableTracing does not load ngx_otel_module",
			nProxyCfg: &graph.EffectiveNginxProxy{
				Telemetry: &ngfAPIv1alpha2.Telemetry{
					DisabledFeatures: []ngfAPIv1alpha2.DisableTelemetryFeature{
						ngfAPIv1alpha2.DisableTracing,
					},
					Exporter: &ngfAPIv1alpha2.TelemetryExporter{
						Endpoint: helpers.GetPointer("otel-collector:4317"),
					},
				},
			},
			assertions: []confAssertion{
				{
					confKey: configmaps.MainConfKey,
					notExpSubStrings: []string{
						"load_module modules/ngx_otel_module.so;",
					},
				},
			},
		},
		{
			name: "WAF enabled with Plus disabled does not load ngx_http_app_protect_module",
			nProxyCfg: &graph.EffectiveNginxProxy{
				WAF: &ngfAPIv1alpha2.WAFSpec{
					Enable: helpers.GetPointer(true),
				},
			},
			assertions: []confAssertion{
				{
					confKey: configmaps.MainConfKey,
					notExpSubStrings: []string{
						"load_module modules/ngx_http_app_protect_module.so;",
					},
				},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			provisioner := &NginxProvisioner{
				k8sClient: createFakeClientWithScheme(),
				cfg: Config{
					GatewayPodConfig: &config.GatewayPodConfig{
						Namespace:   "default",
						ServiceName: "test-service",
					},
					AgentLabels: make(map[string]string),
				},
			}
			if test.plus {
				provisioner.cfg.Plus = true
				provisioner.cfg.PlusUsageConfig = &config.UsageReportConfig{SecretName: jwtTestSecretName}
			}

			objectMeta := metav1.ObjectMeta{Name: "test", Namespace: "default"}
			gateway := &gatewayv1.Gateway{
				ObjectMeta: metav1.ObjectMeta{Name: "gw", Namespace: "default"},
			}
			names := provisioner.buildResourceNames("gw-nginx")

			configMaps, errs := provisioner.buildNginxConfigMaps(objectMeta, test.nProxyCfg, names, gateway)
			g.Expect(errs).To(BeNil())

			bootstrapCM, ok := configMaps[0].(*corev1.ConfigMap)
			g.Expect(ok).To(BeTrue())

			for _, assertion := range test.assertions {
				conf := bootstrapCM.Data[assertion.confKey]
				for _, sub := range assertion.expSubStrings {
					g.Expect(conf).To(ContainSubstring(sub))
				}
				for _, sub := range assertion.notExpSubStrings {
					g.Expect(conf).ToNot(ContainSubstring(sub))
				}
			}
		})
	}
}

func TestBuildNginxConfigMaps_AgentFields(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	fakeClient := createFakeClientWithScheme()
	provisioner := &NginxProvisioner{
		k8sClient: fakeClient,
		cfg: Config{
			GatewayPodConfig: &config.GatewayPodConfig{
				Namespace:   "default",
				ServiceName: "test-service",
			},
			AgentLabels: map[string]string{
				"key1": "val1",
				"key2": "val2",
			},
			NginxOneConsoleTelemetryConfig: config.ManagementPlaneTelemetryConfig{
				DataplaneKeySecretName: "dataplane-key",
				EndpointHost:           "console.example.com",
				EndpointPort:           443,
				EndpointTLSSkipVerify:  false,
			},
			NginxInstanceManagerTelemetryConfig: config.ManagementPlaneTelemetryConfig{
				EndpointHost: "nim.example.com",
				EndpointPort: 4317,
			},
			ServerTLSDomain: "svc",
		},
	}
	objectMeta := metav1.ObjectMeta{Name: "test", Namespace: "default"}

	nProxyCfgEmpty := &graph.EffectiveNginxProxy{}

	gateway := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "gw",
			Namespace: "default",
		},
	}

	resourceName := "gw-nginx"
	names := provisioner.buildResourceNames(resourceName)
	configMaps, errs := provisioner.buildNginxConfigMaps(
		objectMeta,
		nProxyCfgEmpty,
		names,
		gateway,
	)
	g.Expect(errs).To(BeNil())
	g.Expect(configMaps).To(HaveLen(2))

	agentCM, ok := configMaps[1].(*corev1.ConfigMap)
	g.Expect(ok).To(BeTrue())
	data := agentCM.Data[configmaps.AgentConfKey]

	g.Expect(data).To(ContainSubstring("key1: val1"))
	g.Expect(data).To(ContainSubstring("key2: val2"))
	g.Expect(data).To(ContainSubstring("owner-name: default_test"))
	g.Expect(data).To(ContainSubstring("owner-type: Deployment"))
	g.Expect(data).To(ContainSubstring("host: console.example.com"))
	g.Expect(data).To(ContainSubstring("port: 443"))
	g.Expect(data).To(ContainSubstring("skip_verify: false"))
	g.Expect(data).To(ContainSubstring("host: test-service.default.svc"))
	g.Expect(data).To(ContainSubstring("server_name: test-service.default.svc"))
	// Verify base agent features are present (metrics enabled by default)
	g.Expect(data).To(ContainSubstring("- configuration"))
	g.Expect(data).To(ContainSubstring("- certificates"))
	g.Expect(data).To(ContainSubstring("- metrics"))
	// Should not have WAF or Plus features
	g.Expect(data).ToNot(ContainSubstring("- logs-nap"))
	g.Expect(data).ToNot(ContainSubstring("- api-action"))

	// Verify NIM reporting fields are present
	g.Expect(data).To(ContainSubstring("nim.example.com"))
	g.Expect(data).To(ContainSubstring("4317"))
	g.Expect(data).To(ContainSubstring("otlp"))
	g.Expect(data).To(ContainSubstring("headers_setter"))
	g.Expect(data).To(ContainSubstring("securityviolationsfilter"))
	g.Expect(data).To(ContainSubstring("license.jwt"))
}

func TestBuildNginxConfigMaps_AgentConfigUsesCustomServerTLSDomain(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	fakeClient := createFakeClientWithScheme()
	provisioner := &NginxProvisioner{
		k8sClient: fakeClient,
		cfg: Config{
			GatewayPodConfig: &config.GatewayPodConfig{
				Namespace:   "default",
				ServiceName: "test-service",
			},
			AgentLabels:     make(map[string]string),
			ServerTLSDomain: "internal.mycompany.com",
		},
	}
	objectMeta := metav1.ObjectMeta{Name: "test", Namespace: "default"}

	gateway := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{Name: "gw", Namespace: "default"},
	}

	names := provisioner.buildResourceNames("gw-nginx")
	configMaps, errs := provisioner.buildNginxConfigMaps(objectMeta, &graph.EffectiveNginxProxy{}, names, gateway)
	g.Expect(errs).To(BeNil())

	agentCM, ok := configMaps[1].(*corev1.ConfigMap)
	g.Expect(ok).To(BeTrue())
	data := agentCM.Data[configmaps.AgentConfKey]

	g.Expect(data).To(ContainSubstring("host: test-service.default.internal.mycompany.com"))
	g.Expect(data).To(ContainSubstring("server_name: test-service.default.internal.mycompany.com"))
}

func TestBuildMgmtBootstrapSecret_ProxyConfig(t *testing.T) {
	t.Parallel()

	const (
		proxyHost            = "proxy.example.com:3128"
		proxyCredsSecretName = "proxy-creds"
		ngfNamespace         = "nginx-gateway"
	)

	proxyCredsSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      proxyCredsSecretName,
			Namespace: ngfNamespace,
		},
		Data: map[string][]byte{
			secrets.ProxyUsernameKey: []byte("myuser"),
			secrets.ProxyPasswordKey: []byte("mypass"),
		},
	}

	tests := []struct {
		name          string
		usageConfig   *config.UsageReportConfig
		fakeObjects   []client.Object
		expProxy      bool
		expProxyCreds bool
		expErr        bool
	}{
		{
			name: "proxy host only - no credentials",
			usageConfig: &config.UsageReportConfig{
				SecretName: "nplus-license",
				ProxyHost:  proxyHost,
			},
			expProxy:      true,
			expProxyCreds: false,
		},
		{
			name: "proxy host with credentials secret",
			usageConfig: &config.UsageReportConfig{
				SecretName:                 "nplus-license",
				ProxyHost:                  proxyHost,
				ProxyCredentialsSecretName: proxyCredsSecretName,
			},
			fakeObjects:   []client.Object{proxyCredsSecret},
			expProxy:      true,
			expProxyCreds: true,
		},
		{
			name: "proxy credentials secret not found - error appended",
			usageConfig: &config.UsageReportConfig{
				SecretName:                 "nplus-license",
				ProxyHost:                  proxyHost,
				ProxyCredentialsSecretName: proxyCredsSecretName,
			},
			expProxy: true,
			expErr:   true,
		},
		{
			name: "no proxy config",
			usageConfig: &config.UsageReportConfig{
				SecretName: "nplus-license",
			},
			expProxy:      false,
			expProxyCreds: false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			fakeClient := createFakeClientWithScheme(test.fakeObjects...)
			provisioner := &NginxProvisioner{
				k8sClient: fakeClient,
				cfg: Config{
					Plus: true,
					GatewayPodConfig: &config.GatewayPodConfig{
						Namespace: ngfNamespace,
					},
					PlusUsageConfig: test.usageConfig,
					AgentLabels:     make(map[string]string),
					EventRecorder:   &k8sEvents.FakeRecorder{},
				},
			}

			objectMeta := metav1.ObjectMeta{Name: "test", Namespace: "default"}
			gateway := &gatewayv1.Gateway{
				ObjectMeta: metav1.ObjectMeta{Name: "gw", Namespace: "default", UID: testGatewayUID},
			}
			names := provisioner.buildResourceNames("gw-nginx")

			mgmtSecret, errs := provisioner.buildMgmtBootstrapSecret(objectMeta, names, gateway)

			if test.expErr {
				g.Expect(errs).ToNot(BeEmpty())
				return
			}
			g.Expect(errs).To(BeEmpty())

			mgmtConf := string(mgmtSecret.Data[configmaps.MgmtConfKey])

			if test.expProxy {
				g.Expect(mgmtConf).To(ContainSubstring("proxy " + proxyHost + ";"))
			} else {
				g.Expect(mgmtConf).NotTo(ContainSubstring("proxy "))
			}
			if test.expProxyCreds {
				g.Expect(mgmtConf).To(ContainSubstring(`proxy_username "myuser";`))
				g.Expect(mgmtConf).To(ContainSubstring(`proxy_password "mypass";`))
			} else {
				g.Expect(mgmtConf).NotTo(ContainSubstring("proxy_username"))
				g.Expect(mgmtConf).NotTo(ContainSubstring("proxy_password"))
			}
		})
	}
}

func TestBuildReadinessProbe(t *testing.T) {
	t.Parallel()

	defaultProbe := &corev1.Probe{
		ProbeHandler: corev1.ProbeHandler{
			HTTPGet: &corev1.HTTPGetAction{
				Path: "/readyz",
				Port: intstr.FromInt32(dataplane.DefaultNginxReadinessProbePort),
			},
		},
		InitialDelaySeconds: 3,
	}

	provisioner := &NginxProvisioner{}

	tests := []struct {
		nProxyCfg *graph.EffectiveNginxProxy
		expected  *corev1.Probe
		name      string
	}{
		{
			name:      "nginx proxy config is nil, default probe is returned",
			nProxyCfg: nil,
			expected:  defaultProbe,
		},
		{
			name: "deployment is nil, default probe is returned",
			nProxyCfg: &graph.EffectiveNginxProxy{
				Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
					Deployment: nil,
				},
			},
			expected: defaultProbe,
		},
		{
			name: "container is nil, default probe is returned",
			nProxyCfg: &graph.EffectiveNginxProxy{
				Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
					Deployment: &ngfAPIv1alpha2.DeploymentSpec{
						Container: ngfAPIv1alpha2.ContainerSpec{},
					},
				},
			},
			expected: defaultProbe,
		},
		{
			name: "readinessProbe is nil, default probe is returned",
			nProxyCfg: &graph.EffectiveNginxProxy{
				Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
					Deployment: &ngfAPIv1alpha2.DeploymentSpec{
						Container: ngfAPIv1alpha2.ContainerSpec{
							ReadinessProbe: nil,
						},
					},
				},
			},
			expected: defaultProbe,
		},
		{
			name: "port & initialDelaySeconds is set in readinessProbe, custom probe is returned",
			nProxyCfg: &graph.EffectiveNginxProxy{
				Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
					Deployment: &ngfAPIv1alpha2.DeploymentSpec{
						Container: ngfAPIv1alpha2.ContainerSpec{
							ReadinessProbe: &ngfAPIv1alpha2.ReadinessProbeSpec{
								Port:                helpers.GetPointer[int32](9091),
								InitialDelaySeconds: helpers.GetPointer[int32](10),
							},
						},
					},
				},
			},
			expected: &corev1.Probe{
				ProbeHandler: corev1.ProbeHandler{
					HTTPGet: &corev1.HTTPGetAction{
						Path: "/readyz",
						Port: intstr.FromInt32(9091),
					},
				},
				InitialDelaySeconds: 10,
			},
		},
		{
			name: "custom path is set in readinessProbe, custom probe with path is returned",
			nProxyCfg: &graph.EffectiveNginxProxy{
				Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
					Deployment: &ngfAPIv1alpha2.DeploymentSpec{
						Container: ngfAPIv1alpha2.ContainerSpec{
							ReadinessProbe: &ngfAPIv1alpha2.ReadinessProbeSpec{
								Port:                helpers.GetPointer[int32](8080),
								Path:                helpers.GetPointer("/custom/health"),
								InitialDelaySeconds: helpers.GetPointer[int32](5),
							},
						},
					},
				},
			},
			expected: &corev1.Probe{
				ProbeHandler: corev1.ProbeHandler{
					HTTPGet: &corev1.HTTPGetAction{
						Path: "/custom/health",
						Port: intstr.FromInt32(8080),
					},
				},
				InitialDelaySeconds: 5,
			},
		},
		{
			name: "daemonset with custom readiness probe configuration",
			nProxyCfg: &graph.EffectiveNginxProxy{
				Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
					DaemonSet: &ngfAPIv1alpha2.DaemonSetSpec{
						Container: ngfAPIv1alpha2.ContainerSpec{
							ReadinessProbe: &ngfAPIv1alpha2.ReadinessProbeSpec{
								Port: helpers.GetPointer[int32](7777),
								Path: helpers.GetPointer("/status"),
							},
						},
					},
				},
			},
			expected: &corev1.Probe{
				ProbeHandler: corev1.ProbeHandler{
					HTTPGet: &corev1.HTTPGetAction{
						Path: "/status",
						Port: intstr.FromInt32(7777),
					},
				},
				InitialDelaySeconds: 3,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			probe := provisioner.buildReadinessProbe(tt.nProxyCfg)
			g.Expect(probe).To(Equal(tt.expected))
		})
	}
}

func TestNginxImage(t *testing.T) {
	t.Parallel()

	const defaultImage = "ghcr.io/nginx/nginx-gateway-fabric/nginx:1.0.0"

	patch := func(patchType ngfAPIv1alpha2.PatchType, raw string) []ngfAPIv1alpha2.Patch {
		return []ngfAPIv1alpha2.Patch{{Type: helpers.GetPointer(patchType), Value: &apiextv1.JSON{Raw: []byte(raw)}}}
	}
	imagePatch := func(image string) string {
		return `{"spec":{"template":{"spec":{"containers":[{"name":"nginx","image":"` + image + `"}]}}}}`
	}

	tests := []struct {
		kubernetes    *ngfAPIv1alpha2.KubernetesSpec
		name          string
		expectedImage string
		patchFails    bool
	}{
		{
			name:          "no NginxProxy config",
			expectedImage: defaultImage,
		},
		{
			name: "configured image",
			kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
				Deployment: &ngfAPIv1alpha2.DeploymentSpec{
					Container: ngfAPIv1alpha2.ContainerSpec{
						Image: &ngfAPIv1alpha2.Image{
							Repository: helpers.GetPointer("custom"),
							Tag:        helpers.GetPointer("2.0.0"),
						},
					},
				},
			},
			expectedImage: "custom:2.0.0",
		},
		{
			name: "Deployment strategic merge patch changes the image",
			kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
				Deployment: &ngfAPIv1alpha2.DeploymentSpec{
					Patches: patch(ngfAPIv1alpha2.PatchTypeStrategicMerge, imagePatch("patched-nginx:1.0.0")),
				},
			},
			expectedImage: "patched-nginx:1.0.0",
		},
		{
			name: "Deployment JSON patch changes the image",
			kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
				Deployment: &ngfAPIv1alpha2.DeploymentSpec{
					Patches: patch(
						ngfAPIv1alpha2.PatchTypeJSONPatch,
						`[{"op":"replace","path":"/spec/template/spec/containers/0/image","value":"patched-nginx:2.0.0"}]`,
					),
				},
			},
			expectedImage: "patched-nginx:2.0.0",
		},
		{
			name: "DaemonSet patch changes the image",
			kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
				DaemonSet: &ngfAPIv1alpha2.DaemonSetSpec{
					Patches: patch(ngfAPIv1alpha2.PatchTypeStrategicMerge, imagePatch("patched-nginx:3.0.0")),
				},
			},
			expectedImage: "patched-nginx:3.0.0",
		},
		{
			name: "failed patch leaves the unpatched image that is provisioned",
			kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
				Deployment: &ngfAPIv1alpha2.DeploymentSpec{
					Patches: patch(ngfAPIv1alpha2.PatchType("unsupported"), imagePatch("patched-nginx:4.0.0")),
				},
			},
			expectedImage: defaultImage,
			patchFails:    true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			agentTLSSecret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: agentTLSTestSecretName, Namespace: ngfNamespace},
				Data:       map[string][]byte{secrets.TLSCertKey: []byte("tls")},
			}
			provisioner := &NginxProvisioner{
				cfg: Config{
					GatewayPodConfig: &config.GatewayPodConfig{
						Namespace: ngfNamespace,
						Version:   "1.0.0",
						Image:     "ngf-image",
					},
					AgentTLSSecretName: agentTLSTestSecretName,
					AgentLabels:        make(map[string]string),
				},
				baseLabelSelector: metav1.LabelSelector{MatchLabels: map[string]string{"app": "nginx"}},
				k8sClient:         createFakeClientWithScheme(agentTLSSecret),
			}
			source := &gatewayv1.Gateway{
				ObjectMeta: metav1.ObjectMeta{Name: "gw", Namespace: "default"},
				Spec:       gatewayv1.GatewaySpec{Listeners: []gatewayv1.Listener{{Port: 80}}},
			}
			var nProxyCfg *graph.EffectiveNginxProxy
			if test.kubernetes != nil {
				nProxyCfg = &graph.EffectiveNginxProxy{Kubernetes: test.kubernetes}
			}
			listeners := graphListenersFromGateway(source)

			image := provisioner.NginxImage(
				&graph.Gateway{Source: source, Listeners: listeners, EffectiveNginxProxy: nProxyCfg},
				"gw-nginx",
			)
			g.Expect(image).To(Equal(test.expectedImage))

			objects, err := provisioner.buildNginxResourceObjects("gw-nginx", source, nProxyCfg, listeners, nil)
			if test.patchFails {
				g.Expect(err).To(HaveOccurred())
			} else {
				g.Expect(err).ToNot(HaveOccurred())
			}

			var template corev1.PodTemplateSpec
			if daemonSet := findDaemonSet(objects); daemonSet != nil {
				template = daemonSet.Spec.Template
			} else {
				template = findDeployment(objects).Spec.Template
			}
			g.Expect(template.Spec.Containers[0].Image).To(Equal(image))
			if test.patchFails {
				g.Expect(template.Annotations).ToNot(HaveKey(nginxTypes.NginxImageAnnotation))
			} else {
				g.Expect(template.Annotations).To(HaveKeyWithValue(nginxTypes.NginxImageAnnotation, image))
			}
		})
	}
}

func TestBuildNginxResourceObjects_Patches(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	agentTLSSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      agentTLSTestSecretName,
			Namespace: ngfNamespace,
		},
		Data: map[string][]byte{secrets.TLSCertKey: []byte("tls")},
	}
	fakeClient := createFakeClientWithScheme(agentTLSSecret)

	provisioner := &NginxProvisioner{
		cfg: Config{
			GatewayPodConfig: &config.GatewayPodConfig{
				Namespace: ngfNamespace,
				Version:   "1.0.0",
				Image:     "ngf-image",
			},
			AgentTLSSecretName: agentTLSTestSecretName,
			AgentLabels:        make(map[string]string),
		},
		baseLabelSelector: metav1.LabelSelector{
			MatchLabels: map[string]string{
				"app": "nginx",
			},
		},
		k8sClient: fakeClient,
	}

	gateway := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "gw",
			Namespace: "default",
		},
		Spec: gatewayv1.GatewaySpec{
			Listeners: []gatewayv1.Listener{
				{
					Port: 80,
				},
				{
					Port: 8888,
				},
			},
		},
	}

	// Test successful patches with all three resource types and all patch types
	nProxyCfg := &graph.EffectiveNginxProxy{
		Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
			Service: &ngfAPIv1alpha2.ServiceSpec{
				Patches: []ngfAPIv1alpha2.Patch{
					{
						Type: helpers.GetPointer(ngfAPIv1alpha2.PatchTypeStrategicMerge),
						Value: &apiextv1.JSON{
							Raw: []byte(`{"metadata":{"labels":{"svc-strategic":"true"}}}`),
						},
					},
					{
						Type: helpers.GetPointer(ngfAPIv1alpha2.PatchTypeMerge),
						Value: &apiextv1.JSON{
							Raw: []byte(`{"metadata":{"labels":{"svc-merge":"true"}}}`),
						},
					},
					{
						Type: helpers.GetPointer(ngfAPIv1alpha2.PatchTypeJSONPatch),
						Value: &apiextv1.JSON{
							Raw: []byte(`[{"op": "add", "path": "/metadata/labels/svc-json", "value": "true"}]`),
						},
					},
				},
			},
			Deployment: &ngfAPIv1alpha2.DeploymentSpec{
				Patches: []ngfAPIv1alpha2.Patch{
					{
						Type: helpers.GetPointer(ngfAPIv1alpha2.PatchTypeStrategicMerge),
						Value: &apiextv1.JSON{
							Raw: []byte(`{"metadata":{"labels":{"dep-patched":"true"}},"spec":{"replicas":3,` +
								`"template":{"spec":{"containers":[{"name":"nginx","image":"patched-nginx:1.0.0"}]}}}}`),
						},
					},
				},
			},
		},
	}

	objects, err := provisioner.buildNginxResourceObjects(
		"gw-nginx",
		gateway,
		nProxyCfg,
		graphListenersFromGateway(gateway),
		nil,
	)
	g.Expect(err).ToNot(HaveOccurred())
	g.Expect(objects).To(HaveLen(6))

	// Find and validate service
	var svc *corev1.Service
	for _, obj := range objects {
		if s, ok := obj.(*corev1.Service); ok {
			svc = s
			break
		}
	}
	g.Expect(svc).ToNot(BeNil())
	g.Expect(svc.Labels).To(HaveKeyWithValue("svc-strategic", "true"))
	g.Expect(svc.Labels).To(HaveKeyWithValue("svc-merge", "true"))
	g.Expect(svc.Labels).To(HaveKeyWithValue("svc-json", "true"))

	// Find and validate deployment
	dep := findDeployment(objects)
	g.Expect(dep).ToNot(BeNil())
	g.Expect(dep.Labels).To(HaveKeyWithValue("dep-patched", "true"))
	g.Expect(dep.Spec.Replicas).To(Equal(helpers.GetPointer(int32(3))))
	g.Expect(dep.Spec.Template.Annotations).To(HaveKeyWithValue(nginxTypes.NginxImageAnnotation, "patched-nginx:1.0.0"))

	// Test that a later patch overrides a field set by an earlier patch
	nProxyCfg = &graph.EffectiveNginxProxy{
		Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
			Service: &ngfAPIv1alpha2.ServiceSpec{
				Patches: []ngfAPIv1alpha2.Patch{
					{
						Type: helpers.GetPointer(ngfAPIv1alpha2.PatchTypeStrategicMerge),
						Value: &apiextv1.JSON{
							Raw: []byte(`{"metadata":{"labels":{"override-label":"first"}}}`),
						},
					},
					{
						Type: helpers.GetPointer(ngfAPIv1alpha2.PatchTypeStrategicMerge),
						Value: &apiextv1.JSON{
							Raw: []byte(`{"metadata":{"labels":{"override-label":"second"}}}`),
						},
					},
				},
			},
		},
	}

	objects, err = provisioner.buildNginxResourceObjects(
		"gw-nginx",
		gateway,
		nProxyCfg,
		graphListenersFromGateway(gateway),
		nil,
	)
	g.Expect(err).ToNot(HaveOccurred())
	g.Expect(objects).To(HaveLen(6))

	// Find and validate service label override
	svc = nil
	for _, obj := range objects {
		if s, ok := obj.(*corev1.Service); ok {
			svc = s
			break
		}
	}
	g.Expect(svc).ToNot(BeNil())
	g.Expect(svc.Labels).To(HaveKeyWithValue("override-label", "second"))

	// Test successful daemonset patch
	nProxyCfg = &graph.EffectiveNginxProxy{
		Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
			DaemonSet: &ngfAPIv1alpha2.DaemonSetSpec{
				Patches: []ngfAPIv1alpha2.Patch{
					{
						Type: helpers.GetPointer(ngfAPIv1alpha2.PatchTypeStrategicMerge),
						Value: &apiextv1.JSON{
							Raw: []byte(`{"metadata":{"labels":{"ds-patched":"true"}}}`),
						},
					},
				},
			},
		},
	}

	objects, err = provisioner.buildNginxResourceObjects(
		"gw-nginx",
		gateway,
		nProxyCfg,
		graphListenersFromGateway(gateway),
		nil,
	)
	g.Expect(err).ToNot(HaveOccurred())
	g.Expect(objects).To(HaveLen(6))

	// Find and validate daemonset
	var ds *appsv1.DaemonSet
	for _, obj := range objects {
		if d, ok := obj.(*appsv1.DaemonSet); ok {
			ds = d
			break
		}
	}
	g.Expect(ds).ToNot(BeNil())
	g.Expect(ds.Labels).To(HaveKeyWithValue("ds-patched", "true"))

	// Test error cases - invalid patches should return objects and errors
	nProxyCfg = &graph.EffectiveNginxProxy{
		Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
			Service: &ngfAPIv1alpha2.ServiceSpec{
				Patches: []ngfAPIv1alpha2.Patch{
					{
						Type: helpers.GetPointer(ngfAPIv1alpha2.PatchTypeStrategicMerge),
						Value: &apiextv1.JSON{
							Raw: []byte(`{"invalid json":`),
						},
					},
				},
			},
			Deployment: &ngfAPIv1alpha2.DeploymentSpec{
				Patches: []ngfAPIv1alpha2.Patch{
					{
						Type: helpers.GetPointer(ngfAPIv1alpha2.PatchTypeJSONPatch),
						Value: &apiextv1.JSON{
							Raw: []byte(`[{"op": "invalid", "path": "/test"}]`),
						},
					},
				},
			},
		},
	}

	objects, err = provisioner.buildNginxResourceObjects(
		"gw-nginx",
		gateway,
		nProxyCfg,
		graphListenersFromGateway(gateway),
		nil,
	)
	g.Expect(err).To(HaveOccurred())
	g.Expect(err.Error()).To(ContainSubstring("failed to apply service patches"))
	g.Expect(err.Error()).To(ContainSubstring("failed to apply deployment patches"))
	g.Expect(objects).To(HaveLen(6)) // Objects should still be returned

	// Test unsupported patch type
	nProxyCfg = &graph.EffectiveNginxProxy{
		Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
			Service: &ngfAPIv1alpha2.ServiceSpec{
				Patches: []ngfAPIv1alpha2.Patch{
					{
						Type: helpers.GetPointer(ngfAPIv1alpha2.PatchType("unsupported")),
						Value: &apiextv1.JSON{
							Raw: []byte(`{"metadata":{"labels":{"test":"true"}}}`),
						},
					},
				},
			},
		},
	}

	objects, err = provisioner.buildNginxResourceObjects(
		"gw-nginx",
		gateway,
		nProxyCfg,
		graphListenersFromGateway(gateway),
		nil,
	)
	g.Expect(err).To(HaveOccurred())
	g.Expect(err.Error()).To(ContainSubstring("unsupported patch type"))
	g.Expect(objects).To(HaveLen(6))

	// Test edge cases - nil values and empty patches should be ignored
	nProxyCfg = &graph.EffectiveNginxProxy{
		Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
			Service: &ngfAPIv1alpha2.ServiceSpec{
				Patches: []ngfAPIv1alpha2.Patch{
					{
						Type:  helpers.GetPointer(ngfAPIv1alpha2.PatchTypeStrategicMerge),
						Value: nil, // Should be ignored
					},
					{
						Type: helpers.GetPointer(ngfAPIv1alpha2.PatchTypeStrategicMerge),
						Value: &apiextv1.JSON{
							Raw: []byte(""), // Should be ignored
						},
					},
				},
			},
		},
	}

	objects, err = provisioner.buildNginxResourceObjects(
		"gw-nginx",
		gateway,
		nProxyCfg,
		graphListenersFromGateway(gateway),
		nil,
	)
	g.Expect(err).ToNot(HaveOccurred())
	g.Expect(objects).To(HaveLen(6))

	// Find service and verify no patches were applied
	for _, obj := range objects {
		if s, ok := obj.(*corev1.Service); ok {
			svc = s
			break
		}
	}
	g.Expect(svc).ToNot(BeNil())
	g.Expect(svc.Labels).ToNot(HaveKey("patched")) // Should not have patch-related labels

	// Test that Service patches don't affect Deployment labels and vice versa (cross-contamination)
	nProxyCfg = &graph.EffectiveNginxProxy{
		Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
			Service: &ngfAPIv1alpha2.ServiceSpec{
				Patches: []ngfAPIv1alpha2.Patch{
					{
						Type: helpers.GetPointer(ngfAPIv1alpha2.PatchTypeStrategicMerge),
						Value: &apiextv1.JSON{
							Raw: []byte(`{"metadata":{"labels":{"service-only":"true"}}}`),
						},
					},
				},
			},
			Deployment: &ngfAPIv1alpha2.DeploymentSpec{
				Patches: []ngfAPIv1alpha2.Patch{
					{
						Type: helpers.GetPointer(ngfAPIv1alpha2.PatchTypeStrategicMerge),
						Value: &apiextv1.JSON{
							Raw: []byte(`{"metadata":{"labels":{"deployment-only":"true"}}}`),
						},
					},
				},
			},
		},
	}

	objects, err = provisioner.buildNginxResourceObjects(
		"gw-nginx",
		gateway,
		nProxyCfg,
		graphListenersFromGateway(gateway),
		nil,
	)
	g.Expect(err).ToNot(HaveOccurred())
	g.Expect(objects).To(HaveLen(6))

	// Find and validate service - should only have service-specific labels
	svc = nil
	for _, obj := range objects {
		if s, ok := obj.(*corev1.Service); ok {
			svc = s
			break
		}
	}
	g.Expect(svc).ToNot(BeNil())
	g.Expect(svc.Labels).To(HaveKeyWithValue("service-only", "true"))
	g.Expect(svc.Labels).ToNot(HaveKey("deployment-only"))

	// Find and validate deployment - should only have deployment-specific labels
	dep = findDeployment(objects)
	g.Expect(dep).ToNot(BeNil())
	g.Expect(dep.Labels).To(HaveKeyWithValue("deployment-only", "true"))
	g.Expect(dep.Labels).ToNot(HaveKey("service-only"))

	// Both should still have the common base labels
	g.Expect(svc.Labels).To(HaveKeyWithValue("app", "nginx"))
	g.Expect(dep.Labels).To(HaveKeyWithValue("app", "nginx"))

	// Test that a patch cannot move the Deployment to the control plane's namespace or run it under the
	// control plane's service account
	nProxyCfg = &graph.EffectiveNginxProxy{
		Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
			Deployment: &ngfAPIv1alpha2.DeploymentSpec{
				Patches: []ngfAPIv1alpha2.Patch{
					{
						Type: helpers.GetPointer(ngfAPIv1alpha2.PatchTypeMerge),
						Value: &apiextv1.JSON{
							Raw: []byte(`{"metadata":{"namespace":"` + ngfNamespace + `","name":"stolen-nginx"},` +
								`"spec":{"template":{"spec":{"serviceAccountName":"ngf-nginx-gateway-fabric"}}}}`),
						},
					},
				},
			},
		},
	}

	objects, err = provisioner.buildNginxResourceObjects(
		"gw-nginx",
		gateway,
		nProxyCfg,
		graphListenersFromGateway(gateway),
		nil,
	)
	g.Expect(err).To(HaveOccurred())
	g.Expect(err.Error()).To(ContainSubstring("failed to apply deployment patches"))

	dep = findDeployment(objects)
	g.Expect(dep).ToNot(BeNil())
	g.Expect(dep.Name).To(Equal("gw-nginx"))
	g.Expect(dep.Namespace).To(Equal(gateway.Namespace))
	g.Expect(dep.Labels).To(HaveKeyWithValue("app", "nginx"))
	g.Expect(dep.Spec.Template.Spec.ServiceAccountName).To(Equal("gw-nginx"))
	g.Expect(dep.OwnerReferences).To(HaveLen(1))
	g.Expect(dep.OwnerReferences[0].Name).To(Equal(gateway.Name))
}

func TestApplyPatches(t *testing.T) {
	t.Parallel()

	deployment := func() client.Object {
		return &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "gw-nginx",
				Namespace: "default",
				Labels:    map[string]string{"app": "nginx"},
			},
		}
	}
	service := func() client.Object {
		return &corev1.Service{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "gw-nginx",
				Namespace: "default",
			},
		}
	}

	patches := func(patchType ngfAPIv1alpha2.PatchType, raw string) []ngfAPIv1alpha2.Patch {
		return []ngfAPIv1alpha2.Patch{
			{
				Type:  helpers.GetPointer(patchType),
				Value: &apiextv1.JSON{Raw: []byte(raw)},
			},
		}
	}

	tests := []struct {
		name    string
		newObj  func() client.Object
		patches []ngfAPIv1alpha2.Patch
		valid   bool
	}{
		{
			name:    "strategic merge patch adds a label",
			newObj:  deployment,
			patches: patches(ngfAPIv1alpha2.PatchTypeStrategicMerge, `{"metadata":{"labels":{"patched":"true"}}}`),
			valid:   true,
		},
		{
			name:    "merge patch sets the namespace to its current value",
			newObj:  deployment,
			patches: patches(ngfAPIv1alpha2.PatchTypeMerge, `{"metadata":{"namespace":"default"}}`),
			valid:   true,
		},
		{
			name:    "strategic merge patch moves the object to another namespace",
			newObj:  deployment,
			patches: patches(ngfAPIv1alpha2.PatchTypeStrategicMerge, `{"metadata":{"namespace":"nginx-gateway"}}`),
		},
		{
			name:    "merge patch moves the object to another namespace",
			newObj:  deployment,
			patches: patches(ngfAPIv1alpha2.PatchTypeMerge, `{"metadata":{"namespace":"nginx-gateway"}}`),
		},
		{
			name:   "JSON patch moves the object to another namespace",
			newObj: deployment,
			patches: patches(
				ngfAPIv1alpha2.PatchTypeJSONPatch,
				`[{"op":"replace","path":"/metadata/namespace","value":"nginx-gateway"}]`,
			),
		},
		{
			name:    "merge patch renames the object",
			newObj:  deployment,
			patches: patches(ngfAPIv1alpha2.PatchTypeMerge, `{"metadata":{"name":"other-nginx"}}`),
		},
		{
			name:   "JSON patch deletes the metadata",
			newObj: deployment,
			patches: patches(
				ngfAPIv1alpha2.PatchTypeJSONPatch,
				`[{"op":"remove","path":"/metadata"}]`,
			),
		},
		{
			name:    "merge patch deletes the metadata",
			newObj:  deployment,
			patches: patches(ngfAPIv1alpha2.PatchTypeMerge, `{"metadata":null}`),
		},
		{
			name:    "merge patch moves a Service to another namespace",
			newObj:  service,
			patches: patches(ngfAPIv1alpha2.PatchTypeMerge, `{"metadata":{"namespace":"nginx-gateway"}}`),
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			baseline := test.newObj()
			obj := test.newObj()
			err := applyPatches(obj, test.patches)

			if test.valid {
				g.Expect(err).ToNot(HaveOccurred())
				g.Expect(client.ObjectKeyFromObject(obj)).To(Equal(client.ObjectKeyFromObject(baseline)))
				return
			}

			g.Expect(err).To(HaveOccurred())
			g.Expect(err.Error()).To(ContainSubstring("must not change metadata.name or metadata.namespace"))
			g.Expect(obj).To(Equal(baseline), "a rejected patch must leave the object unmodified")
		})
	}
}

func TestOwnerReferencesAreSet(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	gateway := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "my-gateway",
			Namespace: "default",
			UID:       "gateway-uid-123",
			Labels:    map[string]string{"app": "nginx"},
		},
		Spec: gatewayv1.GatewaySpec{
			Listeners: []gatewayv1.Listener{
				{
					Name:     "http",
					Port:     80,
					Protocol: gatewayv1.HTTPProtocolType,
				},
			},
		},
	}

	// Create all secrets that the provisioner needs
	agentTLSSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      agentTLSTestSecretName,
			Namespace: ngfNamespace,
		},
		Data: map[string][]byte{
			"tls.crt": []byte("cert"),
			"tls.key": []byte("key"),
		},
		Type: corev1.SecretTypeTLS,
	}

	dockerSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      dockerTestSecretName,
			Namespace: ngfNamespace,
		},
		Data: map[string][]byte{
			".dockerconfigjson": []byte("{}"),
		},
		Type: corev1.SecretTypeDockerConfigJson,
	}

	jwtSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      jwtTestSecretName,
			Namespace: ngfNamespace,
		},
		Data: map[string][]byte{
			"license.jwt": []byte("jwt-token"),
		},
		Type: corev1.SecretTypeOpaque,
	}

	caSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      caTestSecretName,
			Namespace: ngfNamespace,
		},
		Data: map[string][]byte{
			"ca.crt": []byte("ca-cert"),
		},
		Type: corev1.SecretTypeOpaque,
	}

	clientSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      clientTestSecretName,
			Namespace: ngfNamespace,
		},
		Data: map[string][]byte{
			"tls.crt": []byte("client-cert"),
			"tls.key": []byte("client-key"),
		},
		Type: corev1.SecretTypeTLS,
	}

	dataplaneKeySecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      dataplaneKeySecretName,
			Namespace: ngfNamespace,
		},
		Data: map[string][]byte{
			secrets.DataplaneSecretKey: []byte("key"),
		},
		Type: corev1.SecretTypeOpaque,
	}

	provisioner, _, _ := defaultNginxProvisioner(
		gateway,
		agentTLSSecret,
		dockerSecret,
		jwtSecret,
		caSecret,
		clientSecret,
		dataplaneKeySecret,
	)

	resourceName := controller.CreateNginxResourceName(gateway.Name, "nginx")

	// Build resources. An ExternalLoadBalancer is attached so the external load balancer object is
	// among them and is covered by the owner reference check below.
	provisioner.cfg.ExternalLoadBalancer = true
	objects, err := provisioner.buildNginxResourceObjects(
		resourceName,
		gateway,
		nil,
		graphListenersFromGateway(gateway),
		elbWithGatewayLink(&ngfAPIv1alpha1.GatewayLinkConfig{
			VirtualServerAddress: helpers.GetPointer("10.0.0.1"),
		}),
	)
	g.Expect(err).ToNot(HaveOccurred())
	g.Expect(objects).ToNot(BeEmpty())

	// Verify each object has one owner reference
	for _, obj := range objects {
		ownerRefs := obj.GetOwnerReferences()
		g.Expect(ownerRefs).To(HaveLen(1))
		g.Expect(ownerRefs[0].Kind).To(Equal("Gateway"))
		g.Expect(ownerRefs[0].Name).To(Equal("my-gateway"))
		g.Expect(ownerRefs[0].UID).To(Equal(types.UID("gateway-uid-123")))
		g.Expect(ownerRefs[0].Controller).ToNot(BeNil())
		g.Expect(*ownerRefs[0].Controller).To(BeTrue())
		g.Expect(ownerRefs[0].BlockOwnerDeletion).ToNot(BeNil())
		g.Expect(*ownerRefs[0].BlockOwnerDeletion).To(BeTrue())
	}
}

func TestBuildNginxResourceObjects_LoadBalancerClass(t *testing.T) {
	t.Parallel()

	const ctlrName = "gateway.nginx.org/test-controller"

	makeProvisioner := func(gatewayCtlrName string) *NginxProvisioner {
		// Create a fresh secret per call so parallel subtests don't share a mutable object.
		// The fake client builder writes ResourceVersion on the objects passed to it, which
		// causes a data race when the same object pointer is used concurrently.
		agentTLSSecret := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name:      agentTLSTestSecretName,
				Namespace: ngfNamespace,
			},
			Data: map[string][]byte{secrets.TLSCertKey: []byte("tls")},
		}
		return &NginxProvisioner{
			cfg: Config{
				GatewayPodConfig: &config.GatewayPodConfig{
					Namespace: ngfNamespace,
					Version:   "1.0.0",
				},
				AgentTLSSecretName: agentTLSTestSecretName,
				AgentLabels:        make(map[string]string),
				GatewayCtlrName:    gatewayCtlrName,
			},
			baseLabelSelector: metav1.LabelSelector{
				MatchLabels: map[string]string{"app": "nginx"},
			},
			k8sClient: createFakeClientWithScheme(agentTLSSecret),
		}
	}

	ipAddresses := []gatewayv1.GatewaySpecAddress{
		{Type: helpers.GetPointer(gatewayv1.IPAddressType), Value: "10.0.0.1"},
	}

	tests := []struct {
		nProxyCfg                     *graph.EffectiveNginxProxy
		expectedLBClass               *string
		name                          string
		gatewayCtlrName               string
		expectedExternalTrafficPolicy corev1.ServiceExternalTrafficPolicy
		gatewayAddresses              []gatewayv1.GatewaySpecAddress
	}{
		{
			name:                          "LB service + IP addresses + no user LBClass → LoadBalancerClass nil",
			gatewayCtlrName:               ctlrName,
			gatewayAddresses:              ipAddresses,
			nProxyCfg:                     nil,
			expectedLBClass:               nil,
			expectedExternalTrafficPolicy: defaultServicePolicy,
		},
		{
			name:             "LB service + IP addresses + user LBClass in nProxyCfg → respects user LBClass",
			gatewayCtlrName:  ctlrName,
			gatewayAddresses: ipAddresses,
			nProxyCfg: &graph.EffectiveNginxProxy{
				Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
					Service: &ngfAPIv1alpha2.ServiceSpec{
						LoadBalancerClass: helpers.GetPointer("custom-lb-class"),
					},
				},
			},
			expectedLBClass:               helpers.GetPointer("custom-lb-class"),
			expectedExternalTrafficPolicy: defaultServicePolicy,
		},
		{
			name:                          "LB service + no IP addresses → LoadBalancerClass nil",
			gatewayCtlrName:               ctlrName,
			gatewayAddresses:              nil,
			nProxyCfg:                     nil,
			expectedLBClass:               nil,
			expectedExternalTrafficPolicy: defaultServicePolicy,
		},
		{
			name:             "ClusterIP service + IP addresses → LoadBalancerClass nil, ExternalTrafficPolicy Local",
			gatewayCtlrName:  ctlrName,
			gatewayAddresses: ipAddresses,
			nProxyCfg: &graph.EffectiveNginxProxy{
				Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
					Service: &ngfAPIv1alpha2.ServiceSpec{
						ServiceType: helpers.GetPointer(ngfAPIv1alpha2.ServiceTypeClusterIP),
					},
				},
			},
			expectedLBClass:               nil,
			expectedExternalTrafficPolicy: defaultServicePolicy,
		},
		{
			name:             "ClusterIP service + no IP addresses → LoadBalancerClass nil, ExternalTrafficPolicy unset",
			gatewayCtlrName:  ctlrName,
			gatewayAddresses: nil,
			nProxyCfg: &graph.EffectiveNginxProxy{
				Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
					Service: &ngfAPIv1alpha2.ServiceSpec{
						ServiceType: helpers.GetPointer(ngfAPIv1alpha2.ServiceTypeClusterIP),
					},
				},
			},
			expectedLBClass:               nil,
			expectedExternalTrafficPolicy: "",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			provisioner := makeProvisioner(test.gatewayCtlrName)

			gateway := &gatewayv1.Gateway{
				ObjectMeta: metav1.ObjectMeta{Name: "gw", Namespace: "default"},
				Spec: gatewayv1.GatewaySpec{
					Listeners: []gatewayv1.Listener{{Port: 80}},
					Addresses: test.gatewayAddresses,
				},
			}

			objects, err := provisioner.buildNginxResourceObjects(
				"gw-nginx",
				gateway,
				test.nProxyCfg,
				graphListenersFromGateway(gateway),
				nil,
			)
			g.Expect(err).ToNot(HaveOccurred())

			var svc *corev1.Service
			for _, obj := range objects {
				if s, ok := obj.(*corev1.Service); ok {
					svc = s
					break
				}
			}
			g.Expect(svc).ToNot(BeNil())
			if test.gatewayAddresses == nil {
				g.Expect(svc.Spec.ExternalIPs).To(BeNil())
			} else {
				g.Expect(svc.Spec.ExternalIPs).To(Equal([]string{"10.0.0.1"}))
			}
			if test.expectedLBClass == nil {
				g.Expect(svc.Spec.LoadBalancerClass).To(BeNil())
			} else {
				g.Expect(svc.Spec.LoadBalancerClass).ToNot(BeNil())
				g.Expect(*svc.Spec.LoadBalancerClass).To(Equal(*test.expectedLBClass))
			}
			g.Expect(svc.Spec.ExternalTrafficPolicy).To(Equal(test.expectedExternalTrafficPolicy))
		})
	}
}

func TestBuildNginxResourceObjects_WAF(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	agentTLSSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      agentTLSTestSecretName,
			Namespace: ngfNamespace,
		},
		Data: map[string][]byte{secrets.TLSCertKey: []byte("tls")},
	}
	jwtSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      jwtTestSecretName,
			Namespace: ngfNamespace,
		},
		Data: map[string][]byte{secrets.LicenseJWTKey: []byte("jwt")},
	}
	fakeClient := createFakeClientWithScheme(agentTLSSecret, jwtSecret)

	provisioner := &NginxProvisioner{
		cfg: Config{
			Plus: true,
			PlusUsageConfig: &config.UsageReportConfig{
				SecretName: jwtTestSecretName,
			},
			GatewayPodConfig: &config.GatewayPodConfig{
				Namespace: ngfNamespace,
				Version:   "1.0.0",
			},
			AgentTLSSecretName: agentTLSTestSecretName,
			AgentLabels:        make(map[string]string),
		},
		k8sClient: fakeClient,
		baseLabelSelector: metav1.LabelSelector{
			MatchLabels: map[string]string{"app": "nginx"},
		},
	}

	gateway := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "gw",
			Namespace: "default",
		},
		Spec: gatewayv1.GatewaySpec{
			Listeners: []gatewayv1.Listener{{Port: 80}},
		},
	}

	resourceName := "gw-nginx"
	nProxyCfg := &graph.EffectiveNginxProxy{
		WAF: &ngfAPIv1alpha2.WAFSpec{Enable: helpers.GetPointer(true)},
		Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
			Deployment: &ngfAPIv1alpha2.DeploymentSpec{
				WAFContainers: &ngfAPIv1alpha2.WAFContainerSpec{
					Enforcer: &ngfAPIv1alpha2.WAFContainerConfig{
						Image: &ngfAPIv1alpha2.Image{
							Repository: helpers.GetPointer("custom-registry/waf-enforcer"),
							Tag:        helpers.GetPointer("custom-tag"),
						},
						Resources: &corev1.ResourceRequirements{
							Requests: corev1.ResourceList{
								corev1.ResourceMemory: resource.MustParse("512Mi"),
								corev1.ResourceCPU:    resource.MustParse("200m"),
							},
						},
						VolumeMounts: []corev1.VolumeMount{
							{
								Name:      "waf-logs",
								MountPath: "/var/log/waf",
							},
						},
					},
					ConfigManager: &ngfAPIv1alpha2.WAFContainerConfig{
						Image: &ngfAPIv1alpha2.Image{
							Repository: helpers.GetPointer("custom-registry/waf-config-mgr"),
							Tag:        helpers.GetPointer("config-tag"),
						},
						Resources: &corev1.ResourceRequirements{
							Limits: corev1.ResourceList{
								corev1.ResourceCPU: resource.MustParse("300m"),
							},
						},
					},
				},
			},
		},
	}

	objects, err := provisioner.buildNginxResourceObjects(
		resourceName,
		gateway,
		nProxyCfg,
		graphListenersFromGateway(gateway),
		nil,
	)
	g.Expect(err).ToNot(HaveOccurred())

	// 2 secrets (agentTLS, JWT) + 1 mgmt-bootstrap secret + 2 configmaps + serviceaccount + service + deployment
	g.Expect(objects).To(HaveLen(8))

	dep := findDeployment(objects)
	agentCM := findAgentConfigMap(objects)
	g.Expect(dep).ToNot(BeNil())
	g.Expect(agentCM).ToNot(BeNil())

	// Verify agent ConfigMap contains WAF logs-nap feature
	g.Expect(agentCM.Data[configmaps.AgentConfKey]).To(ContainSubstring("- configuration"))
	g.Expect(agentCM.Data[configmaps.AgentConfKey]).To(ContainSubstring("- certificates"))
	g.Expect(agentCM.Data[configmaps.AgentConfKey]).To(ContainSubstring("- logs-nap"))

	template := dep.Spec.Template

	// Should have 3 containers: nginx + waf-enforcer + waf-config-mgr
	g.Expect(template.Spec.Containers).To(HaveLen(3))

	// Validate NGINX container (first container)
	nginxContainer := template.Spec.Containers[0]
	g.Expect(nginxContainer.Name).To(Equal("nginx"))
	g.Expect(nginxContainer.Image).To(Equal(fmt.Sprintf("%s:1.0.0", defaultNginxPlusWAFImagePath)))

	// Check NGINX container has WAF volume mounts
	wafVolumeMountNames := []string{
		"app-protect-bundles",
		"app-protect-config",
		"app-protect-bd-config",
		"app-protect-lock",
	}

	expectedNginxWAFMounts := map[string]string{
		"app-protect-bundles":   "/etc/app_protect/bundles",
		"app-protect-config":    "/opt/app_protect/config",
		"app-protect-bd-config": "/opt/app_protect/bd_config",
		"app-protect-lock":      "/opt/app_protect/lock",
	}

	for _, expectedMount := range wafVolumeMountNames {
		found := false
		for _, mount := range nginxContainer.VolumeMounts {
			if mount.Name == expectedMount {
				found = true
				g.Expect(mount.MountPath).To(Equal(expectedNginxWAFMounts[expectedMount]))
				break
			}
		}
		g.Expect(found).To(BeTrue(), "NGINX container missing WAF volume mount: %s", expectedMount)
	}

	// Validate WAF Enforcer container (second container)
	enforcerContainer := template.Spec.Containers[1]
	g.Expect(enforcerContainer.Name).To(Equal("waf-enforcer"))
	g.Expect(enforcerContainer.Image).To(Equal("custom-registry/waf-enforcer:custom-tag"))
	g.Expect(enforcerContainer.ImagePullPolicy).To(Equal(defaultImagePullPolicy))

	// Check enforcer resources
	g.Expect(enforcerContainer.Resources.Requests).To(HaveKey(corev1.ResourceMemory))
	g.Expect(enforcerContainer.Resources.Requests[corev1.ResourceMemory]).To(Equal(resource.MustParse("512Mi")))
	g.Expect(enforcerContainer.Resources.Requests[corev1.ResourceCPU]).To(Equal(resource.MustParse("200m")))

	// Check enforcer volume mounts (should have default + custom)
	g.Expect(enforcerContainer.VolumeMounts).To(HaveLen(2))

	// Default mount
	defaultMount := false
	customMount := false
	for _, mount := range enforcerContainer.VolumeMounts {
		if mount.Name == "app-protect-bd-config" && mount.MountPath == "/opt/app_protect/bd_config" {
			defaultMount = true
		}
		if mount.Name == "waf-logs" && mount.MountPath == "/var/log/waf" {
			customMount = true
		}
	}
	g.Expect(defaultMount).To(BeTrue())
	g.Expect(customMount).To(BeTrue())

	// Validate WAF Config Manager container (third container)
	configMgrContainer := template.Spec.Containers[2]
	g.Expect(configMgrContainer.Name).To(Equal("waf-config-mgr"))
	g.Expect(configMgrContainer.Image).To(Equal("custom-registry/waf-config-mgr:config-tag"))

	// Check config manager security context
	g.Expect(configMgrContainer.SecurityContext).ToNot(BeNil())
	g.Expect(configMgrContainer.SecurityContext.AllowPrivilegeEscalation).To(Equal(helpers.GetPointer(false)))
	g.Expect(configMgrContainer.SecurityContext.RunAsNonRoot).To(Equal(helpers.GetPointer(true)))
	g.Expect(configMgrContainer.SecurityContext.RunAsUser).To(Equal(helpers.GetPointer[int64](101)))
	g.Expect(configMgrContainer.SecurityContext.Capabilities.Drop).To(ContainElement(corev1.Capability("ALL")))

	// Check config manager resources
	g.Expect(configMgrContainer.Resources.Limits).To(HaveKey(corev1.ResourceCPU))
	g.Expect(configMgrContainer.Resources.Limits[corev1.ResourceCPU]).To(Equal(resource.MustParse("300m")))

	// Check config manager volume mounts (should have all 4 WAF volumes)
	g.Expect(configMgrContainer.VolumeMounts).To(HaveLen(4))

	expectedConfigMgrMounts := map[string]string{
		"app-protect-bd-config": "/opt/app_protect/bd_config",
		"app-protect-config":    "/opt/app_protect/config",
		"app-protect-bundles":   "/etc/app_protect/bundles",
		"app-protect-lock":      "/opt/app_protect/lock",
	}

	for _, mount := range configMgrContainer.VolumeMounts {
		expectedPath, exists := expectedConfigMgrMounts[mount.Name]
		g.Expect(exists).To(BeTrue(), "Unexpected volume mount in config manager: %s", mount.Name)
		g.Expect(mount.MountPath).To(Equal(expectedPath))
	}

	// Validate WAF volumes are present in pod spec
	volumeNames := make([]string, len(template.Spec.Volumes))
	for i, volume := range template.Spec.Volumes {
		volumeNames[i] = volume.Name
	}

	for _, expectedVolume := range wafVolumeMountNames {
		g.Expect(volumeNames).To(ContainElement(expectedVolume))
	}
}

func TestNginxContainerSecurityContext(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	provisioner := &NginxProvisioner{
		cfg: Config{
			GatewayPodConfig: &config.GatewayPodConfig{Version: "1.0.0"},
		},
	}

	container := provisioner.buildNginxContainer(nil, nil)
	g.Expect(container.SecurityContext).To(Equal(&corev1.SecurityContext{
		Capabilities: &corev1.Capabilities{
			Drop: []corev1.Capability{"ALL"},
		},
		AllowPrivilegeEscalation: helpers.GetPointer(false),
		ReadOnlyRootFilesystem:   helpers.GetPointer(true),
		RunAsGroup:               helpers.GetPointer[int64](1001),
		RunAsUser:                helpers.GetPointer[int64](101),
		SeccompProfile: &corev1.SeccompProfile{
			Type: corev1.SeccompProfileTypeRuntimeDefault,
		},
	}))
}

func TestInitContainerSecurityContext(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	provisioner := &NginxProvisioner{
		cfg: Config{
			GatewayPodConfig: &config.GatewayPodConfig{
				Version: "1.0.0",
				Image:   "ngf-image",
			},
			AgentLabels: make(map[string]string),
		},
	}

	initContainers := provisioner.buildInitContainers(nil)
	g.Expect(initContainers).To(HaveLen(1))
	g.Expect(initContainers[0].SecurityContext).To(Equal(&corev1.SecurityContext{
		Capabilities: &corev1.Capabilities{
			Drop: []corev1.Capability{"ALL"},
		},
		AllowPrivilegeEscalation: helpers.GetPointer(false),
		ReadOnlyRootFilesystem:   helpers.GetPointer(true),
		RunAsGroup:               helpers.GetPointer[int64](1001),
		RunAsUser:                helpers.GetPointer[int64](101),
		SeccompProfile: &corev1.SeccompProfile{
			Type: corev1.SeccompProfileTypeRuntimeDefault,
		},
	}))
}

func TestDetermineNginxImageName(t *testing.T) {
	t.Parallel()

	tests := []struct {
		nProxyCfg      *graph.EffectiveNginxProxy
		name           string
		version        string
		expectedImage  string
		expectedPolicy corev1.PullPolicy
		isPlus         bool
	}{
		{
			name:           "OSS default, no NginxProxy",
			nProxyCfg:      nil,
			isPlus:         false,
			version:        "1.0.0",
			expectedImage:  defaultNginxImagePath + ":1.0.0",
			expectedPolicy: defaultImagePullPolicy,
		},
		{
			name:           "Plus default, no NginxProxy",
			nProxyCfg:      nil,
			isPlus:         true,
			version:        "1.0.0",
			expectedImage:  defaultNginxPlusImagePath + ":1.0.0",
			expectedPolicy: defaultImagePullPolicy,
		},
		{
			name: "Plus WAF default, no container image override",
			nProxyCfg: &graph.EffectiveNginxProxy{
				WAF: &ngfAPIv1alpha2.WAFSpec{Enable: helpers.GetPointer(true)},
			},
			isPlus:         true,
			version:        "1.0.0",
			expectedImage:  defaultNginxPlusWAFImagePath + ":1.0.0",
			expectedPolicy: defaultImagePullPolicy,
		},
		{
			name: "Plus WAF with Helm-injected OSS default image should still use WAF image",
			nProxyCfg: &graph.EffectiveNginxProxy{
				WAF: &ngfAPIv1alpha2.WAFSpec{Enable: helpers.GetPointer(true)},
				Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
					Deployment: &ngfAPIv1alpha2.DeploymentSpec{
						Container: ngfAPIv1alpha2.ContainerSpec{
							Image: &ngfAPIv1alpha2.Image{
								Repository: helpers.GetPointer(defaultNginxImagePath),
								Tag:        helpers.GetPointer("edge"),
								PullPolicy: helpers.GetPointer(ngfAPIv1alpha2.PullAlways),
							},
						},
					},
				},
			},
			isPlus:         true,
			version:        "1.0.0",
			expectedImage:  defaultNginxPlusWAFImagePath + ":edge",
			expectedPolicy: corev1.PullAlways,
		},
		{
			name: "Plus WAF with explicit Plus image should preserve user choice",
			nProxyCfg: &graph.EffectiveNginxProxy{
				WAF: &ngfAPIv1alpha2.WAFSpec{Enable: helpers.GetPointer(true)},
				Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
					Deployment: &ngfAPIv1alpha2.DeploymentSpec{
						Container: ngfAPIv1alpha2.ContainerSpec{
							Image: &ngfAPIv1alpha2.Image{
								Repository: helpers.GetPointer(defaultNginxPlusImagePath),
							},
						},
					},
				},
			},
			isPlus:         true,
			version:        "2.0.0",
			expectedImage:  defaultNginxPlusImagePath + ":2.0.0",
			expectedPolicy: defaultImagePullPolicy,
		},
		{
			name: "Plus WAF with custom image should preserve user choice",
			nProxyCfg: &graph.EffectiveNginxProxy{
				WAF: &ngfAPIv1alpha2.WAFSpec{Enable: helpers.GetPointer(true)},
				Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
					Deployment: &ngfAPIv1alpha2.DeploymentSpec{
						Container: ngfAPIv1alpha2.ContainerSpec{
							Image: &ngfAPIv1alpha2.Image{
								Repository: helpers.GetPointer("my-registry.example.com/custom-nginx"),
								Tag:        helpers.GetPointer("custom-tag"),
							},
						},
					},
				},
			},
			isPlus:         true,
			version:        "1.0.0",
			expectedImage:  "my-registry.example.com/custom-nginx:custom-tag",
			expectedPolicy: defaultImagePullPolicy,
		},
		{
			name: "Plus WAF with DaemonSet and Helm-injected OSS default should still use WAF image",
			nProxyCfg: &graph.EffectiveNginxProxy{
				WAF: &ngfAPIv1alpha2.WAFSpec{Enable: helpers.GetPointer(true)},
				Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
					DaemonSet: &ngfAPIv1alpha2.DaemonSetSpec{
						Container: ngfAPIv1alpha2.ContainerSpec{
							Image: &ngfAPIv1alpha2.Image{
								Repository: helpers.GetPointer(defaultNginxImagePath),
							},
						},
					},
				},
			},
			isPlus:         true,
			version:        "1.0.0",
			expectedImage:  defaultNginxPlusWAFImagePath + ":1.0.0",
			expectedPolicy: defaultImagePullPolicy,
		},
		{
			name: "Plus without WAF and Helm-injected OSS default should use Plus image",
			nProxyCfg: &graph.EffectiveNginxProxy{
				Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
					Deployment: &ngfAPIv1alpha2.DeploymentSpec{
						Container: ngfAPIv1alpha2.ContainerSpec{
							Image: &ngfAPIv1alpha2.Image{
								Repository: helpers.GetPointer(defaultNginxImagePath),
							},
						},
					},
				},
			},
			isPlus:         true,
			version:        "1.0.0",
			expectedImage:  defaultNginxPlusImagePath + ":1.0.0",
			expectedPolicy: defaultImagePullPolicy,
		},
		{
			name: "Plus without WAF and custom image should preserve user choice",
			nProxyCfg: &graph.EffectiveNginxProxy{
				Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
					Deployment: &ngfAPIv1alpha2.DeploymentSpec{
						Container: ngfAPIv1alpha2.ContainerSpec{
							Image: &ngfAPIv1alpha2.Image{
								Repository: helpers.GetPointer("my-registry.example.com/my-nginx-plus"),
								Tag:        helpers.GetPointer("v2"),
							},
						},
					},
				},
			},
			isPlus:         true,
			version:        "1.0.0",
			expectedImage:  "my-registry.example.com/my-nginx-plus:v2",
			expectedPolicy: defaultImagePullPolicy,
		},
		{
			name: "Plus WAF with explicit Plus image via DaemonSet should preserve user choice",
			nProxyCfg: &graph.EffectiveNginxProxy{
				WAF: &ngfAPIv1alpha2.WAFSpec{Enable: helpers.GetPointer(true)},
				Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
					DaemonSet: &ngfAPIv1alpha2.DaemonSetSpec{
						Container: ngfAPIv1alpha2.ContainerSpec{
							Image: &ngfAPIv1alpha2.Image{
								Repository: helpers.GetPointer(defaultNginxPlusImagePath),
							},
						},
					},
				},
			},
			isPlus:         true,
			version:        "3.0.0",
			expectedImage:  defaultNginxPlusImagePath + ":3.0.0",
			expectedPolicy: defaultImagePullPolicy,
		},
		{
			name: "OSS with WAF enabled should not switch to WAF image",
			nProxyCfg: &graph.EffectiveNginxProxy{
				WAF: &ngfAPIv1alpha2.WAFSpec{Enable: helpers.GetPointer(true)},
			},
			isPlus:         false,
			version:        "1.0.0",
			expectedImage:  defaultNginxImagePath + ":1.0.0",
			expectedPolicy: defaultImagePullPolicy,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			image, pullPolicy := DetermineNginxImageName(test.nProxyCfg, test.isPlus, test.version)
			g.Expect(image).To(Equal(test.expectedImage))
			g.Expect(pullPolicy).To(Equal(test.expectedPolicy))
		})
	}
}

func TestBuildNginxServices_OwnerReferenceErrors(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	// A scheme without the Gateway type makes setting the owner reference fail.
	provisioner := &NginxProvisioner{
		serviceMonitorInstalled: true,
		k8sClient:               fake.NewClientBuilder().WithScheme(runtime.NewScheme()).Build(),
	}

	gateway := &gatewayv1.Gateway{ObjectMeta: metav1.ObjectMeta{Name: "gw", Namespace: "default"}}
	nProxyCfg := &graph.EffectiveNginxProxy{
		Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
			Deployment: &ngfAPIv1alpha2.DeploymentSpec{
				ServiceMonitor: &ngfAPIv1alpha2.ServiceMonitorSpec{Enable: true},
			},
		},
	}

	services, errs := provisioner.buildNginxServices(
		metav1.ObjectMeta{Name: "gw-nginx", Namespace: "default", Labels: map[string]string{}},
		gateway,
		nProxyCfg,
		[]portProtoEntry{{Port: 80, Protocol: corev1.ProtocolTCP}},
		0,
		map[string]string{"app": "nginx"},
	)

	// Both Services are still returned, and both errors are reported.
	g.Expect(services).To(HaveLen(2))
	g.Expect(errs).To(ConsistOf(
		MatchError(ContainSubstring("failed to set owner reference on Service gw-nginx:")),
		MatchError(ContainSubstring("failed to set owner reference on Service gw-nginx-metrics")),
	))
}

// TestBuildNginxResourceObjects_SelectorsMatchOnlyTheirService verifies that the IngressLink, which exposes
// the data plane through BIG-IP, selects only the traffic Service, and the ServiceMonitor only the metrics
// Service. The metrics endpoint is unauthenticated, so it must never become an IngressLink pool member.
func TestBuildNginxResourceObjects_SelectorsMatchOnlyTheirService(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	agentTLSSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: agentTLSTestSecretName, Namespace: ngfNamespace},
		Data:       map[string][]byte{secrets.TLSCertKey: []byte("tls")},
	}
	provisioner := &NginxProvisioner{
		serviceMonitorInstalled: true,
		cfg: Config{
			GatewayPodConfig:     &config.GatewayPodConfig{Namespace: ngfNamespace, Version: "1.0.0"},
			AgentTLSSecretName:   agentTLSTestSecretName,
			AgentLabels:          make(map[string]string),
			ExternalLoadBalancer: true,
			RuntimeLogger:        config.RuntimeLogger{Logger: logr.Discard()},
		},
		baseLabelSelector: metav1.LabelSelector{MatchLabels: map[string]string{"app": "nginx"}},
		k8sClient:         createFakeClientWithScheme(agentTLSSecret),
	}

	gateway := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{Name: "gw", Namespace: "default"},
		Spec: gatewayv1.GatewaySpec{
			Listeners: []gatewayv1.Listener{{Name: "http", Port: 80, Protocol: gatewayv1.HTTPProtocolType}},
		},
	}
	nProxyCfg := &graph.EffectiveNginxProxy{
		Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
			Deployment: &ngfAPIv1alpha2.DeploymentSpec{
				ServiceMonitor: &ngfAPIv1alpha2.ServiceMonitorSpec{Enable: true},
			},
		},
	}
	elb := &ngfAPIv1alpha1.ExternalLoadBalancer{
		Spec: ngfAPIv1alpha1.ExternalLoadBalancerSpec{
			GatewayLink: &ngfAPIv1alpha1.GatewayLinkConfig{VirtualServerAddress: helpers.GetPointer("10.0.0.1")},
		},
	}

	objects, err := provisioner.buildNginxResourceObjects(
		"gw-nginx",
		gateway,
		nProxyCfg,
		graphListenersFromGateway(gateway),
		elb,
	)
	g.Expect(err).ToNot(HaveOccurred())

	svc, metricsSvc := findServices(objects)
	g.Expect(svc).ToNot(BeNil())
	g.Expect(metricsSvc).ToNot(BeNil())

	var il *unstructured.Unstructured
	for _, obj := range objects {
		if u, ok := obj.(*unstructured.Unstructured); ok && u.GroupVersionKind() == kinds.IngressLinkGVK {
			il = u
		}
	}
	g.Expect(il).ToNot(BeNil())

	ilMatchLabels, found, err := unstructured.NestedStringMap(il.Object, "spec", "selector", "matchLabels")
	g.Expect(err).ToNot(HaveOccurred())
	g.Expect(found).To(BeTrue())
	ilSelector := k8slabels.SelectorFromSet(ilMatchLabels)
	g.Expect(ilSelector.Matches(k8slabels.Set(svc.GetLabels()))).To(BeTrue())
	g.Expect(ilSelector.Matches(k8slabels.Set(metricsSvc.GetLabels()))).To(BeFalse())

	sm := findServiceMonitor(objects)
	g.Expect(sm).ToNot(BeNil())
	smSelector, err := metav1.LabelSelectorAsSelector(&sm.Spec.Selector)
	g.Expect(err).ToNot(HaveOccurred())
	g.Expect(smSelector.Matches(k8slabels.Set(metricsSvc.GetLabels()))).To(BeTrue())
	g.Expect(smSelector.Matches(k8slabels.Set(svc.GetLabels()))).To(BeFalse())
}

func TestBuildNginxService_SetsTrafficLabelWithoutExistingLabels(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	provisioner := &NginxProvisioner{}
	nProxyCfg := &graph.EffectiveNginxProxy{
		Kubernetes: &ngfAPIv1alpha2.KubernetesSpec{
			Service: &ngfAPIv1alpha2.ServiceSpec{
				Patches: []ngfAPIv1alpha2.Patch{{
					Value: &apiextv1.JSON{Raw: []byte(`{"metadata":{"annotations":{"a":"b"}}}`)},
				}},
			},
		},
	}

	svc, err := provisioner.buildNginxService(
		metav1.ObjectMeta{Name: "gw-nginx", Namespace: "default"},
		nProxyCfg,
		[]portProtoEntry{{Port: 80, Protocol: corev1.ProtocolTCP}},
		0,
		map[string]string{"app": "nginx"},
		nil,
	)
	g.Expect(err).ToNot(HaveOccurred())
	g.Expect(svc.GetLabels()).To(Equal(map[string]string{trafficServiceLabel: "true"}))
}

func TestBuildNginxSecretsAppliesSecretLabels(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	sourceSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "agent-tls", Namespace: "ngf-ns"},
		Type:       corev1.SecretTypeTLS,
		Data:       map[string][]byte{"tls.crt": []byte("crt"), "tls.key": []byte("key")},
	}

	provisioner := &NginxProvisioner{
		cfg: Config{
			GatewayPodConfig:   &config.GatewayPodConfig{Namespace: "ngf-ns"},
			AgentTLSSecretName: "agent-tls",
			Plus:               true,
			PlusUsageConfig:    &config.UsageReportConfig{},
			EventRecorder:      &k8sEvents.FakeRecorder{},
			SecretLabels:       map[string]string{"gateway.nginx.org/watch": "true"},
			SecretSelector: k8slabels.SelectorFromSet(
				k8slabels.Set{"gateway.nginx.org/watch": "true"},
			),
		},
		k8sClient: createFakeClientWithScheme(sourceSecret),
	}

	gateway := &gatewayv1.Gateway{ObjectMeta: metav1.ObjectMeta{Name: "gw", Namespace: "app-ns"}}
	objectMeta := metav1.ObjectMeta{
		Name:        "gw-nginx",
		Namespace:   "app-ns",
		Labels:      map[string]string{"app": "nginx"},
		Annotations: map[string]string{"a": "b"},
	}

	objs, err := provisioner.buildNginxSecrets(
		objectMeta,
		resourceNames{agentTLS: "gw-agent-tls", mgmtBootstrap: "gw-mgmt-bootstrap"},
		gateway,
	)
	g.Expect(err).ToNot(HaveOccurred())
	g.Expect(objs).To(HaveLen(2))

	expLabels := map[string]string{
		"app":                     "nginx",
		"gateway.nginx.org/watch": "true",
	}

	agentTLSSecret, ok := objs[0].(*corev1.Secret)
	g.Expect(ok).To(BeTrue())
	g.Expect(agentTLSSecret.Labels).To(Equal(expLabels))
	g.Expect(agentTLSSecret.OwnerReferences).To(HaveLen(1))

	// mgmt-bootstrap Secret must also carry the selector label so it stays
	// visible to the label-filtered informer cache.
	mgmtSecret, ok := objs[1].(*corev1.Secret)
	g.Expect(ok).To(BeTrue())
	g.Expect(mgmtSecret.Labels).To(Equal(expLabels))
	g.Expect(mgmtSecret.OwnerReferences).To(HaveLen(1))

	// shared objectMeta labels map must not be mutated for the other objects that use it
	g.Expect(objectMeta.Labels).To(Equal(map[string]string{"app": "nginx"}))
}

func TestBuildNginxSecretsStripsSelectorConflictingLabels(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	sourceSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "agent-tls", Namespace: "ngf-ns"},
		Type:       corev1.SecretTypeTLS,
		Data:       map[string][]byte{"tls.crt": []byte("crt"), "tls.key": []byte("key")},
	}

	// A negative-only selector derives no labels, so SecretLabels stays empty, but inherited labels
	// must still be checked: env=prod arrives from Gateway.Spec.Infrastructure.Labels upstream.
	selector, err := k8slabels.Parse("env!=prod")
	g.Expect(err).ToNot(HaveOccurred())

	provisioner := &NginxProvisioner{
		cfg: Config{
			GatewayPodConfig:   &config.GatewayPodConfig{Namespace: "ngf-ns"},
			AgentTLSSecretName: "agent-tls",
			SecretSelector:     selector,
		},
		k8sClient: createFakeClientWithScheme(sourceSecret),
	}

	gateway := &gatewayv1.Gateway{ObjectMeta: metav1.ObjectMeta{Name: "gw", Namespace: "app-ns"}}
	objectMeta := metav1.ObjectMeta{
		Name:      "gw-nginx",
		Namespace: "app-ns",
		Labels:    map[string]string{"app": "nginx", "env": "prod", "tier": "1"},
	}

	objs, err := provisioner.buildNginxSecrets(objectMeta, resourceNames{agentTLS: "gw-agent-tls"}, gateway)
	g.Expect(err).ToNot(HaveOccurred())
	g.Expect(objs).To(HaveLen(1))

	secret, ok := objs[0].(*corev1.Secret)
	g.Expect(ok).To(BeTrue())
	g.Expect(secret.Labels).To(Equal(map[string]string{"app": "nginx", "tier": "1"}))
	g.Expect(selector.Matches(k8slabels.Set(secret.Labels))).To(BeTrue())

	// shared objectMeta labels map must not be mutated for the other objects that use it
	g.Expect(objectMeta.Labels).To(HaveKeyWithValue("env", "prod"))
}
