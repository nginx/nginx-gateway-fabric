package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-logr/logr"
	"github.com/go-logr/zapr"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"go.uber.org/zap"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
	k8sConfig "sigs.k8s.io/controller-runtime/pkg/client/config"
	"sigs.k8s.io/controller-runtime/pkg/log"
	ctlrZap "sigs.k8s.io/controller-runtime/pkg/log/zap"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/config"
	ngxConfig "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/file"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
)

type loggerBootstrap struct {
	atomicLevel zap.AtomicLevel
	flush       func()
	rawLogger   *zap.Logger
	logger      logr.Logger
}

func newLoggerBootstrap(opts ...ctlrZap.Opts) loggerBootstrap {
	atom := zap.NewAtomicLevel()
	rawLogger := ctlrZap.NewRaw(append(opts, ctlrZap.Level(atom))...)
	logger := zapr.NewLogger(rawLogger)
	klog.SetLogger(logger)
	log.SetLogger(logger)

	return loggerBootstrap{
		atomicLevel: atom,
		flush: func() {
			if err := rawLogger.Sync(); err != nil {
				var pathErr *os.PathError
				if errors.As(err, &pathErr) && errors.Is(pathErr.Err, io.ErrClosedPipe) {
					return
				}
			}
		},
		logger:    logger,
		rawLogger: rawLogger,
	}
}

func runWithPanicFlush(loggerCfg loggerBootstrap, run func() error) (err error) {
	defer func() {
		recovered := recover()
		helpers.RecoverAndFlush(loggerCfg.logger, loggerCfg.flush, "panic recovered at command boundary", recovered, true)
	}()

	return run()
}

// These flags are shared by multiple commands.
const (
	domain                = "gateway.nginx.org"
	gatewayClassFlag      = "gatewayclass"
	gatewayClassNameUsage = `The name of the GatewayClass resource. ` +
		`Every NGINX Gateway Fabric must have a unique corresponding GatewayClass resource.`
	gatewayCtlrNameFlag     = "gateway-ctlr-name"
	gatewayCtlrNameUsageFmt = `The name of the Gateway controller. ` +
		`The controller name must be of the form: DOMAIN/PATH. The controller's domain is '%s'`
	plusFlag = "nginx-plus"

	serverTLSSecret                 = "server-tls"
	agentTLSSecret                  = "agent-tls"
	nginxOneTelemetryEndpointHost   = "agent.connect.nginx.com"
	endpointPickerDisableTLSFlag    = "endpoint-picker-disable-tls"
	endpointPickerTLSSkipVerifyFlag = "endpoint-picker-tls-skip-verify"
	eppResponsePhaseFlag            = "epp-response-phase"
	clusterDomainFlag               = "cluster-domain"

	plmStorageURLFlag               = "plm-storage-url"
	plmStorageCredentialsSecretFlag = "plm-storage-credentials-secret" //nolint:gosec // not credentials
	plmStorageCASecretFlag          = "plm-storage-ca-secret"          //nolint:gosec // not credentials
	plmStorageClientSSLSecretFlag   = "plm-storage-client-ssl-secret"  //nolint:gosec // not credentials
	plmStorageSkipVerifyFlag        = "plm-storage-skip-verify"
)

// usageReportParams holds the parameters for building the usage report configuration for PLUS.
type usageReportParams struct {
	SecretName                 stringValidatingValue
	ClientSSLSecretName        stringValidatingValue
	CASecretName               stringValidatingValue
	Endpoint                   stringValidatingValue
	Resolver                   stringValidatingValue
	ProxyHost                  stringValidatingValue
	ProxyCredentialsSecretName stringValidatingValue
	SkipVerify                 bool
	EnforceInitialReport       bool
}

// plmStorageParams holds the parameters for building the PLM storage configuration.
type plmStorageParams struct {
	URL               stringValidatingValue
	CredentialsSecret stringValidatingValue
	CASecret          stringValidatingValue
	ClientSSLSecret   stringValidatingValue
	SkipVerify        bool
}

func createRootCommand() *cobra.Command {
	rootCmd := &cobra.Command{
		Use:           "gateway",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}

	return rootCmd
}

func createControllerCommand() *cobra.Command {
	// flag names
	const (
		configFlag                            = "config"
		serviceFlag                           = "service"
		agentTLSSecretFlag                    = "agent-tls-secret"
		nginxOneDataplaneKeySecretFlag        = "nginx-one-dataplane-key-secret" //nolint:gosec // not credentials
		nginxOneTelemetryEndpointHostFlag     = "nginx-one-telemetry-endpoint-host"
		nginxOneTelemetryEndpointPortFlag     = "nginx-one-telemetry-endpoint-port"
		nginxOneTLSSkipVerifyFlag             = "nginx-one-tls-skip-verify"
		nimTelemetryEndpointHostFlag          = "nim-telemetry-endpoint-host"
		nimTelemetryEndpointPortFlag          = "nim-telemetry-endpoint-port"
		metricsDisableFlag                    = "metrics-disable"
		metricsSecureFlag                     = "metrics-secure-serving"
		metricsPortFlag                       = "metrics-port"
		healthDisableFlag                     = "health-disable"
		healthPortFlag                        = "health-port"
		leaderElectionDisableFlag             = "leader-election-disable"
		leaderElectionLockNameFlag            = "leader-election-lock-name"
		leaderElectionLeaseDurationFlag       = "leader-election-lease-duration"
		leaderElectionRenewDeadlineFlag       = "leader-election-renew-deadline"
		leaderElectionRetryPeriodFlag         = "leader-election-retry-period"
		productTelemetryDisableFlag           = "product-telemetry-disable"
		gwAPIExperimentalFlag                 = "gateway-api-experimental-features"
		gwAPIInferenceExtensionFlag           = "gateway-api-inference-extension"
		nginxDockerSecretFlag                 = "nginx-docker-secret" //nolint:gosec // not credentials
		usageReportSecretFlag                 = "usage-report-secret"
		usageReportEndpointFlag               = "usage-report-endpoint"
		usageReportResolverFlag               = "usage-report-resolver"
		usageReportSkipVerifyFlag             = "usage-report-skip-verify"
		usageReportClientSSLSecretFlag        = "usage-report-client-ssl-secret" //nolint:gosec // not credentials
		usageReportCASecretFlag               = "usage-report-ca-secret"         //nolint:gosec // not credentials
		usageReportEnforceInitialReportFlag   = "usage-report-enforce-initial-report"
		usageReportProxyHostFlag              = "usage-report-proxy-host"
		usageReportProxyCredentialsSecretFlag = "usage-report-proxy-credentials-secret"
		snippetsFiltersFlag                   = "snippets-filters"
		snippetsFlag                          = "snippets"
		payloadProcessorFlag                  = "payload-processor"
		nginxSCCFlag                          = "nginx-scc"
		watchNamespacesFlag                   = "watch-namespaces"
		watchSecretLabelSelectorFlag          = "watch-secret-label-selector"
		watchSecretNamespacesFlag             = "watch-secret-namespaces"
		serverTLSDomainFlag                   = "server-tls-domain"
		externalLoadBalancerFlag              = "external-load-balancer"
		topologyAwareRoutingFlag              = "enable-topology-aware-routing"
	)

	// flag values
	var (
		gatewayCtlrName = stringValidatingValue{
			validator: validateGatewayControllerName,
		}

		gatewayClassName = stringValidatingValue{
			validator: validateResourceName,
		}

		configName = stringValidatingValue{
			validator: validateResourceName,
		}
		serviceName = stringValidatingValue{
			validator: validateResourceName,
		}
		agentTLSSecretName = stringValidatingValue{
			validator: validatePlusSecretName,
			value:     agentTLSSecret,
		}
		nginxOneConsoleDataplaneKeySecretName = stringValidatingValue{
			validator: validatePlusSecretName,
		}
		nginxOneConsoleTelemetryEndpointHost = stringValidatingValue{
			validator: validateResourceName,
			value:     nginxOneTelemetryEndpointHost,
		}
		nginxOneConsoleTelemetryEndpointPort = intValidatingValue{
			validator: validateAnyPort,
			value:     443,
		}
		nginxOneConsoleTLSSkipVerify bool

		nimTelemetryEndpointHost = stringValidatingValue{
			validator: validateResourceName,
		}
		nimTelemetryEndpointPort = intValidatingValue{
			validator: validateAnyPort,
			value:     4317,
		}
		nginxSCCName = stringValidatingValue{
			validator: validateResourceName,
		}
		disableMetrics    bool
		metricsSecure     bool
		metricsListenPort = intValidatingValue{
			validator: validatePort,
			value:     9113,
		}
		disableHealth    bool
		healthListenPort = intValidatingValue{
			validator: validatePort,
			value:     8081,
		}

		disableLeaderElection  bool
		leaderElectionLockName = stringValidatingValue{
			validator: validateResourceName,
			value:     "nginx-gateway-leader-election-lock",
		}

		leaderElectionLeaseDuration time.Duration
		leaderElectionRenewDeadline time.Duration
		leaderElectionRetryPeriod   time.Duration

		gwExperimentalFeatures bool
		gwInferenceExtension   bool

		disableProductTelemetry bool

		snippetsFilters      bool
		snippets             bool
		externalLoadBalancer bool
		topologyAwareRouting bool

		payloadProcessor bool

		endpointPickerDisableTLS    bool
		endpointPickerTLSSkipVerify bool
		eppResponsePhase            string

		plus               bool
		nginxDockerSecrets = stringSliceValidatingValue{
			validator: validatePlusSecretName,
		}

		watchNamespaces = stringSliceValidatingValue{
			validator: validateResourceName,
		}

		watchSecretLabelSelector = stringValidatingValue{
			validator: validateLabelSelector,
		}

		watchSecretNamespaces = stringSliceValidatingValue{
			validator: validateResourceName,
		}

		serverTLSDomain = stringValidatingValue{
			validator: validateResourceName,
			value:     "svc",
		}

		clusterDomain = stringValidatingValue{
			validator: validateClusterDomain,
			value:     defaultDomain,
		}
	)

	plmParams := plmStorageParams{
		URL: stringValidatingValue{
			validator: validateURL,
		},
		CredentialsSecret: stringValidatingValue{
			validator: validateNamespacedResourceName,
		},
		CASecret: stringValidatingValue{
			validator: validateNamespacedResourceName,
		},
		ClientSSLSecret: stringValidatingValue{
			validator: validateNamespacedResourceName,
		},
	}

	usageReportParams := usageReportParams{
		SecretName: stringValidatingValue{
			validator: validatePlusSecretName,
			value:     "nplus-license",
		},
		Endpoint: stringValidatingValue{
			validator: validateEndpointOptionalPort,
		},
		Resolver: stringValidatingValue{
			validator: validateEndpointOptionalPort,
		},
		ClientSSLSecretName: stringValidatingValue{
			validator: validatePlusSecretName,
		},
		CASecretName: stringValidatingValue{
			validator: validatePlusSecretName,
		},
		ProxyHost: stringValidatingValue{
			validator: validateEndpoint,
		},
		ProxyCredentialsSecretName: stringValidatingValue{
			validator: validatePlusSecretName,
		},
	}

	cmd := &cobra.Command{
		Use:   "controller",
		Short: "Run the NGINX Gateway Fabric control plane",
		PreRunE: func(_ *cobra.Command, _ []string) error {
			controllerNamespace := os.Getenv("POD_NAMESPACE")
			if err := validateSecretNamespacesWatched(
				watchSecretNamespaces.values,
				watchNamespaces.values,
				controllerNamespace,
			); err != nil {
				return err
			}

			// Secrets are only visible in the Secret watch scope: --watch-secret-namespaces when set,
			// otherwise --watch-namespaces.
			secretScope, secretScopeFlag := watchNamespaces.values, watchNamespacesFlag
			if len(watchSecretNamespaces.values) > 0 {
				secretScope, secretScopeFlag = watchSecretNamespaces.values, watchSecretNamespacesFlag
			}
			return validatePLMSecretNamespacesWatched(plmParams, secretScope, secretScopeFlag, controllerNamespace)
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			loggerCfg := newLoggerBootstrap()
			return runWithPanicFlush(loggerCfg, func() error {
				logger := loggerCfg.logger

				commit, date, dirty := getBuildInfo()
				logger.Info(
					"Starting the NGINX Gateway Fabric control plane",
					"version", version,
					"commit", commit,
					"date", date,
					"dirty", dirty,
				)

				if err := ensureNoPortCollisions(metricsListenPort.value, healthListenPort.value); err != nil {
					return fmt.Errorf("error validating ports: %w", err)
				}

				imageSource := os.Getenv("BUILD_AGENT")
				if imageSource != "gha" && imageSource != "local" {
					imageSource = "unknown"
				}

				period, err := time.ParseDuration(telemetryReportPeriod)
				if err != nil {
					return fmt.Errorf("error parsing telemetry report period: %w", err)
				}

				if telemetryEndpoint != "" {
					if err := validateEndpoint(telemetryEndpoint); err != nil {
						return fmt.Errorf("error validating telemetry endpoint: %w", err)
					}
				}

				telemetryEndpointInsecure, err := strconv.ParseBool(telemetryEndpointInsecure)
				if err != nil {
					return fmt.Errorf("error parsing telemetry endpoint insecure: %w", err)
				}

				var usageReportConfig config.UsageReportConfig
				if plus {
					usageReportConfig, err = buildUsageReportConfig(usageReportParams)
					if err != nil {
						return err
					}
				}
				flagKeys, flagValues := parseFlags(cmd.Flags())

				podConfig, err := createGatewayPodConfig(version, serviceName.value)
				if err != nil {
					return fmt.Errorf("error creating gateway pod config: %w", err)
				}

				plmStorageConfig := buildPLMStorageConfig(plmParams)
				conf := config.Config{
					GatewayCtlrName:  gatewayCtlrName.value,
					ConfigName:       configName.String(),
					RuntimeLogger:    config.RuntimeLogger{Logger: logger, Flush: loggerCfg.flush},
					AtomicLevel:      loggerCfg.atomicLevel,
					GatewayClassName: gatewayClassName.value,
					GatewayPodConfig: podConfig,
					HealthConfig: config.HealthConfig{
						Enabled: !disableHealth,
						Port:    healthListenPort.value,
					},
					MetricsConfig: config.MetricsConfig{
						Enabled: !disableMetrics,
						Port:    metricsListenPort.value,
						Secure:  metricsSecure,
					},
					LeaderElection: config.LeaderElectionConfig{
						Enabled:       !disableLeaderElection,
						LockName:      leaderElectionLockName.String(),
						Identity:      podConfig.Name,
						LeaseDuration: leaderElectionLeaseDuration,
						RenewDeadline: leaderElectionRenewDeadline,
						RetryPeriod:   leaderElectionRetryPeriod,
					},
					UsageReportConfig: usageReportConfig,
					ProductTelemetryConfig: config.ProductTelemetryConfig{
						ReportPeriod:     period,
						Enabled:          !disableProductTelemetry,
						Endpoint:         telemetryEndpoint,
						EndpointInsecure: telemetryEndpointInsecure,
					},
					Plus:                 plus,
					ExperimentalFeatures: gwExperimentalFeatures,
					InferenceExtension:   gwInferenceExtension,
					ImageSource:          imageSource,
					Flags: config.Flags{
						Names:  flagKeys,
						Values: flagValues,
					},
					SnippetsFilters:        snippetsFilters,
					Snippets:               snippets,
					PayloadProcessor:       payloadProcessor,
					NginxDockerSecretNames: nginxDockerSecrets.values,
					AgentTLSSecretName:     agentTLSSecretName.value,
					NGINXSCCName:           nginxSCCName.value,
					NginxOneConsoleTelemetryConfig: config.ManagementPlaneTelemetryConfig{
						DataplaneKeySecretName: nginxOneConsoleDataplaneKeySecretName.value,
						EndpointHost:           nginxOneConsoleTelemetryEndpointHost.value,
						EndpointPort:           nginxOneConsoleTelemetryEndpointPort.value,
						EndpointTLSSkipVerify:  nginxOneConsoleTLSSkipVerify,
					},
					NginxInstanceManagerTelemetryConfig: config.ManagementPlaneTelemetryConfig{
						EndpointHost: nimTelemetryEndpointHost.value,
						EndpointPort: nimTelemetryEndpointPort.value,
					},
					EndpointPickerDisableTLS:    endpointPickerDisableTLS,
					EndpointPickerTLSSkipVerify: endpointPickerTLSSkipVerify,
					EPPResponsePhase:            eppResponsePhase,
					WatchNamespaces:             watchNamespaces.values,
					SecretLabelSelector:         watchSecretLabelSelector.value,
					SecretNamespaces:            watchSecretNamespaces.values,
					ServerTLSDomain:             serverTLSDomain.value,
					ClusterDomain:               clusterDomain.value,
					PLMStorageConfig:            plmStorageConfig,
					ExternalLoadBalancer:        externalLoadBalancer,
					TopologyAwareRouting:        topologyAwareRouting,
				}

				if err := controller.StartManager(conf); err != nil {
					return fmt.Errorf("failed to start control loop: %w", err)
				}

				return nil
			})
		},
	}

	cmd.Flags().Var(
		&gatewayCtlrName,
		gatewayCtlrNameFlag,
		fmt.Sprintf(gatewayCtlrNameUsageFmt, domain),
	)
	utilruntime.Must(cmd.MarkFlagRequired(gatewayCtlrNameFlag))

	cmd.Flags().Var(
		&gatewayClassName,
		gatewayClassFlag,
		gatewayClassNameUsage,
	)
	utilruntime.Must(cmd.MarkFlagRequired(gatewayClassFlag))

	cmd.Flags().VarP(
		&configName,
		configFlag,
		"c",
		`The name of the NginxGateway resource to be used for this controller's dynamic configuration.`+
			` Lives in the same Namespace as the controller.`,
	)

	cmd.Flags().Var(
		&serviceName,
		serviceFlag,
		`The name of the Service that fronts this NGINX Gateway Fabric Pod.`+
			` Lives in the same Namespace as the controller.`,
	)

	cmd.Flags().Var(
		&agentTLSSecretName,
		agentTLSSecretFlag,
		`The name of the base Secret containing TLS CA, certificate, and key for the NGINX Agent to securely `+
			`communicate with the NGINX Gateway Fabric control plane. Must exist in the same namespace that the `+
			`NGINX Gateway Fabric control plane is running in (default namespace: nginx-gateway).`,
	)

	cmd.Flags().Var(
		&nginxOneConsoleDataplaneKeySecretName,
		nginxOneDataplaneKeySecretFlag,
		`The name of the Secret containing the NGINX One Console's dataplane key. Must exist in the same namespace that `+
			`the NGINX Gateway Fabric control plane is running in (default namespace: nginx-gateway).`,
	)

	cmd.Flags().Var(
		&nginxOneConsoleTelemetryEndpointHost,
		nginxOneTelemetryEndpointHostFlag,
		`The host of the NGINX One Console's telemetry endpoint.`,
	)

	cmd.Flags().Var(
		&nginxOneConsoleTelemetryEndpointPort,
		nginxOneTelemetryEndpointPortFlag,
		`The port of the NGINX One Console's telemetry endpoint.`,
	)

	cmd.Flags().BoolVar(
		&nginxOneConsoleTLSSkipVerify,
		nginxOneTLSSkipVerifyFlag,
		false,
		"Disable client verification of the NGINX One Console's telemetry endpoint server certificate.",
	)

	cmd.Flags().Var(
		&nimTelemetryEndpointHost,
		nimTelemetryEndpointHostFlag,
		`The host of the NGINX Instance Manager's telemetry endpoint.`,
	)

	cmd.Flags().Var(
		&nimTelemetryEndpointPort,
		nimTelemetryEndpointPortFlag,
		`The port of the NGINX Instance Manager's telemetry endpoint.`,
	)

	cmd.Flags().BoolVar(
		&disableMetrics,
		metricsDisableFlag,
		false,
		"Disable exposing metrics in the Prometheus format.",
	)

	cmd.Flags().Var(
		&metricsListenPort,
		metricsPortFlag,
		"Set the port where the metrics are exposed. Format: [1024 - 65535]",
	)

	cmd.Flags().BoolVar(
		&metricsSecure,
		metricsSecureFlag,
		false,
		"Enable serving metrics via https. By default metrics are served via http."+
			" Please note that this endpoint will be secured with a self-signed certificate.",
	)

	cmd.Flags().BoolVar(
		&disableHealth,
		healthDisableFlag,
		false,
		"Disable running the health probe server.",
	)

	cmd.Flags().Var(
		&healthListenPort,
		healthPortFlag,
		"Set the port where the health probe server is exposed. Format: [1024 - 65535]",
	)

	cmd.Flags().BoolVar(
		&disableLeaderElection,
		leaderElectionDisableFlag,
		false,
		"Disable leader election. Leader election is used to avoid multiple replicas of the NGINX Gateway Fabric"+
			" reporting the status of the Gateway API resources. If disabled, "+
			"all replicas of NGINX Gateway Fabric will update the statuses of the Gateway API resources.",
	)

	cmd.Flags().Var(
		&leaderElectionLockName,
		leaderElectionLockNameFlag,
		"The name of the leader election lock. "+
			"A Lease object with this name will be created in the same Namespace as the controller.",
	)

	cmd.Flags().DurationVar(
		&leaderElectionLeaseDuration,
		leaderElectionLeaseDurationFlag,
		leaderElectionLeaseDuration,
		"The duration that non-leader candidates will wait to force acquire leadership. "+
			"Must be parsable by https://pkg.go.dev/time#ParseDuration. Must be greater than the renew deadline. "+
			"If not set, defaults to controller-runtime's built-in default (15s).",
	)

	cmd.Flags().DurationVar(
		&leaderElectionRenewDeadline,
		leaderElectionRenewDeadlineFlag,
		leaderElectionRenewDeadline,
		"The duration that the acting leader will retry refreshing leadership before giving up. "+
			"Must be parsable by https://pkg.go.dev/time#ParseDuration. "+
			"Must be greater than the retry period and less than the lease duration. Increase this value if leader "+
			"election is failing due to slow Kubernetes API server responses. "+
			"If not set, defaults to controller-runtime's built-in default (10s).",
	)

	cmd.Flags().DurationVar(
		&leaderElectionRetryPeriod,
		leaderElectionRetryPeriodFlag,
		leaderElectionRetryPeriod,
		"The duration the leader election clients should wait between action tries. "+
			"Must be parsable by https://pkg.go.dev/time#ParseDuration. Must be less than the renew deadline. "+
			"If not set, defaults to controller-runtime's built-in default (2s).",
	)

	cmd.Flags().BoolVar(
		&disableProductTelemetry,
		productTelemetryDisableFlag,
		false,
		"Disable the collection of product telemetry.",
	)

	cmd.Flags().BoolVar(
		&plus,
		plusFlag,
		false,
		"Use NGINX Plus",
	)

	cmd.Flags().BoolVar(
		&gwExperimentalFeatures,
		gwAPIExperimentalFlag,
		false,
		"Enable the experimental features of Gateway API which are supported by NGINX Gateway Fabric. "+
			"Requires the Gateway APIs installed from the experimental channel.",
	)

	cmd.Flags().BoolVar(
		&gwInferenceExtension,
		gwAPIInferenceExtensionFlag,
		false,
		"Enable Gateway API Inference Extension support. Allows for configuring InferencePools to route "+
			"traffic to AI workloads.",
	)

	addEPPConnectionFlags(cmd, &endpointPickerDisableTLS, &endpointPickerTLSSkipVerify, &eppResponsePhase)

	cmd.Flags().Var(
		&nginxDockerSecrets,
		nginxDockerSecretFlag,
		"The name of the NGINX docker registry Secret(s). Must exist in the same namespace "+
			"that the NGINX Gateway Fabric control plane is running in (default namespace: nginx-gateway).",
	)

	cmd.Flags().Var(
		&usageReportParams.SecretName,
		usageReportSecretFlag,
		"The name of the Secret containing the JWT for NGINX Plus usage reporting. Must exist in the same namespace "+
			"that the NGINX Gateway Fabric control plane is running in (default namespace: nginx-gateway).",
	)

	cmd.Flags().Var(
		&usageReportParams.Endpoint,
		usageReportEndpointFlag,
		"The endpoint of the NGINX Plus usage reporting server.",
	)

	cmd.Flags().Var(
		&usageReportParams.Resolver,
		usageReportResolverFlag,
		"The nameserver used to resolve the NGINX Plus usage reporting endpoint. Used with NGINX Instance Manager.",
	)

	cmd.Flags().BoolVar(
		&usageReportParams.SkipVerify,
		usageReportSkipVerifyFlag,
		false,
		"Disable client verification of the NGINX Plus usage reporting server certificate.",
	)

	cmd.Flags().Var(
		&usageReportParams.ClientSSLSecretName,
		usageReportClientSSLSecretFlag,
		"The name of the Secret containing the client certificate and key for authenticating with NGINX Instance Manager. "+
			"Must exist in the same namespace that the NGINX Gateway Fabric control plane is running in "+
			"(default namespace: nginx-gateway).",
	)

	cmd.Flags().Var(
		&usageReportParams.CASecretName,
		usageReportCASecretFlag,
		"The name of the Secret containing the NGINX Instance Manager CA certificate. "+
			"Must exist in the same namespace that the NGINX Gateway Fabric control plane is running in "+
			"(default namespace: nginx-gateway).",
	)

	cmd.Flags().BoolVar(
		&usageReportParams.EnforceInitialReport,
		usageReportEnforceInitialReportFlag,
		true,
		"Enable enforcement of the initial NGINX Plus licensing report. If set to false, the initial report is not enforced.",
	)

	cmd.Flags().Var(
		&usageReportParams.ProxyHost,
		usageReportProxyHostFlag,
		"The host:port of the HTTP CONNECT forward proxy used for NGINX Plus usage reporting.",
	)

	cmd.Flags().Var(
		&usageReportParams.ProxyCredentialsSecretName,
		usageReportProxyCredentialsSecretFlag,
		"The name of the Secret containing the proxy username and password (keys: username, password). "+
			"Must exist in the same namespace as the control plane. Requires --usage-report-proxy-host.",
	)

	cmd.Flags().BoolVar(
		&snippetsFilters,
		snippetsFiltersFlag,
		false,
		"Enable SnippetsFilters feature. SnippetsFilters allow inserting NGINX configuration "+
			"into the generated NGINX config for HTTPRoute and GRPCRoute resources.",
	)
	_ = cmd.Flags().MarkDeprecated(snippetsFiltersFlag, "This flag is deprecated in favor of --snippets, "+
		"which enables both SnippetsFilters and SnippetsPolicies.")

	cmd.Flags().BoolVar(
		&snippets,
		snippetsFlag,
		false,
		"Enable Snippets feature through SnippetsFilter and SnippetsPolicy APIs. SnippetsFilters allow inserting "+
			"NGINX configuration into the generated NGINX config for HTTPRoute and GRPCRoute resources. SnippetsPolicies "+
			"allow inserting NGINX configuration into the generated NGINX config for Gateway resources.",
	)

	cmd.Flags().BoolVar(
		&externalLoadBalancer,
		externalLoadBalancerFlag,
		false,
		"Enable ExternalLoadBalancer support. Allows for fronting a Gateway with an external load "+
			"balancer. Supported load balancers: F5 BIG-IP, through F5 Container Ingress Services.",
	)

	cmd.Flags().BoolVar(
		&topologyAwareRouting,
		topologyAwareRoutingFlag,
		false,
		"Enable topology-aware routing support. Allows for routing traffic to Gateway backend Pods based on "+
			"topology constraints.",
	)

	cmd.Flags().BoolVar(
		&payloadProcessor,
		payloadProcessorFlag,
		false,
		"Enable the PayloadProcessor API. PayloadProcessors enable declarative, ordered processing of HTTP "+
			"request and response payloads by attaching to a Gateway or HTTPRoute, and are used to implement "+
			"features such as Guardrails for AI workloads.",
	)

	cmd.Flags().Var(
		&nginxSCCName,
		nginxSCCFlag,
		`The name of the SecurityContextConstraints to be used with the NGINX data plane Pods.`+
			` Only applicable in OpenShift.`,
	)

	cmd.Flags().Var(
		&watchNamespaces,
		watchNamespacesFlag,
		`Comma-separated list of namespaces to watch for resources. If not set, all namespaces are watched. `+
			`The controller's own namespace is always watched.`,
	)

	cmd.Flags().Var(
		&watchSecretLabelSelector,
		watchSecretLabelSelectorFlag,
		`Label selector to restrict which Secrets the controller watches and caches `+
			`(e.g. "gateway.nginx.org/watch=true"). If not set, all Secrets in the watch scope are watched. `+
			`Secrets in the NGF namespace are always watched, and Secrets that NGF provisions for Gateways are `+
			`labeled automatically. Users must label every Secret referenced by Gateway resources (TLS `+
			`certificates, etc.) with a label matching the selector before enabling this option to avoid `+
			`breaking existing Gateway configurations.`,
	)

	cmd.Flags().Var(
		&watchSecretNamespaces,
		watchSecretNamespacesFlag,
		`Comma-separated list of namespaces to watch for Secrets. If not set, Secrets are watched in the same `+
			`namespaces as all other resources (see --watch-namespaces). The controller's own namespace is always `+
			`watched. Use this to run the controller without cluster-wide read access to Secrets. Every namespace `+
			`that contains a Gateway, or a Secret referenced by Gateway API or NGINX Gateway Fabric resources, `+
			`must be listed; Secrets in other namespaces are treated as if they do not exist. When `+
			`--watch-namespaces is also set, these namespaces must be a subset of it.`,
	)

	cmd.Flags().Var(
		&serverTLSDomain,
		serverTLSDomainFlag,
		`The domain suffix used in the server TLS certificate SAN and agent config host. Defaults to "svc".`,
	)

	cmd.Flags().Var(
		&clusterDomain,
		clusterDomainFlag,
		`The DNS domain of your Kubernetes cluster.`,
	)

	cmd.Flags().Var(
		&plmParams.URL,
		plmStorageURLFlag,
		"The URL of the PLM S3-compatible storage endpoint. Required when any WAFPolicy uses type: PLM.",
	)

	cmd.Flags().Var(
		&plmParams.CredentialsSecret,
		plmStorageCredentialsSecretFlag,
		"The name of the Secret containing the PLM S3 credentials key (seaweedfs_admin_secret). "+
			"Use \"name\" for the controller namespace or \"namespace/name\" for a watched namespace.",
	)

	cmd.Flags().Var(
		&plmParams.CASecret,
		plmStorageCASecretFlag,
		"The name of the Secret containing the CA certificate for verifying PLM storage TLS. "+
			"Use \"name\" for the controller namespace or \"namespace/name\" for a watched namespace.",
	)

	cmd.Flags().Var(
		&plmParams.ClientSSLSecret,
		plmStorageClientSSLSecretFlag,
		"The name of the Secret containing client TLS certificate and key for mutual TLS with PLM storage. "+
			"Use \"name\" for the controller namespace or \"namespace/name\" for a watched namespace.",
	)

	cmd.Flags().BoolVar(
		&plmParams.SkipVerify,
		plmStorageSkipVerifyFlag,
		false,
		"Disable TLS certificate verification when connecting to PLM storage. Not recommended for production.",
	)

	return cmd
}

func buildUsageReportConfig(params usageReportParams) (config.UsageReportConfig, error) {
	if params.SecretName.value == "" {
		return config.UsageReportConfig{}, errors.New("usage-report-secret is required when using NGINX Plus")
	}

	if params.ProxyCredentialsSecretName.value != "" && params.ProxyHost.value == "" {
		return config.UsageReportConfig{}, errors.New(
			"usage-report-proxy-host is required when usage-report-proxy-credentials-secret is set",
		)
	}

	return config.UsageReportConfig{
		SecretName:                 params.SecretName.value,
		ClientSSLSecretName:        params.ClientSSLSecretName.value,
		CASecretName:               params.CASecretName.value,
		Endpoint:                   params.Endpoint.value,
		Resolver:                   params.Resolver.value,
		SkipVerify:                 params.SkipVerify,
		EnforceInitialReport:       params.EnforceInitialReport,
		ProxyHost:                  params.ProxyHost.value,
		ProxyCredentialsSecretName: params.ProxyCredentialsSecretName.value,
	}, nil
}

func buildPLMStorageConfig(params plmStorageParams) *config.PLMStorageConfig {
	if params.URL.value == "" {
		return nil
	}

	return &config.PLMStorageConfig{
		URL:                   params.URL.value,
		CredentialsSecretName: params.CredentialsSecret.value,
		CASecretName:          params.CASecret.value,
		ClientSSLSecretName:   params.ClientSSLSecret.value,
		SkipVerify:            params.SkipVerify,
	}
}

// validateSecretNamespacesWatched ensures that --watch-secret-namespaces does not widen the watch scope.
// When --watch-namespaces is set, every Secret namespace must be one of the watched namespaces or the
// controller's own namespace, which is always watched.
func validateSecretNamespacesWatched(
	secretNamespaces []string,
	watchNamespaces []string,
	controllerNamespace string,
) error {
	if len(secretNamespaces) == 0 || len(watchNamespaces) == 0 {
		return nil
	}

	for _, namespace := range secretNamespaces {
		if namespace == controllerNamespace || slices.Contains(watchNamespaces, namespace) {
			continue
		}

		return fmt.Errorf(
			"--watch-secret-namespaces references namespace %q, which is not included in --watch-namespaces",
			namespace,
		)
	}

	return nil
}

func validatePLMSecretNamespacesWatched(
	params plmStorageParams,
	watchNamespaces []string,
	watchNamespacesFlagName string,
	controllerNamespace string,
) error {
	if params.URL.value == "" {
		return nil
	}

	if len(watchNamespaces) == 0 {
		return nil
	}

	watchedNamespacesSet := make(map[string]struct{}, len(watchNamespaces)+1)
	for _, namespace := range watchNamespaces {
		watchedNamespacesSet[namespace] = struct{}{}
	}
	// The controller's own namespace is always watched at runtime (see buildManagerCache in
	// internal/controller/manager.go), so secrets explicitly scoped to it are valid even when
	// it is not listed in the watch scope.
	if controllerNamespace != "" {
		watchedNamespacesSet[controllerNamespace] = struct{}{}
	}

	secretFlags := []struct {
		flagName string
		value    string
	}{
		{flagName: plmStorageCredentialsSecretFlag, value: params.CredentialsSecret.value},
		{flagName: plmStorageCASecretFlag, value: params.CASecret.value},
		{flagName: plmStorageClientSSLSecretFlag, value: params.ClientSSLSecret.value},
	}

	for _, secretFlag := range secretFlags {
		namespace, _, hasExplicitNamespace := strings.Cut(secretFlag.value, "/")
		if !hasExplicitNamespace {
			continue
		}

		if _, ok := watchedNamespacesSet[namespace]; ok {
			continue
		}

		return fmt.Errorf(
			"--%s references namespace %q, which is not included in --%s",
			secretFlag.flagName,
			namespace,
			watchNamespacesFlagName,
		)
	}

	return nil
}

func createGenerateCertsCommand() *cobra.Command {
	// flag names
	const (
		serverTLSSecretFlag = "server-tls-secret" //nolint:gosec // not credentials
		agentTLSSecretFlag  = "agent-tls-secret"
		serviceFlag         = "service"
		overwriteFlag       = "overwrite"
		serverTLSDomainFlag = "server-tls-domain"
	)

	// flag values
	var (
		serverTLSSecretName = stringValidatingValue{
			validator: validateResourceName,
			value:     serverTLSSecret,
		}
		agentTLSSecretName = stringValidatingValue{
			validator: validateResourceName,
			value:     agentTLSSecret,
		}
		serviceName = stringValidatingValue{
			validator: validateResourceName,
		}
		clusterDomain = stringValidatingValue{
			validator: validateClusterDomain,
			value:     defaultDomain,
		}
		serverTLSDomain = stringValidatingValue{
			validator: validateResourceName,
			value:     "svc",
		}
		overwrite bool
	)

	cmd := &cobra.Command{
		Use:   "generate-certs",
		Short: "Generate self-signed certificates for securing control plane to data plane communication",
		RunE: func(cmd *cobra.Command, _ []string) error {
			namespace, err := getValueFromEnv("POD_NAMESPACE")
			if err != nil {
				return fmt.Errorf("POD_NAMESPACE must be specified in the ENV")
			}

			certConfig, err := generateCertificates(serviceName.value, namespace, clusterDomain.value, serverTLSDomain.value)
			if err != nil {
				return fmt.Errorf("error generating certificates: %w", err)
			}

			k8sClient, err := client.New(k8sConfig.GetConfigOrDie(), client.Options{})
			if err != nil {
				return fmt.Errorf("error creating k8s client: %w", err)
			}

			if err := createSecrets(
				cmd.Context(),
				k8sClient,
				certConfig,
				serverTLSSecretName.value,
				agentTLSSecretName.value,
				namespace,
				overwrite,
			); err != nil {
				return fmt.Errorf("error creating secrets: %w", err)
			}

			return nil
		},
	}

	cmd.Flags().Var(
		&serverTLSSecretName,
		serverTLSSecretFlag,
		`The name of the Secret containing TLS CA, certificate, and key for the NGINX Gateway Fabric control plane `+
			`to securely communicate with the NGINX Agent. Must exist in the same namespace that the `+
			`NGINX Gateway Fabric control plane is running in (default namespace: nginx-gateway).`,
	)

	cmd.Flags().Var(
		&agentTLSSecretName,
		agentTLSSecretFlag,
		`The name of the base Secret containing TLS CA, certificate, and key for the NGINX Agent to securely `+
			`communicate with the NGINX Gateway Fabric control plane. Must exist in the same namespace that the `+
			`NGINX Gateway Fabric control plane is running in (default namespace: nginx-gateway).`,
	)

	cmd.Flags().Var(
		&serviceName,
		serviceFlag,
		`The name of the Service that fronts the NGINX Gateway Fabric Pod.`+
			` Lives in the same Namespace as the controller.`,
	)

	cmd.Flags().Var(
		&clusterDomain,
		clusterDomainFlag,
		`The DNS domain of your Kubernetes cluster.`,
	)

	cmd.Flags().Var(
		&serverTLSDomain,
		serverTLSDomainFlag,
		`The domain suffix used in the server TLS certificate SAN. Defaults to "svc".`,
	)

	cmd.Flags().BoolVar(
		&overwrite,
		overwriteFlag,
		false,
		"Overwrite existing certificates.",
	)

	return cmd
}

func createInitializeCommand() *cobra.Command {
	// flag names
	const srcFlag = "source"
	const destFlag = "destination"
	const permissionsFlag = "permissions"

	// flag values
	var srcFiles []string
	var destDirs []string
	var permissions []string
	var plus bool

	cmd := &cobra.Command{
		Use:   "initialize",
		Short: "Write initial configuration files",
		RunE: func(_ *cobra.Command, _ []string) error {
			loggerCfg := newLoggerBootstrap()
			return runWithPanicFlush(loggerCfg, func() error {
				if len(permissions) == 0 {
					permissions = make([]string, len(srcFiles))
					for i := range permissions {
						permissions[i] = file.RegularFileMode
					}
				}
				if err := validateCopyArgs(srcFiles, destDirs, permissions); err != nil {
					return err
				}

				podUID, err := getValueFromEnv("POD_UID")
				if err != nil {
					return fmt.Errorf("could not get pod UID: %w", err)
				}

				clusterUID, err := getValueFromEnv("CLUSTER_UID")
				if err != nil {
					return fmt.Errorf("could not get cluster UID: %w", err)
				}

				logger := loggerCfg.logger
				logger.Info(
					"Starting init container",
					"sourceFilenamesToCopy", srcFiles,
					"destinationDirectories", destDirs,
					"nginx-plus",
					plus,
				)

				files := make([]fileToCopy, 0, len(srcFiles))
				for i, src := range srcFiles {
					files = append(files, fileToCopy{
						destDirName: destDirs[i],
						srcFileName: src,
						permissions: permissions[i],
					})
				}

				return initialize(initializeConfig{
					fileManager:   file.NewStdLibOSFileManager(),
					fileGenerator: ngxConfig.NewGeneratorImpl(plus, nil, nil),
					logger:        logger,
					podUID:        podUID,
					clusterUID:    clusterUID,
					plus:          plus,
					copy:          files,
				})
			})
		},
	}

	cmd.Flags().StringSliceVar(
		&srcFiles,
		srcFlag,
		[]string{},
		"The source files to be copied",
	)

	cmd.Flags().StringSliceVar(
		&destDirs,
		destFlag,
		[]string{},
		"The destination directories for the source files at the same array index to be copied to",
	)

	cmd.Flags().StringSliceVar(
		&permissions,
		permissionsFlag,
		[]string{},
		fmt.Sprintf(
			"The file permissions (octal, e.g. %s for regular files or %s for secrets) to apply to the "+
				"source file at the same array index. Defaults to %s for all files.",
			file.RegularFileMode, file.SecretFileMode, file.RegularFileMode,
		),
	)

	cmd.Flags().BoolVar(
		&plus,
		plusFlag,
		false,
		"Use NGINX Plus",
	)

	cmd.MarkFlagsRequiredTogether(srcFlag, destFlag)

	return cmd
}

// FIXME(pleshakov): Remove this command once NGF min supported Kubernetes version supports sleep action in
// preStop hook.
// See https://github.com/kubernetes/enhancements/tree/4ec371d92dcd4f56a2ab18c8ba20bb85d8d20efe/keps/sig-node/3960-pod-lifecycle-sleep-action
//
//nolint:lll
func createSleepCommand() *cobra.Command {
	// flag names
	const durationFlag = "duration"
	// flag values
	var duration time.Duration

	cmd := &cobra.Command{
		Use:   "sleep",
		Short: "Sleep for specified duration and exit",
		Run: func(_ *cobra.Command, _ []string) {
			// It is expected that this command is run from lifecycle hook.
			// Because logs from hooks are not visible in the container logs, we don't log here at all.
			time.Sleep(duration)
		},
	}

	cmd.Flags().DurationVar(
		&duration,
		durationFlag,
		30*time.Second,
		"Set the duration of sleep. Must be parsable by https://pkg.go.dev/time#ParseDuration",
	)

	return cmd
}

func addEPPConnectionFlags(cmd *cobra.Command, disableTLS, tlsSkipVerify *bool, responsePhase *string) {
	cmd.Flags().BoolVar(
		disableTLS,
		endpointPickerDisableTLSFlag,
		false,
		"Disables TLS when connecting to the EndpointPicker. "+
			"Set to true only for development/testing or when using a service mesh for encryption.",
	)

	cmd.Flags().BoolVar(
		tlsSkipVerify,
		endpointPickerTLSSkipVerifyFlag,
		false,
		"Disables server certificate verification when connecting to the EndpointPicker. "+
			"If a BackendTLSPolicy is not defined and TLS is enabled, certificate verification is disabled.",
	)

	cmd.Flags().StringVar(
		responsePhase,
		eppResponsePhaseFlag,
		"notify",
		"EPP response processing phase (notify or headers). "+
			"Internal flag for conformance testing; do not use in production.",
	)
	// Hidden: not for production use.
	_ = cmd.Flags().MarkHidden(eppResponsePhaseFlag)

	// Chain after any existing PreRunE (e.g. PLM secret validation) rather than replacing it.
	existingPreRunE := cmd.PreRunE
	cmd.PreRunE = func(cmd *cobra.Command, args []string) error {
		if existingPreRunE != nil {
			if err := existingPreRunE(cmd, args); err != nil {
				return err
			}
		}

		switch *responsePhase {
		case "notify", "headers":
			return nil
		default:
			return fmt.Errorf(
				"invalid value %q for --%s: must be \"notify\" or \"headers\"",
				*responsePhase,
				eppResponsePhaseFlag,
			)
		}
	}
}

func parseFlags(flags *pflag.FlagSet) ([]string, []string) {
	var flagKeys, flagValues []string

	flags.VisitAll(
		func(flag *pflag.Flag) {
			flagKeys = append(flagKeys, flag.Name)

			if flag.Value.Type() == "bool" {
				flagValues = append(flagValues, flag.Value.String())
			} else {
				val := "user-defined"
				if flag.Value.String() == flag.DefValue {
					val = "default"
				}

				flagValues = append(flagValues, val)
			}
		},
	)

	return flagKeys, flagValues
}

func getBuildInfo() (commitHash string, commitTime string, dirtyBuild string) {
	commitHash = "unknown"
	commitTime = "unknown"
	dirtyBuild = "unknown"

	info, ok := debug.ReadBuildInfo()
	if !ok {
		return commitHash, commitTime, dirtyBuild
	}
	for _, kv := range info.Settings {
		switch kv.Key {
		case "vcs.revision":
			commitHash = kv.Value
		case "vcs.time":
			commitTime = kv.Value
		case "vcs.modified":
			dirtyBuild = kv.Value
		}
	}

	return commitHash, commitTime, dirtyBuild
}

func createGatewayPodConfig(version, svcName string) (config.GatewayPodConfig, error) {
	podUID, err := getValueFromEnv("POD_UID")
	if err != nil {
		return config.GatewayPodConfig{}, err
	}

	ns, err := getValueFromEnv("POD_NAMESPACE")
	if err != nil {
		return config.GatewayPodConfig{}, err
	}

	name, err := getValueFromEnv("POD_NAME")
	if err != nil {
		return config.GatewayPodConfig{}, err
	}

	instance, err := getValueFromEnv("INSTANCE_NAME")
	if err != nil {
		return config.GatewayPodConfig{}, err
	}

	image, err := getValueFromEnv("IMAGE_NAME")
	if err != nil {
		return config.GatewayPodConfig{}, err
	}

	c := config.GatewayPodConfig{
		ServiceName:  svcName,
		Namespace:    ns,
		Name:         name,
		UID:          podUID,
		InstanceName: instance,
		Version:      version,
		Image:        image,
	}

	return c, nil
}

func getValueFromEnv(key string) (string, error) {
	val := os.Getenv(key)
	if val == "" {
		return "", fmt.Errorf("environment variable %s not set", key)
	}

	return val, nil
}
