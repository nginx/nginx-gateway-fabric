package provisioner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	jsonpatch "gopkg.in/evanphx/json-patch.v5"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	k8slabels "k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/strategicpatch"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	ngfAPIv1alpha1 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	ngfAPIv1alpha2 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha2"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/config"
	nginxconfig "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config"
	nginxTypes "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/types"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/dataplane"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph/shared/configmaps"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph/shared/secrets"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/controller"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/file"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/kinds"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/waf"
)

const (
	defaultNginxErrorLogLevel        = "info"
	nginxIncludesConfigMapNameSuffix = "includes-bootstrap"
	nginxAgentConfigMapNameSuffix    = "agent-config"
	// NginxMgmtBootstrapSecretNameSuffix is the fixed suffix for the provisioner-managed
	// mgmt-bootstrap Secret. Exported so the CLI validation layer can reject any user-provided
	// Plus Secret name equal to this value, preventing suffix collision in assignNamedSecret.
	NginxMgmtBootstrapSecretNameSuffix = "nginx-plus-mgmt-bootstrap" //nolint:gosec // not credentials
	metricsServiceName                 = "metrics"
	// metricsServiceLabel marks the metrics Service, so the ServiceMonitor never selects the traffic Service.
	metricsServiceLabel = "gateway.nginx.org/metrics-service"
	// trafficServiceLabel marks the traffic Service, so an IngressLink never selects the metrics Service.
	trafficServiceLabel = "gateway.nginx.org/traffic-service"

	defaultServiceType   = corev1.ServiceTypeLoadBalancer
	defaultServicePolicy = corev1.ServiceExternalTrafficPolicyLocal

	defaultNginxImagePath        = "ghcr.io/nginx/nginx-gateway-fabric/nginx"
	defaultNginxPlusImagePath    = "private-registry.nginx.com/nginx-gateway-fabric/nginx-plus"
	defaultNginxPlusWAFImagePath = "private-registry.nginx.com/nginx-gateway-fabric/nginx-plus-f5waf"
	defaultImagePullPolicy       = corev1.PullIfNotPresent
	defaultInitialDelaySeconds   = int32(3)

	// WAF container defaults.
	defaultWAFEnforcerImagePath  = "private-registry.nginx.com/nap/waf-enforcer"
	defaultWAFConfigMgrImagePath = "private-registry.nginx.com/nap/waf-config-mgr"

	// WAF shared volume names.
	appProtectBundlesVolumeName  = "app-protect-bundles"
	appProtectConfigVolumeName   = "app-protect-config"
	appProtectBdConfigVolumeName = "app-protect-bd-config"
	appProtectLockVolumeName     = "app-protect-lock"

	agentVolumeMountPath     = "/etc/nginx-agent/secrets"
	agentNICVolumeName       = "agent-dataplane-key"
	agentNICDataplaneKeyFile = "dataplane.key"

	// usageCertsSourceMountPath is where the raw CA/client SSL Secrets for NGINX Plus usage reporting are
	// mounted (read-only) in the init container, so their contents can be copied into the writable
	// nginx-secrets volume under mgmt-prefixed filenames before the agent starts managing them.
	usageCertsSourceMountPath = "/etc/nginx/certs-bootstrap-source"

	// mgmtBootstrapMountPath is where the mgmt-bootstrap Secret is mounted read-only in the init container.
	mgmtBootstrapMountPath = "/etc/nginx/mgmt-bootstrap-source"
)

// portProtoEntry represents a unique port and protocol combination.
type portProtoEntry struct {
	Protocol corev1.Protocol
	Port     int32
}

var emptyDirVolumeSource = corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}

// setOwnerReference is a helper to set owner reference on an object.
func (p *NginxProvisioner) setOwnerReference(obj client.Object, gateway *gatewayv1.Gateway) error {
	return controllerutil.SetControllerReference(gateway, obj, p.k8sClient.Scheme())
}

// resourceNames holds all the generated resource names.
type resourceNames struct {
	// new name -> original name
	dockerSecrets          map[string]string
	nginxIncludesConfigMap string
	nginxAgentConfigMap    string
	agentTLS               string
	jwt                    string
	ca                     string
	clientSSL              string
	dataplaneKey           string
	mgmtBootstrap          string
}

// buildNginxResourceObjects builds all the NGINX resource objects for a given Gateway and EffectiveNginxProxy.
// The allListeners parameter must include all listeners from both the Gateway and any attached ListenerSets;
// these are used to determine which ports the Service and container should expose.
func (p *NginxProvisioner) buildNginxResourceObjects(
	resourceName string,
	gateway *gatewayv1.Gateway,
	nProxyCfg *graph.EffectiveNginxProxy,
	allListeners []*graph.Listener,
	elb *ngfAPIv1alpha1.ExternalLoadBalancer,
) ([]client.Object, error) {
	// NOTE: When adding new fields to the generated objects, please ensure to update the corresponding spec
	// setter function in setter.go to set the new fields when updating the object.

	var errs []error

	// Need to ensure nginx resource objects are generated deterministically. Specifically when generating
	// an object's field by ranging over a map, since ranging over a map is done in random order, we need to
	// do some processing to ensure the generated results are the same each time.

	// build resource names
	resourceNames := p.buildResourceNames(resourceName)

	// build labels, annotations, and objectMeta
	selectorLabels, labels, annotations := p.buildLabelsAndAnnotations(resourceName, gateway)
	objectMeta := metav1.ObjectMeta{
		Name:        resourceName,
		Namespace:   gateway.GetNamespace(),
		Labels:      labels,
		Annotations: annotations,
	}

	// build secrets
	secretsList, secretsErr := p.buildNginxSecrets(
		objectMeta,
		resourceNames,
		gateway,
	)
	if secretsErr != nil {
		errs = append(errs, secretsErr)
	}

	configmapsList, configMapErrs := p.buildNginxConfigMaps(
		objectMeta,
		nProxyCfg,
		resourceNames,
		gateway,
	)
	if configMapErrs != nil {
		errs = append(errs, configMapErrs...)
	}

	// build service account
	serviceAccount, err := p.buildServiceAccount(objectMeta, gateway)
	if err != nil {
		errs = append(errs, err)
	}

	var serviceMonitor []client.Object
	if p.serviceMonitorInstalled {
		serviceMonitor = p.buildServiceMonitor(
			objectMeta,
			gateway,
			nProxyCfg,
			selectorLabels,
		)
	}

	var openshiftObjs []client.Object
	if p.isOpenshift {
		var openShiftErrs []error
		openshiftObjs, openShiftErrs = p.buildOpenshiftObjects(objectMeta, gateway)
		if openShiftErrs != nil {
			errs = append(errs, openShiftErrs...)
		}
	}

	ports, healthcheckPort := p.addNginxServicePorts(allListeners, nProxyCfg)

	services, serviceErrs := p.buildNginxServices(
		objectMeta,
		gateway,
		nProxyCfg,
		ports,
		healthcheckPort,
		selectorLabels,
	)
	errs = append(errs, serviceErrs...)

	// build deployment/daemonset
	deployment, err := p.buildNginxDeployment(
		cloneObjectMeta(objectMeta),
		nProxyCfg,
		ports,
		selectorLabels,
		resourceNames,
	)
	if err != nil {
		errs = append(errs, err)
	}
	if err := p.setOwnerReference(deployment, gateway); err != nil {
		errs = append(errs, fmt.Errorf(
			"failed to set owner reference on %s %s: %w",
			deployment.GetObjectKind().GroupVersionKind().Kind,
			deployment.GetName(),
			err,
		))
	}

	// order to install resources:
	// secrets
	// configmaps
	// serviceaccount
	// servicemonitor
	// role/binding (if openshift)
	// service
	// metrics service (if servicemonitor)
	// deployment/daemonset
	// hpa
	// pdb
	// external load balancer (last: it selects the service, which must exist first)

	// +4: serviceaccount, service, metrics service, deployment
	objects := make([]client.Object, 0, len(configmapsList)+len(secretsList)+len(openshiftObjs)+4)
	objects = append(objects, secretsList...)
	objects = append(objects, configmapsList...)
	objects = append(objects, serviceAccount)
	if p.serviceMonitorInstalled {
		objects = append(objects, serviceMonitor...)
	}
	if p.isOpenshift {
		objects = append(objects, openshiftObjs...)
	}

	objects = append(objects, services...)
	objects = append(objects, deployment)

	objects, errs = p.buildHPAAndPDB(objectMeta, nProxyCfg, selectorLabels, gateway, objects, errs)

	// ingresslink
	if lb := p.buildExternalLoadBalancer(objectMeta, elb, trafficServiceSelector(selectorLabels)); lb != nil {
		if err := p.setOwnerReference(lb, gateway); err != nil {
			errs = append(errs, fmt.Errorf("failed to set owner reference on %s %s: %w",
				lb.GetObjectKind().GroupVersionKind().Kind, lb.GetName(), err))
		}
		objects = append(objects, lb)
	}

	return objects, errors.Join(errs...)
}

// buildNginxServices builds the Gateway's traffic Service and, if a ServiceMonitor needs one, its metrics Service.
func (p *NginxProvisioner) buildNginxServices(
	objectMeta metav1.ObjectMeta,
	gateway *gatewayv1.Gateway,
	nProxyCfg *graph.EffectiveNginxProxy,
	ports []portProtoEntry,
	healthcheckPort int32,
	selectorLabels map[string]string,
) ([]client.Object, []error) {
	var errs []error

	service, err := p.buildNginxService(
		cloneObjectMeta(objectMeta),
		nProxyCfg,
		ports,
		healthcheckPort,
		selectorLabels,
		gateway.Spec.Addresses,
	)
	if err != nil {
		errs = append(errs, err)
	}
	if err := p.setOwnerReference(service, gateway); err != nil {
		errs = append(errs, fmt.Errorf("failed to set owner reference on Service %s: %w", service.GetName(), err))
	}

	services := []client.Object{service}

	metricsService, err := p.buildMetricsService(objectMeta, gateway, nProxyCfg, selectorLabels)
	if err != nil {
		errs = append(errs, err)
	}
	if metricsService != nil {
		services = append(services, metricsService)
	}

	return services, errs
}

func (p *NginxProvisioner) addNginxServicePorts(
	allListeners []*graph.Listener,
	nProxyCfg *graph.EffectiveNginxProxy,
) ([]portProtoEntry, int32) {
	// build ports from all listeners (Gateway + ListenerSets)
	ports := p.buildPortsFromListeners(allListeners)

	// Add healthcheck port to service if expose is enabled
	var healthcheckPort int32
	if isNginxReadinessProbeExposed(nProxyCfg) {
		healthcheckPort = dataplane.GetNginxReadinessProbePort(nProxyCfg)
		ports = appendUniquePortProtoEntry(ports, portProtoEntry{Port: healthcheckPort, Protocol: corev1.ProtocolTCP})
	}

	return ports, healthcheckPort
}

// metricsServicePort returns the port for the metrics Service, or 0 if no metrics Service is needed.
// A metrics Service only exists for a ServiceMonitor to scrape.
func (p *NginxProvisioner) metricsServicePort(nProxyCfg *graph.EffectiveNginxProxy) int32 {
	if !p.serviceMonitorEnabled(nProxyCfg) {
		return 0
	}

	port, enabled := graph.MetricsEnabledForNginxProxy(nProxyCfg)
	if !enabled {
		return 0
	}
	if port != nil {
		return *port
	}

	return config.DefaultNginxMetricsPort
}

// serviceMonitorEnabled returns whether the ServiceMonitor CRD is installed and the NginxProxy enables it.
func (p *NginxProvisioner) serviceMonitorEnabled(nProxyCfg *graph.EffectiveNginxProxy) bool {
	if !p.serviceMonitorInstalled {
		return false
	}

	monitoring := serviceMonitorSpec(nProxyCfg)
	return monitoring != nil && monitoring.Enable
}

// serviceMonitorSpec returns the ServiceMonitor config from the DaemonSet spec, else the Deployment spec, else nil.
func serviceMonitorSpec(nProxyCfg *graph.EffectiveNginxProxy) *ngfAPIv1alpha2.ServiceMonitorSpec {
	if nProxyCfg == nil || nProxyCfg.Kubernetes == nil {
		return nil
	}

	if nProxyCfg.Kubernetes.DaemonSet != nil && nProxyCfg.Kubernetes.DaemonSet.ServiceMonitor != nil {
		return nProxyCfg.Kubernetes.DaemonSet.ServiceMonitor
	}
	if nProxyCfg.Kubernetes.Deployment != nil && nProxyCfg.Kubernetes.Deployment.ServiceMonitor != nil {
		return nProxyCfg.Kubernetes.Deployment.ServiceMonitor
	}

	return nil
}

// buildHPAAndPDB builds the HPA and PDB for the NGINX deployment
// if they are enabled in the EffectiveNginxProxy configuration.
func (p *NginxProvisioner) buildHPAAndPDB(
	objectMeta metav1.ObjectMeta,
	nProxyCfg *graph.EffectiveNginxProxy,
	selectorLabels map[string]string,
	gateway *gatewayv1.Gateway,
	objects []client.Object,
	errs []error,
) ([]client.Object, []error) {
	if hpa := p.buildHPA(objectMeta, nProxyCfg); hpa != nil {
		if err := p.setOwnerReference(hpa, gateway); err != nil {
			errs = append(errs, fmt.Errorf("failed to set owner reference on HPA %s: %w", hpa.GetName(), err))
		}
		objects = append(objects, hpa)
	}

	if pdb := p.buildPDB(objectMeta, nProxyCfg, selectorLabels); pdb != nil {
		if err := p.setOwnerReference(pdb, gateway); err != nil {
			errs = append(errs, fmt.Errorf("failed to set owner reference on pod disruption budget %s: %w", pdb.GetName(), err))
		}
		objects = append(objects, pdb)
	}

	return objects, errs
}

// buildResourceNames builds all the resource names for a given gateway resource name.
func (p *NginxProvisioner) buildResourceNames(resourceName string) resourceNames {
	names := resourceNames{
		nginxIncludesConfigMap: controller.CreateNginxResourceName(resourceName, nginxIncludesConfigMapNameSuffix),
		nginxAgentConfigMap:    controller.CreateNginxResourceName(resourceName, nginxAgentConfigMapNameSuffix),
		agentTLS:               controller.CreateNginxResourceName(resourceName, p.cfg.AgentTLSSecretName),
		dockerSecrets:          make(map[string]string),
	}

	if p.cfg.Plus {
		names.jwt = controller.CreateNginxResourceName(resourceName, p.cfg.PlusUsageConfig.SecretName)
		if p.cfg.PlusUsageConfig.CASecretName != "" {
			names.ca = controller.CreateNginxResourceName(resourceName, p.cfg.PlusUsageConfig.CASecretName)
		}
		if p.cfg.PlusUsageConfig.ClientSSLSecretName != "" {
			names.clientSSL = controller.CreateNginxResourceName(resourceName, p.cfg.PlusUsageConfig.ClientSSLSecretName)
		}
		names.mgmtBootstrap = controller.CreateNginxResourceName(resourceName, NginxMgmtBootstrapSecretNameSuffix)
	}

	if p.cfg.NginxOneConsoleTelemetryConfig.DataplaneKeySecretName != "" {
		names.dataplaneKey = controller.CreateNginxResourceName(
			resourceName,
			p.cfg.NginxOneConsoleTelemetryConfig.DataplaneKeySecretName,
		)
	}

	for _, name := range p.cfg.NginxDockerSecretNames {
		newName := controller.CreateNginxResourceName(resourceName, name)
		names.dockerSecrets[newName] = name
	}

	return names
}

// buildLabelsAndAnnotations builds labels and annotations for NGINX resources.
func (p *NginxProvisioner) buildLabelsAndAnnotations(
	resourceName string,
	gateway *gatewayv1.Gateway,
) (selectorLabels, labels, annotations map[string]string) {
	selectorLabels = make(map[string]string)
	maps.Copy(selectorLabels, p.baseLabelSelector.MatchLabels)
	selectorLabels[controller.AppNameLabel] = resourceName

	annotations = make(map[string]string)
	if len(gateway.GetName()) > controller.MaxServiceNameLen {
		annotations[controller.GatewayLabel] = gateway.GetName()
	} else {
		selectorLabels[controller.GatewayLabel] = gateway.GetName()
	}

	labels = make(map[string]string)
	maps.Copy(labels, selectorLabels)

	if gateway.Spec.Infrastructure != nil {
		for key, value := range gateway.Spec.Infrastructure.Labels {
			if isReservedMetadataKey(string(key)) {
				continue
			}
			labels[string(key)] = string(value)
		}
		for key, value := range gateway.Spec.Infrastructure.Annotations {
			if isReservedMetadataKey(string(key)) {
				continue
			}
			annotations[string(key)] = string(value)
		}
	}

	return selectorLabels, labels, annotations
}

// reservedMetadataKeys are the label/annotation keys managed by NGF that must not be
// overwritten by user-supplied Gateway.Spec.Infrastructure labels/annotations.
var reservedMetadataKeys = map[string]struct{}{
	controller.GatewayLabel:      {},
	controller.AppNameLabel:      {},
	controller.AppInstanceLabel:  {},
	controller.AppManagedByLabel: {},
	metricsServiceLabel:          {},
	trafficServiceLabel:          {},
}

// isReservedMetadataKey returns true if key is a label/annotation key managed by NGF.
func isReservedMetadataKey(key string) bool {
	_, ok := reservedMetadataKeys[key]
	return ok
}

// buildServiceAccount builds the ServiceAccount for NGINX deployment/daemonset.
func (p *NginxProvisioner) buildServiceAccount(
	objectMeta metav1.ObjectMeta,
	gateway *gatewayv1.Gateway,
) (*corev1.ServiceAccount, error) {
	serviceAccount := &corev1.ServiceAccount{
		ObjectMeta:                   objectMeta,
		AutomountServiceAccountToken: helpers.GetPointer(false),
	}
	if err := p.setOwnerReference(serviceAccount, gateway); err != nil {
		return serviceAccount, fmt.Errorf(
			"failed to set owner reference on ServiceAccount %s: %w", serviceAccount.GetName(),
			err,
		)
	}
	return serviceAccount, nil
}

// buildServiceMonitor builds the ServiceMonitor for the NGINX deployment.
func (p *NginxProvisioner) buildServiceMonitor(
	objectMeta metav1.ObjectMeta,
	gateway *gatewayv1.Gateway,
	nProxyCfg *graph.EffectiveNginxProxy,
	selectorLabels map[string]string,
) []client.Object {
	monitoring := serviceMonitorSpec(nProxyCfg)
	if monitoring == nil || !monitoring.Enable {
		return nil
	}

	objectMeta.Name = controller.CreateNginxResourceName(objectMeta.Name, metricsServiceName)

	if len(monitoring.Labels) > 0 {
		objectMeta.Labels = maps.Clone(objectMeta.Labels)
		if objectMeta.Labels == nil {
			objectMeta.Labels = make(map[string]string)
		}
		for key, value := range monitoring.Labels {
			if isReservedMetadataKey(key) {
				continue
			}
			objectMeta.Labels[key] = value
		}
	}
	if len(monitoring.Annotations) > 0 {
		objectMeta.Annotations = maps.Clone(objectMeta.Annotations)
		if objectMeta.Annotations == nil {
			objectMeta.Annotations = make(map[string]string)
		}
		for key, value := range monitoring.Annotations {
			if isReservedMetadataKey(key) {
				continue
			}
			objectMeta.Annotations[key] = value
		}
	}

	// Set the defaults for the service monitor if not specified in the NginxProxy
	matchNames, useAny, matchLabels, endpoints := setServiceMonitorDefaults(monitoring, gateway, selectorLabels)

	serviceMonitor := &monitoringv1.ServiceMonitor{
		ObjectMeta: objectMeta,
		Spec: monitoringv1.ServiceMonitorSpec{
			NamespaceSelector: monitoringv1.NamespaceSelector{
				MatchNames: matchNames,
				Any:        *useAny,
			},
			Selector: metav1.LabelSelector{
				MatchLabels: matchLabels,
			},
			Endpoints: endpoints,
		},
	}

	if err := p.setOwnerReference(serviceMonitor, gateway); err != nil {
		return []client.Object{serviceMonitor}
	}

	return []client.Object{serviceMonitor}
}

func setServiceMonitorDefaults(
	monitoring *ngfAPIv1alpha2.ServiceMonitorSpec,
	gateway *gatewayv1.Gateway,
	selectorLabels map[string]string,
) ([]string, *bool, map[string]string, []monitoringv1.Endpoint) {
	var matchNames []string
	useAny := helpers.GetPointer(false)

	if monitoring.NamespaceSelector != nil {
		if monitoring.NamespaceSelector.Any != nil {
			useAny = monitoring.NamespaceSelector.Any
		}
		if monitoring.NamespaceSelector.MatchNames != nil {
			matchNames = monitoring.NamespaceSelector.MatchNames
		}
	} else {
		matchNames = []string{gateway.Namespace}
		useAny = helpers.GetPointer(false)
	}

	baseLabels := selectorLabels
	if monitoring.Selector != nil && monitoring.Selector.MatchLabels != nil {
		baseLabels = monitoring.Selector.MatchLabels
	}

	// Always require the metrics label, so the ServiceMonitor can never select the Gateway's traffic Service.
	// Copy first: the selector belongs to the NginxProxy and must not be modified.
	matchLabels := make(map[string]string, len(baseLabels)+1)
	maps.Copy(matchLabels, baseLabels)
	matchLabels[metricsServiceLabel] = "true"

	var endpoints []monitoringv1.Endpoint
	for _, endpoint := range monitoring.Endpoints {
		ep := monitoringv1.Endpoint{}
		if endpoint.Port != nil {
			ep.Port = *endpoint.Port
		} else {
			ep.Port = "metrics"
		}

		if endpoint.Interval != nil {
			ep.Interval = monitoringv1.Duration(*endpoint.Interval)
		}

		endpoints = append(endpoints, ep)
	}

	return matchNames, useAny, matchLabels, endpoints
}

// buildPortsFromListeners builds a list of port/protocol entries from the graph listeners.
// This includes listeners from both the Gateway and any attached ListenerSets.
// A port number can appear multiple times if it has different protocols (e.g., TCP and UDP on port 53).
func (p *NginxProvisioner) buildPortsFromListeners(listeners []*graph.Listener) []portProtoEntry {
	seen := make(map[portProtoEntry]struct{}, len(listeners))
	ports := make([]portProtoEntry, 0, len(listeners))
	for _, listener := range listeners {
		var protocol corev1.Protocol
		switch listener.Source.Protocol {
		case gatewayv1.UDPProtocolType:
			protocol = corev1.ProtocolUDP
		default:
			protocol = corev1.ProtocolTCP
		}
		entry := portProtoEntry{Port: listener.Source.Port, Protocol: protocol}
		if _, exists := seen[entry]; !exists {
			seen[entry] = struct{}{}
			ports = append(ports, entry)
		}
	}
	return ports
}

// appendUniquePortProtoEntry appends the entry to ports only if an identical port+protocol does not already exist.
func appendUniquePortProtoEntry(ports []portProtoEntry, entry portProtoEntry) []portProtoEntry {
	for _, p := range ports {
		if p.Port == entry.Port && p.Protocol == entry.Protocol {
			return ports
		}
	}
	return append(ports, entry)
}

// cloneObjectMeta clones the given ObjectMeta.
func cloneObjectMeta(meta metav1.ObjectMeta) metav1.ObjectMeta {
	return metav1.ObjectMeta{
		Name:        meta.Name,
		Namespace:   meta.Namespace,
		Labels:      maps.Clone(meta.Labels),
		Annotations: maps.Clone(meta.Annotations),
	}
}

func isAutoscalingEnabled(dep *ngfAPIv1alpha2.DeploymentSpec) bool {
	return dep != nil && dep.Autoscaling != nil && dep.Autoscaling.Enable
}

func isServiceMonitorEnabledForDeployment(dep *ngfAPIv1alpha2.DeploymentSpec) bool {
	return dep != nil && dep.ServiceMonitor != nil && dep.ServiceMonitor.Enable
}

func isServiceMonitorEnabledForDaemonSet(dep *ngfAPIv1alpha2.DaemonSetSpec) bool {
	return dep != nil && dep.ServiceMonitor != nil && dep.ServiceMonitor.Enable
}

func (p *NginxProvisioner) buildHPA(
	objectMeta metav1.ObjectMeta,
	nProxyCfg *graph.EffectiveNginxProxy,
) client.Object {
	if nProxyCfg == nil || nProxyCfg.Kubernetes == nil || !isAutoscalingEnabled(nProxyCfg.Kubernetes.Deployment) {
		return nil
	}

	return buildNginxDeploymentHPA(objectMeta, nProxyCfg.Kubernetes.Deployment.Autoscaling)
}

func (p *NginxProvisioner) buildPDB(
	objectMeta metav1.ObjectMeta,
	nProxyCfg *graph.EffectiveNginxProxy,
	selectorLabels map[string]string,
) client.Object {
	if nProxyCfg == nil || nProxyCfg.Kubernetes == nil || nProxyCfg.Kubernetes.Deployment == nil ||
		nProxyCfg.Kubernetes.Deployment.PodDisruptionBudget == nil {
		return nil
	}

	pdbSpec := nProxyCfg.Kubernetes.Deployment.PodDisruptionBudget
	return &policyv1.PodDisruptionBudget{
		ObjectMeta: objectMeta,
		Spec: policyv1.PodDisruptionBudgetSpec{
			Selector: &metav1.LabelSelector{
				MatchLabels: selectorLabels,
			},
			MinAvailable:               pdbSpec.MinAvailable,
			MaxUnavailable:             pdbSpec.MaxUnavailable,
			UnhealthyPodEvictionPolicy: pdbSpec.UnhealthyPodEvictionPolicy,
		},
	}
}

// secretFields contains the properties of a secret
// to be copied from the source secret to the target secret.
type secretFields struct {
	sourceSecretName string
	targetSecretName string
	secretType       corev1.SecretType
}

func (p *NginxProvisioner) buildNginxSecrets(
	objectMeta metav1.ObjectMeta,
	names resourceNames,
	gateway *gatewayv1.Gateway,
) ([]client.Object, error) {
	var errs []error

	// Build the full ordered list of secret specs, starting with agentTLS secrets.
	// Order: agentTLS, docker (sorted), plus (jwt, ca, clientSSL), n1c dataplane key, nim dataplane key.
	fields := []secretFields{
		{
			sourceSecretName: p.cfg.AgentTLSSecretName,
			targetSecretName: names.agentTLS,
			secretType:       corev1.SecretTypeTLS,
		},
	}

	// Docker secrets need to be sorted for everytime this function is called since
	// names.dockerSecrets is a map. This is needed to satisfy deterministic results of the method.
	dockerTargetNames := make([]string, 0, len(names.dockerSecrets))
	for targetName := range names.dockerSecrets {
		dockerTargetNames = append(dockerTargetNames, targetName)
	}
	sort.Strings(dockerTargetNames)

	// Docker secrets.
	for _, targetName := range dockerTargetNames {
		fields = append(fields, secretFields{
			sourceSecretName: names.dockerSecrets[targetName],
			targetSecretName: targetName,
			secretType:       corev1.SecretTypeDockerConfigJson,
		})
	}

	// Plus secrets (in order: jwt, ca, clientSSL).
	if p.cfg.PlusUsageConfig != nil {
		fields = append(
			fields,
			secretFields{
				sourceSecretName: p.cfg.PlusUsageConfig.SecretName,
				targetSecretName: names.jwt,
				secretType:       corev1.SecretTypeOpaque,
			},
			secretFields{
				sourceSecretName: p.cfg.PlusUsageConfig.CASecretName,
				targetSecretName: names.ca,
				secretType:       corev1.SecretTypeOpaque,
			},
			secretFields{
				sourceSecretName: p.cfg.PlusUsageConfig.ClientSSLSecretName,
				targetSecretName: names.clientSSL,
				secretType:       corev1.SecretTypeTLS,
			},
		)
	}

	//  Dataplane key secrets.
	fields = append(
		fields,
		secretFields{
			sourceSecretName: p.cfg.NginxOneConsoleTelemetryConfig.DataplaneKeySecretName,
			targetSecretName: names.dataplaneKey,
			secretType:       corev1.SecretTypeOpaque,
		},
	)

	// Copied secrets carry the derived label set so they remain visible to the label-filtered cache.
	secretLabels := objectMeta.Labels
	if p.cfg.SecretSelector != nil {
		secretLabels = p.copiedSecretLabels(objectMeta.Labels)
	}

	// Process all secrets in order.
	secretsList := make([]client.Object, 0, len(fields))
	for _, f := range fields {
		if f.targetSecretName == "" {
			continue
		}

		newSecret, err := p.getAndUpdateSecret(
			f.sourceSecretName,
			metav1.ObjectMeta{
				Name:        f.targetSecretName,
				Namespace:   objectMeta.Namespace,
				Labels:      secretLabels,
				Annotations: objectMeta.Annotations,
			},
			f.secretType,
		)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if err := p.setOwnerReference(newSecret, gateway); err != nil {
			errs = append(errs, fmt.Errorf("failed to set owner reference on Secret %s: %w", newSecret.GetName(), err))
			continue
		}
		secretsList = append(secretsList, newSecret)
	}

	if names.mgmtBootstrap != "" {
		mgmtSecret, mgmtErrs := p.buildMgmtBootstrapSecret(objectMeta, names, gateway)
		errs = append(errs, mgmtErrs...)
		secretsList = append(secretsList, mgmtSecret)
	}

	return secretsList, errors.Join(errs...)
}

// copiedSecretLabels merges the derived secret labels into the labels of a Secret NGF copies into a
// Gateway namespace, then drops any other label that would violate the configured selector, such as
// a label inherited from Gateway.Spec.Infrastructure.Labels, which would make the copy invisible to
// the label-filtered cache.
func (p *NginxProvisioner) copiedSecretLabels(objectLabels map[string]string) map[string]string {
	merged := make(map[string]string, len(objectLabels)+len(p.cfg.SecretLabels))
	maps.Copy(merged, objectLabels)
	maps.Copy(merged, p.cfg.SecretLabels)

	requirements, _ := p.cfg.SecretSelector.Requirements()
	for _, req := range requirements {
		if _, ok := merged[req.Key()]; ok && !req.Matches(k8slabels.Set(merged)) {
			delete(merged, req.Key())
		}
	}
	return merged
}

func (p *NginxProvisioner) getAndUpdateSecret(
	name string,
	newObjectMeta metav1.ObjectMeta,
	secretType corev1.SecretType,
) (*corev1.Secret, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	key := types.NamespacedName{Namespace: p.cfg.GatewayPodConfig.Namespace, Name: name}
	secret := &corev1.Secret{}
	if err := p.k8sClient.Get(ctx, key, secret); err != nil {
		return nil, fmt.Errorf("error getting secret: %w", err)
	}

	// The cache transform retains non-allow-listed keys with emptied values to support mounted-file
	// resolution. Drop any empty-valued keys here so they are not propagated into the provisioned
	// data plane Secret.
	var data map[string][]byte
	if secret.Data != nil {
		data = make(map[string][]byte, len(secret.Data))
		for k, v := range secret.Data {
			if len(v) == 0 {
				continue
			}
			data[k] = v
		}
	}

	newSecret := &corev1.Secret{
		ObjectMeta: newObjectMeta,
		Data:       data,
		Type:       secretType,
	}

	return newSecret, nil
}

func (p *NginxProvisioner) buildNginxConfigMaps(
	objectMeta metav1.ObjectMeta,
	nProxyCfg *graph.EffectiveNginxProxy,
	names resourceNames,
	gateway *gatewayv1.Gateway,
) ([]client.Object, []error) {
	var errs []error

	bootstrapCM := p.buildBootstrapConfigMap(objectMeta, nProxyCfg, names.nginxIncludesConfigMap)
	if err := p.setOwnerReference(bootstrapCM, gateway); err != nil {
		errs = append(errs, fmt.Errorf("failed to set owner reference on ConfigMap %s: %w", bootstrapCM.GetName(), err))
	}

	agentCM := p.buildAgentConfigMap(objectMeta, nProxyCfg, names.nginxAgentConfigMap)
	if err := p.setOwnerReference(agentCM, gateway); err != nil {
		errs = append(errs, fmt.Errorf("failed to set owner reference on ConfigMap %s: %w", agentCM.GetName(), err))
	}

	return []client.Object{bootstrapCM, agentCM}, errs
}

// buildMgmtBootstrapSecret renders the mgmt {} block directly into a Secret.
func (p *NginxProvisioner) buildMgmtBootstrapSecret(
	objectMeta metav1.ObjectMeta,
	names resourceNames,
	gateway *gatewayv1.Gateway,
) (*corev1.Secret, []error) {
	var errs []error

	var proxyUsername, proxyPassword string
	if p.cfg.PlusUsageConfig.ProxyCredentialsSecretName != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		proxyCredsSecret := &corev1.Secret{}
		nsName := types.NamespacedName{
			Namespace: p.cfg.GatewayPodConfig.Namespace,
			Name:      p.cfg.PlusUsageConfig.ProxyCredentialsSecretName,
		}
		if err := p.k8sClient.Get(ctx, nsName, proxyCredsSecret); err != nil {
			errs = append(errs, fmt.Errorf("failed to get proxy credentials secret %q: %w", nsName, err))
			p.cfg.EventRecorder.Eventf(
				gateway,
				nil,
				corev1.EventTypeWarning,
				"ProxyCredentialsSecretNotFound",
				"GetSecret",
				"Failed to get proxy credentials secret %s: %v",
				nsName,
				err,
			)
		} else {
			proxyUsername = helpers.NginxQuoteValue(string(proxyCredsSecret.Data[secrets.ProxyUsernameKey]))
			proxyPassword = helpers.NginxQuoteValue(string(proxyCredsSecret.Data[secrets.ProxyPasswordKey]))
		}
	}

	mgmtFields := map[string]any{
		"UsageEndpoint": p.cfg.PlusUsageConfig.Endpoint,
		"SkipVerify":    p.cfg.PlusUsageConfig.SkipVerify,
		"ProxyHost":     p.cfg.PlusUsageConfig.ProxyHost,
		"ProxyUsername": proxyUsername,
		"ProxyPassword": proxyPassword,
	}
	if names.ca != "" {
		mgmtFields["UsageCAFile"] = nginxconfig.MgmtCAFile
	}
	if names.clientSSL != "" {
		mgmtFields["UsageClientSSLCertFile"] = nginxconfig.MgmtClientSSLCertFile
		mgmtFields["UsageClientSSLKeyFile"] = nginxconfig.MgmtClientSSLKeyFile
	}

	mgmtSecretLabels := objectMeta.Labels
	if p.cfg.SecretSelector != nil {
		mgmtSecretLabels = p.copiedSecretLabels(objectMeta.Labels)
	}

	mgmtSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:        names.mgmtBootstrap,
			Namespace:   objectMeta.Namespace,
			Labels:      mgmtSecretLabels,
			Annotations: objectMeta.Annotations,
		},
		Data: map[string][]byte{
			configmaps.MgmtConfKey: helpers.MustExecuteTemplate(mgmtTemplate, mgmtFields),
		},
		Type: corev1.SecretTypeOpaque,
	}
	if err := p.setOwnerReference(mgmtSecret, gateway); err != nil {
		errs = append(errs, fmt.Errorf("failed to set owner reference on Secret %s: %w", mgmtSecret.GetName(), err))
	}

	return mgmtSecret, errs
}

func (p *NginxProvisioner) buildBootstrapConfigMap(
	objectMeta metav1.ObjectMeta,
	nProxyCfg *graph.EffectiveNginxProxy,
	name string,
) *corev1.ConfigMap {
	logLevel := defaultNginxErrorLogLevel
	if nProxyCfg != nil && nProxyCfg.Logging != nil && nProxyCfg.Logging.ErrorLevel != nil {
		logLevel = string(*nProxyCfg.Logging.ErrorLevel)
	}

	workerConnections := dataplane.DefaultWorkerConnections
	if nProxyCfg != nil && nProxyCfg.WorkerConnections != nil {
		workerConnections = *nProxyCfg.WorkerConnections
	}

	workerProcesses := dataplane.DefaultWorkerProcesses
	if nProxyCfg != nil && nProxyCfg.WorkerProcesses != nil {
		workerProcesses = strconv.FormatInt(int64(*nProxyCfg.WorkerProcesses), 10)
	}

	var workerRlimitNofile string
	if nProxyCfg != nil && nProxyCfg.WorkerRlimitNofile != nil {
		workerRlimitNofile = strconv.FormatInt(int64(*nProxyCfg.WorkerRlimitNofile), 10)
	}

	mainFields := map[string]any{
		"ErrorLevel":         logLevel,
		"WorkerConnections":  workerConnections,
		"WorkerProcesses":    workerProcesses,
		"WorkerRlimitNofile": workerRlimitNofile,
		"Telemetry":          graph.TelemetryEnabledForNginxProxy(nProxyCfg),
		"WAF":                p.cfg.Plus && graph.WAFEnabledForNginxProxy(nProxyCfg),
		"Guardrails":         p.cfg.PayloadProcessor,
		"Inference":          p.cfg.InferenceExtension,
	}

	eventsFields := map[string]any{
		"WorkerConnections": workerConnections,
	}

	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:        name,
			Namespace:   objectMeta.Namespace,
			Labels:      objectMeta.Labels,
			Annotations: objectMeta.Annotations,
		},
		Data: map[string]string{
			configmaps.MainConfKey:   string(helpers.MustExecuteTemplate(mainTemplate, mainFields)),
			configmaps.EventsConfKey: string(helpers.MustExecuteTemplate(eventsTemplate, eventsFields)),
		},
	}

	return cm
}

func (p *NginxProvisioner) buildAgentConfigMap(
	objectMeta metav1.ObjectMeta,
	nProxyCfg *graph.EffectiveNginxProxy,
	name string,
) *corev1.ConfigMap {
	metricsPort := config.DefaultNginxMetricsPort
	port, enableMetrics := graph.MetricsEnabledForNginxProxy(nProxyCfg)
	if port != nil {
		metricsPort = *port
	}

	depType := nginxTypes.DeploymentType
	if nProxyCfg != nil && nProxyCfg.Kubernetes != nil && nProxyCfg.Kubernetes.DaemonSet != nil {
		depType = nginxTypes.DaemonSetType
	}

	agentLabels := maps.Clone(p.cfg.AgentLabels)
	if agentLabels == nil {
		agentLabels = make(map[string]string)
	}
	agentLabels[nginxTypes.AgentOwnerNameLabel] = fmt.Sprintf("%s_%s", objectMeta.Namespace, objectMeta.Name)
	agentLabels[nginxTypes.AgentOwnerTypeLabel] = depType

	agentFields := map[string]any{
		"Plus":               p.cfg.Plus,
		"ServiceName":        p.cfg.GatewayPodConfig.ServiceName,
		"Namespace":          p.cfg.GatewayPodConfig.Namespace,
		"ServerTLSDomain":    p.cfg.ServerTLSDomain,
		"EnableMetrics":      enableMetrics,
		"MetricsPort":        metricsPort,
		"AgentLabels":        agentLabels,
		"AllowedDirectories": AllowedDirectories,
	}

	if nProxyCfg != nil {
		if graph.WAFEnabledForNginxProxy(nProxyCfg) {
			agentFields["WafEnabled"] = true
		}

		if nProxyCfg.Logging != nil && nProxyCfg.Logging.AgentLevel != nil {
			agentFields["LogLevel"] = *nProxyCfg.Logging.AgentLevel
		}
	}

	if p.cfg.NginxOneConsoleTelemetryConfig.DataplaneKeySecretName != "" {
		agentFields["NginxOneReporting"] = true
		agentFields["EndpointHost"] = p.cfg.NginxOneConsoleTelemetryConfig.EndpointHost
		agentFields["EndpointPort"] = strconv.Itoa(p.cfg.NginxOneConsoleTelemetryConfig.EndpointPort)
		agentFields["EndpointTLSSkipVerify"] = p.cfg.NginxOneConsoleTelemetryConfig.EndpointTLSSkipVerify
	}

	if p.cfg.NginxInstanceManagerTelemetryConfig.EndpointHost != "" {
		agentFields["NIMReporting"] = true
		agentFields["NIMEndpointHost"] = p.cfg.NginxInstanceManagerTelemetryConfig.EndpointHost
		agentFields["NIMEndpointPort"] = strconv.Itoa(p.cfg.NginxInstanceManagerTelemetryConfig.EndpointPort)
	}

	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:        name,
			Namespace:   objectMeta.Namespace,
			Labels:      objectMeta.Labels,
			Annotations: objectMeta.Annotations,
		},
		Data: map[string]string{
			configmaps.AgentConfKey: string(helpers.MustExecuteTemplate(agentTemplate, agentFields)),
		},
	}
}

func (p *NginxProvisioner) buildOpenshiftObjects(
	objectMeta metav1.ObjectMeta,
	gateway *gatewayv1.Gateway,
) ([]client.Object, []error) {
	var errs []error
	role := &rbacv1.Role{
		ObjectMeta: objectMeta,
		Rules: []rbacv1.PolicyRule{
			{
				APIGroups:     []string{"security.openshift.io"},
				ResourceNames: []string{p.cfg.NGINXSCCName},
				Resources:     []string{"securitycontextconstraints"},
				Verbs:         []string{"use"},
			},
		},
	}

	if err := p.setOwnerReference(role, gateway); err != nil {
		errs = append(errs, fmt.Errorf("failed to set owner reference on Role %s: %w", role.GetName(), err))
	}

	roleBinding := &rbacv1.RoleBinding{
		ObjectMeta: objectMeta,
		RoleRef: rbacv1.RoleRef{
			APIGroup: "rbac.authorization.k8s.io",
			Kind:     "Role",
			Name:     objectMeta.Name,
		},
		Subjects: []rbacv1.Subject{
			{
				Kind:      rbacv1.ServiceAccountKind,
				Name:      objectMeta.Name,
				Namespace: objectMeta.Namespace,
			},
		},
	}

	if err := p.setOwnerReference(roleBinding, gateway); err != nil {
		errs = append(errs, fmt.Errorf("failed to set owner reference on RoleBinding %s: %w", roleBinding.GetName(), err))
	}

	return []client.Object{role, roleBinding}, errs
}

func (p *NginxProvisioner) buildNginxService(
	objectMeta metav1.ObjectMeta,
	nProxyCfg *graph.EffectiveNginxProxy,
	ports []portProtoEntry,
	healthcheckPort int32,
	selectorLabels map[string]string,
	addresses []gatewayv1.GatewaySpecAddress,
) (*corev1.Service, error) {
	var serviceCfg ngfAPIv1alpha2.ServiceSpec
	if nProxyCfg != nil && nProxyCfg.Kubernetes != nil && nProxyCfg.Kubernetes.Service != nil {
		serviceCfg = *nProxyCfg.Kubernetes.Service
	}

	serviceType := defaultServiceType
	if serviceCfg.ServiceType != nil {
		serviceType = corev1.ServiceType(*serviceCfg.ServiceType)
	}

	var externalIPs []string
	for _, addr := range addresses {
		if addr.Type != nil && *addr.Type == gatewayv1.IPAddressType && net.ParseIP(addr.Value) != nil {
			externalIPs = append(externalIPs, addr.Value)
		}
	}

	servicePolicy := buildServiceExternalTrafficPolicy(serviceType, externalIPs, serviceCfg)

	servicePorts := buildServicePorts(ports, healthcheckPort, serviceType, serviceCfg.NodePorts)

	svc := &corev1.Service{
		ObjectMeta: objectMeta,
		Spec: corev1.ServiceSpec{
			Type:                  serviceType,
			Ports:                 servicePorts,
			ExternalTrafficPolicy: servicePolicy,
			ExternalIPs:           externalIPs,
			Selector:              selectorLabels,
			IPFamilyPolicy:        helpers.GetPointer(corev1.IPFamilyPolicyPreferDualStack),
		},
	}

	p.setIPFamily(nProxyCfg, svc)

	setSvcLoadBalancerSettings(serviceCfg, &svc.Spec)

	var patchErr error
	if nProxyCfg != nil && nProxyCfg.Kubernetes != nil && nProxyCfg.Kubernetes.Service != nil {
		patchErr = applyPatches(svc, nProxyCfg.Kubernetes.Service.Patches)
	}

	// Set the role labels after patches so they cannot be changed: the ServiceMonitor selects on the metrics
	// label and an IngressLink on the traffic label, so each only ever selects its own Service.
	if svc.Labels == nil {
		svc.Labels = make(map[string]string)
	}
	delete(svc.Labels, metricsServiceLabel)
	svc.Labels[trafficServiceLabel] = "true"

	if patchErr != nil {
		return svc, fmt.Errorf("failed to apply service patches: %w", patchErr)
	}

	return svc, nil
}

// buildMetricsService builds a headless Service exposing only the metrics port, for the ServiceMonitor to
// scrape, or returns nil if no ServiceMonitor needs one. The metrics endpoint is unauthenticated, so it must
// never be on the Gateway's traffic Service, which is often externally reachable. Service config and patches
// from the NginxProxy are not applied.
func (p *NginxProvisioner) buildMetricsService(
	gatewayMeta metav1.ObjectMeta,
	gateway *gatewayv1.Gateway,
	nProxyCfg *graph.EffectiveNginxProxy,
	selectorLabels map[string]string,
) (*corev1.Service, error) {
	metricsPort := p.metricsServicePort(nProxyCfg)
	if metricsPort == 0 {
		return nil, nil //nolint:nilnil // no metrics Service is needed
	}

	objectMeta := cloneObjectMeta(gatewayMeta)
	objectMeta.Name = metricsServiceNameFor(objectMeta.Name)
	objectMeta.Labels[metricsServiceLabel] = "true"

	svc := &corev1.Service{
		ObjectMeta: objectMeta,
		Spec: corev1.ServiceSpec{
			Type:      corev1.ServiceTypeClusterIP,
			ClusterIP: corev1.ClusterIPNone,
			Ports: []corev1.ServicePort{
				{
					Name:       metricsServiceName,
					Port:       metricsPort,
					TargetPort: intstr.FromInt32(metricsPort),
					Protocol:   corev1.ProtocolTCP,
				},
			},
			Selector:       selectorLabels,
			IPFamilyPolicy: helpers.GetPointer(corev1.IPFamilyPolicyPreferDualStack),
		},
	}

	p.setIPFamily(nProxyCfg, svc)

	if err := p.setOwnerReference(svc, gateway); err != nil {
		return svc, fmt.Errorf("failed to set owner reference on Service %s: %w", svc.GetName(), err)
	}

	return svc, nil
}

// trafficServiceSelector returns the labels that select only the Gateway's traffic Service, not its metrics
// Service, which shares the same Pod selector labels.
func trafficServiceSelector(selectorLabels map[string]string) map[string]string {
	selector := make(map[string]string, len(selectorLabels)+1)
	maps.Copy(selector, selectorLabels)
	selector[trafficServiceLabel] = "true"
	return selector
}

// metricsServiceNameFor returns the name of the metrics Service for the given nginx resource name.
func metricsServiceNameFor(resourceName string) string {
	return controller.CreateNginxResourceName(resourceName, metricsServiceName)
}

// buildServiceExternalTrafficPolicy determines the Service's ExternalTrafficPolicy field.
func buildServiceExternalTrafficPolicy(
	serviceType corev1.ServiceType,
	externalIPs []string,
	serviceCfg ngfAPIv1alpha2.ServiceSpec,
) corev1.ServiceExternalTrafficPolicy {
	if serviceType == corev1.ServiceTypeClusterIP && len(externalIPs) == 0 {
		return ""
	}

	if serviceCfg.ExternalTrafficPolicy != nil {
		return corev1.ServiceExternalTrafficPolicy(*serviceCfg.ExternalTrafficPolicy)
	}

	return defaultServicePolicy
}

func buildServicePorts(
	ports []portProtoEntry,
	healthcheckPort int32,
	serviceType corev1.ServiceType,
	nodePorts []ngfAPIv1alpha2.NodePort,
) []corev1.ServicePort {
	// Determine which port numbers have multiple protocols (e.g., TCP and UDP on the same port).
	protocolsPerPort := make(map[int32]int)
	for _, entry := range ports {
		protocolsPerPort[entry.Port]++
	}

	servicePorts := make([]corev1.ServicePort, 0, len(ports))
	for _, entry := range ports {
		name := fmt.Sprintf("port-%d", entry.Port)
		if protocolsPerPort[entry.Port] > 1 {
			name = fmt.Sprintf("port-%d-%s", entry.Port, strings.ToLower(string(entry.Protocol)))
		}
		if healthcheckPort > 0 && entry.Port == healthcheckPort && entry.Protocol == corev1.ProtocolTCP {
			name = "health"
		}
		servicePort := corev1.ServicePort{
			Name:       name,
			Port:       entry.Port,
			TargetPort: intstr.FromInt32(entry.Port),
			Protocol:   entry.Protocol,
		}

		if serviceType != corev1.ServiceTypeClusterIP {
			for _, nodePort := range nodePorts {
				if nodePort.ListenerPort == entry.Port {
					servicePort.NodePort = nodePort.Port
				}
			}
		}

		servicePorts = append(servicePorts, servicePort)
	}

	// need to sort ports so everytime buildNginxService is called it will generate the exact same
	// array of ports. This is needed to satisfy deterministic results of the method.
	sort.Slice(servicePorts, func(i, j int) bool {
		if servicePorts[i].Port != servicePorts[j].Port {
			return servicePorts[i].Port < servicePorts[j].Port
		}
		return servicePorts[i].Protocol < servicePorts[j].Protocol
	})

	return servicePorts
}

// detectClusterIPFamily detects the IP family of the cluster by checking the
// kubernetes Service in kube-system. Returns Dual if detection fails, as a safe fallback.
func detectClusterIPFamily(ctx context.Context, reader client.Reader) ngfAPIv1alpha2.IPFamilyType {
	svc := &corev1.Service{}
	if err := reader.Get(ctx, types.NamespacedName{
		Namespace: corev1.NamespaceDefault,
		Name:      "kubernetes",
	}, svc); err != nil {
		return ngfAPIv1alpha2.Dual
	}
	if len(svc.Spec.IPFamilies) == 1 {
		if svc.Spec.IPFamilies[0] == corev1.IPv4Protocol {
			return ngfAPIv1alpha2.IPv4
		}
		return ngfAPIv1alpha2.IPv6
	}
	return ngfAPIv1alpha2.Dual
}

func (p *NginxProvisioner) setIPFamily(nProxyCfg *graph.EffectiveNginxProxy, svc *corev1.Service) {
	ipFamily := p.clusterIPFamily
	if ipFamily == "" {
		ipFamily = ngfAPIv1alpha2.Dual
	}
	if nProxyCfg != nil && nProxyCfg.IPFamily != nil {
		ipFamily = *nProxyCfg.IPFamily
	}
	if ipFamily == ngfAPIv1alpha2.Dual {
		return
	}
	svc.Spec.IPFamilyPolicy = helpers.GetPointer(corev1.IPFamilyPolicySingleStack)
	if ipFamily == ngfAPIv1alpha2.IPv4 {
		svc.Spec.IPFamilies = []corev1.IPFamily{corev1.IPv4Protocol}
	} else {
		svc.Spec.IPFamilies = []corev1.IPFamily{corev1.IPv6Protocol}
	}
}

func setSvcLoadBalancerSettings(svcCfg ngfAPIv1alpha2.ServiceSpec, svcSpec *corev1.ServiceSpec) {
	if svcCfg.LoadBalancerIP != nil {
		svcSpec.LoadBalancerIP = *svcCfg.LoadBalancerIP
	}
	if svcCfg.LoadBalancerClass != nil {
		svcSpec.LoadBalancerClass = svcCfg.LoadBalancerClass
	}
	if svcCfg.LoadBalancerSourceRanges != nil {
		svcSpec.LoadBalancerSourceRanges = svcCfg.LoadBalancerSourceRanges
	}
}

func (p *NginxProvisioner) buildNginxDeployment(
	objectMeta metav1.ObjectMeta,
	nProxyCfg *graph.EffectiveNginxProxy,
	ports []portProtoEntry,
	selectorLabels map[string]string,
	names resourceNames,
) (client.Object, error) {
	workload, err := p.buildPatchedNginxWorkload(objectMeta, nProxyCfg, ports, selectorLabels, names)
	if err != nil {
		return workload, err
	}

	deployment, isDeployment := workload.(*appsv1.Deployment)
	if !isDeployment {
		return workload, nil
	}

	var deploymentCfg ngfAPIv1alpha2.DeploymentSpec
	if nProxyCfg != nil && nProxyCfg.Kubernetes != nil && nProxyCfg.Kubernetes.Deployment != nil {
		deploymentCfg = *nProxyCfg.Kubernetes.Deployment
	}

	// Determine replica count based on HPA status
	replicas := p.determineReplicas(objectMeta, deploymentCfg)
	if replicas != nil {
		deployment.Spec.Replicas = replicas
	}

	return deployment, nil
}

// buildPatchedNginxWorkload builds the Deployment or DaemonSet with its patches applied. If a patch fails, it
// returns the unpatched workload along with the error.
func (p *NginxProvisioner) buildPatchedNginxWorkload(
	objectMeta metav1.ObjectMeta,
	nProxyCfg *graph.EffectiveNginxProxy,
	ports []portProtoEntry,
	selectorLabels map[string]string,
	names resourceNames,
) (client.Object, error) {
	podTemplateSpec := p.buildNginxPodTemplateSpec(
		objectMeta,
		nProxyCfg,
		ports,
		names,
	)

	if nProxyCfg != nil && nProxyCfg.Kubernetes != nil && nProxyCfg.Kubernetes.DaemonSet != nil {
		daemonSet := &appsv1.DaemonSet{
			ObjectMeta: objectMeta,
			Spec: appsv1.DaemonSetSpec{
				Selector: &metav1.LabelSelector{
					MatchLabels: selectorLabels,
				},
				Template: podTemplateSpec,
			},
		}

		// Apply DaemonSet patches
		if err := applyPatches(daemonSet, nProxyCfg.Kubernetes.DaemonSet.Patches); err != nil {
			return daemonSet, fmt.Errorf("failed to apply daemonset patches: %w", err)
		}
		setNginxImageAnnotation(&daemonSet.Spec.Template)

		return daemonSet, nil
	}

	deployment := &appsv1.Deployment{
		ObjectMeta: objectMeta,
		Spec: appsv1.DeploymentSpec{
			Selector: &metav1.LabelSelector{
				MatchLabels: selectorLabels,
			},
			Template: podTemplateSpec,
		},
	}

	if nProxyCfg != nil && nProxyCfg.Kubernetes != nil && nProxyCfg.Kubernetes.Deployment != nil {
		// Apply Deployment patches
		if err := applyPatches(deployment, nProxyCfg.Kubernetes.Deployment.Patches); err != nil {
			return deployment, fmt.Errorf("failed to apply deployment patches: %w", err)
		}
	}
	setNginxImageAnnotation(&deployment.Spec.Template)

	return deployment, nil
}

// NginxImage returns the nginx image of the Gateway's pod template after workload patches, the same value the
// template records in NginxImageAnnotation.
func (p *NginxProvisioner) NginxImage(gateway *graph.Gateway, resourceName string) string {
	selectorLabels, labels, annotations := p.buildLabelsAndAnnotations(resourceName, gateway.Source)
	objectMeta := metav1.ObjectMeta{
		Name:        resourceName,
		Namespace:   gateway.Source.GetNamespace(),
		Labels:      labels,
		Annotations: annotations,
	}
	ports, _ := p.addNginxServicePorts(gateway.Listeners, gateway.EffectiveNginxProxy)

	// A failed patch is reported by RegisterGateway, which provisions this same unpatched workload.
	workload, _ := p.buildPatchedNginxWorkload(
		objectMeta,
		gateway.EffectiveNginxProxy,
		ports,
		selectorLabels,
		p.buildResourceNames(resourceName),
	)

	switch obj := workload.(type) {
	case *appsv1.DaemonSet:
		return nginxTemplateImage(obj.Spec.Template)
	case *appsv1.Deployment:
		return nginxTemplateImage(obj.Spec.Template)
	default:
		return ""
	}
}

// setNginxImageAnnotation records the nginx container image of the template, after patches, so the
// control plane can validate a Pod against it even if a webhook rewrites the Pod's image.
func setNginxImageAnnotation(template *corev1.PodTemplateSpec) {
	image := nginxTemplateImage(*template)
	if image == "" {
		return
	}
	if template.Annotations == nil {
		template.Annotations = make(map[string]string)
	}
	template.Annotations[nginxTypes.NginxImageAnnotation] = image
}

// nginxTemplateImage returns the image of the template's nginx container, or "" if it has none.
func nginxTemplateImage(template corev1.PodTemplateSpec) string {
	for _, c := range template.Spec.Containers {
		if c.Name == "nginx" {
			return c.Image
		}
	}
	return ""
}

// determineReplicas determines the appropriate replica count for a deployment based on HPA status.
//
// HPA Replicas Management Strategy:
//
// When an HPA is managing a deployment, we must read the current deployment's replicas
// from the cluster and use that value, rather than trying to set our own value or read
// from HPA.Status.DesiredReplicas (which is eventually consistent and stale).
//
// Why we can't use HPA.Status.DesiredReplicas:
// - HPA.Status updates lag behind Deployment.Spec.Replicas changes
// - When HPA scales down: HPA writes Deployment.Spec → then updates its own Status
// - If we read Status during this window, we get the OLD value and overwrite HPA's new value
// - This creates a race condition causing pod churn
//
// Our approach:
// - When HPA exists: Read current deployment replicas from cluster and use that
// - When HPA doesn't exist yet: Set replicas for initial deployment creation
// - When HPA exists but Deployment doesn't exist yet: Set replicas for initial deployment creation
// - When HPA is disabled: Set replicas normally.
func (p *NginxProvisioner) determineReplicas(
	objectMeta metav1.ObjectMeta,
	deploymentCfg ngfAPIv1alpha2.DeploymentSpec,
) *int32 {
	replicas := deploymentCfg.Replicas

	if !isAutoscalingEnabled(&deploymentCfg) {
		return replicas
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	hpa := &autoscalingv2.HorizontalPodAutoscaler{}
	err := p.k8sClient.Get(ctx, types.NamespacedName{
		Namespace: objectMeta.Namespace,
		Name:      objectMeta.Name,
	}, hpa)
	if err != nil {
		return replicas
	}

	existingDeployment := &appsv1.Deployment{}
	err = p.k8sClient.Get(ctx, types.NamespacedName{
		Namespace: objectMeta.Namespace,
		Name:      objectMeta.Name,
	}, existingDeployment)

	if err == nil && existingDeployment.Spec.Replicas != nil {
		replicas = existingDeployment.Spec.Replicas
	}

	return replicas
}

// applyPatches applies the provided patches to the given object.
func applyPatches(obj client.Object, patches []ngfAPIv1alpha2.Patch) error {
	if len(patches) == 0 {
		return nil
	}

	// Convert object to JSON
	objData, err := json.Marshal(obj)
	if err != nil {
		return fmt.Errorf("failed to marshal object: %w", err)
	}

	// Apply each patch in sequence
	for i, patch := range patches {
		if patch.Value == nil || len(patch.Value.Raw) == 0 {
			continue
		}
		patchType := ngfAPIv1alpha2.PatchTypeStrategicMerge
		if patch.Type != nil {
			patchType = *patch.Type
		}

		patchedData, applyErr := applyPatch(obj, objData, patch.Value.Raw, patchType, i)
		if applyErr != nil {
			return applyErr
		}

		objData = patchedData
	}

	if err := validatePatchedIdentity(obj, objData); err != nil {
		return err
	}

	if err := json.Unmarshal(objData, obj); err != nil {
		return fmt.Errorf("failed to unmarshal patched object: %w", err)
	}

	return nil
}

// applyPatch applies a single patch of the given type to the JSON of an object and returns the patched JSON.
func applyPatch(
	obj client.Object,
	objData, patchData []byte,
	patchType ngfAPIv1alpha2.PatchType,
	index int,
) ([]byte, error) {
	switch patchType {
	case ngfAPIv1alpha2.PatchTypeStrategicMerge:
		patchedData, err := strategicpatch.StrategicMergePatch(objData, patchData, obj)
		if err != nil {
			return nil, fmt.Errorf("failed to apply %s patch %d: %w", patchType, index, err)
		}
		return patchedData, nil
	case ngfAPIv1alpha2.PatchTypeMerge:
		patchedData, err := jsonpatch.MergePatch(objData, patchData)
		if err != nil {
			return nil, fmt.Errorf("failed to apply %s patch %d: %w", patchType, index, err)
		}
		return patchedData, nil
	case ngfAPIv1alpha2.PatchTypeJSONPatch:
		jsonPatch, err := jsonpatch.DecodePatch(patchData)
		if err != nil {
			return nil, fmt.Errorf("failed to decode json patch %d: %w", index, err)
		}
		patchedData, err := jsonPatch.Apply(objData)
		if err != nil {
			return nil, fmt.Errorf("failed to apply %s patch %d: %w", patchType, index, err)
		}
		return patchedData, nil
	default:
		return nil, fmt.Errorf("unsupported patch type: %s", patchType)
	}
}

// validatePatchedIdentity ensures the patched object keeps the name and namespace NGF chose for it. Without it, a
// patch could place a data plane object in a namespace the Gateway has no rights to and run it under the service
// account of that namespace.
func validatePatchedIdentity(obj client.Object, objData []byte) error {
	var patchedIdentity metav1.PartialObjectMetadata
	if err := json.Unmarshal(objData, &patchedIdentity); err != nil {
		return fmt.Errorf("failed to unmarshal patched object metadata: %w", err)
	}

	if patchedIdentity.GetName() != obj.GetName() || patchedIdentity.GetNamespace() != obj.GetNamespace() {
		return errors.New("patches must not change metadata.name or metadata.namespace")
	}

	return nil
}

// buildNginxPodTemplateSpec builds the complete pod template spec.
func (p *NginxProvisioner) buildNginxPodTemplateSpec(
	objectMeta metav1.ObjectMeta,
	nProxyCfg *graph.EffectiveNginxProxy,
	ports []portProtoEntry,
	names resourceNames,
) corev1.PodTemplateSpec {
	// Build container ports and pod annotations
	containerPorts, podAnnotations := p.buildContainerPortsAndAnnotations(ports, nProxyCfg, objectMeta.Annotations)

	// Build NGINX container
	nginxContainer := p.buildNginxContainer(containerPorts, nProxyCfg)

	// Build base volumes
	volumes := p.buildBaseVolumes(names)

	// Build containers list
	containers := []corev1.Container{nginxContainer}

	// Configure WAF if enabled (requires NGINX Plus)
	if p.cfg.Plus && graph.WAFEnabledForNginxProxy(nProxyCfg) {
		containers, volumes = p.configureWAF(containers, volumes, nProxyCfg)
	}

	// Build init containers
	initContainers := p.buildInitContainers(nProxyCfg)

	// Create base pod template spec
	spec := p.buildBasePodTemplateSpec(objectMeta, podAnnotations, containers, initContainers, volumes)

	// Apply user configuration overrides
	p.applyUserConfiguration(&spec, nProxyCfg)

	// Configure image pull secrets
	p.configureImagePullSecrets(&spec, names)

	// Configure NGINX Plus if enabled
	if p.cfg.Plus {
		p.configureNginxPlus(&spec, names)
	}

	// Configure dataplane key secret for NGINX One Console telemetry
	if p.cfg.NginxOneConsoleTelemetryConfig.DataplaneKeySecretName != "" {
		p.configureDataplaneKeySecret(
			&spec,
			names.dataplaneKey,
			agentNICVolumeName,
			fmt.Sprintf("%s/%s", agentVolumeMountPath, agentNICDataplaneKeyFile),
			secrets.DataplaneSecretKey,
		)
	}

	return spec
}

// buildContainerPortsAndAnnotations builds container ports and pod annotations.
func (p *NginxProvisioner) buildContainerPortsAndAnnotations(
	ports []portProtoEntry,
	nProxyCfg *graph.EffectiveNginxProxy,
	baseAnnotations map[string]string,
) ([]corev1.ContainerPort, map[string]string) {
	hostPorts := configuredHostPorts(nProxyCfg)
	var exposedReadinessPort int32
	if isNginxReadinessProbeExposed(nProxyCfg) {
		exposedReadinessPort = dataplane.GetNginxReadinessProbePort(nProxyCfg)
	}

	// Keep only ports with hostPort mappings and the exposed readiness port,
	// and count protocols only across retained entries so omitted listeners
	// cannot change declared port names.
	declaredPorts := make([]portProtoEntry, 0, len(ports))
	protocolsPerPort := make(map[int32]int)
	for _, entry := range ports {
		_, bound := hostPorts[entry.Port]
		isExposedReadiness := exposedReadinessPort != 0 &&
			entry.Port == exposedReadinessPort &&
			entry.Protocol == corev1.ProtocolTCP
		if !bound && !isExposedReadiness {
			continue
		}
		declaredPorts = append(declaredPorts, entry)
		protocolsPerPort[entry.Port]++
	}

	containerPorts := make([]corev1.ContainerPort, 0, len(declaredPorts))
	for _, entry := range declaredPorts {
		name := fmt.Sprintf("port-%d", entry.Port)
		if protocolsPerPort[entry.Port] > 1 {
			name = fmt.Sprintf("port-%d-%s", entry.Port, strings.ToLower(string(entry.Protocol)))
		}
		containerPort := corev1.ContainerPort{
			Name:          name,
			ContainerPort: entry.Port,
			Protocol:      entry.Protocol,
			HostPort:      hostPorts[entry.Port],
		}
		containerPorts = append(containerPorts, containerPort)
	}

	podAnnotations := make(map[string]string)
	maps.Copy(podAnnotations, baseAnnotations)

	// Add metrics port if enabled
	if port, enabled := graph.MetricsEnabledForNginxProxy(nProxyCfg); enabled {
		metricsPort := config.DefaultNginxMetricsPort
		if port != nil {
			metricsPort = *port
		}

		containerPorts = append(containerPorts, corev1.ContainerPort{
			Name:          "metrics",
			ContainerPort: metricsPort,
			HostPort:      hostPorts[metricsPort],
		})

		podAnnotations["prometheus.io/scrape"] = "true"
		podAnnotations["prometheus.io/port"] = strconv.Itoa(int(metricsPort))
	}

	// need to sort ports so everytime buildNginxPodTemplateSpec is called it will generate the exact same
	// array of ports. This is needed to satisfy deterministic results of the method.
	sort.Slice(containerPorts, func(i, j int) bool {
		if containerPorts[i].ContainerPort != containerPorts[j].ContainerPort {
			return containerPorts[i].ContainerPort < containerPorts[j].ContainerPort
		}
		return containerPorts[i].Protocol < containerPorts[j].Protocol
	})

	return containerPorts, podAnnotations
}

// configuredHostPorts returns host port mappings for the effective workload.
func configuredHostPorts(nProxyCfg *graph.EffectiveNginxProxy) map[int32]int32 {
	if nProxyCfg == nil || nProxyCfg.Kubernetes == nil {
		return nil
	}

	var mappings []ngfAPIv1alpha2.HostPort
	if nProxyCfg.Kubernetes.Deployment != nil {
		mappings = nProxyCfg.Kubernetes.Deployment.Container.HostPorts
	} else if nProxyCfg.Kubernetes.DaemonSet != nil {
		mappings = nProxyCfg.Kubernetes.DaemonSet.Container.HostPorts
	}

	ports := make(map[int32]int32, len(mappings))
	for _, mapping := range mappings {
		ports[mapping.ContainerPort] = mapping.Port
	}
	return ports
}

// buildNginxContainer builds the base NGINX container.
func (p *NginxProvisioner) buildNginxContainer(
	containerPorts []corev1.ContainerPort,
	nProxyCfg *graph.EffectiveNginxProxy,
) corev1.Container {
	image, pullPolicy := p.buildImage(nProxyCfg)

	return corev1.Container{
		Name:            "nginx",
		Image:           image,
		ImagePullPolicy: pullPolicy,
		Ports:           containerPorts,
		ReadinessProbe:  p.buildReadinessProbe(nProxyCfg),
		SecurityContext: &corev1.SecurityContext{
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
		},
		VolumeMounts: []corev1.VolumeMount{
			{MountPath: "/etc/nginx-agent", Name: "nginx-agent"},
			{MountPath: "/var/run/secrets/ngf", Name: "nginx-agent-tls"},
			{MountPath: "/var/run/secrets/ngf/serviceaccount", Name: "token"},
			{MountPath: "/var/log/nginx-agent", Name: "nginx-agent-log"},
			{MountPath: "/var/lib/nginx-agent", Name: "nginx-agent-lib"},
			{MountPath: "/etc/nginx/conf.d", Name: "nginx-conf"},
			{MountPath: "/etc/nginx/stream-conf.d", Name: "nginx-stream-conf"},
			{MountPath: "/etc/nginx/main-includes", Name: "nginx-main-includes"},
			{MountPath: "/etc/nginx/events-includes", Name: "nginx-events-includes"},
			{MountPath: "/etc/nginx/secrets", Name: "nginx-secrets"},
			{MountPath: "/var/run/nginx", Name: "nginx-run"},
			{MountPath: "/var/cache/nginx", Name: "nginx-cache"},
			{MountPath: "/etc/nginx/includes", Name: "nginx-includes"},
		},
	}
}

// buildBaseVolumes builds the base volumes needed for NGINX.
func (p *NginxProvisioner) buildBaseVolumes(names resourceNames) []corev1.Volume {
	tokenAudience := fmt.Sprintf("%s.%s.svc", p.cfg.GatewayPodConfig.ServiceName, p.cfg.GatewayPodConfig.Namespace)

	return []corev1.Volume{
		{
			Name: "token",
			VolumeSource: corev1.VolumeSource{
				Projected: &corev1.ProjectedVolumeSource{
					Sources: []corev1.VolumeProjection{
						{
							ServiceAccountToken: &corev1.ServiceAccountTokenProjection{
								Path:     "token",
								Audience: tokenAudience,
							},
						},
					},
				},
			},
		},
		{Name: "nginx-agent", VolumeSource: emptyDirVolumeSource},
		{
			Name: "nginx-agent-config",
			VolumeSource: corev1.VolumeSource{
				ConfigMap: &corev1.ConfigMapVolumeSource{
					LocalObjectReference: corev1.LocalObjectReference{
						Name: names.nginxAgentConfigMap,
					},
				},
			},
		},
		{
			Name: "nginx-agent-tls",
			VolumeSource: corev1.VolumeSource{
				Secret: &corev1.SecretVolumeSource{
					SecretName: names.agentTLS,
				},
			},
		},
		{Name: "nginx-agent-log", VolumeSource: emptyDirVolumeSource},
		{Name: "nginx-agent-lib", VolumeSource: emptyDirVolumeSource},
		{Name: "nginx-conf", VolumeSource: emptyDirVolumeSource},
		{Name: "nginx-stream-conf", VolumeSource: emptyDirVolumeSource},
		{Name: "nginx-main-includes", VolumeSource: emptyDirVolumeSource},
		{Name: "nginx-events-includes", VolumeSource: emptyDirVolumeSource},
		{Name: "nginx-secrets", VolumeSource: emptyDirVolumeSource},
		{Name: "nginx-run", VolumeSource: emptyDirVolumeSource},
		{Name: "nginx-cache", VolumeSource: emptyDirVolumeSource},
		{Name: "nginx-includes", VolumeSource: emptyDirVolumeSource},
		{
			Name: "nginx-includes-bootstrap",
			VolumeSource: corev1.VolumeSource{
				ConfigMap: &corev1.ConfigMapVolumeSource{
					LocalObjectReference: corev1.LocalObjectReference{
						Name: names.nginxIncludesConfigMap,
					},
				},
			},
		},
	}
}

// buildInitContainers builds the init containers.
func (p *NginxProvisioner) buildInitContainers(nProxyCfg *graph.EffectiveNginxProxy) []corev1.Container {
	_, pullPolicy := p.buildImage(nProxyCfg)

	clusterID := "unknown"
	if val, ok := p.cfg.AgentLabels["cluster-id"]; ok {
		clusterID = val
	}

	return []corev1.Container{
		{
			Name:            "init",
			Image:           p.cfg.GatewayPodConfig.Image,
			ImagePullPolicy: pullPolicy,
			Command: []string{
				"/usr/bin/gateway",
				"initialize",
				"--source", "/agent/nginx-agent.conf",
				"--destination", "/etc/nginx-agent",
				"--permissions", file.RegularFileMode,
				"--source", "/includes/main.conf",
				"--destination", "/etc/nginx/main-includes",
				"--permissions", file.RegularFileMode,
				"--source", "/includes/events.conf",
				"--destination", "/etc/nginx/events-includes",
				"--permissions", file.RegularFileMode,
			},
			Env: []corev1.EnvVar{
				{
					Name: "POD_UID",
					ValueFrom: &corev1.EnvVarSource{
						FieldRef: &corev1.ObjectFieldSelector{
							FieldPath: "metadata.uid",
						},
					},
				},
				{
					Name:  "CLUSTER_UID",
					Value: clusterID,
				},
			},
			VolumeMounts: []corev1.VolumeMount{
				{MountPath: "/agent", Name: "nginx-agent-config"},
				{MountPath: "/etc/nginx-agent", Name: "nginx-agent"},
				{MountPath: "/includes", Name: "nginx-includes-bootstrap"},
				{MountPath: "/etc/nginx/main-includes", Name: "nginx-main-includes"},
				{MountPath: "/etc/nginx/events-includes", Name: "nginx-events-includes"},
			},
			SecurityContext: &corev1.SecurityContext{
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
			},
		},
	}
}

// buildBasePodTemplateSpec builds the base pod template spec.
func (p *NginxProvisioner) buildBasePodTemplateSpec(
	objectMeta metav1.ObjectMeta,
	podAnnotations map[string]string,
	containers []corev1.Container,
	initContainers []corev1.Container,
	volumes []corev1.Volume,
) corev1.PodTemplateSpec {
	return corev1.PodTemplateSpec{
		ObjectMeta: metav1.ObjectMeta{
			Labels:      objectMeta.Labels,
			Annotations: podAnnotations,
		},
		Spec: corev1.PodSpec{
			AutomountServiceAccountToken: helpers.GetPointer(true),
			Containers:                   containers,
			InitContainers:               initContainers,
			ImagePullSecrets:             []corev1.LocalObjectReference{},
			ServiceAccountName:           objectMeta.Name,
			SecurityContext: &corev1.PodSecurityContext{
				FSGroup:      helpers.GetPointer[int64](1001),
				RunAsNonRoot: helpers.GetPointer(true),
				Sysctls: []corev1.Sysctl{
					{
						Name:  "net.ipv4.ip_unprivileged_port_start",
						Value: "0",
					},
				},
			},
			Volumes: volumes,
		},
	}
}

// applyUserConfiguration applies user-defined configuration overrides.
func (p *NginxProvisioner) applyUserConfiguration(
	spec *corev1.PodTemplateSpec,
	nProxyCfg *graph.EffectiveNginxProxy,
) {
	if nProxyCfg == nil || nProxyCfg.Kubernetes == nil {
		return
	}

	var podSpec *ngfAPIv1alpha2.PodSpec
	var containerSpec *ngfAPIv1alpha2.ContainerSpec

	if nProxyCfg.Kubernetes.Deployment != nil {
		podSpec = &nProxyCfg.Kubernetes.Deployment.Pod
		containerSpec = &nProxyCfg.Kubernetes.Deployment.Container
	} else if nProxyCfg.Kubernetes.DaemonSet != nil {
		podSpec = &nProxyCfg.Kubernetes.DaemonSet.Pod
		containerSpec = &nProxyCfg.Kubernetes.DaemonSet.Container
	}

	// Apply pod-level configuration
	if podSpec != nil {
		spec.Spec.TerminationGracePeriodSeconds = podSpec.TerminationGracePeriodSeconds
		if podSpec.PriorityClassName != nil {
			spec.Spec.PriorityClassName = *podSpec.PriorityClassName
		}
		spec.Spec.Affinity = podSpec.Affinity
		spec.Spec.NodeSelector = podSpec.NodeSelector
		spec.Spec.Tolerations = podSpec.Tolerations
		spec.Spec.Volumes = append(spec.Spec.Volumes, podSpec.Volumes...)
		spec.Spec.TopologySpreadConstraints = podSpec.TopologySpreadConstraints
	}

	// Apply container-level configuration (NGINX container only)
	if containerSpec != nil {
		container := spec.Spec.Containers[0]
		if containerSpec.Resources != nil {
			container.Resources = *containerSpec.Resources
		}
		container.Lifecycle = containerSpec.Lifecycle
		container.VolumeMounts = append(container.VolumeMounts, containerSpec.VolumeMounts...)

		if containerSpec.Debug != nil && *containerSpec.Debug {
			container.Command = append(container.Command, "/agent/entrypoint.sh")
			container.Args = append(container.Args, "debug")
		}

		spec.Spec.Containers[0] = container
	}
}

// configureImagePullSecrets configures image pull secrets.
func (p *NginxProvisioner) configureImagePullSecrets(
	spec *corev1.PodTemplateSpec,
	names resourceNames,
) {
	for name := range names.dockerSecrets {
		ref := corev1.LocalObjectReference{Name: name}
		spec.Spec.ImagePullSecrets = append(spec.Spec.ImagePullSecrets, ref)
	}

	// need to sort secret names so everytime buildNginxPodTemplateSpec is called it will generate the exact same
	// array of secrets. This is needed to satisfy deterministic results of the method.
	sort.Slice(spec.Spec.ImagePullSecrets, func(i, j int) bool {
		return spec.Spec.ImagePullSecrets[i].Name < spec.Spec.ImagePullSecrets[j].Name
	})
}

// configureNginxPlus configures NGINX Plus specific settings.
func (p *NginxProvisioner) configureNginxPlus(
	spec *corev1.PodTemplateSpec,
	names resourceNames,
) {
	initCmd := spec.Spec.InitContainers[0].Command
	initCmd = append(
		initCmd,
		"--source", path.Join(mgmtBootstrapMountPath, configmaps.MgmtConfKey),
		"--destination", "/etc/nginx/main-includes",
		"--permissions", file.SecretFileMode,
		"--nginx-plus",
	)
	spec.Spec.InitContainers[0].Command = initCmd

	spec.Spec.Volumes = append(spec.Spec.Volumes, corev1.Volume{
		Name: "nginx-mgmt-bootstrap",
		VolumeSource: corev1.VolumeSource{
			Secret: &corev1.SecretVolumeSource{SecretName: names.mgmtBootstrap},
		},
	})
	spec.Spec.InitContainers[0].VolumeMounts = append(
		spec.Spec.InitContainers[0].VolumeMounts,
		corev1.VolumeMount{
			Name:      "nginx-mgmt-bootstrap",
			MountPath: mgmtBootstrapMountPath,
			ReadOnly:  true,
		},
	)

	// Add NGINX Plus volumes and volume mounts
	volumeMounts := spec.Spec.Containers[0].VolumeMounts

	// Add nginx-lib volume
	volumeMounts = append(volumeMounts, corev1.VolumeMount{
		Name:      "nginx-lib",
		MountPath: "/var/lib/nginx/state",
	})
	spec.Spec.Volumes = append(spec.Spec.Volumes, corev1.Volume{
		Name:         "nginx-lib",
		VolumeSource: emptyDirVolumeSource,
	})

	// Add JWT license if configured
	if names.jwt != "" {
		volumeMounts = append(volumeMounts, corev1.VolumeMount{
			Name:      "nginx-plus-license",
			MountPath: "/etc/nginx/" + secrets.LicenseJWTKey,
			SubPath:   secrets.LicenseJWTKey,
		})
		spec.Spec.Volumes = append(spec.Spec.Volumes, corev1.Volume{
			Name: "nginx-plus-license",
			VolumeSource: corev1.VolumeSource{
				Secret: &corev1.SecretVolumeSource{SecretName: names.jwt},
			},
		})
	}

	// Add usage certs if configured. The Secrets are mounted read-only into the init container only; the
	// init container copies their contents into the writable nginx-secrets volume (under the same
	// filenames the dynamic config generator uses) so nginx-agent has write access for its own file
	// management once it takes over from this bootstrap config.
	if names.ca != "" || names.clientSSL != "" {
		sources := []corev1.VolumeProjection{}
		initCmd := spec.Spec.InitContainers[0].Command
		destDir := path.Dir(nginxconfig.MgmtCAFile)
		if names.ca != "" {
			caFileName := path.Base(nginxconfig.MgmtCAFile)
			sources = append(sources, corev1.VolumeProjection{
				Secret: &corev1.SecretProjection{
					LocalObjectReference: corev1.LocalObjectReference{Name: names.ca},
					Items:                []corev1.KeyToPath{{Key: secrets.CAKey, Path: caFileName}},
				},
			})
			initCmd = append(initCmd,
				"--source", path.Join(usageCertsSourceMountPath, caFileName),
				"--destination", destDir,
				"--permissions", file.SecretFileMode,
			)
		}
		if names.clientSSL != "" {
			certFileName := path.Base(nginxconfig.MgmtClientSSLCertFile)
			keyFileName := path.Base(nginxconfig.MgmtClientSSLKeyFile)
			sources = append(sources, corev1.VolumeProjection{
				Secret: &corev1.SecretProjection{
					LocalObjectReference: corev1.LocalObjectReference{Name: names.clientSSL},
					Items: []corev1.KeyToPath{
						{Key: secrets.TLSCertKey, Path: certFileName},
						{Key: secrets.TLSKeyKey, Path: keyFileName},
					},
				},
			})
			initCmd = append(initCmd,
				"--source", path.Join(usageCertsSourceMountPath, certFileName),
				"--destination", destDir,
				"--permissions", file.SecretFileMode,
				"--source", path.Join(usageCertsSourceMountPath, keyFileName),
				"--destination", destDir,
				"--permissions", file.SecretFileMode,
			)
		}
		spec.Spec.InitContainers[0].Command = initCmd

		spec.Spec.Volumes = append(spec.Spec.Volumes, corev1.Volume{
			Name: "nginx-plus-usage-certs",
			VolumeSource: corev1.VolumeSource{
				Projected: &corev1.ProjectedVolumeSource{
					Sources: sources,
				},
			},
		})

		spec.Spec.InitContainers[0].VolumeMounts = append(spec.Spec.InitContainers[0].VolumeMounts,
			corev1.VolumeMount{Name: "nginx-plus-usage-certs", MountPath: usageCertsSourceMountPath, ReadOnly: true},
			corev1.VolumeMount{Name: "nginx-secrets", MountPath: destDir},
		)
	}

	spec.Spec.Containers[0].VolumeMounts = volumeMounts
}

// configureDataplaneKeySecret configures a dataplane key.
func (p *NginxProvisioner) configureDataplaneKeySecret(
	spec *corev1.PodTemplateSpec,
	resourceName, volumeName, mountPath, subPath string,
) {
	spec.Spec.Containers[0].VolumeMounts = append(
		spec.Spec.Containers[0].VolumeMounts, corev1.VolumeMount{
			Name:      volumeName,
			MountPath: mountPath,
			SubPath:   subPath,
		},
	)
	spec.Spec.Volumes = append(spec.Spec.Volumes, corev1.Volume{
		Name: volumeName,
		VolumeSource: corev1.VolumeSource{
			Secret: &corev1.SecretVolumeSource{
				SecretName: resourceName,
			},
		},
	})
}

func (p *NginxProvisioner) buildImage(nProxyCfg *graph.EffectiveNginxProxy) (string, corev1.PullPolicy) {
	return DetermineNginxImageName(nProxyCfg, p.cfg.Plus, p.cfg.GatewayPodConfig.Version)
}

func buildNginxDeploymentHPA(
	objectMeta metav1.ObjectMeta,
	autoScaling *ngfAPIv1alpha2.AutoscalingSpec,
) *autoscalingv2.HorizontalPodAutoscaler {
	cpuUtil := autoScaling.TargetCPUUtilizationPercentage
	memUtil := autoScaling.TargetMemoryUtilizationPercentage

	metricsLen := len(autoScaling.Metrics)
	if cpuUtil != nil {
		metricsLen++
	}
	if memUtil != nil {
		metricsLen++
	}

	metrics := make([]autoscalingv2.MetricSpec, 0, metricsLen)

	if cpuUtil != nil {
		metrics = append(metrics, autoscalingv2.MetricSpec{
			Type: autoscalingv2.ResourceMetricSourceType,
			Resource: &autoscalingv2.ResourceMetricSource{
				Name: "cpu",
				Target: autoscalingv2.MetricTarget{
					Type:               autoscalingv2.UtilizationMetricType,
					AverageUtilization: cpuUtil,
				},
			},
		})
	}

	if memUtil != nil {
		metrics = append(metrics, autoscalingv2.MetricSpec{
			Type: autoscalingv2.ResourceMetricSourceType,
			Resource: &autoscalingv2.ResourceMetricSource{
				Name: "memory",
				Target: autoscalingv2.MetricTarget{
					Type:               autoscalingv2.UtilizationMetricType,
					AverageUtilization: memUtil,
				},
			},
		})
	}

	metrics = append(metrics, autoScaling.Metrics...)

	return &autoscalingv2.HorizontalPodAutoscaler{
		ObjectMeta: objectMeta,
		Spec: autoscalingv2.HorizontalPodAutoscalerSpec{
			ScaleTargetRef: autoscalingv2.CrossVersionObjectReference{
				APIVersion: "apps/v1",
				Kind:       "Deployment",
				Name:       objectMeta.Name,
			},
			MinReplicas: autoScaling.MinReplicas,
			MaxReplicas: autoScaling.MaxReplicas,
			Metrics:     metrics,
			Behavior:    autoScaling.Behavior,
		},
	}
}

// configureWAF configures WAF containers, volume mounts, and volumes.
func (p *NginxProvisioner) configureWAF(
	containers []corev1.Container,
	volumes []corev1.Volume,
	nProxyCfg *graph.EffectiveNginxProxy,
) ([]corev1.Container, []corev1.Volume) {
	// Add WAF containers
	wafContainers := p.buildWAFContainers(nProxyCfg)
	containers = append(containers, wafContainers...)

	// Add WAF volume mounts to NGINX container
	nginxContainer := containers[0]
	nginxContainer.VolumeMounts = append(nginxContainer.VolumeMounts, buildNginxWAFVolumeMounts()...)
	containers[0] = nginxContainer

	// Add WAF volumes
	wafVolumes := buildWAFSharedVolumes()
	volumes = append(volumes, wafVolumes...)

	return containers, volumes
}

// buildWAFSharedVolumes creates the required shared volumes for WAF containers.
func buildWAFSharedVolumes() []corev1.Volume {
	return []corev1.Volume{
		{
			Name:         appProtectBundlesVolumeName,
			VolumeSource: emptyDirVolumeSource,
		},
		{
			Name:         appProtectConfigVolumeName,
			VolumeSource: emptyDirVolumeSource,
		},
		{
			Name:         appProtectBdConfigVolumeName,
			VolumeSource: emptyDirVolumeSource,
		},
		{
			Name:         appProtectLockVolumeName,
			VolumeSource: emptyDirVolumeSource,
		},
	}
}

// buildNginxWAFVolumeMounts creates the required volume mounts for NGINX container when WAF is enabled.
func buildNginxWAFVolumeMounts() []corev1.VolumeMount {
	return []corev1.VolumeMount{
		{
			Name:      appProtectBundlesVolumeName,
			MountPath: "/etc/app_protect/bundles",
		},
		{
			Name:      appProtectConfigVolumeName,
			MountPath: "/opt/app_protect/config",
		},
		{
			Name:      appProtectBdConfigVolumeName,
			MountPath: "/opt/app_protect/bd_config",
		},
		{
			Name:      appProtectLockVolumeName,
			MountPath: "/opt/app_protect/lock",
		},
	}
}

// buildWAFContainers creates the WAF enforcer and config manager containers.
func (p *NginxProvisioner) buildWAFContainers(nProxyCfg *graph.EffectiveNginxProxy) []corev1.Container {
	var containers []corev1.Container
	var wafContainersCfg *ngfAPIv1alpha2.WAFContainerSpec

	// Get WAF container configuration
	if nProxyCfg != nil && nProxyCfg.Kubernetes != nil {
		if nProxyCfg.Kubernetes.Deployment != nil {
			wafContainersCfg = nProxyCfg.Kubernetes.Deployment.WAFContainers
		} else if nProxyCfg.Kubernetes.DaemonSet != nil {
			wafContainersCfg = nProxyCfg.Kubernetes.DaemonSet.WAFContainers
		}
	}

	// Build WAF Enforcer container
	enforcerContainer := p.buildWAFEnforcerContainer(wafContainersCfg)
	containers = append(containers, enforcerContainer)

	// Build WAF Config Manager container
	configMgrContainer := p.buildWAFConfigManagerContainer(wafContainersCfg)
	containers = append(containers, configMgrContainer)

	return containers
}

// buildWAFEnforcerContainer creates the WAF enforcer container.
func (p *NginxProvisioner) buildWAFEnforcerContainer(
	wafContainersCfg *ngfAPIv1alpha2.WAFContainerSpec,
) corev1.Container {
	image := p.buildWAFImage(
		defaultWAFEnforcerImagePath,
		waf.Release,
		wafContainersCfg,
		"enforcer",
	)

	container := corev1.Container{
		Name:            "waf-enforcer",
		Image:           image,
		ImagePullPolicy: defaultImagePullPolicy,
		SecurityContext: &corev1.SecurityContext{
			RunAsUser:                helpers.GetPointer[int64](101),
			AllowPrivilegeEscalation: helpers.GetPointer(false),
			RunAsNonRoot:             helpers.GetPointer(true),
			ReadOnlyRootFilesystem:   helpers.GetPointer(true),
			Capabilities: &corev1.Capabilities{
				Drop: []corev1.Capability{"ALL"},
			},
		},
		Env: []corev1.EnvVar{
			{Name: "ENFORCER_PORT", Value: "50000"},
			{Name: "ENFORCER_CONFIG_TIMEOUT", Value: "0"},
		},
		VolumeMounts: []corev1.VolumeMount{
			{
				Name:      appProtectBdConfigVolumeName,
				MountPath: "/opt/app_protect/bd_config",
			},
		},
	}

	// Apply user-configured settings
	if wafContainersCfg != nil && wafContainersCfg.Enforcer != nil {
		if wafContainersCfg.Enforcer.Resources != nil {
			container.Resources = *wafContainersCfg.Enforcer.Resources
		}
		if len(wafContainersCfg.Enforcer.VolumeMounts) > 0 {
			container.VolumeMounts = append(container.VolumeMounts, wafContainersCfg.Enforcer.VolumeMounts...)
		}
	}

	return container
}

// buildWAFConfigManagerContainer creates the WAF config manager container.
func (p *NginxProvisioner) buildWAFConfigManagerContainer(
	wafContainersCfg *ngfAPIv1alpha2.WAFContainerSpec,
) corev1.Container {
	image := p.buildWAFImage(
		defaultWAFConfigMgrImagePath,
		waf.Release,
		wafContainersCfg,
		"configManager",
	)

	container := corev1.Container{
		Name:            "waf-config-mgr",
		Image:           image,
		ImagePullPolicy: defaultImagePullPolicy,
		SecurityContext: &corev1.SecurityContext{
			AllowPrivilegeEscalation: helpers.GetPointer(false),
			RunAsNonRoot:             helpers.GetPointer(true),
			RunAsUser:                helpers.GetPointer[int64](101),
			ReadOnlyRootFilesystem:   helpers.GetPointer(true),
			Capabilities: &corev1.Capabilities{
				Drop: []corev1.Capability{"ALL"},
			},
		},
		VolumeMounts: []corev1.VolumeMount{
			{
				Name:      appProtectBdConfigVolumeName,
				MountPath: "/opt/app_protect/bd_config",
			},
			{
				Name:      appProtectConfigVolumeName,
				MountPath: "/opt/app_protect/config",
			},
			{
				Name:      appProtectBundlesVolumeName,
				MountPath: "/etc/app_protect/bundles",
			},
			{
				Name:      appProtectLockVolumeName,
				MountPath: "/opt/app_protect/lock",
			},
		},
	}

	// Apply user-configured settings
	if wafContainersCfg != nil && wafContainersCfg.ConfigManager != nil {
		if wafContainersCfg.ConfigManager.Resources != nil {
			container.Resources = *wafContainersCfg.ConfigManager.Resources
		}
		if len(wafContainersCfg.ConfigManager.VolumeMounts) > 0 {
			container.VolumeMounts = append(container.VolumeMounts, wafContainersCfg.ConfigManager.VolumeMounts...)
		}
	}

	return container
}

// buildWAFImage builds the WAF container image string.
func (p *NginxProvisioner) buildWAFImage(
	defaultImagePath,
	defaultTag string,
	wafContainersCfg *ngfAPIv1alpha2.WAFContainerSpec,
	containerType string,
) string {
	image := defaultImagePath
	tag := defaultTag

	if wafContainersCfg != nil {
		var containerCfg *ngfAPIv1alpha2.WAFContainerConfig
		switch containerType {
		case "enforcer":
			containerCfg = wafContainersCfg.Enforcer
		case "configManager":
			containerCfg = wafContainersCfg.ConfigManager
		}

		if containerCfg != nil && containerCfg.Image != nil {
			if containerCfg.Image.Repository != nil {
				image = *containerCfg.Image.Repository
			}
			if containerCfg.Image.Tag != nil {
				tag = *containerCfg.Image.Tag
			}
		}
	}

	return fmt.Sprintf("%s:%s", image, tag)
}

// TODO(sberman): see about how this can be made more elegant. Maybe create some sort of Object factory
// that can better store/build all the objects we need, to reduce the amount of duplicate object lists that we
// have everywhere.
func (p *NginxProvisioner) buildResourcesForInvalidGatewayCleanup(
	deploymentNSName types.NamespacedName,
) []client.Object {
	// Returned in deletion order, reversing the order these are created in: the external load
	// balancer stops directing traffic at the data plane before the data plane goes away, and the
	// secrets and config the data plane reads outlive it.

	// Order to delete:
	// 1. external load balancer
	// 2. deployment/daemonset
	// 3. service and metrics service
	// 4. hpa (Horizontal Pod Autoscaler)
	// 5. pdb (Pod Disruption Budget)
	// 6. service monitor
	// 7. role/binding (if openshift)
	// 8. serviceaccount
	// 9. configmaps
	// 10. secrets

	var objects []client.Object

	meta := func(name string) metav1.ObjectMeta {
		return metav1.ObjectMeta{
			Name:      name,
			Namespace: deploymentNSName.Namespace,
		}
	}

	resourceName := func(suffix string) string {
		return controller.CreateNginxResourceName(deploymentNSName.Name, suffix)
	}

	baseMeta := meta(deploymentNSName.Name)

	// 1. External load balancer
	if p.cfg.ExternalLoadBalancer {
		il := &unstructured.Unstructured{}
		il.SetGroupVersionKind(kinds.IngressLinkGVK)
		il.SetName(baseMeta.Name)
		il.SetNamespace(baseMeta.Namespace)
		objects = append(objects, il)
	}

	// 2. Deployment/DaemonSet
	objects = append(
		objects,
		&appsv1.Deployment{ObjectMeta: baseMeta},
		&appsv1.DaemonSet{ObjectMeta: baseMeta},
	)

	// 3. Service. The metrics Service is deleted even if the ServiceMonitor CRD has since been removed.
	objects = append(
		objects,
		&corev1.Service{ObjectMeta: baseMeta},
		&corev1.Service{ObjectMeta: meta(metricsServiceNameFor(deploymentNSName.Name))},
	)

	// 4. HorizontalPodAutoscaler
	objects = append(objects, &autoscalingv2.HorizontalPodAutoscaler{ObjectMeta: baseMeta})

	// 5. PodDisruptionBudget
	objects = append(objects, &policyv1.PodDisruptionBudget{ObjectMeta: baseMeta})

	// 6. ServiceMonitor
	if p.serviceMonitorInstalled {
		objects = append(objects, &monitoringv1.ServiceMonitor{ObjectMeta: meta(resourceName(metricsServiceName))})
	}

	// 7. RBAC (OpenShift only)
	if p.isOpenshift {
		objects = append(
			objects,
			&rbacv1.Role{ObjectMeta: baseMeta},
			&rbacv1.RoleBinding{ObjectMeta: baseMeta},
		)
	}

	// 8. ServiceAccount
	objects = append(objects, &corev1.ServiceAccount{ObjectMeta: baseMeta})

	// 9. ConfigMaps
	objects = append(
		objects,
		&corev1.ConfigMap{ObjectMeta: meta(resourceName(nginxIncludesConfigMapNameSuffix))},
		&corev1.ConfigMap{ObjectMeta: meta(resourceName(nginxAgentConfigMapNameSuffix))},
	)

	// 10. Secrets
	objects = append(objects, &corev1.Secret{ObjectMeta: meta(resourceName(p.cfg.AgentTLSSecretName))})

	for _, name := range p.cfg.NginxDockerSecretNames {
		objects = append(objects, &corev1.Secret{ObjectMeta: meta(resourceName(name))})
	}

	if p.cfg.Plus && p.cfg.PlusUsageConfig != nil {
		if p.cfg.PlusUsageConfig.CASecretName != "" {
			objects = append(objects, &corev1.Secret{ObjectMeta: meta(resourceName(p.cfg.PlusUsageConfig.CASecretName))})
		}
		if p.cfg.PlusUsageConfig.ClientSSLSecretName != "" {
			objects = append(objects, &corev1.Secret{ObjectMeta: meta(resourceName(p.cfg.PlusUsageConfig.ClientSSLSecretName))})
		}
		if p.cfg.PlusUsageConfig.SecretName != "" {
			objects = append(objects, &corev1.Secret{ObjectMeta: meta(resourceName(p.cfg.PlusUsageConfig.SecretName))})
		}
		objects = append(objects, &corev1.Secret{ObjectMeta: meta(resourceName(NginxMgmtBootstrapSecretNameSuffix))})
	}

	if p.cfg.NginxOneConsoleTelemetryConfig.DataplaneKeySecretName != "" {
		objects = append(
			objects,
			&corev1.Secret{ObjectMeta: meta(resourceName(p.cfg.NginxOneConsoleTelemetryConfig.DataplaneKeySecretName))},
		)
	}

	return objects
}

// buildReadinessProbe creates a readiness probe configuration for the NGINX container.
func (p *NginxProvisioner) buildReadinessProbe(nProxyCfg *graph.EffectiveNginxProxy) *corev1.Probe {
	probe := &corev1.Probe{
		ProbeHandler: corev1.ProbeHandler{
			HTTPGet: &corev1.HTTPGetAction{
				Path: dataplane.GetNginxReadinessProbePath(nProxyCfg),
				Port: intstr.FromInt32(dataplane.GetNginxReadinessProbePort(nProxyCfg)),
			},
		},
		InitialDelaySeconds: defaultInitialDelaySeconds,
	}

	var containerSpec *ngfAPIv1alpha2.ContainerSpec
	if nProxyCfg != nil && nProxyCfg.Kubernetes != nil {
		if nProxyCfg.Kubernetes.Deployment != nil {
			containerSpec = &nProxyCfg.Kubernetes.Deployment.Container
		} else if nProxyCfg.Kubernetes.DaemonSet != nil {
			containerSpec = &nProxyCfg.Kubernetes.DaemonSet.Container
		}
	}

	if containerSpec == nil || containerSpec.ReadinessProbe == nil {
		return probe
	}

	if containerSpec.ReadinessProbe.InitialDelaySeconds != nil {
		probe.InitialDelaySeconds = *containerSpec.ReadinessProbe.InitialDelaySeconds
	}

	return probe
}

// isNginxReadinessProbeExposed returns true if the readiness probe should be exposed
// through the Gateway Service object for external load balancer healthchecks.
func isNginxReadinessProbeExposed(nProxyCfg *graph.EffectiveNginxProxy) bool {
	if nProxyCfg != nil && nProxyCfg.Kubernetes != nil {
		var containerSpec *ngfAPIv1alpha2.ContainerSpec
		if nProxyCfg.Kubernetes.Deployment != nil {
			containerSpec = &nProxyCfg.Kubernetes.Deployment.Container
		} else if nProxyCfg.Kubernetes.DaemonSet != nil {
			containerSpec = &nProxyCfg.Kubernetes.DaemonSet.Container
		}
		if containerSpec != nil && containerSpec.ReadinessProbe != nil && containerSpec.ReadinessProbe.Expose != nil {
			return *containerSpec.ReadinessProbe.Expose
		}
	}
	return false
}

func DetermineNginxImageName(
	nProxyCfg *graph.EffectiveNginxProxy,
	isPlus bool,
	version string,
) (string, corev1.PullPolicy) {
	image := defaultNginxImagePath
	tag := version
	pullPolicy := defaultImagePullPolicy

	getImageAndPullPolicy := func(container ngfAPIv1alpha2.ContainerSpec) (string, string, corev1.PullPolicy) {
		if container.Image != nil {
			if container.Image.Repository != nil {
				image = *container.Image.Repository
			}
			if container.Image.Tag != nil {
				tag = *container.Image.Tag
			}
			if container.Image.PullPolicy != nil {
				pullPolicy = corev1.PullPolicy(*container.Image.PullPolicy)
			}
		}

		return image, tag, pullPolicy
	}

	if nProxyCfg != nil && nProxyCfg.Kubernetes != nil {
		if nProxyCfg.Kubernetes.Deployment != nil {
			image, tag, pullPolicy = getImageAndPullPolicy(nProxyCfg.Kubernetes.Deployment.Container)
		} else if nProxyCfg.Kubernetes.DaemonSet != nil {
			image, tag, pullPolicy = getImageAndPullPolicy(nProxyCfg.Kubernetes.DaemonSet.Container)
		}
	}

	// If Plus is enabled and the resolved image is still the OSS default (either because
	// no override was specified, or because the Helm chart unconditionally injects the OSS
	// default into the NginxProxy), correct it to the appropriate Plus image.
	if isPlus && image == defaultNginxImagePath {
		if graph.WAFEnabledForNginxProxy(nProxyCfg) {
			image = defaultNginxPlusWAFImagePath
		} else {
			image = defaultNginxPlusImagePath
		}
	}

	return fmt.Sprintf("%s:%s", image, tag), pullPolicy
}
