package telemetry

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strings"

	tel "github.com/nginx/telemetry-exporter/pkg/telemetry"
	appsv1 "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	k8sversion "k8s.io/apimachinery/pkg/util/version"
	"sigs.k8s.io/controller-runtime/pkg/client"

	ngfAPIv1alpha1 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/config"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/dataplane"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/kinds"
)

//go:generate go tool moq -skip-ensure -pkg telemetryfakes -out telemetryfakes/fake_graph_getter.go . GraphGetter

// GraphGetter gets the latest Graph.
type GraphGetter interface {
	GetLatestGraph() *graph.Graph
}

//go:generate go tool moq -skip-ensure -pkg telemetryfakes -out telemetryfakes/fake_configuration_getter.go . ConfigurationGetter

// ConfigurationGetter gets the latest Configuration.
type ConfigurationGetter interface {
	GetLatestConfiguration() []*dataplane.Configuration
}

// Data is telemetry data.
//
//go:generate go run -tags generator github.com/nginx/telemetry-exporter/cmd/generator -type=Data -scheme -scheme-protocol=NGFProductTelemetry -scheme-df-datatype=ngf-product-telemetry
type Data struct { //nolint //required to skip golangci-lint-full fieldalignment
	// ImageSource tells whether the image was built by GitHub or locally (values are 'gha', 'local', or 'unknown')
	ImageSource string
	tel.Data    // embedding is required by the generator.
	// FlagNames contains the command-line flag names.
	FlagNames []string
	// FlagValues contains the values of the command-line flags, where each value corresponds to the flag from FlagNames
	// at the same index.
	// Each value is either 'true' or 'false' for boolean flags and 'default' or 'user-defined' for non-boolean flags.
	FlagValues []string
	// SnippetsFiltersDirectives contains the directive-context strings of all applied SnippetsFilters.
	// Both lists are ordered first by count, then by lexicographical order of the context string,
	// then lastly by directive string.
	SnippetsFiltersDirectives []string
	// SnippetsFiltersDirectivesCount contains the count of the directive-context strings, where each count
	// corresponds to the string from SnippetsFiltersDirectives at the same index.
	// Both lists are ordered first by count, then by lexicographical order of the context string,
	// then lastly by directive string.
	SnippetsFiltersDirectivesCount []int64
	NGFResourceCounts              // embedding is required by the generator.
	// NginxPodCount is the total number of Nginx data plane Pods.
	NginxPodCount int64
	// ControlPlanePodCount is the total number of NGF control plane Pods.
	ControlPlanePodCount int64
	// NginxOneConnectionEnabled is a boolean that indicates whether the connection to the Nginx One Console is enabled.
	NginxOneConnectionEnabled bool
	// BuildOS is the base operating system the control plane was built on (e.g. alpine, ubi).
	BuildOS string
	// SnippetsPoliciesDirectives contains the directive-context strings of all applied SnippetsPolicy.
	// Both lists are ordered first by count, then by lexicographical order of the context string,
	// then lastly by directive string.
	SnippetsPoliciesDirectives []string
	// SnippetsPoliciesDirectivesCount contains the count of the directive-context strings, where each count
	// corresponds to the string from SnippetsPoliciesDirectives at the same index.
	// Both lists are ordered first by count, then by lexicographical order of the context string,
	// then lastly by directive string.
	SnippetsPoliciesDirectivesCount []int64
}

// NGFResourceCounts stores the counts of all relevant resources that NGF processes and generates configuration from.
//
//go:generate go run -tags generator github.com/nginx/telemetry-exporter/cmd/generator -type=NGFResourceCounts
type NGFResourceCounts struct {
	// GatewayCount is the number of relevant Gateways.
	GatewayCount int64
	// GatewayClassCount is the number of relevant GatewayClasses.
	GatewayClassCount int64
	// HTTPRouteCount is the number of relevant HTTPRoutes.
	HTTPRouteCount int64
	// TLSRouteCount is the number of relevant TLSRoutes.
	TLSRouteCount int64
	// SecretCount is the number of relevant Secrets.
	SecretCount int64
	// ServiceCount is the number of relevant Services.
	ServiceCount int64
	// EndpointCount include the total count of Endpoints(IP:port) across all referenced services.
	EndpointCount int64
	// GRPCRouteCount is the number of relevant GRPCRoutes.
	GRPCRouteCount int64
	// BackendTLSPolicyCount is the number of relevant BackendTLSPolicies.
	BackendTLSPolicyCount int64
	// GatewayAttachedClientSettingsPolicyCount is the number of relevant ClientSettingsPolicies
	// attached at the Gateway level.
	GatewayAttachedClientSettingsPolicyCount int64
	// RouteAttachedClientSettingsPolicyCount is the number of relevant ClientSettingsPolicies attached at the Route level.
	RouteAttachedClientSettingsPolicyCount int64
	// ObservabilityPolicyCount is the number of relevant ObservabilityPolicies.
	ObservabilityPolicyCount int64
	// NginxProxyCount is the number of NginxProxies.
	NginxProxyCount int64
	// SnippetsFilterCount is the number of SnippetsFilters.
	SnippetsFilterCount int64
	// UpstreamSettingsPolicyCount is the number of UpstreamSettingsPolicies.
	UpstreamSettingsPolicyCount int64
	// GatewayAttachedNpCount is the total number of NginxProxy resources that are attached to a Gateway.
	GatewayAttachedNpCount int64
	// GatewayAttachedRateLimitPolicyCount is the number of RateLimitPolicy resources attached at the Gateway level.
	GatewayAttachedRateLimitPolicyCount int64
	// RouteAttachedRateLimitPolicyCount is the number of RateLimitPolicy resources attached at the Route level.
	RouteAttachedRateLimitPolicyCount int64
	// AuthenticationFilterCount is the number of AuthenticationFilters.
	AuthenticationFilterCount int64
	// SnippetsPolicyCount is the number of SnippetsPolicies.
	SnippetsPolicyCount int64
	// TCPRouteCount is the number of relevant TCPRoutes.
	TCPRouteCount int64
	// UDPRouteCount is the number of relevant UDPRoutes.
	UDPRouteCount int64
	// InferencePoolCount is the number of InferencePools that are referenced by at least one Route.
	InferencePoolCount int64
	// GatewayAttachedProxySettingsPolicyCount is the number of relevant ProxySettingsPolicies
	// attached at the Gateway level.
	GatewayAttachedProxySettingsPolicyCount int64
	// RouteAttachedProxySettingsPolicyCount is the number of relevant ProxySettingsPolicies
	// attached at the Route level.
	RouteAttachedProxySettingsPolicyCount int64
	// GatewayAttachedPayloadProcessorPolicyCount is the number of PayloadProcessor
	// policies attached at the Gateway level.
	GatewayAttachedPayloadProcessorPolicyCount int64
	// RouteAttachedPayloadProcessorPolicyCount is the number of PayloadProcessor
	// policies attached at the Route level.
	RouteAttachedPayloadProcessorPolicyCount int64
	// GatewayAttachedWAFPolicyCount is the number of WAFPolicy resources
	// attached at the Gateway level.
	GatewayAttachedWAFPolicyCount int64
	// RouteAttachedWAFPolicyCount is the number of WAFPolicy resources
	// attached at the Route level.
	RouteAttachedWAFPolicyCount int64
	// WAFEnabledGatewayCount is the number of Gateways with WAF enabled on their effective NginxProxy.
	WAFEnabledGatewayCount int64
	// HTTPWAFPolicyCount is the number of WAFPolicies with HTTP source type.
	HTTPWAFPolicyCount int64
	// NIMWAFPolicyCount is the number of WAFPolicies with NIM source type.
	NIMWAFPolicyCount int64
	// N1CWAFPolicyCount is the number of WAFPolicies with N1C source type.
	N1CWAFPolicyCount int64
	// PLMWAFPolicyCount is the number of WAFPolicies with PLM source type.
	PLMWAFPolicyCount int64
	// ListenerSetCount is the number of relevant ListenerSets.
	ListenerSetCount int64
	// ExternalLoadBalancerCount is the number of relevant ExternalLoadBalancers.
	ExternalLoadBalancerCount int64
	// GatewayAttachedAccessPolicyCount is the number of AccessPolicy resources attached at the Gateway level.
	GatewayAttachedAccessPolicyCount int64
	// RouteAttachedAccessPolicyCount is the number of AccessPolicy resources attached at the Route level.
	RouteAttachedAccessPolicyCount int64
}

func (rc *NGFResourceCounts) CountPolicies(g *graph.Graph) {
	rc.BackendTLSPolicyCount = int64(len(g.BackendTLSPolicies))

	for policyKey, policy := range g.NGFPolicies {
		switch policyKey.GVK.Kind {
		case kinds.ClientSettingsPolicy:
			gatewayCount, routeCount := countPolicyTargetRefs(policy)
			rc.GatewayAttachedClientSettingsPolicyCount += gatewayCount
			rc.RouteAttachedClientSettingsPolicyCount += routeCount
		case kinds.RateLimitPolicy:
			gatewayCount, routeCount := countPolicyTargetRefs(policy)
			rc.GatewayAttachedRateLimitPolicyCount += gatewayCount
			rc.RouteAttachedRateLimitPolicyCount += routeCount
		case kinds.SnippetsPolicy:
			rc.SnippetsPolicyCount++
		case kinds.ObservabilityPolicy:
			rc.ObservabilityPolicyCount++
		case kinds.UpstreamSettingsPolicy:
			rc.UpstreamSettingsPolicyCount++
		case kinds.WAFPolicy:
			gatewayCount, routeCount := countPolicyTargetRefs(policy)
			rc.GatewayAttachedWAFPolicyCount += gatewayCount
			rc.RouteAttachedWAFPolicyCount += routeCount
			rc.countWAFPolicySourceType(policy)
		case kinds.ProxySettingsPolicy:
			gatewayCount, routeCount := countPolicyTargetRefs(policy)
			rc.GatewayAttachedProxySettingsPolicyCount += gatewayCount
			rc.RouteAttachedProxySettingsPolicyCount += routeCount
		case kinds.PayloadProcessor:
			gatewayCount, routeCount := countPolicyTargetRefs(policy)
			rc.GatewayAttachedPayloadProcessorPolicyCount += gatewayCount
			rc.RouteAttachedPayloadProcessorPolicyCount += routeCount
		case kinds.AccessPolicy:
			gatewayCount, routeCount := countPolicyTargetRefs(policy)
			rc.GatewayAttachedAccessPolicyCount += gatewayCount
			rc.RouteAttachedAccessPolicyCount += routeCount
		}
	}
}

// countWAFPolicySourceType increments the per-source-type WAFPolicy counters based on the policy's
// configured source type.
func (rc *NGFResourceCounts) countWAFPolicySourceType(policy *graph.Policy) {
	wafPolicy, ok := policy.Source.(*ngfAPIv1alpha1.WAFPolicy)
	if !ok || wafPolicy == nil {
		return
	}

	switch wafPolicy.Spec.Type {
	case ngfAPIv1alpha1.PolicySourceTypeHTTP:
		rc.HTTPWAFPolicyCount++
	case ngfAPIv1alpha1.PolicySourceTypeNIM:
		rc.NIMWAFPolicyCount++
	case ngfAPIv1alpha1.PolicySourceTypeN1C:
		rc.N1CWAFPolicyCount++
	case ngfAPIv1alpha1.PolicySourceTypePLM:
		rc.PLMWAFPolicyCount++
	}
}

// countPolicyTargetRefs counts the number of TargetRefs in the policy that reference Gateways and Routes, respectively.
// Returns the gateway and route counts, in that order.
func countPolicyTargetRefs(policy *graph.Policy) (gatewayTargetRefCount int64, routeTargetRefCount int64) {
	if len(policy.TargetRefs) == 0 {
		return 0, 0
	}

	for _, targetRef := range policy.TargetRefs {
		switch targetRef.Kind {
		case kinds.Gateway:
			gatewayTargetRefCount++
		case kinds.HTTPRoute, kinds.GRPCRoute, kinds.MCPRoute:
			routeTargetRefCount++
		}
	}

	return gatewayTargetRefCount, routeTargetRefCount
}

func (rc *NGFResourceCounts) CountFilters(g *graph.Graph) {
	rc.AuthenticationFilterCount = int64(len(g.AuthenticationFilters))
	rc.SnippetsFilterCount = int64(len(g.SnippetsFilters))
}

// DataCollectorConfig holds configuration parameters for DataCollectorImpl.
type DataCollectorConfig struct {
	// K8sClientReader is a Kubernetes API client Reader.
	K8sClientReader client.Reader
	// GraphGetter allows us to get the Graph.
	GraphGetter GraphGetter
	// ConfigurationGetter allows us to get the Configuration.
	ConfigurationGetter ConfigurationGetter
	// PodNSName is the NamespacedName of the NGF Pod.
	PodNSName types.NamespacedName
	// Version is the NGF version.
	Version string
	// ImageSource is the source of the NGF image.
	ImageSource string
	// BuildOS is the base operating system the control plane was built on (e.g. alpine, ubi).
	BuildOS string
	// Flags contains the command-line NGF flag keys and values.
	Flags config.Flags
	// NginxOneConsoleConnection is a boolean that indicates whether the connection to the Nginx One Console is enabled.
	NginxOneConsoleConnection bool
}

// DataCollectorImpl is am implementation of DataCollector.
type DataCollectorImpl struct {
	cfg DataCollectorConfig
}

// NewDataCollectorImpl creates a new DataCollectorImpl for a telemetry Job.
func NewDataCollectorImpl(
	cfg DataCollectorConfig,
) *DataCollectorImpl {
	return &DataCollectorImpl{
		cfg: cfg,
	}
}

// Collect collects and returns telemetry Data.
func (c DataCollectorImpl) Collect(ctx context.Context) (Data, error) {
	g := c.cfg.GraphGetter.GetLatestGraph()
	if g == nil {
		return Data{}, errors.New("failed to collect telemetry data: latest graph cannot be nil")
	}

	clusterInfo, err := CollectClusterInformation(ctx, c.cfg.K8sClientReader)
	if err != nil {
		return Data{}, fmt.Errorf("failed to collect cluster information: %w", err)
	}

	graphResourceCount := collectGraphResourceCount(g, c.cfg.ConfigurationGetter)

	replicaSet, err := getPodReplicaSet(ctx, c.cfg.K8sClientReader, c.cfg.PodNSName)
	if err != nil {
		return Data{}, fmt.Errorf("failed to get replica set for pod %v: %w", c.cfg.PodNSName, err)
	}

	replicaCount, err := getReplicas(replicaSet)
	if err != nil {
		return Data{}, fmt.Errorf("failed to collect NGF replica count: %w", err)
	}

	_, deploymentID, err := getDeploymentNameAndID(replicaSet)
	if err != nil {
		return Data{}, fmt.Errorf("failed to get NGF deploymentID: %w", err)
	}

	// List of distinct NGINX directives and their counts from SnippetsFilters, and SnippetsPolicy.
	snippetsFiltersDirectives, snippetsFiltersDirectivesCount := collectSnippetsFilterDirectives(g)
	snippetsPoliciesDirectives, snippetsPoliciesDirectivesCount := collectSnippetsPoliciesDirectives(g)

	nginxPodCount := getNginxPodCount(g, clusterInfo.NodeCount)

	buildOs := os.Getenv("BUILD_OS")
	if buildOs == "" {
		buildOs = "alpine"
	}

	data := Data{
		Data: tel.Data{
			ProjectName:         "NGF",
			ProjectVersion:      c.cfg.Version,
			ProjectArchitecture: runtime.GOARCH,
			ClusterID:           clusterInfo.ClusterID,
			ClusterVersion:      clusterInfo.Version,
			ClusterPlatform:     clusterInfo.Platform,
			InstallationID:      deploymentID,
			ClusterNodeCount:    int64(clusterInfo.NodeCount),
		},
		NGFResourceCounts:               graphResourceCount,
		ImageSource:                     c.cfg.ImageSource,
		BuildOS:                         buildOs,
		FlagNames:                       c.cfg.Flags.Names,
		FlagValues:                      c.cfg.Flags.Values,
		SnippetsFiltersDirectives:       snippetsFiltersDirectives,
		SnippetsFiltersDirectivesCount:  snippetsFiltersDirectivesCount,
		SnippetsPoliciesDirectives:      snippetsPoliciesDirectives,
		SnippetsPoliciesDirectivesCount: snippetsPoliciesDirectivesCount,
		NginxPodCount:                   nginxPodCount,
		ControlPlanePodCount:            int64(replicaCount),
		NginxOneConnectionEnabled:       c.cfg.NginxOneConsoleConnection,
	}

	return data, nil
}

func collectGraphResourceCount(
	g *graph.Graph,
	configurationGetter ConfigurationGetter,
) NGFResourceCounts {
	ngfResourceCounts := NGFResourceCounts{}
	configs := configurationGetter.GetLatestConfiguration()

	ngfResourceCounts.GatewayClassCount = int64(len(g.IgnoredGatewayClasses))
	if g.GatewayClass != nil {
		ngfResourceCounts.GatewayClassCount++
	}

	ngfResourceCounts.GatewayCount = int64(len(g.Gateways))

	routeCounts := computeRouteCount(g.Routes, g.L4Routes)
	ngfResourceCounts.HTTPRouteCount = routeCounts.HTTPRouteCount
	ngfResourceCounts.GRPCRouteCount = routeCounts.GRPCRouteCount
	ngfResourceCounts.TLSRouteCount = routeCounts.TLSRouteCount
	ngfResourceCounts.TCPRouteCount = routeCounts.TCPRouteCount
	ngfResourceCounts.UDPRouteCount = routeCounts.UDPRouteCount

	ngfResourceCounts.SecretCount = int64(len(g.ReferencedSecrets))
	ngfResourceCounts.ServiceCount = int64(len(g.ReferencedServices))

	for _, cfg := range configs {
		for _, upstream := range cfg.Upstreams {
			if upstream.ErrorMsg == "" {
				ngfResourceCounts.EndpointCount += int64(len(upstream.Endpoints))
			}
		}
	}

	ngfResourceCounts.CountPolicies(g)
	ngfResourceCounts.CountFilters(g)

	ngfResourceCounts.NginxProxyCount = int64(len(g.ReferencedNginxProxies))

	var gatewayAttachedNPCount int64
	if g.GatewayClass != nil && g.GatewayClass.NginxProxy != nil {
		gatewayClassNP := g.GatewayClass.NginxProxy
		for _, np := range g.ReferencedNginxProxies {
			if np != gatewayClassNP {
				gatewayAttachedNPCount++
			}
		}
	}

	ngfResourceCounts.GatewayAttachedNpCount = gatewayAttachedNPCount
	ngfResourceCounts.ListenerSetCount = int64(len(g.ListenerSets))
	ngfResourceCounts.ExternalLoadBalancerCount = int64(len(g.ExternalLoadBalancers))

	ngfResourceCounts.InferencePoolCount = int64(len(g.ReferencedInferencePools))

	ngfResourceCounts.WAFEnabledGatewayCount = int64(0)
	for _, gateway := range g.Gateways {
		if graph.WAFEnabledForNginxProxy(gateway.EffectiveNginxProxy) {
			ngfResourceCounts.WAFEnabledGatewayCount++
		}
	}

	return ngfResourceCounts
}

type RouteCounts struct {
	HTTPRouteCount int64
	GRPCRouteCount int64
	TLSRouteCount  int64
	TCPRouteCount  int64
	UDPRouteCount  int64
}

func computeRouteCount(
	routes map[graph.RouteKey]*graph.L7Route,
	l4routes map[graph.L4RouteKey]*graph.L4Route,
) RouteCounts {
	httpRouteCount := int64(0)
	grpcRouteCount := int64(0)
	tlsRouteCount := int64(0)
	tcpRouteCount := int64(0)
	udpRouteCount := int64(0)

	for _, r := range routes {
		if r.RouteType == graph.RouteTypeHTTP {
			httpRouteCount++
		}
		if r.RouteType == graph.RouteTypeGRPC {
			grpcRouteCount++
		}
	}

	for _, r := range l4routes {
		switch r.RouteType {
		case graph.RouteTypeTLS:
			tlsRouteCount++
		case graph.RouteTypeTCP:
			tcpRouteCount++
		case graph.RouteTypeUDP:
			udpRouteCount++
		}
	}

	return RouteCounts{
		HTTPRouteCount: httpRouteCount,
		GRPCRouteCount: grpcRouteCount,
		TLSRouteCount:  tlsRouteCount,
		TCPRouteCount:  tcpRouteCount,
		UDPRouteCount:  udpRouteCount,
	}
}

// getPodReplicaSet returns the replicaset for the provided Pod.
func getPodReplicaSet(
	ctx context.Context,
	k8sClient client.Reader,
	podNSName types.NamespacedName,
) (*appsv1.ReplicaSet, error) {
	var pod v1.Pod
	if err := k8sClient.Get(
		ctx,
		types.NamespacedName{Namespace: podNSName.Namespace, Name: podNSName.Name},
		&pod,
	); err != nil {
		return nil, fmt.Errorf("failed to get NGF Pod: %w", err)
	}

	podOwnerRefs := pod.GetOwnerReferences()
	if len(podOwnerRefs) != 1 {
		return nil, fmt.Errorf("expected one owner reference of the NGF Pod, got %d", len(podOwnerRefs))
	}

	if podOwnerRefs[0].Kind != "ReplicaSet" {
		return nil, fmt.Errorf("expected pod owner reference to be ReplicaSet, got %s", podOwnerRefs[0].Kind)
	}

	var replicaSet appsv1.ReplicaSet
	if err := k8sClient.Get(
		ctx,
		types.NamespacedName{Namespace: podNSName.Namespace, Name: podOwnerRefs[0].Name},
		&replicaSet,
	); err != nil {
		return nil, fmt.Errorf("failed to get NGF Pod's ReplicaSet: %w", err)
	}

	return &replicaSet, nil
}

func getReplicas(replicaSet *appsv1.ReplicaSet) (int, error) {
	if replicaSet.Spec.Replicas == nil {
		return 0, errors.New("replica set replicas was nil")
	}

	return int(*replicaSet.Spec.Replicas), nil
}

// getDeploymentNameAndID gets the deployment name and ID of the provided ReplicaSet.
func getDeploymentNameAndID(replicaSet *appsv1.ReplicaSet) (string, string, error) {
	replicaOwnerRefs := replicaSet.GetOwnerReferences()
	if len(replicaOwnerRefs) != 1 {
		return "", "", fmt.Errorf("expected one owner reference of the NGF ReplicaSet, got %d", len(replicaOwnerRefs))
	}

	if replicaOwnerRefs[0].Kind != "Deployment" {
		return "", "", fmt.Errorf("expected replicaSet owner reference to be Deployment, got %s", replicaOwnerRefs[0].Kind)
	}

	if replicaOwnerRefs[0].UID == "" {
		return "", "", fmt.Errorf("expected replicaSet owner reference to have a UID")
	}

	return replicaOwnerRefs[0].Name, string(replicaOwnerRefs[0].UID), nil
}

// collectClusterID gets the UID of the kube-system namespace.
func collectClusterID(ctx context.Context, k8sClient client.Reader) (string, error) {
	key := types.NamespacedName{
		Name: metav1.NamespaceSystem,
	}
	var kubeNamespace v1.Namespace
	if err := k8sClient.Get(ctx, key, &kubeNamespace); err != nil {
		return "", fmt.Errorf("failed to get kube-system namespace: %w", err)
	}
	return string(kubeNamespace.GetUID()), nil
}

type ClusterInformation struct {
	Platform  string
	Version   string
	ClusterID string
	NodeCount int
}

// CollectClusterInformation collects information about the cluster.
func CollectClusterInformation(ctx context.Context, k8sClient client.Reader) (ClusterInformation, error) {
	var clusterInfo ClusterInformation

	var nodes v1.NodeList
	if err := k8sClient.List(ctx, &nodes); err != nil {
		return ClusterInformation{}, fmt.Errorf("failed to get NodeList: %w", err)
	}

	nodeCount := len(nodes.Items)
	if nodeCount == 0 {
		return ClusterInformation{}, errors.New("failed to collect cluster information: NodeList length is zero")
	}
	clusterInfo.NodeCount = nodeCount

	node := nodes.Items[0]

	kubeletVersion := node.Status.NodeInfo.KubeletVersion
	version, err := k8sversion.ParseGeneric(kubeletVersion)
	if err != nil {
		clusterInfo.Version = "unknown"
	} else {
		clusterInfo.Version = version.String()
	}

	var namespaces v1.NamespaceList
	if err = k8sClient.List(ctx, &namespaces); err != nil {
		return ClusterInformation{}, fmt.Errorf("failed to collect cluster information: %w", err)
	}

	clusterInfo.Platform = getPlatform(node, namespaces)

	var clusterID string
	clusterID, err = collectClusterID(ctx, k8sClient)
	if err != nil {
		return ClusterInformation{}, fmt.Errorf("failed to collect cluster information: %w", err)
	}
	clusterInfo.ClusterID = clusterID

	return clusterInfo, nil
}

type sfDirectiveContext struct {
	directive string
	context   string
}

func parseNginxContext(ctx ngfAPIv1alpha1.NginxContext) string {
	switch ctx {
	case ngfAPIv1alpha1.NginxContextMain:
		return "main"
	case ngfAPIv1alpha1.NginxContextHTTP:
		return "http"
	case ngfAPIv1alpha1.NginxContextHTTPServer:
		return "server"
	case ngfAPIv1alpha1.NginxContextHTTPServerLocation:
		return "location"
	default:
		return "unknown"
	}
}

func collectSnippetsFilterDirectives(g *graph.Graph) ([]string, []int64) {
	directiveContextMap := make(map[sfDirectiveContext]int)

	for _, sf := range g.SnippetsFilters {
		if sf == nil {
			continue
		}

		for nginxContext, snippetValue := range sf.Snippets {
			directives := parseSnippetValueIntoDirectives(snippetValue)
			for _, directive := range directives {
				directiveContext := sfDirectiveContext{
					directive: directive,
					context:   parseNginxContext(nginxContext),
				}
				directiveContextMap[directiveContext]++
			}
		}
	}

	return parseDirectiveContextMapIntoLists(directiveContextMap)
}

func collectSnippetsPoliciesDirectives(g *graph.Graph) ([]string, []int64) {
	directiveContextMap := make(map[sfDirectiveContext]int)

	// Build a set of existing gateways to validate target references.
	gatewaySet := make(map[types.NamespacedName]struct{}, len(g.Gateways))
	for nsName := range g.Gateways {
		gatewaySet[nsName] = struct{}{}
	}

	// Deduplicate policies by resource name.
	// Avoids double counting when targeting multiple gateways.
	processedPolicies := make(map[types.NamespacedName]struct{})
	for policyKey, policy := range g.NGFPolicies {
		if policyKey.GVK.Kind != kinds.SnippetsPolicy {
			continue
		}
		sp, ok := policy.Source.(*ngfAPIv1alpha1.SnippetsPolicy)
		if !ok || sp == nil {
			continue
		}

		// Deduplicate by policy resource name.
		if _, seen := processedPolicies[policyKey.NsName]; seen {
			continue
		}

		// Policy is considered attached when targeting at least one Gateway.
		attached := false
		for _, tr := range policy.TargetRefs {
			if tr.Kind == kinds.Gateway {
				if _, exists := gatewaySet[tr.Nsname]; exists {
					attached = true
					break
				}
			}
		}
		if !attached {
			continue
		}
		processedPolicies[policyKey.NsName] = struct{}{}
		for _, snippet := range sp.Spec.Snippets {
			directives := parseSnippetValueIntoDirectives(snippet.Value)
			for _, directive := range directives {
				directiveContext := sfDirectiveContext{
					directive: directive,
					context:   parseNginxContext(snippet.Context),
				}
				directiveContextMap[directiveContext]++
			}
		}
	}

	return parseDirectiveContextMapIntoLists(directiveContextMap)
}

func parseSnippetValueIntoDirectives(snippetValue string) []string {
	separatedDirectives := strings.Split(snippetValue, ";")
	directives := make([]string, 0, len(separatedDirectives))

	for _, directive := range separatedDirectives {
		// the strings.TrimSpace is needed in the case of multi-line NGINX Snippet values
		directive = strings.Split(strings.TrimSpace(directive), " ")[0]

		// splitting on the delimiting character can result in a directive being empty or a space/newline character,
		// so we check here to ensure it's not
		if directive != "" {
			directives = append(directives, directive)
		}
	}

	return directives
}

// parseDirectiveContextMapIntoLists returns two same-length lists where the elements at each corresponding index
// are paired together.
// The first list contains strings which are the NGINX directive and context of a Snippet joined with a hyphen.
// The second list contains ints which are the count of total same directive-context values of the first list.
// Both lists are ordered first by count, then by lexicographical order of the context string,
// then lastly by directive string.
func parseDirectiveContextMapIntoLists(directiveContextMap map[sfDirectiveContext]int) ([]string, []int64) {
	type sfDirectiveContextCount struct {
		directive, context string
		count              int64
	}

	kvPairs := make([]sfDirectiveContextCount, 0, len(directiveContextMap))

	for k, v := range directiveContextMap {
		kvPairs = append(kvPairs, sfDirectiveContextCount{k.directive, k.context, int64(v)})
	}

	sort.Slice(kvPairs, func(i, j int) bool {
		if kvPairs[i].count == kvPairs[j].count {
			if kvPairs[i].context == kvPairs[j].context {
				return kvPairs[i].directive < kvPairs[j].directive
			}
			return kvPairs[i].context < kvPairs[j].context
		}
		return kvPairs[i].count > kvPairs[j].count
	})

	directiveContextList := make([]string, len(kvPairs))
	countList := make([]int64, len(kvPairs))

	for i, pair := range kvPairs {
		directiveContextList[i] = pair.directive + "-" + pair.context
		countList[i] = pair.count
	}

	return directiveContextList, countList
}

func getNginxPodCount(g *graph.Graph, nodeCount int) int64 {
	var count int64
	for _, gateway := range g.Gateways {
		replicas := int64(1)

		np := gateway.EffectiveNginxProxy
		if np != nil && np.Kubernetes != nil {
			if np.Kubernetes.Deployment != nil && np.Kubernetes.Deployment.Replicas != nil {
				replicas = int64(*np.Kubernetes.Deployment.Replicas)
			} else if np.Kubernetes.DaemonSet != nil {
				replicas = int64(nodeCount)
			}
		}

		count += replicas
	}

	return count
}
