package controller

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/go-logr/logr"
	v1 "k8s.io/api/core/v1"
	discoveryV1 "k8s.io/api/discovery/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/wait"
	k8sEvents "k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	inference "sigs.k8s.io/gateway-api-inference-extension/api/v1"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	ngfAPI "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	ngfAPIv1alpha2 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha2"
	ngfConfig "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/config"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/licensing"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent"
	ngxConfig "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/provisioner"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/conditions"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/dataplane"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/resolver"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/status"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/controller"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/controller/index"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/events"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/kinds"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/waf/fetch"
	wafPoller "github.com/nginx/nginx-gateway-fabric/v2/internal/framework/waf/poller"
)

type handlerMetricsCollector interface {
	ObserveLastEventBatchProcessTime(time.Duration)
}

// eventHandlerConfig holds configuration parameters for eventHandlerImpl.
type eventHandlerConfig struct {
	// serviceResolver resolves Services to Endpoints.
	serviceResolver resolver.ServiceResolver
	// nginxUpdater updates nginx configuration using the NGINX agent.
	nginxUpdater agent.NginxUpdater
	// nginxProvisioner handles provisioning and deprovisioning nginx resources.
	nginxProvisioner provisioner.Provisioner
	// metricsCollector collects metrics for this controller.
	metricsCollector handlerMetricsCollector
	// statusUpdater updates statuses on Kubernetes resources.
	statusUpdater status.GroupUpdater
	// processor is the state ChangeProcessor.
	processor state.ChangeProcessor
	// wafPollerManager manages WAF bundle polling for policies with polling enabled.
	wafPollerManager wafPoller.Manager
	// configRetry schedules retries of failed NGINX configuration applies.
	configRetry *configRetryScheduler
	// generator is the nginx config generator.
	generator ngxConfig.Generator
	// k8sClient is a Kubernetes API client.
	k8sClient client.Client
	// apiReader is a direct Kubernetes API client reader.
	apiReader client.Reader
	// secretFilter gates Secrets in the NGF namespace when a secret label selector is set. Nil means no filtering.
	secretFilter *secretLabelFilter
	// logLevelSetter is used to update the logging level.
	logLevelSetter logLevelSetter
	// eventRecorder records events for Kubernetes resources.
	eventRecorder k8sEvents.EventRecorder
	// deployCtxCollector collects the deployment context for N+ licensing.
	deployCtxCollector licensing.Collector
	ctx                context.Context
	// graphBuiltHealthChecker sets the health of the Pod to Ready once we've built our initial graph.
	graphBuiltHealthChecker *graphBuiltHealthChecker
	// nginxDeployments contains a map of all nginx Deployments, and data about them.
	nginxDeployments *agent.DeploymentStore
	// statusQueue contains updates when the handler should write statuses.
	statusQueue *status.Queue
	// gatewayPodConfig contains information about this Pod.
	gatewayPodConfig ngfConfig.GatewayPodConfig
	// controlConfigNSName is the NamespacedName of the NginxGateway config for this controller.
	controlConfigNSName types.NamespacedName
	// runtimeLogger is the logger and flush hook for the event handler.
	runtimeLogger ngfConfig.RuntimeLogger
	// gatewayCtlrName is the name of the NGF controller.
	gatewayCtlrName string
	// gatewayInstanceName is the name of the NGINX Gateway instance.
	gatewayInstanceName string
	// gatewayClassName is the name of the GatewayClass.
	gatewayClassName string
	// clusterIPFamily is the IP family detected from the cluster at startup.
	clusterIPFamily ngfAPIv1alpha2.IPFamilyType
	// plus is whether or not we are running NGINX Plus.
	plus bool
	// inferenceExtension indicates if Gateway API Inference Extension support is enabled.
	inferenceExtension bool
	// plmEnabled indicates whether PLM storage is configured.
	plmEnabled bool
	// topologyAwareRouting indicates if Topology Aware Routing is enabled.
	topologyAwareRouting bool
}

const (
	// groups for GroupStatusUpdater.
	groupAllExceptGateways = "all-graphs-except-gateways"
	groupCleanup           = "cleanup"
	groupGateways          = "gateways"
	groupControlPlane      = "control-plane"

	// apResourceFinalizer prevents deletion of AP resources that are still referenced by WAFPolicy.
	apResourceFinalizer = "gateway.nginx.org/ap-policy-protection"

	// Log Messages.
	serviceIPErrorMessage             = "Error getting Gateway Service IP address"
	listInferencePoolErrorMessage     = "Error listing InferencePools for status update"
	controlPlaneConfigErrorMessage    = "Failed to update control plane configuration"
	ownerHeadlessServiceErrorMessage  = "Failed to set owner reference on headless Service for InferencePool"
	upsertHeadlessServiceErrorMessage = "Failed to upsert headless Service for InferencePool"
)

type apResourceType int

const (
	apResourceTypePolicy apResourceType = iota
	apResourceTypeLogConf
)

type apResourceKey struct {
	nsName       types.NamespacedName
	resourceType apResourceType
}

// String implements fmt.Stringer so apResourceType values render as a human-readable kind in logs.
func (t apResourceType) String() string {
	switch t {
	case apResourceTypePolicy:
		return kinds.APPolicy
	case apResourceTypeLogConf:
		return kinds.APLogConf
	default:
		panic(fmt.Sprintf("unknown apResourceType: %d", t))
	}
}

// filterKey is the `kind_namespace_name" of an object being filtered.
type filterKey string

// objectFilter contains callbacks for an object that should be treated differently by the handler instead of
// just using the typical Capture() call.
type objectFilter struct {
	upsert               func(context.Context, logr.Logger, client.Object)
	delete               func(context.Context, logr.Logger, types.NamespacedName)
	captureChangeInGraph bool
}

// eventHandlerImpl implements EventHandler.
// eventHandlerImpl is responsible for:
// (1) Reconciling the Gateway API and Kubernetes built-in resources with the NGINX configuration.
// (2) Keeping the statuses of the Gateway API resources updated.
// (3) Updating control plane configuration.
// (4) Tracks the NGINX Plus usage reporting Secret (if applicable).
type eventHandlerImpl struct {
	latestConfigurations map[types.NamespacedName]*dataplane.Configuration
	objectFilters        map[filterKey]objectFilter
	finalizedAPResources map[apResourceKey]struct{}
	// ingressLinkAddresses is each Gateway's IngressLink address, cached because the graph will not
	// carry it until a later Gateway event rebuilds it.
	ingressLinkAddresses         map[types.NamespacedName]string
	lastHandledResources         status.HandledStatusResources
	lastReferencedInferencePools map[types.NamespacedName]struct{}
	pendingDroppedReqs           []status.UpdateRequest
	// latestReloadResults is each Gateway's last NGINX reload result, cached because every graph rebuild
	// creates new Gateways that do not carry it.
	latestReloadResults   map[types.NamespacedName]graph.NginxReloadResult
	cfg                   eventHandlerConfig
	lock                  sync.RWMutex
	leaderLock            sync.RWMutex
	finalizerLock         sync.Mutex
	finalizersInitialized bool
	leader                bool
}

// newEventHandlerImpl creates a new eventHandlerImpl.
func newEventHandlerImpl(cfg eventHandlerConfig) *eventHandlerImpl {
	handler := &eventHandlerImpl{
		cfg:                          cfg,
		latestConfigurations:         make(map[types.NamespacedName]*dataplane.Configuration),
		finalizedAPResources:         make(map[apResourceKey]struct{}),
		ingressLinkAddresses:         make(map[types.NamespacedName]string),
		latestReloadResults:          make(map[types.NamespacedName]graph.NginxReloadResult),
		lastHandledResources:         status.EmptyHandledStatusResources(),
		lastReferencedInferencePools: make(map[types.NamespacedName]struct{}),
	}

	handler.objectFilters = map[filterKey]objectFilter{
		// NginxGateway CRD
		objectFilterKey(&ngfAPI.NginxGateway{}, handler.cfg.controlConfigNSName): {
			upsert: handler.nginxGatewayCRDUpsert,
			delete: handler.nginxGatewayCRDDelete,
		},
	}

	go func() {
		defer func() {
			helpers.RecoverAndFlush(
				handler.cfg.runtimeLogger.Logger.WithName("statusUpdateLoop"),
				handler.cfg.runtimeLogger.Flush, "panic in waitForStatusUpdates",
				recover(),
				true,
			)
		}()
		handler.waitForStatusUpdates(cfg.ctx)
	}()

	return handler
}

func (h *eventHandlerImpl) HandleEventBatch(ctx context.Context, logger logr.Logger, batch events.EventBatch) {
	start := time.Now()
	logger.V(1).Info("Started processing event batch")

	defer func() {
		duration := time.Since(start)
		logger.V(1).Info(
			"Finished processing event batch",
			"duration", duration.String(),
		)
		h.cfg.metricsCollector.ObserveLastEventBatchProcessTime(duration)
	}()

	processorBatch := make(events.EventBatch, 0, len(batch))
	for _, event := range batch {
		event = h.cfg.secretFilter.filterEvent(event)
		if h.shouldCaptureEventAfterPreprocessing(ctx, logger, event) {
			processorBatch = append(processorBatch, event)
		}
	}

	gr := h.cfg.processor.Process(ctx, logger.WithName("changeProcessor"), processorBatch)

	// Once we've processed resources on startup and built our first graph, mark the Pod as ready.
	if !h.cfg.graphBuiltHealthChecker.ready {
		h.cfg.graphBuiltHealthChecker.setAsReady()
	}

	h.sendNginxConfig(ctx, logger, gr)
}

// enable is called when the pod becomes leader to ensure the provisioner has
// the latest configuration.
func (h *eventHandlerImpl) enable(ctx context.Context) {
	h.leaderLock.Lock()
	h.leader = true
	h.leaderLock.Unlock()

	h.sendNginxConfig(ctx, h.cfg.runtimeLogger.Logger, h.cfg.processor.GetLatestGraph())
}

func (h *eventHandlerImpl) sendNginxConfig(ctx context.Context, logger logr.Logger, gr *graph.Graph) {
	if gr == nil {
		return
	}

	var nodeList *v1.NodeList
	if h.cfg.topologyAwareRouting {
		var list v1.NodeList
		if err := h.cfg.apiReader.List(ctx, &list); err != nil {
			logger.Error(err, "Failed to list Nodes for topology-aware routing variants")
		} else {
			nodeList = &list
		}
	}

	// Reconcile WAF bundle pollers on every graph update, regardless of Gateway state.
	// This ensures pollers for deleted or orphaned policies are stopped even on early returns.
	defer h.reconcileWAFPollers(ctx, gr)

	// activeDeployments is used to stop retries for Deployments that are no longer configured.
	activeDeployments := make(map[types.NamespacedName]struct{})
	defer func() {
		if h.cfg.configRetry != nil {
			h.cfg.configRetry.StopRetriesNotIn(activeDeployments)
		}
	}()

	h.reconcileAPResourceFinalizers(ctx, logger, gr)
	h.prepareDroppedStatusRequests(gr)

	if len(gr.Gateways) == 0 {
		// still need to update GatewayClass status
		obj := &status.QueueObject{
			UpdateType: status.UpdateAll,
		}
		h.cfg.statusQueue.Enqueue(obj)
		return
	}

	// ensure headless "shadow" Services are created for any referenced InferencePools
	h.ensureInferencePoolServices(ctx, gr.ReferencedInferencePools)

	for _, gw := range gr.Gateways {
		// Build the status object for this Gateway inline, then launch a goroutine
		// that waits for RegisterGateway to complete before enqueuing it. This ensures
		// Service status (e.g. LoadBalancer Ingress IPs patched by the provisioner) is
		// fully written before the status handler reads it, without coupling unrelated
		// Gateways together.
		var statusObj *status.QueueObject

		switch {
		// If no listeners or invalid, update status but skip config generation.
		case len(gw.Listeners) == 0 || !gw.Valid:
			statusObj = &status.QueueObject{
				Deployment: status.Deployment{
					NamespacedName: gw.DeploymentName,
					GatewayName:    gw.Source.GetName(),
				},
				UpdateType: status.UpdateAll,
			}
		// Fail-closed (default): a pending bundle blocks the config push until the bundle is available.
		// Enqueue a status update because the config is being withheld in this fail-closed case,
		// making the pending condition visible to the operator.
		case gatewayHasPendingWAFBundle(gr, gw) && !graph.WAFBundleFailOpenForNginxProxy(gw.EffectiveNginxProxy):
			statusObj = &status.QueueObject{
				UpdateType: status.UpdateAll,
				Deployment: status.Deployment{
					NamespacedName: gw.DeploymentName,
					GatewayName:    gw.Source.GetName(),
				},
				Error: errors.New("NGINX configuration update withheld: WAF bundle for Gateway is still pending"),
			}
		default:
			deployment := h.cfg.nginxDeployments.LoadOrStore(ctx, gw.DeploymentName, gw.Source.GetName())
			if deployment == nil {
				panic("expected deployment, got nil")
			}

			deployment.SetImageVersion(h.cfg.nginxProvisioner.NginxImage(gw, gw.DeploymentName.Name))

			cfg := dataplane.BuildConfiguration(
				ctx,
				logger,
				gr,
				gw,
				h.cfg.serviceResolver,
				h.cfg.plus,
				h.cfg.clusterIPFamily,
				h.cfg.topologyAwareRouting,
				resolver.Locality{})
			depCtx, getErr := h.getDeploymentContext(ctx)
			if getErr != nil {
				logger.Error(getErr, "Error getting deployment context for usage reporting")
			}
			cfg.DeploymentContext = depCtx

			h.logProxyCacheZoneChange(logger, gw, &cfg)
			h.setLatestConfiguration(gw, &cfg)

			volumeMounts := effectiveVolumeMounts(gw.EffectiveNginxProxy)
			mountedFileNames := h.resolveMountedFileNames(
				ctx,
				logger,
				gw.DeploymentName.Namespace,
				volumeMounts,
				effectiveVolumes(gw.EffectiveNginxProxy),
			)

			localityConfs := h.buildLocalityConfs(ctx, logger, gr, gw, depCtx, nodeList)

			deployment.FileLock.Lock()
			configPushed := h.updateNginxConf(logger, deployment, cfg, localityConfs, volumeMounts, mountedFileNames)
			deployment.FileLock.Unlock()

			configErr := deployment.GetLatestConfigError()
			upstreamErr := deployment.GetLatestUpstreamError()

			activeDeployments[gw.DeploymentName] = struct{}{}
			if h.cfg.configRetry != nil {
				h.cfg.configRetry.Reconcile(gw.DeploymentName, configErr)
			}

			statusObj = &status.QueueObject{
				UpdateType:        status.UpdateAll,
				Error:             errors.Join(configErr, upstreamErr),
				NginxConfigPushed: configPushed,
				Deployment: status.Deployment{
					NamespacedName: gw.DeploymentName,
					GatewayName:    gw.Source.GetName(),
				},
			}
		}

		go func() {
			if err := h.cfg.nginxProvisioner.RegisterGateway(ctx, gw, gw.DeploymentName.Name); err != nil {
				logger.Error(err, "Error from provisioner")
			}
			h.cfg.statusQueue.Enqueue(statusObj)
		}()
	}
}

func (h *eventHandlerImpl) prepareDroppedStatusRequests(gr *graph.Graph) {
	h.lock.Lock()
	defer h.lock.Unlock()

	currentHandledResources, droppedHandledResources := status.HandledStatusResourcesFromGraph(
		h.lastHandledResources,
		gr,
	)
	h.lastHandledResources = currentHandledResources
	h.pendingDroppedReqs = status.PrepareDroppedRequests(droppedHandledResources, h.cfg.gatewayCtlrName)
}

func (h *eventHandlerImpl) consumeDroppedStatusRequests() []status.UpdateRequest {
	h.lock.Lock()
	defer h.lock.Unlock()

	reqs := h.pendingDroppedReqs
	h.pendingDroppedReqs = nil

	return reqs
}

// inferencePoolCleanupRequests returns inference pools that were removed since the previous graph.
func (h *eventHandlerImpl) inferencePoolCleanupRequests(gr *graph.Graph) map[types.NamespacedName]struct{} {
	current := make(map[types.NamespacedName]struct{}, len(gr.ReferencedInferencePools))
	for nsname := range gr.ReferencedInferencePools {
		current[nsname] = struct{}{}
	}

	h.lock.Lock()
	defer h.lock.Unlock()

	removed := make(map[types.NamespacedName]struct{})
	for nsname := range h.lastReferencedInferencePools {
		if _, stillReferenced := current[nsname]; !stillReferenced {
			removed[nsname] = struct{}{}
		}
	}
	h.lastReferencedInferencePools = current

	return removed
}

// effectiveVolumeMounts returns the user-configured volume mounts from the EffectiveNginxProxy,
// or nil if none are configured.
func effectiveVolumeMounts(np *graph.EffectiveNginxProxy) []v1.VolumeMount {
	if np == nil || np.Kubernetes == nil {
		return nil
	}

	if np.Kubernetes.Deployment != nil {
		return np.Kubernetes.Deployment.Container.VolumeMounts
	}

	if np.Kubernetes.DaemonSet != nil {
		return np.Kubernetes.DaemonSet.Container.VolumeMounts
	}

	return nil
}

// reconcileWAFPollers starts, updates, or stops WAF bundle pollers based on the current graph state.
// For each valid WAFPolicy with polling enabled, a poller is started.
// For policies that are deleted or no longer have polling enabled, the poller is stopped.
func (h *eventHandlerImpl) reconcileWAFPollers(ctx context.Context, gr *graph.Graph) {
	if h.cfg.wafPollerManager == nil {
		return
	}

	activePolicies := make(map[types.NamespacedName]struct{})

	for key, policy := range gr.NGFPolicies {
		if key.GVK.Kind != kinds.WAFPolicy {
			continue
		}

		wafPolicy, ok := policy.Source.(*ngfAPI.WAFPolicy)
		if !ok {
			continue
		}

		// PLM policies use event-driven watches, not polling.
		if wafPolicy.Spec.Type == ngfAPI.PolicySourceTypePLM {
			continue
		}

		if !policy.Valid {
			// Invalid policy - stop any existing poller.
			h.cfg.wafPollerManager.StopPoller(key.NsName)
			continue
		}

		// Build bundle sources (only includes sources with polling enabled).
		var resolvedAuth *fetch.BundleAuth
		var resolvedTLSCA []byte
		if policy.WAFState != nil {
			resolvedAuth = policy.WAFState.ResolvedAuth
			resolvedTLSCA = policy.WAFState.ResolvedTLSCA
		}

		sources := wafPoller.BuildBundleSources(wafPolicy.Spec, resolvedAuth, resolvedTLSCA)
		if len(sources) == 0 {
			// No sources with polling enabled - stop any existing poller.
			h.cfg.wafPollerManager.StopPoller(key.NsName)
			continue
		}

		// Determine target deployments by looking at what gateways this policy targets.
		// WAF policies can target Gateways directly, or HTTPRoutes/GRPCRoutes which are attached to Gateways.
		targetDeployments := collectPolicyTargetDeployments(gr, policy.TargetRefs, policy.InvalidForGateways)

		if len(targetDeployments) == 0 {
			// No valid target gateways - stop any existing poller.
			h.cfg.wafPollerManager.StopPoller(key.NsName)
			continue
		}

		// Collect initial checksums from the just-fetched bundles.
		var wafBundles map[graph.WAFBundleKey]*graph.WAFBundleData
		if policy.WAFState != nil {
			wafBundles = policy.WAFState.Bundles
		}

		initialChecksums := make(map[graph.WAFBundleKey]string, len(wafBundles))
		for bundleKey, bundleData := range wafBundles {
			if bundleData != nil {
				initialChecksums[bundleKey] = bundleData.Checksum
			}
		}

		activePolicies[key.NsName] = struct{}{}

		// Reconcile the poller: starts a new one if needed, updates targets if sources
		// haven't changed, or restarts if sources changed. This avoids unnecessary churn
		// when only unrelated resources in the graph changed.
		h.cfg.wafPollerManager.ReconcilePoller(ctx, wafPoller.Config{
			PolicyNsName:      key.NsName,
			Sources:           sources,
			TargetDeployments: targetDeployments,
			InitialChecksums:  initialChecksums,
		})
	}

	// Stop pollers for policies that are no longer in the graph.
	h.cfg.wafPollerManager.StopPollersNotIn(activePolicies)
}

// gatewayHasPendingWAFBundle returns true if any WAFPolicy that targets this Gateway
// (directly or via an attached route) has BundlePending=true.
// When true, the Gateway config push must be withheld to maintain fail-closed posture.
func gatewayHasPendingWAFBundle(gr *graph.Graph, gw *graph.Gateway) bool {
	gwNsName := types.NamespacedName{
		Namespace: gw.Source.GetNamespace(),
		Name:      gw.Source.GetName(),
	}

	for key, policy := range gr.NGFPolicies {
		if key.GVK.Kind != kinds.WAFPolicy {
			continue
		}
		if policy.WAFState == nil || !policy.WAFState.BundlePending {
			continue
		}
		if _, invalid := policy.InvalidForGateways[gwNsName]; invalid {
			continue
		}
		for _, ref := range policy.TargetRefs {
			switch ref.Kind {
			case kinds.Gateway:
				if ref.Nsname == gwNsName {
					return true
				}
			case kinds.HTTPRoute, kinds.GRPCRoute:
				routeKey := graph.RouteKey{
					NamespacedName: ref.Nsname,
					RouteType:      routeTypeForKind(ref.Kind),
				}
				route, exists := gr.Routes[routeKey]
				if !exists || !route.Valid {
					continue
				}
				for _, parentRef := range route.ParentRefs {
					if parentRef.GatewayNsName == gwNsName {
						return true
					}
				}
			}
		}
	}
	return false
}

// collectPolicyTargetDeployments returns the unique set of deployment names that a policy targets.
// It handles policies targeting Gateways directly, as well as policies targeting HTTPRoutes/GRPCRoutes
// (which are attached to Gateways via ParentRefs).
// Gateways present in invalidForGateways are excluded, since the policy will never be applied there.
func collectPolicyTargetDeployments(
	gr *graph.Graph,
	targetRefs []graph.PolicyTargetRef,
	invalidForGateways map[types.NamespacedName]struct{},
) []types.NamespacedName {
	seen := make(map[types.NamespacedName]struct{})
	var deployments []types.NamespacedName

	addGateway := func(gwNsName types.NamespacedName) {
		if _, invalid := invalidForGateways[gwNsName]; invalid {
			return
		}
		gw, exists := gr.Gateways[gwNsName]
		if !exists || !gw.Valid {
			return
		}
		if _, ok := seen[gw.DeploymentName]; ok {
			return
		}
		seen[gw.DeploymentName] = struct{}{}
		deployments = append(deployments, gw.DeploymentName)
	}

	for _, targetRef := range targetRefs {
		switch targetRef.Kind {
		case kinds.Gateway:
			addGateway(targetRef.Nsname)
		case kinds.HTTPRoute, kinds.GRPCRoute:
			routeKey := graph.RouteKey{
				NamespacedName: targetRef.Nsname,
				RouteType:      routeTypeForKind(targetRef.Kind),
			}
			route, exists := gr.Routes[routeKey]
			if !exists || !route.Valid {
				continue
			}
			for _, parentRef := range route.ParentRefs {
				addGateway(parentRef.GatewayNsName)
			}
		}
	}

	return deployments
}

// routeTypeForKind returns the RouteType for a given kind string.
func routeTypeForKind(kind gatewayv1.Kind) graph.RouteType {
	switch kind {
	case kinds.HTTPRoute:
		return graph.RouteTypeHTTP
	case kinds.GRPCRoute:
		return graph.RouteTypeGRPC
	default:
		return ""
	}
}

func (h *eventHandlerImpl) waitForStatusUpdates(ctx context.Context) {
	for {
		item := h.cfg.statusQueue.Dequeue(ctx)
		if item == nil {
			return
		}

		gr := h.cfg.processor.GetLatestGraph()
		if gr == nil {
			continue
		}

		var nginxReloadRes graph.NginxReloadResult
		var gw *graph.Gateway
		if item.Deployment.NamespacedName.Name != "" {
			gwNSName := types.NamespacedName{
				Namespace: item.Deployment.NamespacedName.Namespace,
				Name:      item.Deployment.GatewayName,
			}

			gw = gr.Gateways[gwNSName]
		}

		switch {
		case item.Error != nil:
			h.cfg.runtimeLogger.Logger.Error(item.Error, "Failed to update NGINX configuration")
			nginxReloadRes.Error = item.Error
		case gw != nil && item.NginxConfigPushed:
			h.cfg.runtimeLogger.Logger.Info("NGINX configuration was successfully updated")
		}
		// Only update LatestReloadResult when a config push was actually attempted.
		// Status-only queue items (e.g., WAF poll callbacks) and no-op UpdateConfig
		// results have NginxConfigPushed=false and no error; updating LatestReloadResult
		// for those would incorrectly clear a prior NGINX reload error without any
		// config change having occurred.
		if gw != nil && (item.NginxConfigPushed || item.Error != nil) {
			h.latestReloadResults[client.ObjectKeyFromObject(gw.Source)] = nginxReloadRes
		}

		switch item.UpdateType {
		case status.UpdateAll:
			h.updateStatuses(ctx, gr, gw, h.consumeDroppedStatusRequests())
		case status.UpdateGateway:
			h.handleGatewayServiceStatusUpdate(ctx, item, gw)
		case status.UpdateGatewayIngressLink:
			h.handleIngressLinkStatusUpdate(ctx, item, gw)
		default:
			panic(fmt.Sprintf("unknown update type %d", item.UpdateType))
		}
	}
}

// handleGatewayServiceStatusUpdate writes the Gateway status with the address resolved from its data
// plane Service.
func (h *eventHandlerImpl) handleGatewayServiceStatusUpdate(
	ctx context.Context,
	item *status.QueueObject,
	gw *graph.Gateway,
) {
	if gw == nil {
		return
	}

	gwAddresses, err := getGatewayAddresses(
		ctx,
		h.cfg.k8sClient,
		item.GatewayService,
		gw,
		h.cfg.gatewayClassName,
	)
	if err != nil {
		h.cfg.runtimeLogger.Logger.Error(err, serviceIPErrorMessage)
		h.cfg.eventRecorder.Eventf(
			item.GatewayService,
			gw.Source,
			v1.EventTypeWarning,
			"GetServiceIPFailed",
			"None",
			serviceIPErrorMessage+": %s",
			err.Error(),
		)
	}

	h.updateGatewayStatus(ctx, gw, gwAddresses)
}

func (h *eventHandlerImpl) handleIngressLinkStatusUpdate(
	ctx context.Context,
	item *status.QueueObject,
	gw *graph.Gateway,
) {
	if gw == nil {
		return
	}

	// Cached because gw.Source comes from the last built graph, which will not carry this address
	// until a later Gateway event rebuilds it.
	gwNSName := client.ObjectKeyFromObject(gw.Source)
	h.ingressLinkAddresses[gwNSName] = item.IngressLinkAddress

	gwAddresses := []gatewayv1.GatewayStatusAddress{
		{
			Type:  helpers.GetPointer(gatewayv1.IPAddressType),
			Value: item.IngressLinkAddress,
		},
	}

	h.updateGatewayStatus(ctx, gw, gwAddresses)
}

// pruneIngressLinkAddresses bounds the cache to the set of Gateways still in the graph.
func (h *eventHandlerImpl) pruneIngressLinkAddresses(gr *graph.Graph) {
	for nsName := range h.ingressLinkAddresses {
		if _, ok := gr.Gateways[nsName]; !ok {
			delete(h.ingressLinkAddresses, nsName)
		}
	}
}

// pruneLatestReloadResults bounds the cache to the set of Gateways still in the graph.
func (h *eventHandlerImpl) pruneLatestReloadResults(gr *graph.Graph) {
	for nsName := range h.latestReloadResults {
		if _, ok := gr.Gateways[nsName]; !ok {
			delete(h.latestReloadResults, nsName)
		}
	}
}

func (h *eventHandlerImpl) updateGatewayStatus(
	ctx context.Context,
	gw *graph.Gateway,
	gwAddresses []gatewayv1.GatewayStatusAddress,
) {
	transitionTime := metav1.Now()
	gatewayStatuses := status.PrepareGatewayRequests(
		gw,
		transitionTime,
		gwAddresses,
		h.latestReloadResults[client.ObjectKeyFromObject(gw.Source)],
	)
	h.cfg.statusUpdater.UpdateGroup(
		ctx,
		h.cfg.runtimeLogger.Logger.WithName("statusUpdater"),
		groupGateways,
		gatewayStatuses...,
	)
}

// configuredAddress returns the address the attached ExternalLoadBalancer configures up front.
func configuredAddress(gw *graph.Gateway) string {
	if gw == nil || gw.ExternalLoadBalancer == nil {
		return ""
	}

	if gl := gw.ExternalLoadBalancer.Spec.GatewayLink; gl != nil && gl.VirtualServerAddress != nil {
		return *gl.VirtualServerAddress
	}

	return ""
}

// getExternalLoadBalancerAddresses returns the Gateway addresses for a Gateway fronted by an
// external load balancer, in priority order:
// 1. The address the load balancer reported back.
// 2. The address configured up front on the ExternalLoadBalancer, known at creation time.
// 3. The Gateway's existing status addresses (fallback).
func (h *eventHandlerImpl) getExternalLoadBalancerAddresses(gw *graph.Gateway) []gatewayv1.GatewayStatusAddress {
	gwNSName := client.ObjectKeyFromObject(gw.Source)

	if addr, ok := h.ingressLinkAddresses[gwNSName]; ok && addr != "" {
		return []gatewayv1.GatewayStatusAddress{
			{
				Type:  helpers.GetPointer(gatewayv1.IPAddressType),
				Value: addr,
			},
		}
	}

	if addr := configuredAddress(gw); addr != "" {
		return []gatewayv1.GatewayStatusAddress{
			{
				Type:  helpers.GetPointer(gatewayv1.IPAddressType),
				Value: addr,
			},
		}
	}

	return gw.Source.Status.Addresses
}

func (h *eventHandlerImpl) updateStatuses(
	ctx context.Context,
	gr *graph.Graph,
	gw *graph.Gateway,
	droppedReqs []status.UpdateRequest,
) {
	// Runs on every graph rebuild, including Gateway deletions.
	h.pruneIngressLinkAddresses(gr)
	h.pruneLatestReloadResults(gr)

	transitionTime := metav1.Now()
	gcReqs := status.PrepareGatewayClassRequests(gr.GatewayClass, gr.IgnoredGatewayClasses, transitionTime)

	if gw == nil {
		h.cfg.statusUpdater.UpdateGroup(
			ctx,
			h.cfg.runtimeLogger.Logger.WithName("statusUpdater"),
			groupAllExceptGateways,
			gcReqs...,
		)
		return
	}

	var gwAddresses []gatewayv1.GatewayStatusAddress
	if gw.ExternalLoadBalancer != nil {
		gwAddresses = h.getExternalLoadBalancerAddresses(gw)
	} else {
		var err error
		gwAddresses, err = getGatewayAddresses(ctx, h.cfg.k8sClient, nil, gw, h.cfg.gatewayClassName)
		if err != nil {
			h.cfg.runtimeLogger.Logger.Error(err, serviceIPErrorMessage)
			h.cfg.eventRecorder.Eventf(
				&v1.Service{},
				gw.Source,
				v1.EventTypeWarning,
				"GetServiceIPFailed",
				"None",
				serviceIPErrorMessage+": %s",
				err.Error(),
			)
		}
	}

	routeReqs := status.PrepareActiveRouteRequests(
		gr.L4Routes,
		gr.Routes,
		transitionTime,
		h.cfg.gatewayCtlrName,
		h.emptyUpstreamsByGateway(),
	)

	polReqs := status.PrepareActiveBackendTLSPolicyRequests(
		gr.BackendTLSPolicies,
		transitionTime,
		h.cfg.gatewayCtlrName,
	)

	// Merge WAF poll results into policy conditions before preparing status requests.
	// Bundle updates are applied first so that active poll errors can overwrite them
	// during deduplication (conditions are deduplicated by Type, last-write wins).
	h.mergeWAFBundleUpdates(gr)
	h.mergeWAFPollErrors(gr)

	ngfPolReqs := status.PrepareActiveNGFPolicyRequests(
		gr.NGFPolicies,
		transitionTime,
		h.cfg.gatewayCtlrName,
	)
	snippetsFilterReqs := status.PrepareActiveSnippetsFilterRequests(
		gr.SnippetsFilters,
		transitionTime,
		h.cfg.gatewayCtlrName,
	)
	authenticationFilterReqs := status.PrepareActiveAuthenticationFilterRequests(
		gr.AuthenticationFilters,
		transitionTime,
		h.cfg.gatewayCtlrName,
	)
	listenerSetReqs := status.PrepareListenerSetRequests(
		gr.ListenerSets,
		transitionTime,
	)
	externalLoadBalancerReqs := status.PrepareActiveExternalLoadBalancerRequests(
		gr.ExternalLoadBalancers,
		transitionTime,
		h.cfg.gatewayCtlrName,
	)

	// unfortunately, status is not on clusterState stored by the change processor, so we need to make a k8sAPI call here
	ipList := &inference.InferencePoolList{}
	if h.cfg.inferenceExtension {
		err := h.cfg.k8sClient.List(ctx, ipList)
		if err != nil {
			h.cfg.runtimeLogger.Logger.Error(err, listInferencePoolErrorMessage)
			h.cfg.eventRecorder.Eventf(
				&inference.InferencePoolList{},
				nil,
				v1.EventTypeWarning,
				"ListInferencePoolsFailed",
				"None",
				listInferencePoolErrorMessage+": %s",
				err.Error(),
			)
			ipList = &inference.InferencePoolList{} // reset to empty list to avoid nil pointer dereference
		}
	}
	inferencePoolReqs := status.PrepareInferencePoolRequests(
		gr.ReferencedInferencePools,
		ipList,
		gr.Gateways,
		transitionTime,
		h.inferencePoolCleanupRequests(gr),
	)

	reqs := make(
		[]status.UpdateRequest,
		0,
		len(gcReqs)+
			len(routeReqs)+
			len(polReqs)+
			len(ngfPolReqs)+
			len(snippetsFilterReqs)+
			len(authenticationFilterReqs)+
			len(listenerSetReqs)+
			len(externalLoadBalancerReqs)+
			len(inferencePoolReqs),
	)
	reqs = append(reqs, gcReqs...)
	reqs = append(reqs, routeReqs...)
	reqs = append(reqs, polReqs...)
	reqs = append(reqs, ngfPolReqs...)
	reqs = append(reqs, snippetsFilterReqs...)
	reqs = append(reqs, authenticationFilterReqs...)
	reqs = append(reqs, listenerSetReqs...)
	reqs = append(reqs, externalLoadBalancerReqs...)
	reqs = append(reqs, inferencePoolReqs...)

	h.cfg.statusUpdater.UpdateGroup(
		ctx,
		h.cfg.runtimeLogger.Logger.WithName("statusUpdater"),
		groupAllExceptGateways,
		reqs...,
	)
	if len(droppedReqs) > 0 {
		h.cfg.statusUpdater.UpdateGroup(
			ctx,
			h.cfg.runtimeLogger.Logger.WithName("statusUpdater"),
			groupCleanup,
			droppedReqs...,
		)
	}

	// We put Gateway status updates separately from the rest of the statuses because we want to be able
	// to update them separately from the rest of the graph whenever the public IP of NGF changes.
	// For a Gateway fronted by an external load balancer, gwAddresses are resolved via
	// getExternalLoadBalancerAddresses.
	gwReqs := status.PrepareGatewayRequests(
		gw,
		transitionTime,
		gwAddresses,
		h.latestReloadResults[client.ObjectKeyFromObject(gw.Source)],
	)
	h.cfg.statusUpdater.UpdateGroup(ctx, h.cfg.runtimeLogger.Logger.WithName("statusUpdater"), groupGateways, gwReqs...)
}

// mergeWAFPollErrors adds StaleBundleWarning conditions to policies that have active poll errors.
// This is called before preparing status requests so that poll failures are reflected in status.
func (h *eventHandlerImpl) mergeWAFPollErrors(gr *graph.Graph) {
	if h.cfg.wafPollerManager == nil {
		return
	}

	pollErrors := h.cfg.wafPollerManager.GetAllPollErrors()
	for policyNsName, pollError := range pollErrors {
		policyKey := findWAFPolicyKey(gr, policyNsName)
		if policyKey == nil {
			continue
		}

		policy := gr.NGFPolicies[*policyKey]
		if policy == nil || !policy.Valid {
			continue
		}

		// Only add a stale-bundle warning if the bundle was previously fetched successfully.
		// If no bundle exists for this key, the initial fetch failed and there's already a
		// Programmed=False condition that we shouldn't mask.
		if policy.WAFState == nil || policy.WAFState.Bundles[pollError.BundleKey] == nil {
			continue
		}

		// Upsert a stale-bundle warning condition for the poll error.
		// Replace any existing condition with the same Type so that repeated calls (e.g.,
		// multiple status updates reusing the same graph) don't accumulate same-Type conditions.
		// Status preparation deduplicates by Type only, so matching on Type is sufficient.
		cond := conditions.NewPolicyProgrammedStaleBundleWarning(pollError.BundleDescription, pollError.Err.Error())

		replaced := false
		for i, existing := range policy.Conditions {
			if existing.Type == cond.Type {
				policy.Conditions[i] = cond
				replaced = true
				break
			}
		}
		if !replaced {
			policy.Conditions = append(policy.Conditions, cond)
		}
	}
}

// mergeWAFBundleUpdates adds a BundleUpdated condition to policies where the poller detected a
// changed bundle and dispatched it to target deployments. The condition reflects the most recent
// detected bundle change and is not cleared after a status update.
func (h *eventHandlerImpl) mergeWAFBundleUpdates(gr *graph.Graph) {
	if h.cfg.wafPollerManager == nil {
		return
	}

	for policyNsName, update := range h.cfg.wafPollerManager.GetAllBundleUpdates() {
		policyKey := findWAFPolicyKey(gr, policyNsName)
		if policyKey == nil {
			continue
		}

		policy := gr.NGFPolicies[*policyKey]
		if policy == nil || !policy.Valid {
			continue
		}

		cond := conditions.NewPolicyProgrammedBundleUpdated(update.BundleDescription, update.Checksum, update.UpdatedAt)

		found := false
		for i, existing := range policy.Conditions {
			if existing.Type != cond.Type {
				continue
			}
			found = true
			// Only overwrite "healthy" Programmed=True conditions (Programmed or BundleUpdated).
			// Do not overwrite Programmed=False states (e.g. BundlePending, FetchError) or
			// Programmed=True warning states (e.g. StaleBundleWarning) — those reflect active
			// error/warning signals that must not be silenced by a historical bundle update.
			healthy := existing.Status == metav1.ConditionTrue &&
				(existing.Reason == string(conditions.PolicyReasonProgrammed) ||
					existing.Reason == string(conditions.PolicyReasonBundleUpdated))
			if healthy {
				policy.Conditions[i] = cond
			}
			break
		}
		if !found {
			policy.Conditions = append(policy.Conditions, cond)
		}
	}
}

// findWAFPolicyKey finds the PolicyKey in the graph for a given WAFPolicy namespace/name.
func findWAFPolicyKey(gr *graph.Graph, nsName types.NamespacedName) *graph.PolicyKey {
	for key := range gr.NGFPolicies {
		if key.GVK.Kind == kinds.WAFPolicy && key.NsName == nsName {
			k := key
			return &k
		}
	}
	return nil
}

func (h *eventHandlerImpl) shouldCaptureEventAfterPreprocessing(
	ctx context.Context,
	logger logr.Logger,
	event any,
) bool {
	switch e := event.(type) {
	case *events.UpsertEvent:
		upFilterKey := objectFilterKey(e.Resource, client.ObjectKeyFromObject(e.Resource))

		if filter, ok := h.objectFilters[upFilterKey]; ok {
			filter.upsert(ctx, logger, e.Resource)
			if !filter.captureChangeInGraph {
				return false
			}
		}
		return true

	case *events.DeleteEvent:
		delFilterKey := objectFilterKey(e.Type, e.NamespacedName)

		if filter, ok := h.objectFilters[delFilterKey]; ok {
			filter.delete(ctx, logger, e.NamespacedName)
			if !filter.captureChangeInGraph {
				return false
			}
		}
		return true

	case events.WAFBundleReconcileEvent:
		// Guard against stale events: the poller may have been stopped (policy deleted) between
		// when the event was queued and when it is processed here. Skip the rebuild if the poller
		// is no longer registered — its bundle cache has already been cleared and a subsequent
		// delete event will drive the correct config update.
		if h.cfg.wafPollerManager != nil && !h.cfg.wafPollerManager.HasPoller(e.PolicyNsName) {
			logger.V(1).Info(
				"WAF bundle reconcile event for policy with no active poller, skipping rebuild",
				"policy", e.PolicyNsName,
			)
			return false
		}
		logger.V(1).Info(
			"WAF bundle now available, triggering re-reconcile",
			"policy", e.PolicyNsName,
		)
		// Mark the processor dirty so Process() performs a graph rebuild even if this is the
		// only event in the batch. Without this, clusterStateChanged=false causes Process() to
		// return nil and the pending Gateway is never unblocked.
		// We do not call CaptureUpsertChange here because that would overwrite the real policy
		// object in cluster state with a metadata-only stub, corrupting the next graph build.
		h.cfg.processor.ForceRebuild()
		return true

	case events.ZoneSizeReevaluateEvent:
		// Mark the processor dirty so Process() performs a graph rebuild even if this is the
		// only event in the batch.
		logger.V(1).Info("Zone size re-evaluation triggered, checking for shrinkable upstream zones")
		h.cfg.processor.ForceRebuild()
		return true

	case events.ConfigRetryEvent:
		logger.V(1).Info("Retrying failed NGINX configuration apply", "deployment", e.Deployment)
		// Mark the processor dirty so Process() rebuilds the graph and resends the configuration.
		h.cfg.processor.ForceRebuild()
		return true
	default:
		panic(fmt.Errorf("unknown event type %T", e))
	}
}

// updateNginxConf updates nginx conf files and reloads nginx.
// It returns true when configuration was broadcast to agents.
func (h *eventHandlerImpl) updateNginxConf(
	logger logr.Logger,
	deployment *agent.Deployment,
	conf dataplane.Configuration,
	localityConfs map[agent.LocalityKey]dataplane.Configuration,
	volumeMounts []v1.VolumeMount,
	mountedFileNames []string,
) bool {
	shrinkEligibleZoneSizes(logger, deployment, conf, h.cfg.plus)

	generate := func(logger logr.Logger) generateResult {
		baseResult := h.cfg.generator.Generate(logger, conf, ngxConfig.Overrides{
			ZoneSizes: deployment.GetZoneSizeOverrides(),
		})

		localityFiles := make(map[agent.LocalityKey]agent.LocalityFiles)
		for key, locConf := range localityConfs {
			result := h.cfg.generator.Generate(logger, locConf, ngxConfig.Overrides{
				ZoneSizes: deployment.GetZoneSizeOverrides(),
			})
			localityFiles[key] = agent.LocalityFiles{
				ConfigApplyFiles:   result.ConfigApplyFiles,
				ContentUpdateFiles: result.ContentUpdateFiles,
			}
		}

		return generateResult{
			baseResult:    baseResult,
			localityFiles: localityFiles,
		}
	}

	remediators := []configApplyRemediator{
		newZoneSizeRemediator(logger, deployment, conf, h.cfg.plus),
	}

	return h.applyConfigWithRetry(deployment, conf, volumeMounts, mountedFileNames, generate, remediators)
}

// updateControlPlaneAndSetStatus updates the control plane configuration and then sets the status
// based on the outcome.
func (h *eventHandlerImpl) updateControlPlaneAndSetStatus(
	ctx context.Context,
	logger logr.Logger,
	cfg *ngfAPI.NginxGateway,
) {
	var cpUpdateRes status.ControlPlaneUpdateResult

	if err := updateControlPlane(
		cfg,
		logger,
		h.cfg.eventRecorder,
		h.cfg.controlConfigNSName,
		h.cfg.logLevelSetter,
	); err != nil {
		logger.Error(err, controlPlaneConfigErrorMessage)
		h.cfg.eventRecorder.Eventf(
			cfg,
			nil,
			v1.EventTypeWarning,
			"UpdateFailed",
			"None",
			controlPlaneConfigErrorMessage+": %s",
			err.Error(),
		)
		cpUpdateRes.Error = err
	} else {
		logger.V(1).Info("Control plane log level update applied")
		if h.cfg.runtimeLogger.Flush != nil {
			h.cfg.runtimeLogger.Flush()
		}
	}

	var reqs []status.UpdateRequest

	req := status.PrepareNginxGatewayStatus(cfg, metav1.Now(), cpUpdateRes)
	if req != nil {
		reqs = append(reqs, *req)
	}

	h.cfg.statusUpdater.UpdateGroup(ctx, logger.WithName("statusUpdater"), groupControlPlane, reqs...)

	logger.Info("Reconfigured control plane")
}

// getGatewayAddresses gets the addresses for the Gateway.
func getGatewayAddresses(
	ctx context.Context,
	k8sClient client.Client,
	svc *v1.Service,
	gateway *graph.Gateway,
	gatewayClassName string,
) ([]gatewayv1.GatewayStatusAddress, error) {
	if gateway == nil || len(gateway.Listeners) == 0 {
		return nil, nil
	}

	var gwSvc v1.Service
	if svc == nil {
		svcName := controller.CreateNginxResourceName(gateway.Source.GetName(), gatewayClassName)
		key := types.NamespacedName{Name: svcName, Namespace: gateway.Source.GetNamespace()}

		expectLBIngress := gatewayExpectsLoadBalancerIngress(gateway)

		pollCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()

		if err := wait.PollUntilContextCancel(
			pollCtx,
			500*time.Millisecond,
			true, /* poll immediately */
			func(ctx context.Context) (bool, error) {
				if err := k8sClient.Get(ctx, key, &gwSvc); err != nil {
					return false, nil //nolint:nilerr // need to retry without returning error
				}

				// When the Gateway declares IP-type spec addresses and the Service is a
				// LoadBalancer, the provisioner patches Service.Status.LoadBalancer.Ingress
				// with those IPs. The informer cache may not reflect that patch yet, so keep
				// polling until the Ingress entries appear.
				if expectLBIngress &&
					gwSvc.Spec.Type == v1.ServiceTypeLoadBalancer &&
					len(gwSvc.Status.LoadBalancer.Ingress) == 0 {
					return false, nil
				}

				return true, nil
			},
		); err != nil {
			return nil, fmt.Errorf("error finding Service %s for Gateway: %w", svcName, err)
		}
	} else {
		gwSvc = *svc
	}

	return getGatewayAddressesForStatus(&gwSvc, gateway.Source.Spec.Addresses), nil
}

// gatewayExpectsLoadBalancerIngress returns true when the Gateway declares at least one
// IP-type spec address with a non-empty value, meaning the provisioner will patch the
// Service's LoadBalancer Ingress status with those IPs.
// Empty values are treated as automatic address assignment requests.
func gatewayExpectsLoadBalancerIngress(gateway *graph.Gateway) bool {
	for _, addr := range gateway.Source.Spec.Addresses {
		if addr.Type != nil && *addr.Type == gatewayv1.IPAddressType && addr.Value != "" {
			return true
		}
	}
	return false
}

// maxGatewayStatusAddresses is the maximum number of addresses that can be
// reported in a Gateway's status per the Gateway API specification.
const maxGatewayStatusAddresses = 16

func getGatewayAddressesForStatus(
	svc *v1.Service,
	specAddresses []gatewayv1.GatewaySpecAddress,
) (gwAddresses []gatewayv1.GatewayStatusAddress) {
	addresses, hostnames := getRoutableAddresses(svc, specAddresses)

	total := len(addresses) + len(hostnames)
	if total > maxGatewayStatusAddresses {
		total = maxGatewayStatusAddresses
	}

	gwAddresses = make([]gatewayv1.GatewayStatusAddress, 0, total)
	for _, addr := range addresses {
		if len(gwAddresses) >= maxGatewayStatusAddresses {
			return gwAddresses
		}
		statusAddr := gatewayv1.GatewayStatusAddress{
			Type:  helpers.GetPointer(gatewayv1.IPAddressType),
			Value: addr,
		}
		gwAddresses = append(gwAddresses, statusAddr)
	}

	for _, hostname := range hostnames {
		if len(gwAddresses) >= maxGatewayStatusAddresses {
			return gwAddresses
		}
		statusAddr := gatewayv1.GatewayStatusAddress{
			Type:  helpers.GetPointer(gatewayv1.HostnameAddressType),
			Value: hostname,
		}
		gwAddresses = append(gwAddresses, statusAddr)
	}

	return gwAddresses
}

// getRoutableAddresses returns the routable IP addresses and hostnames
// for a Gateway based on the Service status and the Gateway spec addresses.
func getRoutableAddresses(svc *v1.Service, specAddresses []gatewayv1.GatewaySpecAddress) ([]string, []string) {
	// Preserve order but deduplicate addresses and hostnames so the Gateway status
	// does not contain duplicates coming from Service status and Gateway spec.addresses.
	addrSeen := make(map[string]struct{})
	hostSeen := make(map[string]struct{})

	var addresses, hostnames []string
	var hasEmptyIPRequest bool

	for _, addr := range specAddresses {
		if addr.Type != nil && *addr.Type == gatewayv1.IPAddressType {
			if addr.Value == "" {
				// Track that an empty IP was requested so the service IP fallback
				// runs even when explicit addresses are present.
				hasEmptyIPRequest = true
			} else {
				addresses = appendUnique(addresses, addrSeen, addr.Value)
			}
		}
	}

	switch svc.Spec.Type {
	case v1.ServiceTypeLoadBalancer:
		for _, ingress := range svc.Status.LoadBalancer.Ingress {
			addresses = appendUnique(addresses, addrSeen, ingress.IP)
			hostnames = appendUnique(hostnames, hostSeen, ingress.Hostname)
		}
	default:
		if len(addresses) == 0 || hasEmptyIPRequest {
			addresses = appendUnique(addresses, addrSeen, svc.Spec.ClusterIP)
		}
	}

	return addresses, hostnames
}

// appendUnique appends val to the slice if it is non-empty and not already in seen.
func appendUnique(slice []string, seen map[string]struct{}, val string) []string {
	if val == "" {
		return slice
	}
	if _, ok := seen[val]; ok {
		return slice
	}
	seen[val] = struct{}{}
	return append(slice, val)
}

// getDeploymentContext gets the deployment context metadata for N+ reporting.
func (h *eventHandlerImpl) getDeploymentContext(ctx context.Context) (dataplane.DeploymentContext, error) {
	if !h.cfg.plus {
		return dataplane.DeploymentContext{}, nil
	}

	return h.cfg.deployCtxCollector.Collect(ctx, h.cfg.runtimeLogger.Logger.WithName("deployCtxCollector"))
}

// GetLatestConfiguration gets configuration snapshots for telemetry consumers.
func (h *eventHandlerImpl) GetLatestConfiguration() []*dataplane.Configuration {
	h.lock.RLock()
	defer h.lock.RUnlock()

	configs := make([]*dataplane.Configuration, 0, len(h.latestConfigurations))
	for _, cfg := range h.latestConfigurations {
		configs = append(configs, cfg.Snapshot())
	}

	return configs
}

// emptyUpstreamsByGateway returns, per Gateway, the names of the HTTP upstreams in the latest
// configuration that have no endpoints. NGINX serves these upstreams from the 503 fallback socket,
// so routes that reference them should report NoReadyEndpoints as an additional condition.
func (h *eventHandlerImpl) emptyUpstreamsByGateway() map[types.NamespacedName]map[string]struct{} {
	h.lock.RLock()
	defer h.lock.RUnlock()

	var empty map[types.NamespacedName]map[string]struct{}

	for gwNsName, cfg := range h.latestConfigurations {
		for _, up := range cfg.Upstreams {
			if len(up.Endpoints) != 0 {
				continue
			}
			if empty == nil {
				empty = make(map[types.NamespacedName]map[string]struct{})
			}
			if _, ok := empty[gwNsName]; !ok {
				empty[gwNsName] = make(map[string]struct{})
			}
			empty[gwNsName][up.Name] = struct{}{}
		}
	}

	return empty
}

// setLatestConfiguration sets the latest configuration.
func (h *eventHandlerImpl) setLatestConfiguration(gateway *graph.Gateway, cfg *dataplane.Configuration) {
	if gateway == nil || gateway.Source == nil {
		return
	}

	h.lock.Lock()
	defer h.lock.Unlock()

	h.latestConfigurations[client.ObjectKeyFromObject(gateway.Source)] = cfg
}

// logProxyCacheZoneChange logs when an existing proxy cache is replaced by one with a different zone name.
func (h *eventHandlerImpl) logProxyCacheZoneChange(
	logger logr.Logger,
	gateway *graph.Gateway,
	cfg *dataplane.Configuration,
) {
	if gateway == nil || gateway.Source == nil || cfg == nil {
		return
	}

	h.lock.RLock()
	prevCfg, exists := h.latestConfigurations[client.ObjectKeyFromObject(gateway.Source)]
	h.lock.RUnlock()

	if !exists || prevCfg == nil {
		return
	}

	prevCache := prevCfg.BaseHTTPConfig.Cache
	newCache := cfg.BaseHTTPConfig.Cache

	if prevCache == nil || newCache == nil || prevCache.ZoneName == newCache.ZoneName {
		return
	}

	logger.Info(
		"Proxy cache levels changed; NGINX will use a new, empty cache. "+
			"The previous cache files will remain on disk until the NGINX Pods are replaced",
		"gateway", client.ObjectKeyFromObject(gateway.Source).String(),
		"previousZone", prevCache.ZoneName,
		"newZone", newCache.ZoneName,
	)
}

func objectFilterKey(obj client.Object, nsName types.NamespacedName) filterKey {
	return filterKey(fmt.Sprintf("%T_%s_%s", obj, nsName.Namespace, nsName.Name))
}

func (h *eventHandlerImpl) reconcileAPResourceFinalizers(
	ctx context.Context,
	logger logr.Logger,
	gr *graph.Graph,
) {
	if !h.isLeader() {
		return
	}

	// When PLM is not configured, the controller does not watch AP resources and has no RBAC
	// permissions to list or patch them, so there is nothing to reconcile.
	if !h.cfg.plmEnabled {
		return
	}

	h.finalizerLock.Lock()
	defer h.finalizerLock.Unlock()

	if err := h.initializeAPResourceFinalizers(ctx); err != nil {
		logger.Error(err, "Failed to initialize AP resource finalizer state")
		return
	}

	desired := make(map[apResourceKey]struct{})
	for nsName := range gr.ReferencedAPPolicies {
		desired[apResourceKey{nsName: nsName, resourceType: apResourceTypePolicy}] = struct{}{}
	}
	for nsName := range gr.ReferencedAPLogConfs {
		desired[apResourceKey{nsName: nsName, resourceType: apResourceTypeLogConf}] = struct{}{}
	}

	for key := range desired {
		if _, exists := h.finalizedAPResources[key]; exists {
			continue
		}

		reconciled, err := h.updateAPResourceFinalizer(ctx, key, controllerutil.AddFinalizer)
		if err != nil {
			logger.Error(
				err, "Failed to add finalizer to AP resource",
				"resource", key.nsName,
			)
			continue
		}
		if !reconciled {
			continue
		}

		h.finalizedAPResources[key] = struct{}{}
	}

	for key := range h.finalizedAPResources {
		if _, exists := desired[key]; exists {
			continue
		}

		reconciled, err := h.updateAPResourceFinalizer(ctx, key, controllerutil.RemoveFinalizer)
		if err != nil {
			logger.Error(
				err, "Failed to remove finalizer from AP resource",
				"resource", key.nsName,
			)
			continue
		}
		if !reconciled {
			delete(h.finalizedAPResources, key)
			continue
		}

		delete(h.finalizedAPResources, key)
	}
}

func (h *eventHandlerImpl) initializeAPResourceFinalizers(ctx context.Context) error {
	if h.finalizersInitialized {
		return nil
	}

	resources, err := h.listFinalizedAPResources(ctx)
	if err != nil {
		return err
	}

	h.finalizedAPResources = resources
	h.finalizersInitialized = true

	return nil
}

func (h *eventHandlerImpl) listFinalizedAPResources(ctx context.Context) (map[apResourceKey]struct{}, error) {
	resources := make(map[apResourceKey]struct{})

	if err := h.collectFinalizedAPResources(ctx, kinds.NewAPPolicyList(), apResourceTypePolicy, resources); err != nil {
		return nil, err
	}

	if err := h.collectFinalizedAPResources(ctx, kinds.NewAPLogConfList(), apResourceTypeLogConf, resources); err != nil {
		return nil, err
	}

	return resources, nil
}

func (h *eventHandlerImpl) collectFinalizedAPResources(
	ctx context.Context,
	list *unstructured.UnstructuredList,
	resourceType apResourceType,
	resources map[apResourceKey]struct{},
) error {
	if err := h.cfg.k8sClient.List(ctx, list); err != nil {
		if apierrors.IsNotFound(err) || apimeta.IsNoMatchError(err) {
			return nil
		}

		return fmt.Errorf("listing %s resources: %w", resourceType, err)
	}

	for i := range list.Items {
		if !controllerutil.ContainsFinalizer(&list.Items[i], apResourceFinalizer) {
			continue
		}

		resources[apResourceKey{
			nsName:       client.ObjectKeyFromObject(&list.Items[i]),
			resourceType: resourceType,
		}] = struct{}{}
	}

	return nil
}

func (h *eventHandlerImpl) updateAPResourceFinalizer(
	ctx context.Context,
	key apResourceKey,
	mutateFinalizer func(client.Object, string) bool,
) (bool, error) {
	obj := kinds.NewAPPolicyObject()
	if key.resourceType == apResourceTypeLogConf {
		obj = kinds.NewAPLogConfObject()
	}

	if err := h.cfg.k8sClient.Get(ctx, key.nsName, obj); err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil
		}

		return false, fmt.Errorf("getting AP resource: %w", err)
	}

	patch := client.MergeFrom(obj.DeepCopy())

	if changed := mutateFinalizer(obj, apResourceFinalizer); !changed {
		return true, nil
	}

	if err := h.cfg.k8sClient.Patch(ctx, obj, patch); err != nil {
		return false, fmt.Errorf("patching AP resource finalizer: %w", err)
	}

	return true, nil
}

// ensureInferencePoolServices ensures a headless Service exists and is up to date for each InferencePool.
func (h *eventHandlerImpl) ensureInferencePoolServices(
	ctx context.Context,
	pools map[types.NamespacedName]*graph.ReferencedInferencePool,
) {
	if !h.isLeader() {
		return
	}

	for _, pool := range pools {
		if pool.Source == nil {
			continue
		}

		selectors := make(map[string]string)
		for k, v := range pool.Source.Spec.Selector.MatchLabels {
			selectors[string(k)] = string(v)
		}

		ports := make([]v1.ServicePort, 0, len(pool.Source.Spec.TargetPorts))
		var appProtocol *string
		if pool.Source.Spec.AppProtocol == inference.AppProtocolH2C {
			appProtocol = helpers.GetPointer(string(inference.AppProtocolH2C))
		}

		for _, port := range pool.Source.Spec.TargetPorts {
			ports = append(ports, v1.ServicePort{
				Name:        fmt.Sprintf("port-%d", port.Number),
				Port:        int32(port.Number),
				TargetPort:  intstr.FromInt32(int32(port.Number)),
				AppProtocol: appProtocol,
			})
		}

		labels := map[string]string{
			controller.AppManagedByLabel: controller.CreateNginxResourceName(
				h.cfg.gatewayInstanceName,
				h.cfg.gatewayClassName,
			),
		}

		svc := &v1.Service{
			ObjectMeta: metav1.ObjectMeta{
				Name:      controller.CreateInferencePoolServiceName(pool.Source.Name),
				Namespace: pool.Source.Namespace,
				Labels:    labels,
			},
			Spec: v1.ServiceSpec{
				ClusterIP: v1.ClusterIPNone, // headless
				Selector:  selectors,
				Ports:     ports,
			},
		}

		if err := controllerutil.SetControllerReference(pool.Source, svc, h.cfg.k8sClient.Scheme()); err != nil {
			h.cfg.runtimeLogger.Logger.Error(
				err, ownerHeadlessServiceErrorMessage,
				"service", svc.Name,
				"inferencePool", pool.Source.Name,
			)
			h.cfg.eventRecorder.Eventf(
				svc,
				&inference.InferencePool{
					ObjectMeta: metav1.ObjectMeta{
						Name:      pool.Source.Name,
						Namespace: pool.Source.Namespace,
					},
				},
				v1.EventTypeWarning,
				"ServiceCreateOrUpdateFailed",
				"None",
				"%s %q: %v", ownerHeadlessServiceErrorMessage, pool.Source.Name, err,
			)
			continue
		}

		svcCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		res, err := controllerutil.CreateOrUpdate(
			svcCtx,
			h.cfg.k8sClient,
			svc,
			serviceSpecSetter(svc, svc.Spec, svc.ObjectMeta),
		)
		if err != nil {
			cancel()
			h.cfg.runtimeLogger.Logger.Error(
				err, upsertHeadlessServiceErrorMessage,
				"service", svc.Name,
				"inferencePool", pool.Source.Name,
			)
			h.cfg.eventRecorder.Eventf(
				svc,
				&inference.InferencePool{
					ObjectMeta: metav1.ObjectMeta{
						Name:      pool.Source.Name,
						Namespace: pool.Source.Namespace,
					},
				},
				v1.EventTypeWarning,
				"ServiceCreateOrUpdateFailed",
				"None",
				"%s %q: %v", upsertHeadlessServiceErrorMessage, pool.Source.Name, err,
			)
			continue
		}
		cancel()

		if res == controllerutil.OperationResultCreated || res == controllerutil.OperationResultUpdated {
			h.cfg.runtimeLogger.Logger.Info(
				"Successfully Created/Updated headless Service for InferencePool",
				"result", res,
				"service", svc.Name,
				"inferencePool", pool.Source.Name,
			)
		}
	}
}

func serviceSpecSetter(
	service *v1.Service,
	spec v1.ServiceSpec,
	objectMeta metav1.ObjectMeta,
) controllerutil.MutateFn {
	return func() error {
		service.Labels = objectMeta.Labels
		service.Spec = spec
		return nil
	}
}

// isLeader returns whether or not this handler is the leader.
func (h *eventHandlerImpl) isLeader() bool {
	h.leaderLock.RLock()
	defer h.leaderLock.RUnlock()

	return h.leader
}

/*

Handler Callback functions

These functions are provided as callbacks to the handler. They are for objects that need special
treatment other than the typical Capture() call that leads to generating nginx config.

*/

func (h *eventHandlerImpl) nginxGatewayCRDUpsert(ctx context.Context, logger logr.Logger, obj client.Object) {
	cfg, ok := obj.(*ngfAPI.NginxGateway)
	if !ok {
		panic(fmt.Errorf("obj type mismatch: got %T, expected %T", obj, &ngfAPI.NginxGateway{}))
	}

	h.updateControlPlaneAndSetStatus(ctx, logger, cfg)
}

func (h *eventHandlerImpl) nginxGatewayCRDDelete(
	ctx context.Context,
	logger logr.Logger,
	_ types.NamespacedName,
) {
	h.updateControlPlaneAndSetStatus(ctx, logger, nil)
}

// collectHintedNodes scans EndpointSlices backing referenced services to find all nodes with
// active topology routing hints (ForNodes) pointing to them. This ensures node-specific variants are
// pre-generated only for nodes where backends are actually running to save CPU and memory.
func (h *eventHandlerImpl) collectHintedNodes(
	ctx context.Context,
	logger logr.Logger,
	referencedServices map[types.NamespacedName]*graph.ReferencedService,
) (map[string]struct{}, bool) {
	hintedNodes := make(map[string]struct{})
	hasAnyHints := false

	for svcNsName := range referencedServices {
		var endpointSliceList discoveryV1.EndpointSliceList
		err := h.cfg.k8sClient.List(
			ctx,
			&endpointSliceList,
			client.MatchingFields{index.KubernetesServiceNameIndexField: svcNsName.Name},
			client.InNamespace(svcNsName.Namespace),
		)
		if err != nil {
			logger.V(1).Info(
				"Failed to list EndpointSlices to collect hinted nodes",
				"service", svcNsName,
				"error", err.Error(),
			)
			continue
		}

		for _, eps := range endpointSliceList.Items {
			for _, ep := range eps.Endpoints {
				if ep.Hints != nil {
					if len(ep.Hints.ForZones) > 0 || len(ep.Hints.ForNodes) > 0 {
						hasAnyHints = true
					}
					for _, node := range ep.Hints.ForNodes {
						if node.Name != "" {
							hintedNodes[node.Name] = struct{}{}
						}
					}
				}
			}
		}
	}

	return hintedNodes, hasAnyHints
}

// buildLocalityConfs pre-generates configuration variants for all active topology zones
// and hinted nodes. These locality-aware configuration variants are distributed to NGINX data-plane pods.
func (h *eventHandlerImpl) buildLocalityConfs(
	ctx context.Context,
	logger logr.Logger,
	gr *graph.Graph,
	gw *graph.Gateway,
	depCtx dataplane.DeploymentContext,
	nodeList *v1.NodeList,
) map[agent.LocalityKey]dataplane.Configuration {
	if !h.cfg.topologyAwareRouting || nodeList == nil {
		return nil
	}

	hintedNodes, hasAnyHints := h.collectHintedNodes(ctx, logger, gr.ReferencedServices)
	if !hasAnyHints {
		return nil
	}

	localities := make(map[agent.LocalityKey]resolver.Locality)

	nodeToZone := make(map[string]string)
	for _, node := range nodeList.Items {
		zone := node.Labels[v1.LabelTopologyZone]
		nodeToZone[node.Name] = zone

		if zone != "" {
			key := agent.LocalityKey{NodeName: "", Zone: zone}
			localities[key] = resolver.Locality{Zone: zone}
		}
	}

	for nodeName := range hintedNodes {
		zone := nodeToZone[nodeName]
		key := agent.LocalityKey{NodeName: nodeName, Zone: zone}
		localities[key] = resolver.Locality{NodeName: nodeName, Zone: zone}
	}

	localityConfs := make(map[agent.LocalityKey]dataplane.Configuration)
	for key, locality := range localities {
		variantCfg := dataplane.BuildConfiguration(
			ctx,
			logger,
			gr,
			gw,
			h.cfg.serviceResolver,
			h.cfg.plus,
			h.cfg.clusterIPFamily,
			h.cfg.topologyAwareRouting,
			locality,
		)
		variantCfg.DeploymentContext = depCtx
		localityConfs[key] = variantCfg
	}

	return localityConfs
}
