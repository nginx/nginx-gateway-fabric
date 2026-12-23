package controller

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/go-logr/logr"
	tel "github.com/nginx/telemetry-exporter/pkg/telemetry"
	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"google.golang.org/grpc"
	appsv1 "k8s.io/api/apps/v1"
	authv1 "k8s.io/api/authentication/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	certificatesv1 "k8s.io/api/certificates/v1"
	apiv1 "k8s.io/api/core/v1"
	discoveryV1 "k8s.io/api/discovery/v1"
	policyv1 "k8s.io/api/policy/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apiext "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/rest"
	k8sEvents "k8s.io/client-go/tools/events"
	ctlr "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlcfg "sigs.k8s.io/controller-runtime/pkg/config"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/metrics"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	k8spredicate "sigs.k8s.io/controller-runtime/pkg/predicate"
	inference "sigs.k8s.io/gateway-api-inference-extension/api/v1"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
	gatewayv1beta1 "sigs.k8s.io/gateway-api/apis/v1beta1"
	"sigs.k8s.io/gateway-api/pkg/consts"

	ngfAPIv1alpha1 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	ngfAPIv1alpha2 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha2"
	wafv1 "github.com/nginx/nginx-gateway-fabric/v2/apis/waf/v1"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/config"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/crd"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/licensing"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/metrics/collectors"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent"
	agentgrpc "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/grpc"
	ngxcfg "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies/accesspolicy"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies/clientsettings"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies/observability"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies/payloadprocessor"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies/proxysettings"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies/ratelimit"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies/snippetspolicy"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies/upstreamsettings"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies/waf"
	ngxvalidation "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/validation"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/provisioner"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph/shared/secrets"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/resolver"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/validation"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/status"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/telemetry"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/controller"
	ctlrCache "github.com/nginx/nginx-gateway-fabric/v2/internal/framework/controller/cache"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/controller/filter"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/controller/index"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/controller/predicate"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/events"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/kinds"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/runnables"
	ngftypes "github.com/nginx/nginx-gateway-fabric/v2/internal/framework/types"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/waf/fetch"
	s3fetch "github.com/nginx/nginx-gateway-fabric/v2/internal/framework/waf/fetch/s3"
	wafpolling "github.com/nginx/nginx-gateway-fabric/v2/internal/framework/waf/poller"
)

const (
	// the following are the names of data fields within NGINX Plus related Secrets.
	grpcServerPort = 8443
)

var scheme = runtime.NewScheme()

func init() {
	utilruntime.Must(gatewayv1.Install(scheme))
	utilruntime.Must(apiv1.AddToScheme(scheme))
	utilruntime.Must(discoveryV1.AddToScheme(scheme))
	utilruntime.Must(ngfAPIv1alpha1.AddToScheme(scheme))
	utilruntime.Must(ngfAPIv1alpha2.AddToScheme(scheme))
	utilruntime.Must(apiext.AddToScheme(scheme))
	utilruntime.Must(appsv1.AddToScheme(scheme))
	utilruntime.Must(autoscalingv2.AddToScheme(scheme))
	utilruntime.Must(policyv1.AddToScheme(scheme))
	utilruntime.Must(authv1.AddToScheme(scheme))
	utilruntime.Must(certificatesv1.AddToScheme(scheme))
	utilruntime.Must(rbacv1.AddToScheme(scheme))
	utilruntime.Must(gatewayv1beta1.Install(scheme))
	utilruntime.Must(inference.Install(scheme))
	utilruntime.Must(monitoringv1.AddToScheme(scheme))

	// Pre-register unstructured AP types (and their List variants) so fake clients built
	// with this scheme don't lazily mutate the shared scheme during parallel test execution.
	scheme.AddKnownTypeWithName(kinds.APPolicyGVK, kinds.NewAPPolicyObject())
	scheme.AddKnownTypeWithName(kinds.APLogConfGVK, kinds.NewAPLogConfObject())
	scheme.AddKnownTypeWithName(
		kinds.APPolicyGVK.GroupVersion().WithKind(kinds.APPolicy+"List"),
		kinds.NewAPPolicyList(),
	)
	scheme.AddKnownTypeWithName(
		kinds.APLogConfGVK.GroupVersion().WithKind(kinds.APLogConf+"List"),
		kinds.NewAPLogConfList(),
	)
}

func StartManager(cfg config.Config) error {
	healthChecker := newGraphBuiltHealthChecker()
	mgr, err := createManager(cfg, healthChecker)
	if err != nil {
		return fmt.Errorf("cannot build runtime manager: %w", err)
	}

	recorderName := fmt.Sprintf("nginx-gateway-fabric-%s", cfg.GatewayClassName)
	recorder := mgr.GetEventRecorder(recorderName)

	logLevelSetter := newMultiLogLevelSetter(newZapLogLevelSetter(cfg.AtomicLevel))

	ctx := ctlr.SetupSignalHandler()

	eventCh := make(chan any)
	controlConfigNSName := types.NamespacedName{
		Namespace: cfg.GatewayPodConfig.Namespace,
		Name:      cfg.ConfigName,
	}

	secretFilter, err := newSecretLabelFilter(cfg)
	if err != nil {
		return err
	}

	discoveredCRDs, err := registerControllers(
		ctx, cfg, mgr, recorder, logLevelSetter, eventCh, controlConfigNSName, secretFilter,
	)
	if err != nil {
		return err
	}

	mustExtractGVK := kinds.NewMustExtractGKV(scheme)

	genericValidator := ngxvalidation.GenericValidator{}
	policyManager := createPolicyManager(mustExtractGVK, genericValidator, cfg)

	plusSecrets, err := createPlusSecretMetadata(cfg, mgr.GetAPIReader())
	if err != nil {
		return err
	}

	wafFetcher := createWAFFetcher(cfg.RuntimeLogger.Logger.WithName("wafFetcher"))
	var wafPollerManager wafpolling.Manager

	plmFetcher, plmSecretNames := createPLMFetcher(cfg)

	endpointSliceOwnership := resolver.NewEndpointSliceOwnership()

	processor := state.NewChangeProcessorImpl(state.ChangeProcessorConfig{
		GatewayCtlrName:  cfg.GatewayCtlrName,
		GatewayClassName: cfg.GatewayClassName,
		ClusterDomain:    cfg.ClusterDomain,
		Validators: validation.Validators{
			HTTPFieldsValidator: ngxvalidation.HTTPValidator{},
			GenericValidator:    genericValidator,
			AuthFieldsValidator: ngxvalidation.AuthFieldValidator{},
			PolicyValidator:     policyManager,
		},
		EventRecorder:  recorder,
		MustExtractGVK: mustExtractGVK,
		PlusSecrets:    plusSecrets,
		WAFFetcher:     wafFetcher,
		PLMFetcher:     plmFetcher,
		PLMSecretNames: plmSecretNames,
		PolledWAFBundles: func() map[graph.WAFBundleKey]*graph.WAFBundleData {
			if wafPollerManager == nil {
				return nil
			}
			return wafPollerManager.GetLatestBundles()
		},
		FeatureFlags: graph.FeatureFlags{
			Plus:                  cfg.Plus,
			Experimental:          cfg.ExperimentalFeatures,
			ClusterTrustBundleAPI: discoveredCRDs[kinds.ClusterTrustBundle],
		},
		DiscoveredCRDs:         discoveredCRDs,
		Snippets:               cfg.Snippets,
		PayloadProcessor:       cfg.PayloadProcessor,
		EndpointSliceOwnership: endpointSliceOwnership,
		SecretReferenceable:    secretFilter.referenceFilter(),
	})

	statusUpdater := status.NewUpdater(
		ctx,
		mgr.GetClient(),
	)

	groupStatusUpdater := status.NewLeaderAwareGroupUpdater(statusUpdater)
	deployCtxCollector := licensing.NewDeploymentContextCollector(licensing.DeploymentContextCollectorConfig{
		K8sClientReader: mgr.GetAPIReader(),
		PodUID:          cfg.GatewayPodConfig.UID,
	})

	statusQueue := status.NewQueue()
	configRetry := newConfigRetryScheduler(ctx, eventCh)

	nginxUpdater, err := createAgentServices(cfg, mgr, statusQueue, configRetry)
	if err != nil {
		return err
	}

	nginxProvisioner, err := createAndRegisterProvisioner(ctx, cfg, mgr, nginxUpdater, statusQueue, recorder, secretFilter)
	if err != nil {
		return err
	}

	wafPollerManager = createWAFPollerManager(ctx, cfg, wafFetcher, nginxUpdater, statusQueue, eventCh)

	zoneSizeTicker := newZoneSizeTicker(
		nginxUpdater.NginxDeployments,
		eventCh,
		cfg.RuntimeLogger.Logger.WithName("zoneSizeTicker"),
	)
	if err = mgr.Add(&runnables.LeaderOrNonLeader{Runnable: zoneSizeTicker}); err != nil {
		return fmt.Errorf("cannot register zone size ticker: %w", err)
	}

	eventHandler := newEventHandlerImpl(eventHandlerConfig{
		ctx:              ctx,
		nginxUpdater:     nginxUpdater,
		nginxProvisioner: nginxProvisioner,
		metricsCollector: createMetricsCollector(cfg),
		statusUpdater:    groupStatusUpdater,
		processor:        processor,
		serviceResolver:  resolver.NewServiceResolverImpl(mgr.GetClient(), endpointSliceOwnership),
		generator: ngxcfg.NewGeneratorImpl(
			cfg.Plus,
			cfg.GatewayPodConfig.Version,
			&cfg.UsageReportConfig,
			&config.EndpointPickerConfig{
				DisableTLS:    cfg.EndpointPickerDisableTLS,
				SkipVerify:    cfg.EndpointPickerTLSSkipVerify,
				ResponsePhase: cfg.EPPResponsePhase,
				ClusterDomain: cfg.ClusterDomain,
			},
		),
		k8sClient:    mgr.GetClient(),
		secretFilter: secretFilter,
		runtimeLogger: config.RuntimeLogger{
			Logger: cfg.RuntimeLogger.Logger.WithName("eventHandler"),
			Flush:  cfg.RuntimeLogger.Flush,
		},
		logLevelSetter:          logLevelSetter,
		eventRecorder:           recorder,
		deployCtxCollector:      deployCtxCollector,
		graphBuiltHealthChecker: healthChecker,
		gatewayPodConfig:        cfg.GatewayPodConfig,
		controlConfigNSName:     controlConfigNSName,
		gatewayCtlrName:         cfg.GatewayCtlrName,
		gatewayInstanceName:     cfg.GatewayPodConfig.InstanceName,
		gatewayClassName:        cfg.GatewayClassName,
		plus:                    cfg.Plus,
		clusterIPFamily:         nginxProvisioner.ClusterIPFamily(),
		statusQueue:             statusQueue,
		nginxDeployments:        nginxUpdater.NginxDeployments,
		wafPollerManager:        wafPollerManager,
		configRetry:             configRetry,
		inferenceExtension:      cfg.InferenceExtension,
		plmEnabled:              cfg.PLMStorageConfig != nil,
	})

	objects, objectLists := prepareFirstEventBatchPreparerArgs(cfg, discoveredCRDs)

	firstBatchPreparer := events.NewFirstEventBatchPreparerImpl(mgr.GetCache(), objects, objectLists)
	eventLoop := events.NewEventLoop(
		eventCh,
		config.RuntimeLogger{Logger: cfg.RuntimeLogger.Logger.WithName("eventLoop"), Flush: cfg.RuntimeLogger.Flush},
		eventHandler,
		firstBatchPreparer,
	)

	if err = mgr.Add(&runnables.LeaderOrNonLeader{Runnable: eventLoop}); err != nil {
		return fmt.Errorf("cannot register event loop: %w", err)
	}

	if err = mgr.Add(runnables.NewCallFunctionsAfterBecameLeader([]func(context.Context){
		func(ctx context.Context) {
			groupStatusUpdater.Enable(ctx, cfg.RuntimeLogger.Logger.WithName("statusUpdater"))
		},
		nginxProvisioner.Enable,
		eventHandler.enable,
	})); err != nil {
		return fmt.Errorf("cannot register functions that get called after Pod becomes leader: %w", err)
	}

	if err = registerTelemetry(cfg, mgr, processor, eventHandler, healthChecker); err != nil {
		return err
	}

	cfg.RuntimeLogger.Logger.Info("Starting manager")
	go func() {
		<-ctx.Done()
		cfg.RuntimeLogger.Logger.Info("Shutting down manager")
	}()

	return mgr.Start(ctx)
}

// createMetricsCollector creates a handler metrics collector and registers it with the Prometheus registry if enabled.
func createMetricsCollector(cfg config.Config) handlerMetricsCollector {
	if !cfg.MetricsConfig.Enabled {
		return collectors.NewControllerNoopCollector()
	}

	constLabels := map[string]string{"class": cfg.GatewayClassName}

	handlerCollector := collectors.NewControllerCollector(constLabels)
	metrics.Registry.MustRegister(handlerCollector)

	return handlerCollector
}

// createAgentServices creates the NGINX agent updater and gRPC server, and registers the server with the manager.
func createAgentServices(
	cfg config.Config,
	mgr manager.Manager,
	statusQueue *status.Queue,
	configRetry agent.ConfigRetryScheduler,
) (*agent.NginxUpdaterImpl, error) {
	resetConnChan := make(chan struct{})
	nginxUpdater := agent.NewNginxUpdater(
		cfg.RuntimeLogger.Logger.WithName("nginxUpdater"),
		mgr.GetAPIReader(),
		statusQueue,
		configRetry,
		resetConnChan,
		cfg.Plus,
	)

	tokenAudience := fmt.Sprintf(
		"%s.%s.svc",
		cfg.GatewayPodConfig.ServiceName,
		cfg.GatewayPodConfig.Namespace,
	)

	grpcServer := agentgrpc.NewServer(
		config.RuntimeLogger{Logger: cfg.RuntimeLogger.Logger.WithName("agentGRPCServer"), Flush: cfg.RuntimeLogger.Flush},
		grpcServerPort,
		[]func(*grpc.Server){
			nginxUpdater.CommandService.Register,
			nginxUpdater.FileService.Register,
		},
		mgr.GetClient(),
		tokenAudience,
		resetConnChan,
	)

	if err := mgr.Add(&runnables.LeaderOrNonLeader{Runnable: grpcServer}); err != nil {
		return nil, fmt.Errorf("cannot register grpc server: %w", err)
	}

	return nginxUpdater, nil
}

// createAndRegisterProvisioner creates the NGINX provisioner and registers its event loop with the manager.
func createAndRegisterProvisioner(
	ctx context.Context,
	cfg config.Config,
	mgr manager.Manager,
	nginxUpdater *agent.NginxUpdaterImpl,
	statusQueue *status.Queue,
	recorder k8sEvents.EventRecorder,
	secretFilter *secretLabelFilter,
) (*provisioner.NginxProvisioner, error) {
	serverTLSDomain := cfg.ServerTLSDomain
	if serverTLSDomain == "" {
		serverTLSDomain = "svc"
	}

	nginxProvisioner, provLoop, err := provisioner.NewNginxProvisioner(
		ctx,
		mgr,
		provisioner.Config{
			DeploymentStore: nginxUpdater.NginxDeployments,
			StatusQueue:     statusQueue,
			RuntimeLogger: config.RuntimeLogger{
				Logger: cfg.RuntimeLogger.Logger.WithName("provisioner"),
				Flush:  cfg.RuntimeLogger.Flush,
			},
			EventRecorder:                       recorder,
			GatewayPodConfig:                    &cfg.GatewayPodConfig,
			GCName:                              cfg.GatewayClassName,
			GatewayCtlrName:                     cfg.GatewayCtlrName,
			AgentTLSSecretName:                  cfg.AgentTLSSecretName,
			NGINXSCCName:                        cfg.NGINXSCCName,
			Plus:                                cfg.Plus,
			NginxDockerSecretNames:              cfg.NginxDockerSecretNames,
			PlusUsageConfig:                     &cfg.UsageReportConfig,
			NginxOneConsoleTelemetryConfig:      cfg.NginxOneConsoleTelemetryConfig,
			NginxInstanceManagerTelemetryConfig: cfg.NginxInstanceManagerTelemetryConfig,
			PayloadProcessor:                    cfg.PayloadProcessor,
			InferenceExtension:                  cfg.InferenceExtension,
			ServerTLSDomain:                     serverTLSDomain,
			ExternalLoadBalancer:                cfg.ExternalLoadBalancer,
			SecretLabels:                        secretFilter.derivedSecretLabels(),
			SecretSelector:                      secretFilter.secretSelector(),
		},
	)
	if err != nil {
		return nil, fmt.Errorf("error building provisioner: %w", err)
	}

	if err := mgr.Add(&runnables.LeaderOrNonLeader{Runnable: provLoop}); err != nil {
		return nil, fmt.Errorf("cannot register provisioner event loop: %w", err)
	}

	return nginxProvisioner, nil
}

// createWAFPollerManager creates a WAF polling manager if Plus is enabled.
// Returns nil when Plus is not enabled.
func createWAFPollerManager(
	ctx context.Context,
	cfg config.Config,
	wafFetcher fetch.Fetcher,
	nginxUpdater *agent.NginxUpdaterImpl,
	statusQueue *status.Queue,
	eventCh chan<- any,
) wafpolling.Manager {
	if !cfg.Plus {
		return nil
	}

	return wafpolling.NewManager(wafpolling.ManagerConfig{
		Logger:      cfg.RuntimeLogger.Logger.WithName("wafPollingManager"),
		Fetcher:     wafFetcher,
		Deployments: nginxUpdater.NginxDeployments,
		EventCh:     eventCh,
		Ctx:         ctx,
		StatusCallback: func(targets []types.NamespacedName) {
			for _, nsName := range targets {
				dep := nginxUpdater.NginxDeployments.Get(nsName)
				if dep == nil {
					continue
				}
				statusQueue.Enqueue(&status.QueueObject{
					UpdateType: status.UpdateAll,
					Deployment: status.Deployment{
						NamespacedName: nsName,
						GatewayName:    dep.GetGatewayName(),
					},
				})
			}
		},
	})
}

// registerTelemetry sets up product telemetry if enabled.
func registerTelemetry(
	cfg config.Config,
	mgr manager.Manager,
	processor *state.ChangeProcessorImpl,
	eventHandler *eventHandlerImpl,
	healthChecker *graphBuiltHealthChecker,
) error {
	if !cfg.ProductTelemetryConfig.Enabled {
		return nil
	}

	dataCollector := telemetry.NewDataCollectorImpl(telemetry.DataCollectorConfig{
		K8sClientReader:     mgr.GetAPIReader(),
		GraphGetter:         processor,
		ConfigurationGetter: eventHandler,
		Version:             cfg.GatewayPodConfig.Version,
		PodNSName: types.NamespacedName{
			Namespace: cfg.GatewayPodConfig.Namespace,
			Name:      cfg.GatewayPodConfig.Name,
		},
		ImageSource:               cfg.ImageSource,
		Flags:                     cfg.Flags,
		NginxOneConsoleConnection: cfg.NginxOneConsoleTelemetryConfig.DataplaneKeySecretName != "",
	})

	job, err := createTelemetryJob(cfg, dataCollector, healthChecker.getReadyCh())
	if err != nil {
		return fmt.Errorf("cannot create telemetry job: %w", err)
	}

	if err = mgr.Add(job); err != nil {
		return fmt.Errorf("cannot register telemetry job: %w", err)
	}

	return nil
}

func createPolicyManager(
	mustExtractGVK kinds.MustExtractGVK,
	validator validation.GenericValidator,
	cfg config.Config,
) *policies.CompositeValidator {
	cfgs := []policies.ManagerConfig{
		{
			GVK:       mustExtractGVK(&ngfAPIv1alpha1.ClientSettingsPolicy{}),
			Validator: clientsettings.NewValidator(validator),
		},
		{
			GVK:       mustExtractGVK(&ngfAPIv1alpha2.ObservabilityPolicy{}),
			Validator: observability.NewValidator(validator),
		},
		{
			GVK:       mustExtractGVK(&ngfAPIv1alpha1.ProxySettingsPolicy{}),
			Validator: proxysettings.NewValidator(validator, cfg.Plus),
		},
		{
			GVK:       mustExtractGVK(&ngfAPIv1alpha1.UpstreamSettingsPolicy{}),
			Validator: upstreamsettings.NewValidator(validator, cfg.Plus),
		},
		{
			GVK:       mustExtractGVK(&ngfAPIv1alpha1.AccessPolicy{}),
			Validator: accesspolicy.NewValidator(validator),
		},
		{
			GVK:       mustExtractGVK(&ngfAPIv1alpha1.RateLimitPolicy{}),
			Validator: ratelimit.NewValidator(validator),
		},
		{
			GVK:       mustExtractGVK(&ngfAPIv1alpha1.WAFPolicy{}),
			Validator: waf.NewValidator(validator),
		},
	}

	if cfg.Snippets {
		cfgs = append(cfgs, policies.ManagerConfig{
			GVK:       mustExtractGVK(&ngfAPIv1alpha1.SnippetsPolicy{}),
			Validator: snippetspolicy.NewValidator(),
		})
	}

	if cfg.PayloadProcessor {
		cfgs = append(cfgs, policies.ManagerConfig{
			GVK:       mustExtractGVK(&ngfAPIv1alpha1.PayloadProcessor{}),
			Validator: payloadprocessor.NewValidator(validator),
		})
	}

	return policies.NewManager(mustExtractGVK, cfgs...)
}

func createManager(cfg config.Config, healthChecker *graphBuiltHealthChecker) (manager.Manager, error) {
	cacheOpts, err := buildManagerCache(cfg)
	if err != nil {
		return nil, err
	}

	options := manager.Options{
		Scheme:  scheme,
		Logger:  cfg.RuntimeLogger.Logger.V(1),
		Metrics: getMetricsOptions(cfg.MetricsConfig),
		// Note: when the leadership is lost, the manager will return an error in the Start() method.
		// However, it will not wait for any Runnable it starts to finish, meaning any in-progress operations
		// might get terminated half-way.
		LeaderElection:          cfg.LeaderElection.Enabled,
		LeaderElectionNamespace: cfg.GatewayPodConfig.Namespace,
		LeaderElectionID:        cfg.LeaderElection.LockName,
		// We're not enabling LeaderElectionReleaseOnCancel because when the Manager stops gracefully, it waits
		// for all started Runnables (including Leader-only ones) to finish. Otherwise, the new leader might start
		// running Leader-only Runnables before the old leader has finished running them.
		// See the doc comment for the LeaderElectionReleaseOnCancel for more details.
		LeaderElectionReleaseOnCancel: false,
		LeaseDuration:                 leaderElectionDurationPtr(cfg.LeaderElection.LeaseDuration),
		RenewDeadline:                 leaderElectionDurationPtr(cfg.LeaderElection.RenewDeadline),
		RetryPeriod:                   leaderElectionDurationPtr(cfg.LeaderElection.RetryPeriod),
		Controller: ctrlcfg.Controller{
			// All of our controllers still need to work in case of non-leader pods
			NeedLeaderElection: helpers.GetPointer(false),
		},
		Cache: cacheOpts,
	}

	if cfg.HealthConfig.Enabled {
		options.HealthProbeBindAddress = fmt.Sprintf(":%d", cfg.HealthConfig.Port)
	}

	clusterCfg, err := ctlr.GetConfig()
	if err != nil {
		return nil, fmt.Errorf("failed to get cluster config: %w", err)
	}

	mgr, err := manager.New(clusterCfg, options)
	if err != nil {
		return nil, err
	}

	if cfg.HealthConfig.Enabled {
		if err := mgr.AddReadyzCheck("readyz", healthChecker.readyCheck); err != nil {
			return nil, fmt.Errorf("error adding ready check: %w", err)
		}
	}

	// Add an indexer to get pods by their IP address. This is used when validating that an agent
	// connection is coming from the right place.
	var podIPIndexFunc client.IndexerFunc = index.PodIPIndexFunc
	if err := controller.AddIndex(
		context.Background(),
		mgr.GetFieldIndexer(),
		&apiv1.Pod{},
		"status.podIP",
		podIPIndexFunc,
	); err != nil {
		return nil, fmt.Errorf("error adding pod IP indexer: %w", err)
	}

	return mgr, nil
}

// buildManagerCache builds the cache options for the manager.
// It ensures that we only cache things that we care about. It strips ManagedFields
// from all resources (we don't use them) and adds additional transforms for specific resources
// (GatewayClass, Secret, ConfigMap).
func buildManagerCache(cfg config.Config) (cache.Options, error) {
	var cacheOpts cache.Options
	if len(cfg.WatchNamespaces) > 0 {
		if !slices.Contains(cfg.WatchNamespaces, cfg.GatewayPodConfig.Namespace) {
			cfg.WatchNamespaces = append(cfg.WatchNamespaces, cfg.GatewayPodConfig.Namespace)
		}
		namespaces := make(map[string]cache.Config)
		for _, ns := range cfg.WatchNamespaces {
			namespaces[ns] = cache.Config{}
		}
		cacheOpts.DefaultNamespaces = namespaces
	}

	cacheOpts.DefaultTransform = cache.TransformStripManagedFields()

	// NGF's own Secrets live in the NGF namespace and must remain cached unlabeled so the
	// provisioner can copy them. secretLabelFilter keeps them out of Gateway configuration.
	ngfNSSecretCacheCfg := cache.Config{}
	if cfg.SecretLabelSelector != "" {
		ngfNSSecretCacheCfg = cache.Config{LabelSelector: labels.Everything()}
	}

	secretByObject := cache.ByObject{
		Transform: ctlrCache.TransformSecret(),
	}
	if cfg.SecretLabelSelector != "" {
		selector, err := labels.Parse(cfg.SecretLabelSelector)
		if err != nil {
			return cache.Options{}, fmt.Errorf("invalid secret label selector %q: %w", cfg.SecretLabelSelector, err)
		}
		secretByObject.Label = selector

		// An empty key is cache.AllNamespaces, which would turn the Secret watch cluster-wide again.
		secretNamespaces := map[string]cache.Config{}
		if cfg.GatewayPodConfig.Namespace != "" {
			secretNamespaces[cfg.GatewayPodConfig.Namespace] = ngfNSSecretCacheCfg
		}
		if len(cfg.WatchNamespaces) == 0 {
			secretNamespaces[cache.AllNamespaces] = cache.Config{}
		} else {
			for _, ns := range cfg.WatchNamespaces {
				if ns != cfg.GatewayPodConfig.Namespace {
					secretNamespaces[ns] = cache.Config{}
				}
			}
		}
		secretByObject.Namespaces = secretNamespaces
	}
	// Setting Namespaces on the Secret ByObject overrides DefaultNamespaces for Secrets only, so the
	// Secret informer issues namespaced List/Watch requests while every other type keeps its scope.
	// This lets the control plane run without cluster-wide read access to Secrets.
	if len(cfg.SecretNamespaces) > 0 {
		secretNamespaces := make(map[string]cache.Config, len(cfg.SecretNamespaces)+1)
		for _, ns := range cfg.SecretNamespaces {
			secretNamespaces[ns] = cache.Config{}
		}
		// The agent and server TLS Secrets live in the controller's namespace. Guard against an empty
		// value: an empty key is cache.AllNamespaces and would silently restore a cluster-wide watch.
		if cfg.GatewayPodConfig.Namespace != "" {
			secretNamespaces[cfg.GatewayPodConfig.Namespace] = ngfNSSecretCacheCfg
		}
		secretByObject.Namespaces = secretNamespaces
	}

	cacheOpts.ByObject = map[client.Object]cache.ByObject{
		&gatewayv1.GatewayClass{}: {
			Transform: ctlrCache.TransformGatewayClass(cfg.GatewayCtlrName),
		},
		&apiv1.Secret{}: secretByObject,
		&apiv1.ConfigMap{}: {
			Transform: ctlrCache.TransformConfigMap(),
		},
	}

	return cacheOpts, nil
}

// ctlrCfg contains the configuration for a controller.
type ctlrCfg struct {
	objectType      ngftypes.ObjectType
	crdGVK          *schema.GroupVersionKind
	name            string
	options         []controller.Option
	requireCRDCheck bool
}

// configProvider provides access to the Kubernetes REST config.
type configProvider interface {
	GetConfig() *rest.Config
}

// filterControllersByCRDExistence filters the controller list to only include controllers
// whose CRDs exist in the cluster (for controllers that require CRD checking).
// Returns the filtered controller list and a map of discovered CRDs.
func filterControllersByCRDExistence(
	cfgProvider configProvider,
	controllers []ctlrCfg,
	checker crd.Checker,
) ([]ctlrCfg, map[string]bool, error) {
	// Collect GVKs that need checking
	var gvksToCheck []schema.GroupVersionKind

	for i := range controllers {
		if controllers[i].requireCRDCheck {
			var gvk schema.GroupVersionKind
			if controllers[i].crdGVK != nil {
				gvk = *controllers[i].crdGVK
			} else {
				// Fall back to object's GVK if no override specified
				gvk = controllers[i].objectType.GetObjectKind().GroupVersionKind()
			}
			gvksToCheck = append(gvksToCheck, gvk)
		}
	}

	// If no CRD checks needed, return original list
	if len(gvksToCheck) == 0 {
		return controllers, map[string]bool{}, nil
	}

	// Batch check CRD existence
	crdResults, err := checker.CheckCRDsExist(cfgProvider.GetConfig(), gvksToCheck)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to check CRD existence: %w", err)
	}

	// Build discovered CRDs map for logging
	discoveredCRDs := make(map[string]bool)
	for gvk, exists := range crdResults {
		discoveredCRDs[gvk.Kind] = exists
	}

	// Filter controllers - only include if CRD exists (or doesn't require check)
	var filtered []ctlrCfg
	for _, ctrl := range controllers {
		if !ctrl.requireCRDCheck {
			// Always include controllers that don't require CRD checking
			filtered = append(filtered, ctrl)
			continue
		}

		var gvk schema.GroupVersionKind
		if ctrl.crdGVK != nil {
			gvk = *ctrl.crdGVK
		} else {
			gvk = ctrl.objectType.GetObjectKind().GroupVersionKind()
		}

		if exists, found := crdResults[gvk]; found && exists {
			// CRD exists, include this controller
			filtered = append(filtered, ctrl)
		}
		// If CRD doesn't exist, skip this controller (don't add to filtered list)
	}

	return filtered, discoveredCRDs, nil
}

// featureFlagControllerCfgs returns controller configs that are gated behind feature flags.
func featureFlagControllerCfgs(cfg config.Config) []ctlrCfg {
	var cfgs []ctlrCfg

	// APPolicy/APLogConf - register only when PLM storage is configured. These resources are
	// reconciled exclusively to support PLM-sourced WAF policies, and their RBAC in the Helm
	// chart is gated on the same condition, so registering them unconditionally would cause
	// the controller to fail to list/watch them on clusters with App Protect CRDs installed
	// but no PLM configuration.
	if cfg.PLMStorageConfig != nil {
		cfgs = append(cfgs,
			ctlrCfg{
				objectType: kinds.NewAPPolicyObject(),
				options: []controller.Option{
					controller.WithK8sPredicate(predicate.PLMStatusChangedPredicate{}),
				},
				requireCRDCheck: true,
				crdGVK: &schema.GroupVersionKind{
					Group:   wafv1.Group,
					Version: wafv1.Version,
					Kind:    kinds.APPolicy,
				},
			},
			ctlrCfg{
				objectType: kinds.NewAPLogConfObject(),
				options: []controller.Option{
					controller.WithK8sPredicate(predicate.PLMStatusChangedPredicate{}),
				},
				requireCRDCheck: true,
				crdGVK: &schema.GroupVersionKind{
					Group:   wafv1.Group,
					Version: wafv1.Version,
					Kind:    kinds.APLogConf,
				},
			},
		)
	}

	if cfg.InferenceExtension {
		cfgs = append(cfgs,
			ctlrCfg{
				objectType: &inference.InferencePool{},
				options: []controller.Option{
					controller.WithK8sPredicate(k8spredicate.GenerationChangedPredicate{}),
				},
				// Skip CRD check for InferenceExtension as it uses a non-standard API group (x-k8s.io)
				// that may not be properly discoverable via the standard API discovery mechanism.
				// The InferenceExtension flag itself controls whether this controller is enabled.
				requireCRDCheck: false,
			},
		)
	}

	if cfg.SnippetsFilters || cfg.Snippets {
		cfgs = append(cfgs,
			ctlrCfg{
				objectType: &ngfAPIv1alpha1.SnippetsFilter{},
				options: []controller.Option{
					controller.WithK8sPredicate(k8spredicate.GenerationChangedPredicate{}),
				},
			},
		)
	}

	if cfg.ExternalLoadBalancer {
		cfgs = append(cfgs,
			ctlrCfg{
				objectType: &ngfAPIv1alpha1.ExternalLoadBalancer{},
				options: []controller.Option{
					controller.WithK8sPredicate(k8spredicate.GenerationChangedPredicate{}),
				},
			},
		)
	}

	if cfg.Snippets {
		cfgs = append(cfgs,
			ctlrCfg{
				objectType: &ngfAPIv1alpha1.SnippetsPolicy{},
				options: []controller.Option{
					controller.WithK8sPredicate(k8spredicate.GenerationChangedPredicate{}),
				},
			},
		)
	}

	if cfg.PayloadProcessor {
		cfgs = append(cfgs,
			ctlrCfg{
				objectType: &ngfAPIv1alpha1.PayloadProcessor{},
				options: []controller.Option{
					controller.WithK8sPredicate(k8spredicate.GenerationChangedPredicate{}),
				},
			},
		)
	}

	return cfgs
}

func registerControllers(
	ctx context.Context,
	cfg config.Config,
	mgr manager.Manager,
	recorder k8sEvents.EventRecorder,
	logLevelSetter logLevelSetter,
	eventCh chan any,
	controlConfigNSName types.NamespacedName,
	secretFilter *secretLabelFilter,
) (map[string]bool, error) {
	crdWithGVK := apiext.CustomResourceDefinition{}
	crdWithGVK.SetGroupVersionKind(
		schema.GroupVersionKind{Group: apiext.GroupName, Version: "v1", Kind: "CustomResourceDefinition"},
	)

	// Note: for any new object type or a change to the existing one,
	// make sure to also update prepareFirstEventBatchPreparerArgs()
	controllerRegCfgs := []ctlrCfg{
		{
			objectType: &gatewayv1.GatewayClass{},
			options: []controller.Option{
				controller.WithK8sPredicate(
					k8spredicate.And(
						k8spredicate.GenerationChangedPredicate{},
						predicate.GatewayClassPredicate{ControllerName: cfg.GatewayCtlrName},
					),
				),
			},
		},
		{
			objectType: &gatewayv1.Gateway{},
			options: func() []controller.Option {
				options := []controller.Option{
					controller.WithK8sPredicate(k8spredicate.GenerationChangedPredicate{}),
				}
				return options
			}(),
		},
		{
			objectType: &gatewayv1.HTTPRoute{},
			options: []controller.Option{
				controller.WithK8sPredicate(k8spredicate.GenerationChangedPredicate{}),
			},
		},
		{
			objectType: &apiv1.ConfigMap{},
		},
		{
			objectType: &apiv1.Service{},
			name:       "user-service", // unique controller names are needed and we have multiple Service ctlrs
			options: []controller.Option{
				controller.WithK8sPredicate(predicate.ServiceChangedPredicate{}),
			},
		},
		{
			objectType: &apiv1.Secret{},
			options: []controller.Option{
				controller.WithK8sPredicate(
					k8spredicate.And(
						k8spredicate.ResourceVersionChangedPredicate{},
						secretFilter.predicate(),
					),
				),
			},
		},
		{
			objectType: &discoveryV1.EndpointSlice{},
			options: []controller.Option{
				controller.WithK8sPredicate(k8spredicate.GenerationChangedPredicate{}),
				controller.WithFieldIndices(index.CreateEndpointSliceFieldIndices()),
			},
		},
		{
			objectType: &apiv1.Namespace{},
			options: []controller.Option{
				controller.WithK8sPredicate(k8spredicate.LabelChangedPredicate{}),
			},
		},
		{
			objectType: &gatewayv1.ReferenceGrant{},
			options: []controller.Option{
				controller.WithK8sPredicate(k8spredicate.GenerationChangedPredicate{}),
			},
			requireCRDCheck: true,
			crdGVK: &schema.GroupVersionKind{
				Group:   gatewayv1.GroupName,
				Version: "v1",
				Kind:    kinds.ReferenceGrant,
			},
		},
		{
			objectType: &certificatesv1.ClusterTrustBundle{},
			options: []controller.Option{
				// ClusterTrustBundle has no status subresource, so metadata.generation is not guaranteed to
				// change on spec updates; use ResourceVersion to catch spec.trustBundle rotations.
				controller.WithK8sPredicate(k8spredicate.ResourceVersionChangedPredicate{}),
			},
			requireCRDCheck: true,
			crdGVK: &schema.GroupVersionKind{
				Group:   certificatesv1.GroupName,
				Version: "v1",
				Kind:    kinds.ClusterTrustBundle,
			},
		},
		{
			objectType: &crdWithGVK,
			options: []controller.Option{
				controller.WithOnlyMetadata(),
				controller.WithK8sPredicate(
					predicate.AnnotationPredicate{Annotation: consts.BundleVersionAnnotation},
				),
			},
		},
		{
			objectType: &ngfAPIv1alpha2.NginxProxy{},
			options: []controller.Option{
				controller.WithK8sPredicate(k8spredicate.GenerationChangedPredicate{}),
			},
		},
		{
			objectType: &gatewayv1.GRPCRoute{},
			options: []controller.Option{
				controller.WithK8sPredicate(k8spredicate.GenerationChangedPredicate{}),
			},
		},
		{
			objectType: &gatewayv1.TCPRoute{},
			options: []controller.Option{
				controller.WithK8sPredicate(k8spredicate.GenerationChangedPredicate{}),
			},
			requireCRDCheck: true,
			crdGVK: &schema.GroupVersionKind{
				Group:   gatewayv1.GroupName,
				Version: "v1",
				Kind:    kinds.TCPRoute,
			},
		},
		{
			objectType: &gatewayv1.UDPRoute{},
			options: []controller.Option{
				controller.WithK8sPredicate(k8spredicate.GenerationChangedPredicate{}),
			},
			requireCRDCheck: true,
			crdGVK: &schema.GroupVersionKind{
				Group:   gatewayv1.GroupName,
				Version: "v1",
				Kind:    kinds.UDPRoute,
			},
		},
		{
			objectType: &gatewayv1.BackendTLSPolicy{},
			options: []controller.Option{
				controller.WithK8sPredicate(k8spredicate.GenerationChangedPredicate{}),
			},
			requireCRDCheck: true,
			crdGVK: &schema.GroupVersionKind{
				Group:   gatewayv1.GroupName,
				Version: "v1",
				Kind:    kinds.BackendTLSPolicy,
			},
		},
		{
			objectType: &gatewayv1.TLSRoute{},
			options: []controller.Option{
				controller.WithK8sPredicate(k8spredicate.GenerationChangedPredicate{}),
			},
			requireCRDCheck: true,
			crdGVK: &schema.GroupVersionKind{
				Group:   gatewayv1.GroupName,
				Version: "v1",
				Kind:    kinds.TLSRoute,
			},
		},
		{
			objectType: &gatewayv1.ListenerSet{},
			options: []controller.Option{
				controller.WithK8sPredicate(k8spredicate.GenerationChangedPredicate{}),
			},
			requireCRDCheck: true,
			crdGVK: &schema.GroupVersionKind{
				Group:   gatewayv1.GroupName,
				Version: "v1",
				Kind:    kinds.ListenerSet,
			},
		},
		{
			objectType: &ngfAPIv1alpha1.ClientSettingsPolicy{},
			options: []controller.Option{
				controller.WithK8sPredicate(k8spredicate.GenerationChangedPredicate{}),
			},
		},
		{
			objectType: &ngfAPIv1alpha2.ObservabilityPolicy{},
			options: []controller.Option{
				controller.WithK8sPredicate(k8spredicate.GenerationChangedPredicate{}),
			},
		},
		{
			objectType: &ngfAPIv1alpha1.ProxySettingsPolicy{},
			options: []controller.Option{
				controller.WithK8sPredicate(k8spredicate.GenerationChangedPredicate{}),
			},
		},
		{
			objectType: &ngfAPIv1alpha1.UpstreamSettingsPolicy{},
			options: []controller.Option{
				controller.WithK8sPredicate(k8spredicate.GenerationChangedPredicate{}),
			},
		},
		{
			objectType: &ngfAPIv1alpha1.AuthenticationFilter{},
			options: []controller.Option{
				controller.WithK8sPredicate(k8spredicate.GenerationChangedPredicate{}),
			},
		},
		{
			objectType: &ngfAPIv1alpha1.MCPRoute{},
			options: []controller.Option{
				controller.WithK8sPredicate(k8spredicate.GenerationChangedPredicate{}),
			},
		},
		{
			objectType: &ngfAPIv1alpha1.AccessPolicy{},
			options: []controller.Option{
				controller.WithK8sPredicate(k8spredicate.GenerationChangedPredicate{}),
			},
		},
		{
			objectType: &ngfAPIv1alpha1.RateLimitPolicy{},
			options: []controller.Option{
				controller.WithK8sPredicate(k8spredicate.GenerationChangedPredicate{}),
			},
		},
		{
			objectType: &ngfAPIv1alpha1.WAFPolicy{},
			options: []controller.Option{
				controller.WithK8sPredicate(k8spredicate.GenerationChangedPredicate{}),
			},
		},
	}

	controllerRegCfgs = append(controllerRegCfgs, featureFlagControllerCfgs(cfg)...)

	if cfg.ConfigName != "" {
		controllerRegCfgs = append(controllerRegCfgs,
			ctlrCfg{
				objectType: &ngfAPIv1alpha1.NginxGateway{},
				options: []controller.Option{
					controller.WithNamespacedNameFilter(filter.CreateSingleResourceFilter(controlConfigNSName)),
					controller.WithK8sPredicate(k8spredicate.GenerationChangedPredicate{}),
				},
			})
		if err := setInitialConfig(
			mgr.GetAPIReader(),
			cfg.RuntimeLogger.Logger,
			recorder,
			logLevelSetter,
			controlConfigNSName,
		); err != nil {
			return nil, fmt.Errorf("error setting initial control plane configuration: %w", err)
		}
	}

	// Filter controllers based on CRD existence
	crdChecker := &crd.CheckerImpl{}
	controllerRegCfgs, discoveredCRDs, err := filterControllersByCRDExistence(
		mgr,
		controllerRegCfgs,
		crdChecker,
	)
	if err != nil {
		return nil, fmt.Errorf("error filtering controllers by CRD existence: %w", err)
	}

	// If v1 ReferenceGrant CRD was not found, fall back to v1beta1.
	// We can't skip ReferenceGrant entirely (unlike other optional CRDs) because it's required
	// for cross-namespace reference validation.
	if !discoveredCRDs[kinds.ReferenceGrant] {
		cfg.RuntimeLogger.Logger.Info("ReferenceGrant v1 CRD not found, falling back to v1beta1")
		controllerRegCfgs = append(controllerRegCfgs, ctlrCfg{
			objectType: &gatewayv1beta1.ReferenceGrant{},
			options: []controller.Option{
				controller.WithK8sPredicate(k8spredicate.GenerationChangedPredicate{}),
			},
		})
	}

	// Log discovered CRDs
	for kind, exists := range discoveredCRDs {
		if exists {
			cfg.RuntimeLogger.Logger.V(1).Info("CRD detected, enabling controller", "kind", kind)
		} else {
			cfg.RuntimeLogger.Logger.Info("CRD not found, controller disabled", "kind", kind)
		}
	}

	for _, regCfg := range controllerRegCfgs {
		name := regCfg.objectType.GetObjectKind().GroupVersionKind().Kind
		if regCfg.name != "" {
			name = regCfg.name
		}

		if err := controller.Register(
			ctx,
			regCfg.objectType,
			name,
			mgr,
			eventCh,
			regCfg.options...,
		); err != nil {
			return nil, fmt.Errorf("cannot register controller for %T: %w", regCfg.objectType, err)
		}
	}
	return discoveredCRDs, nil
}

func createPlusSecretMetadata(
	cfg config.Config,
	reader client.Reader,
) (map[types.NamespacedName][]graph.PlusSecretFile, error) {
	plusSecrets := make(map[types.NamespacedName][]graph.PlusSecretFile)
	if cfg.Plus {
		jwtSecretName := types.NamespacedName{
			Namespace: cfg.GatewayPodConfig.Namespace,
			Name:      cfg.UsageReportConfig.SecretName,
		}

		if err := validateSecret(reader, jwtSecretName, secrets.LicenseJWTKey); err != nil {
			return nil, err
		}

		jwtSecretCfg := graph.PlusSecretFile{
			FieldName: secrets.LicenseJWTKey,
			Type:      graph.PlusReportJWTToken,
		}

		plusSecrets[jwtSecretName] = []graph.PlusSecretFile{jwtSecretCfg}

		if cfg.UsageReportConfig.CASecretName != "" {
			caSecretName := types.NamespacedName{
				Namespace: cfg.GatewayPodConfig.Namespace,
				Name:      cfg.UsageReportConfig.CASecretName,
			}

			if err := validateSecret(reader, caSecretName, secrets.CAKey); err != nil {
				return nil, err
			}

			caSecretCfg := graph.PlusSecretFile{
				FieldName: secrets.CAKey,
				Type:      graph.PlusReportCACertificate,
			}

			plusSecrets[caSecretName] = []graph.PlusSecretFile{caSecretCfg}
		}

		if cfg.UsageReportConfig.ClientSSLSecretName != "" {
			clientSSLSecretName := types.NamespacedName{
				Namespace: cfg.GatewayPodConfig.Namespace,
				Name:      cfg.UsageReportConfig.ClientSSLSecretName,
			}

			if err := validateSecret(
				reader,
				clientSSLSecretName,
				secrets.TLSCertKey,
				secrets.TLSKeyKey,
			); err != nil {
				return nil, err
			}

			clientSSLCertCfg := graph.PlusSecretFile{
				FieldName: secrets.TLSCertKey,
				Type:      graph.PlusReportClientSSLCertificate,
			}

			clientSSLKeyCfg := graph.PlusSecretFile{
				FieldName: secrets.TLSKeyKey,
				Type:      graph.PlusReportClientSSLKey,
			}

			plusSecrets[clientSSLSecretName] = []graph.PlusSecretFile{clientSSLCertCfg, clientSSLKeyCfg}
		}

		if cfg.UsageReportConfig.ProxyCredentialsSecretName != "" {
			proxyCredsSecretName := types.NamespacedName{
				Namespace: cfg.GatewayPodConfig.Namespace,
				Name:      cfg.UsageReportConfig.ProxyCredentialsSecretName,
			}

			if err := validateSecret(
				reader,
				proxyCredsSecretName,
				secrets.ProxyUsernameKey,
				secrets.ProxyPasswordKey,
			); err != nil {
				return nil, err
			}

			plusSecrets[proxyCredsSecretName] = append(plusSecrets[proxyCredsSecretName],
				graph.PlusSecretFile{FieldName: secrets.ProxyUsernameKey, Type: graph.PlusReportProxyUsername},
				graph.PlusSecretFile{FieldName: secrets.ProxyPasswordKey, Type: graph.PlusReportProxyPassword},
			)
		}
	}

	return plusSecrets, nil
}

func validateSecret(reader client.Reader, nsName types.NamespacedName, fields ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	secret, err := getSecret(ctx, reader, nsName)
	if err != nil {
		return err
	}

	return validateSecretData(secret, fields...)
}

func getSecret(
	ctx context.Context,
	reader client.Reader,
	nsName types.NamespacedName,
) (*apiv1.Secret, error) {
	var secret apiv1.Secret
	if err := reader.Get(ctx, nsName, &secret); err != nil {
		return nil, fmt.Errorf("error getting %q Secret: %w", nsName.Name, err)
	}

	return &secret, nil
}

func validateSecretData(secret *apiv1.Secret, fields ...string) error {
	for _, field := range fields {
		if _, ok := secret.Data[field]; !ok {
			return fmt.Errorf("secret %q does not have expected field %q", secret.Name, field)
		}
	}

	return nil
}

// createWAFFetcher creates an HTTP fetcher for WAF policy bundles.
func createWAFFetcher(logger logr.Logger) fetch.Fetcher {
	return fetch.NewHTTPFetcher(logger)
}

// createPLMFetcher creates an S3 fetcher for PLM policy bundles and returns the secret names
// that should be tracked for IsReferenced. Returns (nil, nil) if PLM is not configured.
func createPLMFetcher(cfg config.Config) (*s3fetch.Fetcher, map[types.NamespacedName][]graph.PLMRole) {
	if cfg.PLMStorageConfig == nil {
		return nil, nil
	}

	fetcher := s3fetch.NewFetcher(
		cfg.RuntimeLogger.Logger.WithName("plmFetcher"),
		cfg.PLMStorageConfig.URL,
		cfg.PLMStorageConfig.SkipVerify,
	)

	secretNames := buildPLMSecretNames(cfg.PLMStorageConfig, cfg.GatewayPodConfig.Namespace)

	return fetcher, secretNames
}

// buildPLMSecretNames builds a map of NamespacedName→PLMRole for PLM storage secrets.
// Secret names may be in "namespace/name" format for cross-namespace references,
// or plain "name" format which defaults to the provided namespace.
func buildPLMSecretNames(
	plmCfg *config.PLMStorageConfig,
	defaultNamespace string,
) map[types.NamespacedName][]graph.PLMRole {
	if plmCfg == nil {
		return nil
	}

	names := make(map[types.NamespacedName][]graph.PLMRole)

	addSecret := func(value string, role graph.PLMRole) {
		if value != "" {
			ns, name := parsePLMSecretName(value, defaultNamespace)
			nsName := types.NamespacedName{Namespace: ns, Name: name}
			if !slices.Contains(names[nsName], role) {
				names[nsName] = append(names[nsName], role)
			}
		}
	}

	addSecret(plmCfg.CredentialsSecretName, graph.PLMRoleCredentials)
	addSecret(plmCfg.CASecretName, graph.PLMRoleCA)
	addSecret(plmCfg.ClientSSLSecretName, graph.PLMRoleClientSSL)

	return names
}

// parsePLMSecretName splits a "namespace/name" string into its parts.
// If no namespace prefix is present, the provided defaultNamespace is used.
func parsePLMSecretName(value, defaultNamespace string) (namespace, name string) {
	parts := strings.SplitN(value, "/", 2)
	if len(parts) == 2 {
		return parts[0], parts[1]
	}
	return defaultNamespace, value
}

// 10 min jitter is enough per telemetry destination recommendation
// For the default period of 24 hours, jitter will be 10min /(24*60)min  = 0.0069.
const telemetryJitterFactor = 10.0 / (24 * 60) // added jitter is bound by jitterFactor * period

func createTelemetryJob(
	cfg config.Config,
	dataCollector telemetry.DataCollector,
	readyCh <-chan struct{},
) (*runnables.Leader, error) {
	logger := cfg.RuntimeLogger.Logger.WithName("telemetryJob")

	var exporter telemetry.Exporter

	if cfg.ProductTelemetryConfig.Endpoint != "" {
		errorHandler := tel.NewErrorHandler()

		options := []otlptracegrpc.Option{
			otlptracegrpc.WithEndpoint(cfg.ProductTelemetryConfig.Endpoint),
		}
		if cfg.ProductTelemetryConfig.EndpointInsecure {
			options = append(options, otlptracegrpc.WithInsecure())
		}

		var err error
		exporter, err = tel.NewExporter(
			tel.ExporterConfig{
				SpanProvider: tel.CreateOTLPSpanProvider(options...),
			},
			tel.WithGlobalOTelLogger(logger.WithName("otel")),
			tel.WithGlobalOTelErrorHandler(errorHandler),
		)
		if err != nil {
			return nil, fmt.Errorf("cannot create telemetry exporter: %w", err)
		}
	} else {
		exporter = telemetry.NewLoggingExporter(cfg.RuntimeLogger.Logger.WithName("telemetryExporter").V(1 /* debug */))
	}

	return &runnables.Leader{
		Runnable: runnables.NewCronJob(
			runnables.CronJobConfig{
				Worker:       telemetry.CreateTelemetryJobWorker(logger, exporter, dataCollector),
				Logger:       logger,
				Period:       cfg.ProductTelemetryConfig.ReportPeriod,
				JitterFactor: telemetryJitterFactor,
				ReadyCh:      readyCh,
			},
		),
	}, nil
}

// optionalAPIObjectLists returns the object lists for optional APIs that were discovered in the cluster:
// App Protect resources, the built-in ClusterTrustBundle API, and optional Gateway API CRDs.
func optionalAPIObjectLists(discoveredCRDs map[string]bool) []client.ObjectList {
	var lists []client.ObjectList

	if discoveredCRDs[kinds.APPolicy] {
		lists = append(lists, kinds.NewAPPolicyList())
	}
	if discoveredCRDs[kinds.APLogConf] {
		lists = append(lists, kinds.NewAPLogConfList())
	}

	// ReferenceGrant list - use v1 if available, otherwise fall back to v1beta1.
	if discoveredCRDs[kinds.ReferenceGrant] {
		lists = append(lists, &gatewayv1.ReferenceGrantList{})
	} else {
		lists = append(lists, &gatewayv1beta1.ReferenceGrantList{})
	}

	if discoveredCRDs[kinds.BackendTLSPolicy] {
		lists = append(lists, &gatewayv1.BackendTLSPolicyList{})
	}
	if discoveredCRDs[kinds.ListenerSet] {
		lists = append(lists, &gatewayv1.ListenerSetList{})
	}
	if discoveredCRDs[kinds.TLSRoute] {
		lists = append(lists, &gatewayv1.TLSRouteList{})
	}
	if discoveredCRDs[kinds.TCPRoute] {
		lists = append(lists, &gatewayv1.TCPRouteList{})
	}
	if discoveredCRDs[kinds.UDPRoute] {
		lists = append(lists, &gatewayv1.UDPRouteList{})
	}

	if discoveredCRDs[kinds.ClusterTrustBundle] {
		lists = append(lists, &certificatesv1.ClusterTrustBundleList{})
	}

	return lists
}

func prepareFirstEventBatchPreparerArgs(
	cfg config.Config,
	discoveredCRDs map[string]bool,
) ([]client.Object, []client.ObjectList) {
	objects := []client.Object{
		&gatewayv1.GatewayClass{ObjectMeta: metav1.ObjectMeta{Name: cfg.GatewayClassName}},
	}

	partialObjectMetadataList := &metav1.PartialObjectMetadataList{}
	partialObjectMetadataList.SetGroupVersionKind(
		schema.GroupVersionKind{
			Group:   apiext.GroupName,
			Version: "v1",
			Kind:    "CustomResourceDefinition",
		},
	)

	objectLists := []client.ObjectList{
		&apiv1.ServiceList{},
		&apiv1.SecretList{},
		&apiv1.NamespaceList{},
		&discoveryV1.EndpointSliceList{},
		&gatewayv1.HTTPRouteList{},
		&apiv1.ConfigMapList{},
		&ngfAPIv1alpha2.NginxProxyList{},
		&gatewayv1.GRPCRouteList{},
		&ngfAPIv1alpha1.ClientSettingsPolicyList{},
		&ngfAPIv1alpha2.ObservabilityPolicyList{},
		&ngfAPIv1alpha1.ProxySettingsPolicyList{},
		&ngfAPIv1alpha1.UpstreamSettingsPolicyList{},
		&ngfAPIv1alpha1.AuthenticationFilterList{},
		&ngfAPIv1alpha1.MCPRouteList{},
		&ngfAPIv1alpha1.AccessPolicyList{},
		&ngfAPIv1alpha1.RateLimitPolicyList{},
		&ngfAPIv1alpha1.WAFPolicyList{},
		partialObjectMetadataList,
	}

	objectLists = append(objectLists, optionalAPIObjectLists(discoveredCRDs)...)

	if cfg.InferenceExtension {
		objectLists = append(objectLists, &inference.InferencePoolList{})
	}

	if cfg.SnippetsFilters || cfg.Snippets {
		objectLists = append(
			objectLists,
			&ngfAPIv1alpha1.SnippetsFilterList{},
		)
	}

	if cfg.Snippets {
		objectLists = append(
			objectLists,
			&ngfAPIv1alpha1.SnippetsPolicyList{},
		)
	}

	if cfg.ExternalLoadBalancer {
		objectLists = append(
			objectLists,
			&ngfAPIv1alpha1.ExternalLoadBalancerList{},
		)
	}

	if cfg.PayloadProcessor {
		objectLists = append(
			objectLists,
			&ngfAPIv1alpha1.PayloadProcessorList{},
		)
	}

	objectLists = append(objectLists, &gatewayv1.GatewayList{})

	return objects, objectLists
}

func setInitialConfig(
	reader client.Reader,
	logger logr.Logger,
	eventRecorder k8sEvents.EventRecorder,
	logLevelSetter logLevelSetter,
	configName types.NamespacedName,
) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var conf ngfAPIv1alpha1.NginxGateway
	// Polling to wait for CRD to exist if the Deployment is created first.
	if err := wait.PollUntilContextCancel(
		ctx,
		500*time.Millisecond,
		true, /* poll immediately */
		func(ctx context.Context) (bool, error) {
			if err := reader.Get(ctx, configName, &conf); err != nil {
				if !apierrors.IsNotFound(err) {
					return false, err
				}
				return false, nil
			}
			return true, nil
		},
	); err != nil {
		return fmt.Errorf("NginxGateway %s not found: %w", configName, err)
	}

	// status is not updated until the status updater's cache is started and the
	// resource is processed by the controller
	return updateControlPlane(&conf, logger, eventRecorder, configName, logLevelSetter)
}

func getMetricsOptions(cfg config.MetricsConfig) metricsserver.Options {
	metricsOptions := metricsserver.Options{BindAddress: "0"}

	if cfg.Enabled {
		if cfg.Secure {
			metricsOptions.SecureServing = true
		}
		metricsOptions.BindAddress = fmt.Sprintf(":%v", cfg.Port)
	}

	return metricsOptions
}

// leaderElectionDurationPtr returns a pointer to d, or nil if d is zero so that controller-runtime falls back to
// its own default value.
func leaderElectionDurationPtr(d time.Duration) *time.Duration {
	if d == 0 {
		return nil
	}

	return &d
}
