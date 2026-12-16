package provisioner

import (
	"context"
	"errors"
	"fmt"
	"net"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-logr/logr"
	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/discovery"
	k8sEvents "k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	ngfAPIv1alpha1 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	ngfAPIv1alpha2 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha2"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/config"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/provisioner/openshift"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/status"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/telemetry"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/controller"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/events"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/kinds"
)

//go:generate go tool moq -skip-ensure -pkg provisionerfakes -out provisionerfakes/fake_provisioner.go . Provisioner

const (
	serviceMonitorGroupVersion = "monitoring.coreos.com/v1"
)

// Provisioner is an interface for triggering NGINX resources to be created/updated/deleted.
type Provisioner interface {
	RegisterGateway(ctx context.Context, gateway *graph.Gateway, resourceName string) error
	NginxImage(gateway *graph.Gateway, resourceName string) string
}

// Config is the configuration for the Provisioner.
type Config struct {
	DeploymentStore  agent.DeploymentStorer
	EventRecorder    k8sEvents.EventRecorder
	PlusUsageConfig  *config.UsageReportConfig
	StatusQueue      *status.Queue
	GatewayPodConfig *config.GatewayPodConfig
	AgentLabels      map[string]string
	// SecretLabels are added to the Secrets copied into Gateway namespaces so they remain
	// visible when the controller's secret label filtering is enabled.
	SecretLabels map[string]string
	// SecretSelector is the label selector configured via --watch-secret-label-selector.
	// The provisioner uses it to keep copied Secrets visible to the label-filtered cache.
	SecretSelector labels.Selector
	RuntimeLogger  config.RuntimeLogger
	GCName         string
	NGINXSCCName   string
	// GatewayCtlrName is the controller name string (from main config)
	GatewayCtlrName                     string
	AgentTLSSecretName                  string
	ServerTLSDomain                     string
	NginxDockerSecretNames              []string
	NginxOneConsoleTelemetryConfig      config.ManagementPlaneTelemetryConfig
	NginxInstanceManagerTelemetryConfig config.ManagementPlaneTelemetryConfig
	Plus                                bool
	PayloadProcessor                    bool
	InferenceExtension                  bool
	ExternalLoadBalancer                bool
}

// NginxProvisioner handles provisioning nginx kubernetes resources.
type NginxProvisioner struct {
	k8sClient client.Client
	// k8sReader reads directly from the API server, bypassing the cache. Used to update Secrets
	// that exist but are not visible to the cached client due to label filtering.
	k8sReader         client.Reader
	clusterIPFamily   ngfAPIv1alpha2.IPFamilyType
	store             *store
	baseLabelSelector metav1.LabelSelector
	// resourcesToDeleteOnStartup contains a list of Gateway names that no longer exist
	// but have nginx resources tied to them that need to be deleted.
	resourcesToDeleteOnStartup []types.NamespacedName
	cfg                        Config
	lock                       sync.RWMutex
	leader                     bool
	isOpenshift                bool
	serviceMonitorInstalled    bool
}

var apiChecker openshift.APIChecker = &openshift.APICheckerImpl{}

func (c Config) logger() logr.Logger {
	return c.RuntimeLogger.Logger
}

var labelCollectorFactory func(mgr manager.Manager, cfg Config) AgentLabelCollector = defaultLabelCollectorFactory

func defaultLabelCollectorFactory(mgr manager.Manager, cfg Config) AgentLabelCollector {
	return telemetry.NewLabelCollector(telemetry.LabelCollectorConfig{
		K8sClientReader: mgr.GetAPIReader(),
		Version:         cfg.GatewayPodConfig.Version,
		PodNSName: types.NamespacedName{
			Namespace: cfg.GatewayPodConfig.Namespace,
			Name:      cfg.GatewayPodConfig.Name,
		},
	})
}

type AgentLabelCollector interface {
	Collect(ctx context.Context) (map[string]string, error)
}

// NewNginxProvisioner returns a new instance of a Provisioner that will deploy nginx resources.
func NewNginxProvisioner(
	ctx context.Context,
	mgr manager.Manager,
	cfg Config,
) (*NginxProvisioner, *events.EventLoop, error) {
	var jwtSecretName, caSecretName, clientSSLSecretName string
	if cfg.Plus && cfg.PlusUsageConfig != nil {
		jwtSecretName = cfg.PlusUsageConfig.SecretName
		caSecretName = cfg.PlusUsageConfig.CASecretName
		clientSSLSecretName = cfg.PlusUsageConfig.ClientSSLSecretName
	}

	var dataplaneKeySecretName string
	if cfg.NginxOneConsoleTelemetryConfig.DataplaneKeySecretName != "" {
		dataplaneKeySecretName = cfg.NginxOneConsoleTelemetryConfig.DataplaneKeySecretName
	}

	store := newStore(
		cfg.NginxDockerSecretNames,
		cfg.AgentTLSSecretName,
		jwtSecretName,
		caSecretName,
		clientSSLSecretName,
		dataplaneKeySecretName,
		cfg.GCName,
	)

	selector := metav1.LabelSelector{
		MatchLabels: map[string]string{
			controller.AppInstanceLabel: cfg.GatewayPodConfig.InstanceName,
			controller.AppManagedByLabel: controller.CreateNginxResourceName(
				cfg.GatewayPodConfig.InstanceName,
				cfg.GCName,
			),
		},
	}

	isOpenshift, err := apiChecker.IsOpenshift(mgr.GetConfig())
	if err != nil {
		cfg.logger().Error(err, "Could not determine if running in openshift, will not create Role/RoleBinding")
	}

	agentLabelCollector := labelCollectorFactory(mgr, cfg)
	agentLabels, err := agentLabelCollector.Collect(ctx)
	if err != nil {
		cfg.logger().Error(err, "Failed to collect agent labels")
	}
	cfg.AgentLabels = agentLabels
	if cfg.AgentLabels == nil {
		cfg.AgentLabels = make(map[string]string)
	}

	clusterIPFamily := detectClusterIPFamily(ctx, mgr.GetAPIReader())

	serviceMonitorInstalled := false
	discoveryClient, err := discovery.NewDiscoveryClientForConfig(mgr.GetConfig())
	if err != nil {
		cfg.logger().Error(err, "Failed to create discovery client")
	} else {
		serviceMonitorInstalled = isServiceMonitorCRDInstalled(discoveryClient)
	}

	provisioner := &NginxProvisioner{
		k8sClient:                  mgr.GetClient(),
		k8sReader:                  mgr.GetAPIReader(),
		clusterIPFamily:            clusterIPFamily,
		store:                      store,
		baseLabelSelector:          selector,
		resourcesToDeleteOnStartup: []types.NamespacedName{},
		cfg:                        cfg,
		isOpenshift:                isOpenshift,
		serviceMonitorInstalled:    serviceMonitorInstalled,
	}

	handler, err := newEventHandler(store, provisioner, mgr.GetClient(), selector, cfg.GCName)
	if err != nil {
		return nil, nil, fmt.Errorf("error initializing eventHandler: %w", err)
	}

	eventLoop, err := newEventLoop(
		ctx,
		mgr,
		handler,
		cfg.RuntimeLogger,
		selector,
		cfg.GatewayPodConfig.Namespace,
		cfg.NginxDockerSecretNames,
		cfg.AgentTLSSecretName,
		dataplaneKeySecretName,
		cfg.PlusUsageConfig,
		eventLoopFeatures{
			isOpenshift:             isOpenshift,
			externalLoadBalancer:    cfg.ExternalLoadBalancer,
			serviceMonitorInstalled: serviceMonitorInstalled,
		},
	)
	if err != nil {
		return nil, nil, err
	}

	return provisioner, eventLoop, nil
}

// Enable is called when the Pod becomes leader and allows the provisioner to manage resources.
func (p *NginxProvisioner) Enable(ctx context.Context) {
	p.lock.Lock()
	p.leader = true
	p.lock.Unlock()

	p.lock.RLock()
	for _, gatewayNSName := range p.resourcesToDeleteOnStartup {
		if p.store.getGateway(gatewayNSName) != nil {
			continue
		}
		if err := p.deprovisionNginxForInvalidGateway(ctx, gatewayNSName); err != nil {
			p.cfg.logger().Error(err, "Error deprovisioning nginx resources on startup")
		}
	}
	p.lock.RUnlock()

	p.lock.Lock()
	p.resourcesToDeleteOnStartup = []types.NamespacedName{}
	p.lock.Unlock()
}

// isLeader returns whether or not this provisioner is the leader.
func (p *NginxProvisioner) isLeader() bool {
	p.lock.RLock()
	defer p.lock.RUnlock()

	return p.leader
}

// ClusterIPFamily returns the IP family detected from the cluster at startup.
func (p *NginxProvisioner) ClusterIPFamily() ngfAPIv1alpha2.IPFamilyType {
	return p.clusterIPFamily
}

// setResourceToDelete is called when there are resources to delete, but this pod is not leader.
// Once it becomes leader, it will delete those resources.
func (p *NginxProvisioner) setResourceToDelete(gatewayNSName types.NamespacedName) {
	p.lock.Lock()
	defer p.lock.Unlock()

	p.resourcesToDeleteOnStartup = append(p.resourcesToDeleteOnStartup, gatewayNSName)
}

// patchServiceStatus updates the Service.status.loadBalancer.ingress with the provided IPs.
func (p *NginxProvisioner) patchServiceStatus(ctx context.Context, namespace, name string, ips []string) error {
	if len(ips) == 0 {
		return nil
	}

	svc := &corev1.Service{}
	key := types.NamespacedName{Namespace: namespace, Name: name}
	if err := p.k8sClient.Get(ctx, key, svc); err != nil {
		return fmt.Errorf("failed to get Service for status patch: %w", err)
	}

	// Ensure this Service appears to belong to NGF by checking managed-by and instance labels.
	// If it doesn't, avoid modifying status of unrelated Services.
	managedBy := svc.Labels[controller.AppManagedByLabel]
	instance := svc.Labels[controller.AppInstanceLabel]
	expectedManagedBy := controller.CreateNginxResourceName(p.cfg.GatewayPodConfig.InstanceName, p.cfg.GCName)
	if instance != p.cfg.GatewayPodConfig.InstanceName || managedBy != expectedManagedBy {
		p.cfg.logger().V(1).Info(
			"Skipping status patch for Service that is not managed by NGF",
			"namespace", namespace,
			"name", name,
		)
		return nil
	}

	ingress := mergeIngressList(svc.Status.LoadBalancer.Ingress, ips)

	// If the merged list is identical to what already exists, nothing to do.
	if reflect.DeepEqual(svc.Status.LoadBalancer.Ingress, ingress) {
		return nil
	}

	// Patch the status subresource using MergeFrom to avoid clobbering concurrent updates.
	original := svc.DeepCopy()
	svc.Status.LoadBalancer.Ingress = ingress

	backoff := wait.Backoff{Steps: 5, Duration: 100 * time.Millisecond, Factor: 2.0, Jitter: 0.1}
	err := wait.ExponentialBackoff(backoff, func() (bool, error) {
		if err := p.k8sClient.Status().Patch(ctx, svc, client.MergeFrom(original)); err != nil {
			p.cfg.logger().V(1).Info(
				"Encountered error patching service status",
				"error", err,
				"namespace", svc.Namespace,
				"name", svc.Name,
				"kind", svc.GetObjectKind().GroupVersionKind().Kind,
			)

			if apierrors.IsConflict(err) {
				// Refresh original and svc and retry
				if getErr := p.k8sClient.Get(ctx, key, original); getErr != nil {
					if apierrors.IsNotFound(getErr) {
						return true, getErr
					}
					return false, nil
				}
				// Re-merge against the freshly-fetched state so that externally-added
				// entries that appeared between retries are preserved.
				svc = original.DeepCopy()
				svc.Status.LoadBalancer.Ingress = mergeIngressList(original.Status.LoadBalancer.Ingress, ips)
				return false, nil
			}

			return false, nil
		}

		return true, nil
	})
	if err != nil {
		return fmt.Errorf("failed to patch Service status: %w", err)
	}

	return nil
}

// mergeIngressList merges the desired IPs into the existing ingress list.
// It preserves all existing entries that were not set by NGF, and adds/deduplicates the desired IPs.
// The returned list contains existing externally-managed entries first
// in their original order, followed by IPs managed by NGF.
func mergeIngressList(existing []corev1.LoadBalancerIngress, ips []string) []corev1.LoadBalancerIngress {
	// Build a set of desired IPs for quick lookup.
	desiredIPs := make(map[string]struct{}, len(ips))
	for _, ip := range ips {
		if ip != "" && net.ParseIP(ip) != nil {
			desiredIPs[ip] = struct{}{}
		}
	}

	// Walk existing entries. Keep entries that are not in the desired IP set.
	// For entries whose IP matches a desired IP,
	// keep them and mark that IP as already present.
	seen := make(map[string]struct{})
	ingress := make([]corev1.LoadBalancerIngress, 0, len(existing)+len(desiredIPs))
	for _, entry := range existing {
		if _, isDesired := desiredIPs[entry.IP]; isDesired {
			if _, alreadySeen := seen[entry.IP]; !alreadySeen {
				seen[entry.IP] = struct{}{}
				ingress = append(ingress, entry)
			}
		} else {
			// Preserve externally managed entry.
			ingress = append(ingress, entry)
		}
	}

	// Append any desired IPs that weren't already in the existing list.
	for _, ip := range ips {
		if ip == "" || net.ParseIP(ip) == nil {
			continue
		}
		if _, ok := seen[ip]; ok {
			continue
		}
		seen[ip] = struct{}{}
		ingress = append(ingress, corev1.LoadBalancerIngress{IP: ip})
	}

	return ingress
}

// minimalObjectFactory is a map of constructors for creating minimal objects with only name and namespace set.
var minimalObjectFactory = map[reflect.Type]func(name, namespace string) client.Object{
	reflect.TypeOf(&appsv1.Deployment{}): func(name, namespace string) client.Object {
		return &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}}
	},
	reflect.TypeOf(&appsv1.DaemonSet{}): func(name, namespace string) client.Object {
		return &appsv1.DaemonSet{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}}
	},
	reflect.TypeOf(&corev1.Service{}): func(name, namespace string) client.Object {
		return &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}}
	},
	reflect.TypeOf(&corev1.ServiceAccount{}): func(name, namespace string) client.Object {
		return &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}}
	},
	reflect.TypeOf(&corev1.ConfigMap{}): func(name, namespace string) client.Object {
		return &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}}
	},
	reflect.TypeOf(&corev1.Secret{}): func(name, namespace string) client.Object {
		return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}}
	},
	reflect.TypeOf(&rbacv1.Role{}): func(name, namespace string) client.Object {
		return &rbacv1.Role{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}}
	},
	reflect.TypeOf(&rbacv1.RoleBinding{}): func(name, namespace string) client.Object {
		return &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}}
	},
	reflect.TypeOf(&autoscalingv2.HorizontalPodAutoscaler{}): func(name, namespace string) client.Object {
		return &autoscalingv2.HorizontalPodAutoscaler{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}}
	},
	reflect.TypeOf(&policyv1.PodDisruptionBudget{}): func(name, namespace string) client.Object {
		return &policyv1.PodDisruptionBudget{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}}
	},
	reflect.TypeOf(&monitoringv1.ServiceMonitor{}): func(name, namespace string) client.Object {
		return &monitoringv1.ServiceMonitor{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}}
	},
}

// createMinimalClone creates a new object of the same type with only name and namespace set.
// This follows CreateOrUpdate's requirement that only name/namespace should be set on the input object.
func createMinimalClone(obj client.Object) client.Object {
	// typed factory map does not have unstructured type so handle it separately
	if u, ok := obj.(*unstructured.Unstructured); ok {
		minimal := &unstructured.Unstructured{}
		minimal.SetGroupVersionKind(u.GroupVersionKind())
		minimal.SetName(u.GetName())
		minimal.SetNamespace(u.GetNamespace())
		return minimal
	}

	objType := reflect.TypeOf(obj)
	factory, exists := minimalObjectFactory[objType]
	if !exists {
		panic(fmt.Errorf("failed to create minimal clone: no factory mapping for object type %T", obj))
	}

	// A new object will be created by this factory function
	return factory(obj.GetName(), obj.GetNamespace())
}

func (p *NginxProvisioner) provisionNginx(
	ctx context.Context,
	resourceName string,
	gateway *gatewayv1.Gateway,
	objects []client.Object,
) error {
	if !p.isLeader() {
		return nil
	}

	objNames := make([]string, 0, len(objects))
	for _, obj := range objects {
		objNames = append(objNames, fmt.Sprintf("%s (%s)", obj.GetName(), reflect.TypeOf(obj).Elem().Name()))
	}

	p.cfg.logger().Info(
		"Creating/Updating nginx resources",
		"namespace", gateway.GetNamespace(),
		"nginxResourceName", resourceName,
		"resourceNames", objNames,
	)

	// If the desired Service has a different loadBalancerClass than the existing one,
	// we must delete the existing Service first because loadBalancerClass is immutable.
	// We clear it from the store before deleting so the event handler doesn't try to
	// reprovision it.
	if err := p.deleteServiceForLBClassChange(ctx, gateway, objects); err != nil {
		return err
	}

	var state nginxProvisionState
	for _, obj := range objects {
		minimalObj, res, err := p.createOrUpdateNginxResource(ctx, resourceName, gateway, obj)
		if err != nil {
			return err
		}

		state.track(minimalObj, res)

		// If the Service is a LoadBalancer and the Gateway declares IP-type addresses,
		// patch the Service status with those IPs.
		if svc, ok := minimalObj.(*corev1.Service); ok {
			p.patchLoadBalancerServiceStatus(ctx, svc, gateway)
		}

		if res != controllerutil.OperationResultCreated && res != controllerutil.OperationResultUpdated {
			p.cfg.logger().V(1).Info(
				"Nginx resource already up to date",
				"result", res,
				"namespace", gateway.GetNamespace(),
				"resourceName", resourceName,
				"kind", reflect.TypeOf(minimalObj).Elem().Name(),
			)
			continue
		}

		result := cases.Title(language.English, cases.Compact).String(string(res))
		p.cfg.logger().V(1).Info(
			"Nginx resource reconciled",
			"result", result,
			"kind", reflect.TypeOf(minimalObj).Elem().Name(),
			"namespace", gateway.GetNamespace(),
			"name", resourceName,
		)
		p.store.registerResourceInGatewayConfig(client.ObjectKeyFromObject(gateway), minimalObj)
	}

	// if agent configmap was updated, then we'll need to restart the deployment/daemonset
	return p.restartNginxAfterConfigUpdate(ctx, gateway, state)
}

// nginxProvisionState tracks the resources observed while provisioning a Gateway's nginx objects,
// so that an agent ConfigMap update can trigger a restart of the corresponding Deployment/DaemonSet.
type nginxProvisionState struct {
	deploymentObj         *appsv1.Deployment
	daemonSetObj          *appsv1.DaemonSet
	agentConfigMapUpdated bool
	deploymentCreated     bool
}

// track records the result of creating or updating a single nginx resource.
func (s *nginxProvisionState) track(minimalObj client.Object, res controllerutil.OperationResult) {
	switch o := minimalObj.(type) {
	case *appsv1.Deployment:
		s.deploymentObj = o
		if res == controllerutil.OperationResultCreated {
			s.deploymentCreated = true
		}
	case *appsv1.DaemonSet:
		s.daemonSetObj = o
		if res == controllerutil.OperationResultCreated {
			s.deploymentCreated = true
		}
	case *corev1.ConfigMap:
		if res == controllerutil.OperationResultUpdated &&
			strings.HasSuffix(minimalObj.GetName(), nginxAgentConfigMapNameSuffix) {
			s.agentConfigMapUpdated = true
		}
	}
}

// createOrUpdateNginxResource creates or updates a single nginx resource, retrying on transient
// errors. It returns the minimal clone that was reconciled along with the operation result. On
// failure it records a warning event on the Gateway and returns the error.
func (p *NginxProvisioner) createOrUpdateNginxResource(
	ctx context.Context,
	resourceName string,
	gateway *gatewayv1.Gateway,
	obj client.Object,
) (client.Object, controllerutil.OperationResult, error) {
	// Create a minimal clone with only name and namespace for CreateOrUpdate
	// This follows the CreateOrUpdate documentation that says only name/namespace should be set
	minimalObj := createMinimalClone(obj)

	createCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	var res controllerutil.OperationResult
	var upsertErr error
	if err := wait.PollUntilContextCancel(
		createCtx,
		500*time.Millisecond,
		true, /* poll immediately */
		func(ctx context.Context) (bool, error) {
			// Use minimalObj for CreateOrUpdate but pass both to objectSpecSetter so we can transfer
			// the desired spec and other meta details of the object
			res, upsertErr = controllerutil.CreateOrUpdate(ctx, p.k8sClient, minimalObj, objectSpecSetter(minimalObj, obj))

			// A Secret that exists on the server but lacks the labels needed to match the configured
			// selector is invisible to the cached client, so CreateOrUpdate gets NotFound then Create
			// fails. Update it through the API reader to fix its labels, after which it enters the cache.
			if upsertErr != nil && apierrors.IsAlreadyExists(upsertErr) && p.cfg.SecretSelector != nil {
				if secret, ok := obj.(*corev1.Secret); ok {
					var updated *corev1.Secret
					updated, upsertErr = p.updateExistingSecret(ctx, secret)
					if upsertErr == nil {
						p.cfg.logger().Info(
							"Adopted existing Secret not visible to the label-filtered cache",
							"namespace", secret.Namespace,
							"name", secret.Name,
						)
						res = controllerutil.OperationResultUpdated
						minimalObj = updated
						return true, nil
					}
				}
			}

			if upsertErr != nil {
				if apierrors.IsInvalid(upsertErr) { // log this error at the error level
					p.cfg.logger().Error(
						upsertErr, "Failed to CreateOrUpdate nginx resource after error",
						"namespace", gateway.GetNamespace(),
						"name", resourceName,
						"kind", reflect.TypeOf(obj).Elem().Name(),
					)
				} else {
					p.cfg.logger().V(1).Info(
						"Retrying CreateOrUpdate for nginx resource after error",
						"namespace", gateway.GetNamespace(),
						"name", resourceName,
						"kind", reflect.TypeOf(obj).Elem().Name(),
						"error", upsertErr.Error(),
					)
				}
				return false, nil
			}
			return true, nil
		},
	); err != nil {
		p.cfg.logger().Error(
			err, "Failed to CreateOrUpdate nginx resource after retries",
			"namespace", gateway.GetNamespace(),
			"name", resourceName,
			"kind", reflect.TypeOf(obj).Elem().Name(),
		)

		fullErr := errors.Join(err, upsertErr)
		p.cfg.EventRecorder.Eventf(
			obj,
			gateway,
			corev1.EventTypeWarning,
			"CreateOrUpdateFailed",
			"None",
			"Failed to create or update nginx resource: %s",
			fullErr.Error(),
		)
		return nil, res, fullErr
	}

	return minimalObj, res, nil
}

// updateExistingSecret updates a Secret that exists on the API server but is not visible to the
// cached client, for example a Secret copied into a Gateway namespace before secret label filtering
// was enabled, which lacks the labels needed to match the selector.
func (p *NginxProvisioner) updateExistingSecret(
	ctx context.Context,
	desired *corev1.Secret,
) (*corev1.Secret, error) {
	key := client.ObjectKeyFromObject(desired)

	existing := &corev1.Secret{}
	if err := p.k8sReader.Get(ctx, key, existing); err != nil {
		return nil, fmt.Errorf("error getting Secret %s: %w", key, err)
	}

	mutate := objectSpecSetter(existing, desired)
	if err := mutate(); err != nil {
		return nil, fmt.Errorf("error setting spec of Secret %s: %w", key, err)
	}

	if err := p.k8sClient.Update(ctx, existing); err != nil {
		return nil, fmt.Errorf("error updating Secret %s: %w", key, err)
	}

	return existing, nil
}

// patchLoadBalancerServiceStatus patches a LoadBalancer Service's status with the Gateway's
// IP-type addresses when the Service is managed by this controller. Patch failures are logged
// but not returned, since they should not block provisioning.
func (p *NginxProvisioner) patchLoadBalancerServiceStatus(
	ctx context.Context,
	svc *corev1.Service,
	gateway *gatewayv1.Gateway,
) {
	if svc.Spec.Type != corev1.ServiceTypeLoadBalancer {
		return
	}

	var ips []string
	for _, addr := range gateway.Spec.Addresses {
		if addr.Type != nil && *addr.Type == gatewayv1.IPAddressType {
			ips = append(ips, addr.Value)
		}
	}

	if len(ips) > 0 {
		if err := p.patchServiceStatus(ctx, svc.GetNamespace(), svc.GetName(), ips); err != nil {
			p.cfg.logger().Error(
				err, "Failed to patch Service status with gateway external IPs",
				"namespace", svc.GetNamespace(),
				"name", svc.GetName(),
			)
		}
	}
}

// restartNginxAfterConfigUpdate restarts the provisioned Deployment/DaemonSet when the agent
// ConfigMap was updated without the workload itself being newly created, so that nginx picks up
// the new agent configuration.
func (p *NginxProvisioner) restartNginxAfterConfigUpdate(
	ctx context.Context,
	gateway *gatewayv1.Gateway,
	state nginxProvisionState,
) error {
	if !state.agentConfigMapUpdated || state.deploymentCreated {
		return nil
	}

	updateCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	var object client.Object
	if state.deploymentObj != nil {
		if state.deploymentObj.Spec.Template.Annotations == nil {
			state.deploymentObj.Spec.Template.Annotations = make(map[string]string)
		}
		state.deploymentObj.Spec.Template.Annotations[controller.RestartedAnnotation] = time.Now().Format(time.RFC3339)
		object = state.deploymentObj
	} else if state.daemonSetObj != nil {
		if state.daemonSetObj.Spec.Template.Annotations == nil {
			state.daemonSetObj.Spec.Template.Annotations = make(map[string]string)
		}
		state.daemonSetObj.Spec.Template.Annotations[controller.RestartedAnnotation] = time.Now().Format(time.RFC3339)
		object = state.daemonSetObj
	}

	if object == nil {
		return nil
	}

	p.cfg.logger().V(1).Info(
		"Restarting nginx after agent configmap update",
		"name", object.GetName(),
		"namespace", object.GetNamespace(),
	)

	if err := p.k8sClient.Update(updateCtx, object); err != nil && !apierrors.IsConflict(err) {
		p.cfg.EventRecorder.Eventf(
			object,
			gateway,
			corev1.EventTypeWarning,
			"RestartFailed",
			"None",
			"Failed to restart nginx after agent config update: %s",
			err.Error(),
		)
		return err
	}

	return nil
}

func (p *NginxProvisioner) reprovisionNginx(
	ctx context.Context,
	resourceName string,
	gateway *gatewayv1.Gateway,
	nProxyCfg *graph.EffectiveNginxProxy,
	allListeners []*graph.Listener,
	elb *ngfAPIv1alpha1.ExternalLoadBalancer,
) error {
	if !p.isLeader() {
		return nil
	}
	if len(allListeners) == 0 {
		return nil
	}
	objects, err := p.buildNginxResourceObjects(resourceName, gateway, nProxyCfg, allListeners, elb)
	if err != nil {
		p.cfg.logger().Error(err, "Error provisioning some nginx resources")
	}

	p.cfg.logger().Info(
		"Re-creating nginx resources",
		"namespace", gateway.GetNamespace(),
		"name", resourceName,
	)

	createCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	for _, obj := range objects {
		if err := p.k8sClient.Create(createCtx, obj); err != nil && !apierrors.IsAlreadyExists(err) {
			p.cfg.EventRecorder.Eventf(
				obj,
				gateway,
				corev1.EventTypeWarning,
				"CreateFailed",
				"None",
				"Failed to create nginx resource: %s",
				err.Error(),
			)
			return err
		}
	}

	return nil
}

func (p *NginxProvisioner) deprovisionNginxForInvalidGateway(
	ctx context.Context,
	gatewayNSName types.NamespacedName,
) error {
	deploymentNSName := types.NamespacedName{
		Name:      controller.CreateNginxResourceName(gatewayNSName.Name, p.cfg.GCName),
		Namespace: gatewayNSName.Namespace,
	}

	if p.isLeader() {
		p.cfg.logger().Info(
			"Removing nginx resources for Gateway",
			"name", gatewayNSName.Name,
			"namespace", gatewayNSName.Namespace,
		)

		objects := p.buildResourcesForInvalidGatewayCleanup(deploymentNSName)

		deleteCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()

		for _, obj := range objects {
			if err := p.k8sClient.Delete(deleteCtx, obj); err != nil && !apierrors.IsNotFound(err) {
				p.cfg.EventRecorder.Eventf(
					obj,
					&gatewayv1.Gateway{
						ObjectMeta: metav1.ObjectMeta{
							Name:      gatewayNSName.Name,
							Namespace: gatewayNSName.Namespace,
						},
					},
					corev1.EventTypeWarning,
					"DeleteFailed",
					"None",
					"Failed to delete nginx resource: %s",
					err.Error(),
				)
				return err
			}
		}
	}

	p.store.deleteResourcesForGateway(gatewayNSName)
	p.cfg.DeploymentStore.Remove(deploymentNSName)

	return nil
}

func (p *NginxProvisioner) deleteObject(ctx context.Context, obj client.Object) error {
	if !p.isLeader() {
		return nil
	}

	deleteCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	if err := p.k8sClient.Delete(deleteCtx, obj); err != nil && !apierrors.IsNotFound(err) {
		p.cfg.EventRecorder.Eventf(
			obj,
			nil,
			corev1.EventTypeWarning,
			"DeleteFailed",
			"None",
			"Failed to delete nginx resource: %s",
			err.Error(),
		)
		return err
	}

	return nil
}

// exactMatchCopies returns the ObjectMetas of generated Secret copies in a Gateway namespace whose
// configured source name exactly equals sourceName. Used for safe cleanup when a proxy credentials
// Secret is deleted and may also serve other roles (JWT, CA, SSL), without the HasSuffix collision
// risk of deprovisionMatchingSecrets.
func (p *NginxProvisioner) exactMatchCopies(resources *NginxResources, sourceName string) []metav1.ObjectMeta {
	var copies []metav1.ObjectMeta

	add := func(meta metav1.ObjectMeta) {
		if meta.Name != "" {
			copies = append(copies, meta)
		}
	}

	if p.cfg.AgentTLSSecretName == sourceName {
		add(resources.AgentTLSSecret)
	}
	if p.cfg.NginxOneConsoleTelemetryConfig.DataplaneKeySecretName == sourceName {
		add(resources.DataplaneKeySecret)
	}
	if p.cfg.PlusUsageConfig != nil {
		if p.cfg.PlusUsageConfig.SecretName == sourceName {
			add(resources.PlusJWTSecret)
		}
		if p.cfg.PlusUsageConfig.CASecretName == sourceName {
			add(resources.PlusCASecret)
		}
		if p.cfg.PlusUsageConfig.ClientSSLSecretName == sourceName {
			add(resources.PlusClientSSLSecret)
		}
	}
	return copies
}

// isProxyCredentialsSecret returns true if the provided secret name is the proxy credentials secret.
func (p *NginxProvisioner) isProxyCredentialsSecret(name string) bool {
	return p.cfg.PlusUsageConfig != nil &&
		p.cfg.PlusUsageConfig.ProxyCredentialsSecretName != "" &&
		name == p.cfg.PlusUsageConfig.ProxyCredentialsSecretName
}

// isUserSecret determines if the provided secret name is a special user secret,
// for example an NGINX docker registry secret or NGINX Plus secret.
func (p *NginxProvisioner) isUserSecret(name string) bool {
	if name == p.cfg.AgentTLSSecretName {
		return true
	}

	if slices.Contains(p.cfg.NginxDockerSecretNames, name) {
		return true
	}

	if p.cfg.NginxOneConsoleTelemetryConfig.DataplaneKeySecretName == name {
		return true
	}

	if p.cfg.PlusUsageConfig != nil {
		return name == p.cfg.PlusUsageConfig.SecretName ||
			name == p.cfg.PlusUsageConfig.CASecretName ||
			name == p.cfg.PlusUsageConfig.ClientSSLSecretName ||
			name == p.cfg.PlusUsageConfig.ProxyCredentialsSecretName
	}

	return false
}

// RegisterGateway is called by the main event handler when a Gateway API resource event occurs
// and the graph is built. The provisioner updates the Gateway config in the store and then:
// - If it's a valid Gateway, create or update nginx resources associated with the Gateway, if necessary.
// - If it's an invalid Gateway, delete the associated nginx resources.
func (p *NginxProvisioner) RegisterGateway(
	ctx context.Context,
	gateway *graph.Gateway,
	resourceName string,
) error {
	if !p.isLeader() {
		return nil
	}

	gatewayNSName := client.ObjectKeyFromObject(gateway.Source)
	if updated := p.store.registerResourceInGatewayConfig(gatewayNSName, gateway); !updated {
		return nil
	}

	if gateway.Valid && len(gateway.Listeners) > 0 {
		objects, err := p.buildNginxResourceObjects(
			resourceName,
			gateway.Source,
			gateway.EffectiveNginxProxy,
			gateway.Listeners,
			extractExternalLoadBalancer(gateway),
		)
		if err != nil {
			p.cfg.logger().Error(err, "Error building some nginx resources")
		}

		// If NGINX deployment type switched between Deployment and DaemonSet, clean up the old one.
		// If HPA was disabled, remove it.
		nginxResources := p.store.getNginxResourcesForGateway(gatewayNSName)
		if nginxResources != nil {
			p.handleObjectDeletion(ctx, nginxResources)
		}

		if err := p.provisionNginx(ctx, resourceName, gateway.Source, objects); err != nil {
			return fmt.Errorf("error provisioning nginx resources: %w", err)
		}
	} else {
		if err := p.deprovisionNginxForInvalidGateway(ctx, gatewayNSName); err != nil {
			return fmt.Errorf("error deprovisioning nginx resources: %w", err)
		}
	}

	return nil
}

func (p *NginxProvisioner) handleObjectDeletion(ctx context.Context, nginxResources *NginxResources) {
	if needToDeleteDaemonSet(nginxResources) {
		if err := p.deleteObject(ctx, &appsv1.DaemonSet{ObjectMeta: nginxResources.DaemonSet}); err != nil {
			p.cfg.logger().Error(err, "Error deleting daemonset resource")
		}
	} else if needToDeleteDeployment(nginxResources) {
		if err := p.deleteObject(ctx, &appsv1.Deployment{ObjectMeta: nginxResources.Deployment}); err != nil {
			p.cfg.logger().Error(err, "Error deleting deployment resource")
		}
	}

	if needToDeleteHPA(nginxResources) {
		if err := p.deleteObject(ctx, &autoscalingv2.HorizontalPodAutoscaler{ObjectMeta: nginxResources.HPA}); err != nil {
			p.cfg.logger().Error(err, "Error deleting horizontal pod autoscaler resource")
		}
	}

	if needToDeletePDB(nginxResources) {
		if err := p.deleteObject(ctx, &policyv1.PodDisruptionBudget{ObjectMeta: nginxResources.PDB}); err != nil {
			p.cfg.logger().Error(err, "Error deleting pod disruption budget resource")
		}
	}

	if needToDeleteServiceMonitor(nginxResources) {
		if err := p.deleteObject(ctx, &monitoringv1.ServiceMonitor{ObjectMeta: nginxResources.ServiceMonitor}); err != nil {
			p.cfg.logger().Error(err, "Error deleting service monitor resource")
		}
	}

	if p.needToDeleteMetricsService(nginxResources) {
		gatewayNSName := client.ObjectKeyFromObject(nginxResources.Gateway.Source)
		metricsSvc := &corev1.Service{ObjectMeta: nginxResources.MetricsService}
		// Stop tracking it first, so its delete event does not trigger reprovisioning.
		p.store.clearMetricsServiceForGateway(gatewayNSName)
		if err := p.deleteObject(ctx, metricsSvc); err != nil {
			// Track it again so the next reconcile retries the delete.
			p.store.registerResourceInGatewayConfig(gatewayNSName, metricsSvc)
			p.cfg.logger().Error(err, "Error deleting metrics service resource")
		}
	}

	if p.needToDeleteIngressLink(nginxResources) {
		il := &unstructured.Unstructured{}
		il.SetGroupVersionKind(kinds.IngressLinkGVK)
		il.SetName(nginxResources.ExternalLoadBalancer.Name)
		il.SetNamespace(nginxResources.ExternalLoadBalancer.Namespace)
		if err := p.deleteObject(ctx, il); err != nil {
			p.cfg.logger().Error(err, "Error deleting ingress link resource")
		}
	}
}

func needToDeleteDeployment(cfg *NginxResources) bool {
	if cfg.Deployment.Name != "" {
		if cfg.Gateway != nil && cfg.Gateway.EffectiveNginxProxy != nil &&
			cfg.Gateway.EffectiveNginxProxy.Kubernetes != nil &&
			cfg.Gateway.EffectiveNginxProxy.Kubernetes.DaemonSet != nil {
			return true
		}
	}

	return false
}

func needToDeleteDaemonSet(cfg *NginxResources) bool {
	if cfg.DaemonSet.Name != "" && cfg.Gateway != nil {
		if cfg.Gateway.EffectiveNginxProxy != nil &&
			cfg.Gateway.EffectiveNginxProxy.Kubernetes != nil &&
			cfg.Gateway.EffectiveNginxProxy.Kubernetes.Deployment != nil {
			return true
		} else if cfg.Gateway.EffectiveNginxProxy == nil ||
			cfg.Gateway.EffectiveNginxProxy.Kubernetes == nil ||
			cfg.Gateway.EffectiveNginxProxy.Kubernetes.DaemonSet == nil {
			return true
		}
	}

	return false
}

// deleteServiceForLBClassChange checks whether the desired Service's loadBalancerClass differs
// from the existing Service. It first checks the in-memory store, falling back to a live GET
// when the store doesn't yet have the Service (e.g. after a controller restart before the
// informer delivers the event). If a mismatch is found, it clears the Service from the store
// (so the delete-event handler does not attempt to reprovision it) and deletes the existing
// Service. The subsequent CreateOrUpdate in the provisioning loop will then create a fresh
// Service with the correct loadBalancerClass.
//
// Returns an error if the Service could not be deleted, so the caller can abort and requeue
// rather than proceeding into the immutable-field Invalid error loop.
func (p *NginxProvisioner) deleteServiceForLBClassChange(
	ctx context.Context,
	gateway *gatewayv1.Gateway,
	objects []client.Object,
) error {
	desiredSvc := findTrafficService(objects, gateway.GetName(), p.cfg.GCName)
	if desiredSvc == nil {
		return nil
	}

	gatewayNSName := client.ObjectKeyFromObject(gateway)

	var existingLBClass *string
	var svcToDelete *corev1.Service
	inStore := false

	nginxRes := p.store.getNginxResourcesForGateway(gatewayNSName)
	if nginxRes != nil && nginxRes.Service.Name != "" {
		existingLBClass = nginxRes.ServiceLBClass
		svcToDelete = &corev1.Service{ObjectMeta: nginxRes.Service}
		inStore = true
	} else {
		// Store doesn't have the Service yet; fall back to a live GET.
		existing := &corev1.Service{}
		key := types.NamespacedName{Name: desiredSvc.Name, Namespace: desiredSvc.Namespace}
		if err := p.k8sClient.Get(ctx, key, existing); err != nil {
			if apierrors.IsNotFound(err) {
				return nil
			}
			return fmt.Errorf("failed to get existing Service for loadBalancerClass check: %w", err)
		}
		existingLBClass = existing.Spec.LoadBalancerClass
		svcToDelete = existing
	}

	if !needToDeleteServiceForLBClassChange(existingLBClass, desiredSvc.Spec.LoadBalancerClass) {
		return nil
	}

	p.cfg.logger().Info(
		"Deleting Service to update immutable loadBalancerClass field",
		"namespace", svcToDelete.Namespace,
		"name", svcToDelete.Name,
	)

	p.cfg.EventRecorder.Eventf(
		desiredSvc,
		gateway,
		corev1.EventTypeNormal,
		"RecreatingService",
		"None",
		"Deleting Service %s/%s to update immutable loadBalancerClass; it will be recreated",
		svcToDelete.Namespace,
		svcToDelete.Name,
	)

	// Save the store entry so we can restore it if the delete fails.
	var savedSvc *corev1.Service
	if inStore {
		savedSvc = &corev1.Service{
			ObjectMeta: nginxRes.Service,
			Spec:       corev1.ServiceSpec{LoadBalancerClass: nginxRes.ServiceLBClass},
		}

		// Clear the Service from the store before deleting so the event handler
		// does not treat this as an unexpected deletion requiring reprovisioning.
		p.store.clearServiceForGateway(gatewayNSName)
	}

	deleteCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	key := client.ObjectKeyFromObject(svcToDelete)

	if err := p.k8sClient.Delete(deleteCtx, svcToDelete); err != nil && !apierrors.IsNotFound(err) {
		// Restore the store entry so the next reconcile can retry deletion.
		if savedSvc != nil {
			p.store.registerResourceInGatewayConfig(gatewayNSName, savedSvc)
		}
		return fmt.Errorf("failed to delete Service for loadBalancerClass change: %w", err)
	}

	// The Service may stick around briefly (e.g. due to LoadBalancer finalizers). Wait until it is fully deleted
	// so the subsequent CreateOrUpdate can create a fresh Service instead of retrying an immutable-field update.
	if err := wait.PollUntilContextCancel(deleteCtx, 250*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		var tmp corev1.Service
		getErr := p.k8sClient.Get(ctx, key, &tmp)
		return apierrors.IsNotFound(getErr), nil
	}); err != nil {
		if savedSvc != nil {
			p.store.registerResourceInGatewayConfig(gatewayNSName, savedSvc)
		}
		return fmt.Errorf("timed out waiting for Service deletion for loadBalancerClass change: %w", err)
	}

	return nil
}

// findTrafficService returns the Gateway's traffic Service from objects, skipping its metrics Service.
func findTrafficService(objects []client.Object, gatewayName, gcName string) *corev1.Service {
	for _, obj := range objects {
		if svc, ok := obj.(*corev1.Service); ok && !isMetricsService(svc, gatewayName, gcName) {
			return svc
		}
	}
	return nil
}

// needToDeleteServiceForLBClassChange returns true when the existing and desired loadBalancerClass
// values differ and therefore the Service must be deleted and recreated.
func needToDeleteServiceForLBClassChange(existing, desired *string) bool {
	// Both nil or both point to the same value → no change.
	if (existing == nil) == (desired == nil) {
		if existing == nil {
			return false
		}
		return *existing != *desired
	}
	// Only delete if we actively want a specific class that differs from what exists.
	// If desired is nil, we don't care about the class, and can leave the Service as is.
	// This can occur when an external webhook like the AWS Load Balancer Controller sets the class on the Service.
	return desired != nil
}

// needToDeletePDB returns true if a PDB was previously created for this Gateway
// but is no longer configured in the NginxProxy spec, and therefore should be deleted.
func needToDeletePDB(cfg *NginxResources) bool {
	if cfg.PDB.Name != "" && cfg.Gateway != nil {
		if cfg.Gateway.EffectiveNginxProxy != nil &&
			cfg.Gateway.EffectiveNginxProxy.Kubernetes != nil &&
			(cfg.Gateway.EffectiveNginxProxy.Kubernetes.Deployment == nil ||
				cfg.Gateway.EffectiveNginxProxy.Kubernetes.Deployment.PodDisruptionBudget == nil) {
			return true
		} else if cfg.Gateway.EffectiveNginxProxy == nil ||
			cfg.Gateway.EffectiveNginxProxy.Kubernetes == nil {
			return true
		}
	}

	return false
}

// needToDeleteHPA returns true if an HPA was previously created for this Gateway
// but is no longer configured in the NginxProxy spec, and therefore should be deleted.
func needToDeleteHPA(cfg *NginxResources) bool {
	if cfg.HPA.Name != "" && cfg.Gateway != nil {
		if cfg.Gateway.EffectiveNginxProxy != nil &&
			cfg.Gateway.EffectiveNginxProxy.Kubernetes != nil &&
			!isAutoscalingEnabled(cfg.Gateway.EffectiveNginxProxy.Kubernetes.Deployment) {
			return true
		} else if cfg.Gateway.EffectiveNginxProxy == nil ||
			cfg.Gateway.EffectiveNginxProxy.Kubernetes == nil {
			return true
		}
	}

	return false
}

// needToDeleteServiceMonitor returns true if a ServiceMonitor was previously created for this
// Gateway but is no longer configured in the NginxProxy spec, and therefore should be deleted.
func needToDeleteServiceMonitor(cfg *NginxResources) bool {
	if cfg.ServiceMonitor.Name == "" || cfg.Gateway == nil {
		return false
	}

	nginxProxy := cfg.Gateway.EffectiveNginxProxy
	if nginxProxy == nil || nginxProxy.Kubernetes == nil {
		return true
	}

	var isEnabled bool
	switch {
	case nginxProxy.Kubernetes.DaemonSet != nil:
		isEnabled = isServiceMonitorEnabledForDaemonSet(nginxProxy.Kubernetes.DaemonSet)
	case nginxProxy.Kubernetes.Deployment != nil:
		isEnabled = isServiceMonitorEnabledForDeployment(nginxProxy.Kubernetes.Deployment)
	default:
		return true
	}

	return !isEnabled
}

// needToDeleteMetricsService returns true if a metrics Service was previously created for this Gateway
// but is no longer needed, because the ServiceMonitor or metrics are disabled.
func (p *NginxProvisioner) needToDeleteMetricsService(cfg *NginxResources) bool {
	return cfg.MetricsService.Name != "" &&
		cfg.Gateway != nil &&
		p.metricsServicePort(cfg.Gateway.EffectiveNginxProxy) == 0
}

// needToDeleteIngressLink returns true if an IngressLink was previously provisioned for this Gateway
// but its ExternalLoadBalancer is no longer attached, and therefore the IngressLink should be deleted.
// The IngressLink is owned by the Gateway, so it is not garbage collected when only the
// ExternalLoadBalancer is removed while the Gateway remains.
func (p *NginxProvisioner) needToDeleteIngressLink(cfg *NginxResources) bool {
	return p.cfg.ExternalLoadBalancer &&
		cfg.ExternalLoadBalancer.Name != "" &&
		extractExternalLoadBalancer(cfg.Gateway) == nil
}

func isServiceMonitorCRDInstalled(dc discovery.DiscoveryInterface) bool {
	resources, err := dc.ServerResourcesForGroupVersion(serviceMonitorGroupVersion)
	if err != nil {
		return false
	}

	for _, res := range resources.APIResources {
		if res.Kind == "ServiceMonitor" {
			return true
		}
	}

	return false
}
