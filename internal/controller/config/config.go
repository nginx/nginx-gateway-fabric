package config

import (
	"time"

	"github.com/go-logr/logr"
	"go.uber.org/zap"
)

type RuntimeLogger struct {
	Flush  func()
	Logger logr.Logger
}

const DefaultNginxMetricsPort = int32(9113)

type Config struct {
	// PLMStorageConfig holds configuration for connecting to PLM's S3-compatible storage.
	// Nil when PLM is not configured.
	PLMStorageConfig *PLMStorageConfig
	// AtomicLevel is an atomically changeable, dynamic logging level.
	AtomicLevel zap.AtomicLevel
	// GatewayPodConfig contains information about this Pod.
	GatewayPodConfig GatewayPodConfig
	// RuntimeLogger is the configured logger and its best-effort flush hook.
	RuntimeLogger RuntimeLogger
	// SecretLabelSelector is an optional Kubernetes label selector expression to restrict which Secrets are watched
	// by the informer.
	SecretLabelSelector string
	// NGINXSCCName is the name of the SecurityContextConstraints for the NGINX Pods. Only applicable in OpenShift.
	NGINXSCCName string
	// AgentTLSSecretName is the name of the TLS Secret used by NGINX Agent to communicate with the control plane.
	AgentTLSSecretName string
	// ServerTLSDomain is the domain suffix used in the server TLS cert SAN and agent config host. Defaults to "svc".
	ServerTLSDomain string
	// ClusterDomain is the Kubernetes cluster DNS domain used for in-cluster Service URLs.
	// Defaults to "cluster.local".
	ClusterDomain string
	// ImageSource is the source of the NGINX Gateway image.
	ImageSource string
	// GatewayCtlrName is the name of this controller.
	GatewayCtlrName string
	// EPPResponsePhase controls the EPP response-tier mode ("notify" or "headers").
	// Hidden flag for conformance testing only.
	EPPResponsePhase string
	// ConfigName is the name of the NginxGateway resource for this controller.
	ConfigName string
	// GatewayClassName is the name of the GatewayClass resource that the Gateway will use.
	GatewayClassName string
	// UsageReportConfig specifies the NGINX Plus usage reporting configuration.
	UsageReportConfig UsageReportConfig
	// Flags contains the NGF command-line flag names and values.
	Flags Flags
	// NginxDockerSecretNames are the names of any Docker registry Secrets for the NGINX container.
	NginxDockerSecretNames []string
	// WatchNamespaces is the list of namespaces to watch for resources. If empty, all namespaces are watched.
	WatchNamespaces []string
	// SecretNamespaces is an optional list of namespaces to restrict which Secrets are watched by the informer.
	// If empty, Secrets are watched in the same namespaces as all other resources (see WatchNamespaces).
	// The controller's own namespace is always included.
	SecretNamespaces []string
	// NginxOneConsoleTelemetryConfig contains the configuration for NGINX One Console telemetry.
	NginxOneConsoleTelemetryConfig ManagementPlaneTelemetryConfig
	// NginxInstanceManagerTelemetryConfig contains the configuration for NGINX Instance Manager telemetry.
	NginxInstanceManagerTelemetryConfig ManagementPlaneTelemetryConfig
	// ProductTelemetryConfig contains the configuration for collecting product telemetry.
	ProductTelemetryConfig ProductTelemetryConfig
	// LeaderElection contains the configuration for leader election.
	LeaderElection LeaderElectionConfig
	// HealthConfig specifies the health probe config.
	HealthConfig HealthConfig
	// MetricsConfig specifies the metrics config.
	MetricsConfig MetricsConfig
	// Plus indicates whether NGINX Plus is being used.
	Plus bool
	// ExperimentalFeatures indicates if experimental features are enabled.
	ExperimentalFeatures bool
	// InferenceExtension indicates if Gateway API Inference Extension support is enabled.
	InferenceExtension bool
	// SnippetsFilters indicates if SnippetsFilters are enabled.
	SnippetsFilters bool
	// Snippets indicates if Snippets are enabled. This will enable both SnippetsFilter and SnippetsPolicy APIs.
	Snippets bool
	// PayloadProcessor indicates if the PayloadProcessor API is enabled. Opt-in; used for features such as Guardrails.
	PayloadProcessor bool
	// EndpointPickerDisableTLS indicates if TLS is disabled for EndpointPicker communication.
	EndpointPickerDisableTLS bool
	// EndpointPickerTLSSkipVerify indicates if secure verification is skipped for EndpointPicker communication.
	EndpointPickerTLSSkipVerify bool
	// ExternalLoadBalancer indicates if ExternalLoadBalancer support is enabled.
	ExternalLoadBalancer bool
	// TopologyAwareRouting indicates if TopologyAwareRouting support is enabled.
	TopologyAwareRouting bool
}

// PLMStorageConfig holds configuration for connecting to PLM's S3-compatible storage (SeaweedFS).
type PLMStorageConfig struct {
	// URL is the S3-compatible storage endpoint URL.
	URL string
	// CredentialsSecretName is the name of the Secret containing the S3 secret access key for PLM storage.
	CredentialsSecretName string
	// CASecretName is the name of the Secret containing the CA certificate for TLS verification.
	CASecretName string
	// ClientSSLSecretName is the name of the Secret containing client TLS cert/key for mutual TLS.
	ClientSSLSecretName string
	// SkipVerify disables TLS certificate verification (dev/test only).
	SkipVerify bool
}

// GatewayPodConfig contains information about this Pod.
type GatewayPodConfig struct {
	// ServiceName is the name of the Service that fronts this Pod.
	ServiceName string
	// Namespace is the namespace of this Pod.
	Namespace string
	// Name is the name of the Pod.
	Name string
	// UID is the UID of the Pod.
	UID string
	// InstanceName is the name used in the instance label.
	// Generally this will be the name of the Helm release.
	InstanceName string
	// Version is the running NGF version.
	Version string
	// Image is the image path of the Pod.
	Image string
}

// MetricsConfig specifies the metrics config.
type MetricsConfig struct {
	// Port is the port the metrics should be exposed on.
	Port int
	// Enabled is the flag for toggling metrics on or off.
	Enabled bool
	// Secure is the flag for toggling the metrics endpoint to https.
	Secure bool
}

// HealthConfig specifies the health probe config.
type HealthConfig struct {
	// Port is the port that the health probe server listens on.
	Port int
	// Enabled is the flag for toggling the health probe server on or off.
	Enabled bool
}

// LeaderElectionConfig contains the configuration for leader election.
type LeaderElectionConfig struct {
	// LockName holds the name of the leader election lock.
	LockName string
	// Identity is the unique name of the controller used for identifying the leader.
	Identity string
	// LeaseDuration is the duration that non-leader candidates will wait to force acquire leadership. This is
	// measured against time of last observed ack.
	LeaseDuration time.Duration
	// RenewDeadline is the duration that the acting leader will retry refreshing leadership before giving up.
	RenewDeadline time.Duration
	// RetryPeriod is the duration the LeaderElector clients should wait between action tries.
	RetryPeriod time.Duration
	// Enabled indicates whether leader election is enabled.
	Enabled bool
}

// ProductTelemetryConfig contains the configuration for collecting product telemetry.
type ProductTelemetryConfig struct {
	// Endpoint is the <host>:<port> of the telemetry service.
	Endpoint string
	// ReportPeriod is the period at which telemetry reports are sent.
	ReportPeriod time.Duration
	// EndpointInsecure controls if TLS should be used for the telemetry service.
	EndpointInsecure bool
	// Enabled is the flag for toggling the collection of product telemetry.
	Enabled bool
}

// EndpointPickerConfig holds the global TLS flags for EndpointPicker connections.
type EndpointPickerConfig struct {
	// ResponsePhase controls response processing: "notify" (without delaying the client) or
	// "headers" (wait for EPP's response-header mutations). Hidden; conformance only.
	ResponsePhase string
	// ClusterDomain is the Kubernetes cluster DNS domain used to build the EPP Service FQDN.
	// Defaults to "cluster.local".
	ClusterDomain string
	// DisableTLS disables TLS entirely; the EPP connection uses plaintext.
	DisableTLS bool
	// SkipVerify uses TLS but skips certificate verification.
	SkipVerify bool
}

// UsageReportConfig contains the configuration for NGINX Plus usage reporting.
type UsageReportConfig struct {
	// SecretName is the name of the Secret containing the server credentials.
	SecretName string
	// ClientSSLSecretName is the name of the Secret containing client certificate/key.
	ClientSSLSecretName string
	// CASecretName is the name of the Secret containing the CA certificate.
	CASecretName string
	// Endpoint is the endpoint of the reporting server.
	Endpoint string
	// Resolver is the nameserver for resolving the Endpoint.
	Resolver string
	// ProxyHost is the host of the proxy server.
	ProxyHost string
	// ProxyCredentialsSecretName is the name of the Secret containing the proxy credentials.
	ProxyCredentialsSecretName string
	// SkipVerify controls whether the nginx verifies the server certificate.
	SkipVerify bool
	// EnforceInitialReport controls whether the initial NGINX Plus licensing report is enforced.
	EnforceInitialReport bool
}

// Flags contains the NGF command-line flag names and values.
// Flag Names and Values are paired based off of index in slice.
type Flags struct {
	// Names contains the name of the flag.
	Names []string
	// Values contains the value of the flag in string form.
	// Each Value will be either true or false for boolean flags and default or user-defined for non-boolean flags.
	Values []string
}

// ManagementPlaneTelemetryConfig contains the configuration for management plane telemetry
// such as NGINX One Console or NGINX Instance Manager.
type ManagementPlaneTelemetryConfig struct {
	// DataplaneKeySecretName is the name of the Secret containing the dataplane key.
	DataplaneKeySecretName string
	// EndpointHost is the host of the telemetry endpoint.
	EndpointHost string
	// EndpointPort is the port of the telemetry endpoint.
	EndpointPort int
	// EndpointTLSSkipVerify specifies whether to skip TLS verification for the telemetry endpoint.
	EndpointTLSSkipVerify bool
}
