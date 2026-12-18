package provisioner

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/go-logr/logr"
	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/status"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/controller"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/controller/predicate"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/events"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/kinds"
)

// eventHandler ensures each Gateway for the specific GatewayClass has a corresponding Deployment
// of NGF configured to use that specific Gateway.
//
// eventHandler implements events.Handler interface.
type eventHandler struct {
	store         *store
	provisioner   *NginxProvisioner
	k8sClient     client.Reader
	labelSelector labels.Selector
	// gcName is the GatewayClass name for this control plane.
	gcName string
}

func newEventHandler(
	store *store,
	provisioner *NginxProvisioner,
	k8sClient client.Reader,
	selector metav1.LabelSelector,
	gcName string,
) (*eventHandler, error) {
	labelSelector, err := metav1.LabelSelectorAsSelector(&selector)
	if err != nil {
		return nil, fmt.Errorf("error initializing label selector: %w", err)
	}

	return &eventHandler{
		store:         store,
		provisioner:   provisioner,
		k8sClient:     k8sClient,
		labelSelector: labelSelector,
		gcName:        gcName,
	}, nil
}

func (h *eventHandler) HandleEventBatch(ctx context.Context, logger logr.Logger, batch events.EventBatch) {
	for _, event := range batch {
		switch e := event.(type) {
		case *events.UpsertEvent:
			if err := h.handleUpsertEvent(ctx, e, logger); err != nil {
				logger.Error(err, "Error handling upsert event")
			}
		case *events.DeleteEvent:
			if err := h.handleDeleteEvent(ctx, e); err != nil {
				logger.Error(err, "Error handling delete event")
			}
		default:
			panic(fmt.Errorf("unknown event type %T", e))
		}
	}
}

func (h *eventHandler) handleUpsertEvent(ctx context.Context, e *events.UpsertEvent, logger logr.Logger) error {
	switch obj := e.Resource.(type) {
	case *gatewayv1.Gateway:
		// Clear the deleting mark when a Gateway is (re-)created. Without this, delete + re-create with the
		// same name could leave a stale deleting entry
		// that prevents reprovisionResources from re-creating managed resources.
		h.store.clearGatewayDeleting(client.ObjectKeyFromObject(obj))
		h.store.updateGateway(obj)
	case *appsv1.Deployment, *appsv1.DaemonSet, *corev1.ServiceAccount,
		*corev1.ConfigMap, *rbacv1.Role, *rbacv1.RoleBinding,
		*autoscalingv2.HorizontalPodAutoscaler, *policyv1.PodDisruptionBudget,
		*monitoringv1.ServiceMonitor:
		if gatewayNSName, ok := h.getGatewayForManagedResource(obj); ok {
			if err := h.updateOrDeleteResources(ctx, logger, obj, gatewayNSName); err != nil {
				return fmt.Errorf("error handling resource update: %w", err)
			}
		}
	case *corev1.Service:
		if err := h.handleServiceUpsert(ctx, logger, obj); err != nil {
			return err
		}
	case *corev1.Secret:
		if gatewayNSName, ok := h.getGatewayForManagedResource(obj); ok {
			if err := h.updateOrDeleteResources(ctx, logger, obj, gatewayNSName); err != nil {
				return fmt.Errorf("error handling resource update: %w", err)
			}
		} else if h.provisioner.isUserSecret(obj.GetName()) {
			if err := h.provisionResourceForAllGateways(ctx, logger, obj); err != nil {
				return fmt.Errorf("error provisioning resource for all gateways: %w", err)
			}
		}
	case *unstructured.Unstructured:
		// Handle IngressLink status changes
		if obj.GroupVersionKind() == kinds.IngressLinkGVK {
			h.handleIngressLinkUpdate(logger, obj)
		}
	default:
		panic(fmt.Errorf("unknown resource type %T", e.Resource))
	}
	return nil
}

// handleServiceUpsert reconciles a managed nginx Service and enqueues a Gateway status update so the
// Gateway's address reflects the Service's IP.
func (h *eventHandler) handleServiceUpsert(ctx context.Context, logger logr.Logger, svc *corev1.Service) error {
	gatewayNSName, ok := h.getGatewayForManagedResource(svc)
	if !ok {
		return nil
	}

	if err := h.updateOrDeleteResources(ctx, logger, svc, gatewayNSName); err != nil {
		return fmt.Errorf("error handling resource update: %w", err)
	}

	// The metrics Service is not the Gateway's address source.
	if isMetricsService(svc, gatewayNSName.Name, h.gcName) {
		return nil
	}

	h.provisioner.cfg.StatusQueue.Enqueue(&status.QueueObject{
		Deployment: status.Deployment{
			NamespacedName: client.ObjectKeyFromObject(svc),
			GatewayName:    gatewayNSName.Name,
		},
		UpdateType:     status.UpdateGateway,
		GatewayService: svc,
	})
	return nil
}

// getGatewayForManagedResource checks if the object is managed by us and returns the
// associated Gateway's NamespacedName. Returns false if the object doesn't match our label selector.
func (h *eventHandler) getGatewayForManagedResource(obj client.Object) (types.NamespacedName, bool) {
	objLabels := labels.Set(obj.GetLabels())
	if !h.labelSelector.Matches(objLabels) {
		return types.NamespacedName{}, false
	}
	gatewayName := objLabels.Get(controller.GatewayLabel)
	if gatewayName == "" {
		gatewayName = obj.GetAnnotations()[controller.GatewayLabel]
	}
	return types.NamespacedName{Namespace: obj.GetNamespace(), Name: gatewayName}, true
}

func (h *eventHandler) handleDeleteEvent(ctx context.Context, e *events.DeleteEvent) error {
	switch e.Type.(type) {
	case *gatewayv1.Gateway:
		h.store.markGatewayDeleting(e.NamespacedName)

		if !h.provisioner.isLeader() {
			h.provisioner.setResourceToDelete(e.NamespacedName)
		}
		h.store.deleteGateway(e.NamespacedName)
		h.store.deleteResourcesForGateway(e.NamespacedName)
		deploymentNSName := types.NamespacedName{
			Name:      controller.CreateNginxResourceName(e.NamespacedName.Name, h.gcName),
			Namespace: e.NamespacedName.Namespace,
		}
		h.provisioner.cfg.DeploymentStore.Remove(deploymentNSName)
	case *appsv1.Deployment, *appsv1.DaemonSet, *corev1.Service, *corev1.ServiceAccount,
		*corev1.ConfigMap, *rbacv1.Role, *rbacv1.RoleBinding,
		*autoscalingv2.HorizontalPodAutoscaler, *policyv1.PodDisruptionBudget,
		*monitoringv1.ServiceMonitor, *unstructured.Unstructured:

		if err := h.reprovisionResources(ctx, e); err != nil {
			return fmt.Errorf("error re-provisioning nginx resources: %w", err)
		}
	case *corev1.Secret:
		if h.provisioner.isUserSecret(e.NamespacedName.Name) {
			if h.provisioner.isProxyCredentialsSecret(e.NamespacedName.Name) {
				// use exact match to avoid suffix collision for secret with
				// multiple keys
				if err := h.deprovisionExactMatchCopiesForAllGateways(ctx, e.NamespacedName.Name); err != nil {
					return fmt.Errorf("error removing shared Secret copies: %w", err)
				}
				// Proxy credentials are never copied into Gateway namespaces they are rendered
				// inline into mgmt-bootstrap. Re-render it without credentials so replacement
				// Pods don't bootstrap with the deleted password.
				if err := h.reprovisionMgmtBootstrapForAllGateways(ctx); err != nil {
					return fmt.Errorf("error updating mgmt-bootstrap after proxy credential deletion: %w", err)
				}
			} else {
				if err := h.deprovisionSecretsForAllGateways(ctx, e.NamespacedName.Name); err != nil {
					return fmt.Errorf("error removing secrets: %w", err)
				}
			}
		} else {
			if err := h.reprovisionResources(ctx, e); err != nil {
				return fmt.Errorf("error re-provisioning nginx resources: %w", err)
			}
		}
	default:
		panic(fmt.Errorf("unknown resource type %T", e.Type))
	}

	return nil
}

// updateOrDeleteResources ensures that nginx resources are either:
// - deleted if the Gateway no longer exists (this is for when the controller first starts up)
// - are updated to the proper state in case a user makes a change directly to the resource.
func (h *eventHandler) updateOrDeleteResources(
	ctx context.Context,
	logger logr.Logger,
	obj client.Object,
	gatewayNSName types.NamespacedName,
) error {
	if gw := h.store.getGateway(gatewayNSName); gw == nil {
		if !h.provisioner.isLeader() {
			h.provisioner.setResourceToDelete(gatewayNSName)
			return nil
		}
		logger.Info(
			"Gateway not found, associated resources will be garbage collected",
			"resource", obj.GetName(),
			"gateway", gatewayNSName,
		)
		return nil
	}

	// Record whether the store already has an entry before the version comparison.
	// After a control-plane restart the store is empty, so the first event for each
	// existing resource is a no-op. Without registration on that
	// no-op, MgmtBootstrapSecret.Name stays empty and subsequent credential
	// rotations/deletions cannot find the bootstrap Secret to update.
	storeHasEntry := h.store.getResourceVersionForObject(gatewayNSName, obj) != ""

	if !h.hasResourceVersionChanged(ctx, logger, gatewayNSName, obj) {
		if !storeHasEntry {
			h.store.registerResourceInGatewayConfig(gatewayNSName, obj)
		}
		return nil
	}

	h.store.registerResourceInGatewayConfig(gatewayNSName, obj)
	if err := h.provisionResource(ctx, logger, gatewayNSName, obj); err != nil {
		return fmt.Errorf("error updating nginx resource: %w", err)
	}

	return nil
}

// hasResourceVersionChanged checks if the resource version for the object has changed.
// If the resource version is not found in the store, it uses the k8s client to get the current
// resource version.
func (h *eventHandler) hasResourceVersionChanged(
	ctx context.Context,
	logger logr.Logger,
	gatewayNSName types.NamespacedName,
	obj client.Object,
) bool {
	objectResourceVersion := obj.GetResourceVersion()
	storeResourceVersion := h.store.getResourceVersionForObject(gatewayNSName, obj)
	if storeResourceVersion == "" {
		storeObject, ok := obj.DeepCopyObject().(client.Object)
		if ok {
			getError := h.k8sClient.Get(ctx, client.ObjectKeyFromObject(storeObject), storeObject)
			if getError == nil {
				storeResourceVersion = storeObject.GetResourceVersion()
			} else {
				logger.Error(getError, "Error finding already provisioned resource")
			}
		}
	}

	return storeResourceVersion != objectResourceVersion
}

func (h *eventHandler) provisionResource(
	ctx context.Context,
	logger logr.Logger,
	gatewayNSName types.NamespacedName,
	obj client.Object,
) error {
	resources := h.store.getNginxResourcesForGateway(gatewayNSName)
	if resources != nil && resources.Gateway != nil {
		var objects []client.Object
		var err error
		resourceName := controller.CreateNginxResourceName(gatewayNSName.Name, h.gcName)

		// Provision NGINX resources only when listeners are defined on the Gateway (including ListenerSets).
		if len(resources.Gateway.Listeners) > 0 {
			objects, err = h.provisioner.buildNginxResourceObjects(
				resourceName,
				resources.Gateway.Source,
				resources.Gateway.EffectiveNginxProxy,
				resources.Gateway.Listeners,
				extractExternalLoadBalancer(resources.Gateway),
			)
			if err != nil {
				logger.Error(err, "Error building some nginx resources")
			}
		}

		// only provision the object that was updated
		var objectToProvision client.Object
		for _, object := range objects {
			if strings.HasSuffix(object.GetName(), obj.GetName()) && reflect.TypeOf(object) == reflect.TypeOf(obj) {
				objectToProvision = object
				break
			}
		}

		// When proxy credentials change, always reprovision the mgmt-bootstrap Secret so it
		// reflects the new credentials even when the same Secret is also used as the JWT source
		// and was already selected as objectToProvision above (shared-Secret case).
		if h.provisioner.isProxyCredentialsSecret(obj.GetName()) {
			mgmtBootstrapName := resources.MgmtBootstrapSecret.Name
			for _, object := range objects {
				if _, ok := object.(*corev1.Secret); ok && object.GetName() == mgmtBootstrapName {
					if err := h.provisioner.provisionNginx(
						ctx,
						resourceName,
						resources.Gateway.Source,
						[]client.Object{object},
					); err != nil {
						return fmt.Errorf("error updating mgmt-bootstrap Secret: %w", err)
					}
					break
				}
			}
		}

		if objectToProvision == nil {
			return nil
		}

		if err := h.provisioner.provisionNginx(
			ctx,
			resourceName,
			resources.Gateway.Source,
			[]client.Object{objectToProvision},
		); err != nil {
			return fmt.Errorf("error updating nginx resource: %w", err)
		}
	}

	return nil
}

// reprovisionResources redeploys nginx resources that have been deleted but should not have been.
func (h *eventHandler) reprovisionResources(ctx context.Context, event *events.DeleteEvent) error {
	gateway := h.store.gatewayExistsForResource(event.Type, event.NamespacedName)

	if gateway != nil {
		gatewayNsName := types.NamespacedName{
			Namespace: gateway.Source.Namespace,
			Name:      gateway.Source.Name,
		}

		if gateway.Valid && !h.store.isGatewayDeleting(gatewayNsName) {
			resourceName := controller.CreateNginxResourceName(gateway.Source.GetName(), h.gcName)
			if err := h.provisioner.reprovisionNginx(
				ctx,
				resourceName,
				gateway.Source,
				gateway.EffectiveNginxProxy,
				gateway.Listeners,
				extractExternalLoadBalancer(gateway),
			); err != nil {
				return err
			}
		} else if h.store.isGatewayDeleting(gatewayNsName) {
			h.provisioner.cfg.logger().Info(
				"Skipping reprovisioning of deleted resource because Gateway is marked as deleting",
				"resource", event.NamespacedName,
				"resourceType", event.Type.GetName(),
				"gateway", gatewayNsName,
			)
		}
	}

	return nil
}

// provisionResourceForAllGateways is called when a resource is updated that needs to be applied
// to all Gateway deployments. For example, NGINX Plus secrets.
func (h *eventHandler) provisionResourceForAllGateways(
	ctx context.Context,
	logger logr.Logger,
	obj client.Object,
) error {
	var allErrs []error
	gateways := h.store.getGateways()
	for gateway := range gateways {
		if err := h.provisionResource(ctx, logger, gateway, obj); err != nil {
			allErrs = append(allErrs, err)
		}
	}

	return errors.Join(allErrs...)
}

// reprovisionMgmtBootstrapForAllGateways rebuilds and applies the mgmt-bootstrap Secret for every
// Gateway, rendering it without proxy credentials. Called after the proxy credentials Secret is
// deleted so that replacement Pods do not start with a stale password baked into the bootstrap config.
func (h *eventHandler) reprovisionMgmtBootstrapForAllGateways(ctx context.Context) error {
	logger := h.provisioner.cfg.logger()
	var allErrs []error
	for gateway := range h.store.getGateways() {
		resources := h.store.getNginxResourcesForGateway(gateway)
		if resources == nil || resources.Gateway == nil || !resources.Gateway.Valid {
			continue
		}
		resourceName := controller.CreateNginxResourceName(gateway.Name, h.gcName)
		objects, err := h.provisioner.buildNginxResourceObjects(
			resourceName,
			resources.Gateway.Source,
			resources.Gateway.EffectiveNginxProxy,
			resources.Gateway.Listeners,
			extractExternalLoadBalancer(resources.Gateway),
		)
		if err != nil {
			logger.Error(err, "Error building nginx resources for mgmt-bootstrap redaction")
		}
		mgmtBootstrapName := resources.MgmtBootstrapSecret.Name
		for _, object := range objects {
			if _, ok := object.(*corev1.Secret); ok && object.GetName() == mgmtBootstrapName {
				if err := h.provisioner.provisionNginx(
					ctx, resourceName, resources.Gateway.Source, []client.Object{object},
				); err != nil {
					allErrs = append(allErrs, err)
				}
				break
			}
		}
	}
	return errors.Join(allErrs...)
}

// deprovisionExactMatchCopiesForAllGateways deletes generated Secret copies in every Gateway
// namespace whose configured source name exactly equals sourceName.
func (h *eventHandler) deprovisionExactMatchCopiesForAllGateways(ctx context.Context, sourceName string) error {
	var allErrs []error
	for gateway := range h.store.getGateways() {
		resources := h.store.getNginxResourcesForGateway(gateway)
		if resources == nil {
			continue
		}
		for _, meta := range h.provisioner.exactMatchCopies(resources, sourceName) {
			if err := h.provisioner.deleteObject(ctx, &corev1.Secret{ObjectMeta: meta}); err != nil {
				allErrs = append(allErrs, err)
			}
		}
	}
	return errors.Join(allErrs...)
}

// deprovisionSecretsForAllGateways cleans up any secrets that a user deleted that were duplicated
// for all Gateways. For example, NGINX Plus secrets.
func (h *eventHandler) deprovisionSecretsForAllGateways(ctx context.Context, secret string) error {
	var allErrs []error

	for gateway := range h.store.getGateways() {
		resources := h.store.getNginxResourcesForGateway(gateway)
		if resources == nil {
			continue
		}

		allErrs = append(allErrs, h.deprovisionMatchingSecrets(ctx, resources, secret)...)
	}

	return errors.Join(allErrs...)
}

// deprovisionMatchingSecrets deletes the duplicated secrets for a single Gateway whose names match the
// deleted user secret. The named secrets are checked in priority order and only the first match is
// deprovisioned; if none match, the duplicated docker registry secrets are checked instead.
func (h *eventHandler) deprovisionMatchingSecrets(
	ctx context.Context,
	resources *NginxResources,
	secret string,
) []error {
	namedSecrets := []metav1.ObjectMeta{
		resources.AgentTLSSecret,
		resources.PlusJWTSecret,
		resources.PlusCASecret,
		resources.PlusClientSSLSecret,
		resources.DataplaneKeySecret,
	}

	for _, meta := range namedSecrets {
		if strings.HasSuffix(meta.Name, secret) {
			if err := h.provisioner.deleteObject(ctx, &corev1.Secret{ObjectMeta: meta}); err != nil {
				return []error{err}
			}
			return nil
		}
	}

	var errs []error
	for _, dockerSecret := range resources.DockerSecrets {
		if strings.HasSuffix(dockerSecret.Name, secret) {
			if err := h.provisioner.deleteObject(ctx, &corev1.Secret{ObjectMeta: dockerSecret}); err != nil {
				errs = append(errs, err)
			}
		}
	}

	return errs
}

// handleIngressLinkUpdate processes IngressLink status changes and enqueues Gateway status updates
// when the vsAddress field changes (i.e., when IPAM allocates an address).
func (h *eventHandler) handleIngressLinkUpdate(logger logr.Logger, il *unstructured.Unstructured) {
	objLabels := labels.Set(il.GetLabels())
	if !h.labelSelector.Matches(objLabels) {
		return
	}

	// Get the Gateway name from the labels
	gatewayName := objLabels.Get(controller.GatewayLabel)
	if gatewayName == "" {
		gatewayName = il.GetAnnotations()[controller.GatewayLabel]
	}

	if gatewayName == "" {
		logger.V(1).Info(
			"IngressLink has no gateway label, skipping",
			"name", il.GetName(),
		)
		return
	}

	// Extract vsAddress from status
	vsAddress := predicate.GetVSAddress(il)
	if vsAddress == "" {
		logger.V(1).Info(
			"IngressLink has no vsAddress in status, waiting for IPAM allocation",
			"name", il.GetName(),
			"gateway", gatewayName,
		)
		return
	}

	logger.Info(
		"IngressLink status updated with vsAddress",
		"name", il.GetName(),
		"gateway", gatewayName,
		"vsAddress", vsAddress,
	)

	// Enqueue a status update to update the Gateway addresses
	resourceName := controller.CreateNginxResourceName(gatewayName, h.gcName)
	statusUpdate := &status.QueueObject{
		Deployment: status.Deployment{
			NamespacedName: types.NamespacedName{Namespace: il.GetNamespace(), Name: resourceName},
			GatewayName:    gatewayName,
		},
		UpdateType:         status.UpdateGatewayIngressLink,
		IngressLinkAddress: vsAddress,
	}
	h.provisioner.cfg.StatusQueue.Enqueue(statusUpdate)
}
