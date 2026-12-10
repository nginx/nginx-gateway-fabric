package controller

import (
	"errors"
	"testing"

	"github.com/go-logr/logr"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	certificatesv1 "k8s.io/api/certificates/v1"
	apiv1 "k8s.io/api/core/v1"
	discoveryV1 "k8s.io/api/discovery/v1"
	policyv1 "k8s.io/api/policy/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apiext "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/client-go/rest"
	k8sEvents "k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	crconfig "sigs.k8s.io/controller-runtime/pkg/config"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	inference "sigs.k8s.io/gateway-api-inference-extension/api/v1"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
	gatewayv1beta1 "sigs.k8s.io/gateway-api/apis/v1beta1"

	ngfAPIv1alpha1 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	ngfAPIv1alpha2 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha2"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/config"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/crd/crdfakes"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent"
	agentgrpc "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/agent/grpc"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph/shared/secrets"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/status"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/kinds"
	ngftypes "github.com/nginx/nginx-gateway-fabric/v2/internal/framework/types"
)

func TestPrepareFirstEventBatchPreparerArgs(t *testing.T) {
	t.Parallel()
	const gcName = "nginx"

	partialObjectMetadataList := &metav1.PartialObjectMetadataList{}
	partialObjectMetadataList.SetGroupVersionKind(
		schema.GroupVersionKind{
			Group:   apiext.GroupName,
			Version: "v1",
			Kind:    "CustomResourceDefinition",
		},
	)
	apPolicyList := kinds.NewAPPolicyList()
	apLogConfList := kinds.NewAPLogConfList()

	tests := []struct {
		discoveredCRDs      map[string]bool
		name                string
		expectedObjects     []client.Object
		expectedObjectLists []client.ObjectList
		cfg                 config.Config
	}{
		{
			name: "includes PLM resources when CRDs are discovered",
			cfg: config.Config{
				GatewayClassName: gcName,
			},
			discoveredCRDs: map[string]bool{
				"ReferenceGrant": true,
				kinds.APPolicy:   true,
				kinds.APLogConf:  true,
			},
			expectedObjects: []client.Object{
				&gatewayv1.GatewayClass{ObjectMeta: metav1.ObjectMeta{Name: "nginx"}},
			},
			expectedObjectLists: []client.ObjectList{
				&apiv1.ServiceList{},
				&apiv1.SecretList{},
				&apiv1.NamespaceList{},
				&discoveryV1.EndpointSliceList{},
				&gatewayv1.HTTPRouteList{},
				&apiv1.ConfigMapList{},
				&gatewayv1.ReferenceGrantList{},
				&ngfAPIv1alpha2.NginxProxyList{},
				&gatewayv1.GRPCRouteList{},
				&ngfAPIv1alpha1.MCPRouteList{},
				&ngfAPIv1alpha1.ClientSettingsPolicyList{},
				&ngfAPIv1alpha2.ObservabilityPolicyList{},
				&ngfAPIv1alpha1.ProxySettingsPolicyList{},
				&ngfAPIv1alpha1.UpstreamSettingsPolicyList{},
				&ngfAPIv1alpha1.AuthenticationFilterList{},
				&ngfAPIv1alpha1.AccessPolicyList{},
				&ngfAPIv1alpha1.RateLimitPolicyList{},
				&ngfAPIv1alpha1.WAFPolicyList{},
				partialObjectMetadataList,
				apPolicyList,
				apLogConfList,
				&gatewayv1.GatewayList{},
			},
		},
		{
			name: "base case with BackendTLSPolicy v1 and ListenerSet",
			cfg: config.Config{
				GatewayClassName: gcName,
			},
			discoveredCRDs: map[string]bool{
				"BackendTLSPolicy": true,
				"ListenerSet":      true,
				"ReferenceGrant":   true,
				"TCPRoute":         true,
				"UDPRoute":         true,
			},
			expectedObjects: []client.Object{
				&gatewayv1.GatewayClass{ObjectMeta: metav1.ObjectMeta{Name: "nginx"}},
			},
			expectedObjectLists: []client.ObjectList{
				&apiv1.ServiceList{},
				&apiv1.SecretList{},
				&apiv1.NamespaceList{},
				&discoveryV1.EndpointSliceList{},
				&gatewayv1.HTTPRouteList{},
				&gatewayv1.BackendTLSPolicyList{},
				&gatewayv1.TCPRouteList{},
				&gatewayv1.UDPRouteList{},
				&apiv1.ConfigMapList{},
				&gatewayv1.GatewayList{},
				&gatewayv1.ReferenceGrantList{},
				&ngfAPIv1alpha2.NginxProxyList{},
				&gatewayv1.GRPCRouteList{},
				&ngfAPIv1alpha1.MCPRouteList{},
				partialObjectMetadataList,
				&ngfAPIv1alpha1.ClientSettingsPolicyList{},
				&ngfAPIv1alpha2.ObservabilityPolicyList{},
				&ngfAPIv1alpha1.ProxySettingsPolicyList{},
				&ngfAPIv1alpha1.UpstreamSettingsPolicyList{},
				&ngfAPIv1alpha1.AuthenticationFilterList{},
				&ngfAPIv1alpha1.AccessPolicyList{},
				&ngfAPIv1alpha1.RateLimitPolicyList{},
				&gatewayv1.ListenerSetList{},
				&ngfAPIv1alpha1.WAFPolicyList{},
			},
		},
		{
			name: "base case without BackendTLSPolicy v1 and ListenerSet",
			cfg: config.Config{
				GatewayClassName: gcName,
			},
			discoveredCRDs: map[string]bool{
				"BackendTLSPolicy": false,
				"ListenerSet":      false,
				"ReferenceGrant":   true,
			},
			expectedObjects: []client.Object{
				&gatewayv1.GatewayClass{ObjectMeta: metav1.ObjectMeta{Name: "nginx"}},
			},
			expectedObjectLists: []client.ObjectList{
				&apiv1.ServiceList{},
				&apiv1.SecretList{},
				&apiv1.NamespaceList{},
				&discoveryV1.EndpointSliceList{},
				&gatewayv1.HTTPRouteList{},
				&apiv1.ConfigMapList{},
				&gatewayv1.ReferenceGrantList{},
				&ngfAPIv1alpha2.NginxProxyList{},
				&gatewayv1.GRPCRouteList{},
				&ngfAPIv1alpha1.MCPRouteList{},
				&ngfAPIv1alpha1.ClientSettingsPolicyList{},
				&ngfAPIv1alpha2.ObservabilityPolicyList{},
				&ngfAPIv1alpha1.ProxySettingsPolicyList{},
				&ngfAPIv1alpha1.UpstreamSettingsPolicyList{},
				&ngfAPIv1alpha1.AuthenticationFilterList{},
				&ngfAPIv1alpha1.AccessPolicyList{},
				&ngfAPIv1alpha1.RateLimitPolicyList{},
				partialObjectMetadataList,
				&gatewayv1.GatewayList{},
				&ngfAPIv1alpha1.WAFPolicyList{},
			},
		},
		{
			name: "experimental enabled with BackendTLSPolicy v1 and ListenerSet",
			cfg: config.Config{
				GatewayClassName:     gcName,
				ExperimentalFeatures: true,
			},
			discoveredCRDs: map[string]bool{
				"BackendTLSPolicy": true,
				"ReferenceGrant":   true,
				"TLSRoute":         true,
				"TCPRoute":         true,
				"UDPRoute":         true,
				"ListenerSet":      true,
			},
			expectedObjects: []client.Object{
				&gatewayv1.GatewayClass{ObjectMeta: metav1.ObjectMeta{Name: "nginx"}},
			},
			expectedObjectLists: []client.ObjectList{
				&apiv1.ServiceList{},
				&apiv1.SecretList{},
				&apiv1.NamespaceList{},
				&apiv1.ConfigMapList{},
				&discoveryV1.EndpointSliceList{},
				&gatewayv1.HTTPRouteList{},
				&gatewayv1.GatewayList{},
				&gatewayv1.ReferenceGrantList{},
				&ngfAPIv1alpha2.NginxProxyList{},
				partialObjectMetadataList,
				&gatewayv1.BackendTLSPolicyList{},
				&gatewayv1.TLSRouteList{},
				&gatewayv1.TCPRouteList{},
				&gatewayv1.UDPRouteList{},
				&gatewayv1.GRPCRouteList{},
				&ngfAPIv1alpha1.MCPRouteList{},
				&ngfAPIv1alpha1.ClientSettingsPolicyList{},
				&ngfAPIv1alpha2.ObservabilityPolicyList{},
				&ngfAPIv1alpha1.ProxySettingsPolicyList{},
				&ngfAPIv1alpha1.UpstreamSettingsPolicyList{},
				&ngfAPIv1alpha1.AuthenticationFilterList{},
				&ngfAPIv1alpha1.AccessPolicyList{},
				&ngfAPIv1alpha1.RateLimitPolicyList{},
				&gatewayv1.ListenerSetList{},
				&ngfAPIv1alpha1.WAFPolicyList{},
			},
		},
		{
			name: "inference extension enabled with BackendTLSPolicy v1 and ListenerSet",
			cfg: config.Config{
				GatewayClassName:   gcName,
				InferenceExtension: true,
			},
			discoveredCRDs: map[string]bool{
				"BackendTLSPolicy": true,
				"ListenerSet":      true,
				"ReferenceGrant":   true,
				"InferencePool":    true,
			},
			expectedObjects: []client.Object{
				&gatewayv1.GatewayClass{ObjectMeta: metav1.ObjectMeta{Name: "nginx"}},
			},
			expectedObjectLists: []client.ObjectList{
				&apiv1.ServiceList{},
				&apiv1.SecretList{},
				&apiv1.NamespaceList{},
				&discoveryV1.EndpointSliceList{},
				&gatewayv1.HTTPRouteList{},
				&gatewayv1.BackendTLSPolicyList{},
				&apiv1.ConfigMapList{},
				&gatewayv1.ReferenceGrantList{},
				&ngfAPIv1alpha2.NginxProxyList{},
				&gatewayv1.GRPCRouteList{},
				&ngfAPIv1alpha1.MCPRouteList{},
				&ngfAPIv1alpha1.ClientSettingsPolicyList{},
				&ngfAPIv1alpha2.ObservabilityPolicyList{},
				&ngfAPIv1alpha1.ProxySettingsPolicyList{},
				&ngfAPIv1alpha1.UpstreamSettingsPolicyList{},
				&ngfAPIv1alpha1.AccessPolicyList{},
				&ngfAPIv1alpha1.RateLimitPolicyList{},
				partialObjectMetadataList,
				&inference.InferencePoolList{},
				&gatewayv1.GatewayList{},
				&ngfAPIv1alpha1.AuthenticationFilterList{},
				&gatewayv1.ListenerSetList{},
				&ngfAPIv1alpha1.WAFPolicyList{},
			},
		},
		{
			name: "snippets filters enabled with BackendTLSPolicy v1 and ListenerSet",
			cfg: config.Config{
				GatewayClassName: gcName,
				SnippetsFilters:  true,
			},
			discoveredCRDs: map[string]bool{
				"BackendTLSPolicy": true,
				"ListenerSet":      true,
				"ReferenceGrant":   true,
			},
			expectedObjects: []client.Object{
				&gatewayv1.GatewayClass{ObjectMeta: metav1.ObjectMeta{Name: "nginx"}},
			},
			expectedObjectLists: []client.ObjectList{
				&apiv1.ServiceList{},
				&apiv1.SecretList{},
				&apiv1.NamespaceList{},
				&discoveryV1.EndpointSliceList{},
				&gatewayv1.HTTPRouteList{},
				&gatewayv1.BackendTLSPolicyList{},
				&apiv1.ConfigMapList{},
				&gatewayv1.GatewayList{},
				&gatewayv1.ReferenceGrantList{},
				&ngfAPIv1alpha2.NginxProxyList{},
				partialObjectMetadataList,
				&gatewayv1.GRPCRouteList{},
				&ngfAPIv1alpha1.MCPRouteList{},
				&ngfAPIv1alpha1.ClientSettingsPolicyList{},
				&ngfAPIv1alpha2.ObservabilityPolicyList{},
				&ngfAPIv1alpha1.SnippetsFilterList{},
				&ngfAPIv1alpha1.ProxySettingsPolicyList{},
				&ngfAPIv1alpha1.UpstreamSettingsPolicyList{},
				&ngfAPIv1alpha1.AuthenticationFilterList{},
				&ngfAPIv1alpha1.AccessPolicyList{},
				&ngfAPIv1alpha1.RateLimitPolicyList{},
				&gatewayv1.ListenerSetList{},
				&ngfAPIv1alpha1.WAFPolicyList{},
			},
		},
		{
			name: "snippets enabled",
			cfg: config.Config{
				GatewayClassName: gcName,
				Snippets:         true,
			},
			discoveredCRDs: map[string]bool{
				"BackendTLSPolicy": true,
				"ReferenceGrant":   true,
				"ListenerSet":      true,
			},
			expectedObjects: []client.Object{
				&gatewayv1.GatewayClass{ObjectMeta: metav1.ObjectMeta{Name: "nginx"}},
			},
			expectedObjectLists: []client.ObjectList{
				&apiv1.ServiceList{},
				&apiv1.SecretList{},
				&apiv1.NamespaceList{},
				&discoveryV1.EndpointSliceList{},
				&gatewayv1.HTTPRouteList{},
				&gatewayv1.BackendTLSPolicyList{},
				&apiv1.ConfigMapList{},
				&gatewayv1.GatewayList{},
				&gatewayv1.ReferenceGrantList{},
				&ngfAPIv1alpha2.NginxProxyList{},
				partialObjectMetadataList,
				&gatewayv1.GRPCRouteList{},
				&ngfAPIv1alpha1.MCPRouteList{},
				&ngfAPIv1alpha1.ClientSettingsPolicyList{},
				&ngfAPIv1alpha2.ObservabilityPolicyList{},
				&ngfAPIv1alpha1.SnippetsFilterList{},
				&ngfAPIv1alpha1.SnippetsPolicyList{},
				&ngfAPIv1alpha1.ProxySettingsPolicyList{},
				&ngfAPIv1alpha1.UpstreamSettingsPolicyList{},
				&ngfAPIv1alpha1.AuthenticationFilterList{},
				&ngfAPIv1alpha1.AccessPolicyList{},
				&ngfAPIv1alpha1.RateLimitPolicyList{},
				&gatewayv1.ListenerSetList{},
				&ngfAPIv1alpha1.WAFPolicyList{},
			},
		},
		{
			name: "external load balancers enabled",
			cfg: config.Config{
				GatewayClassName:     gcName,
				ExternalLoadBalancer: true,
			},
			discoveredCRDs: map[string]bool{
				"BackendTLSPolicy": true,
				"ReferenceGrant":   true,
				"ListenerSet":      true,
			},
			expectedObjects: []client.Object{
				&gatewayv1.GatewayClass{ObjectMeta: metav1.ObjectMeta{Name: "nginx"}},
			},
			expectedObjectLists: []client.ObjectList{
				&apiv1.ServiceList{},
				&apiv1.SecretList{},
				&apiv1.NamespaceList{},
				&discoveryV1.EndpointSliceList{},
				&gatewayv1.HTTPRouteList{},
				&gatewayv1.BackendTLSPolicyList{},
				&apiv1.ConfigMapList{},
				&gatewayv1.GatewayList{},
				&gatewayv1.ReferenceGrantList{},
				&ngfAPIv1alpha2.NginxProxyList{},
				partialObjectMetadataList,
				&gatewayv1.GRPCRouteList{},
				&ngfAPIv1alpha1.MCPRouteList{},
				&ngfAPIv1alpha1.ClientSettingsPolicyList{},
				&ngfAPIv1alpha2.ObservabilityPolicyList{},
				&ngfAPIv1alpha1.ProxySettingsPolicyList{},
				&ngfAPIv1alpha1.UpstreamSettingsPolicyList{},
				&ngfAPIv1alpha1.AuthenticationFilterList{},
				&ngfAPIv1alpha1.AccessPolicyList{},
				&ngfAPIv1alpha1.RateLimitPolicyList{},
				&ngfAPIv1alpha1.ExternalLoadBalancerList{},
				&gatewayv1.ListenerSetList{},
				&ngfAPIv1alpha1.WAFPolicyList{},
			},
		},
		{
			name: "experimental, inference, and snippets filters enabled with BackendTLSPolicy v1 and ListenerSet",
			cfg: config.Config{
				GatewayClassName:     gcName,
				ExperimentalFeatures: true,
				InferenceExtension:   true,
				SnippetsFilters:      true,
			},
			discoveredCRDs: map[string]bool{
				"BackendTLSPolicy": true,
				"ListenerSet":      true,
				"ReferenceGrant":   true,
				"TLSRoute":         true,
				"TCPRoute":         true,
				"UDPRoute":         true,
				"InferencePool":    true,
			},
			expectedObjects: []client.Object{
				&gatewayv1.GatewayClass{ObjectMeta: metav1.ObjectMeta{Name: "nginx"}},
			},
			expectedObjectLists: []client.ObjectList{
				&apiv1.ServiceList{},
				&apiv1.SecretList{},
				&apiv1.NamespaceList{},
				&apiv1.ConfigMapList{},
				&discoveryV1.EndpointSliceList{},
				&gatewayv1.HTTPRouteList{},
				&gatewayv1.GatewayList{},
				&gatewayv1.ReferenceGrantList{},
				&ngfAPIv1alpha2.NginxProxyList{},
				partialObjectMetadataList,
				&inference.InferencePoolList{},
				&gatewayv1.BackendTLSPolicyList{},
				&gatewayv1.TLSRouteList{},
				&gatewayv1.TCPRouteList{},
				&gatewayv1.UDPRouteList{},
				&gatewayv1.GRPCRouteList{},
				&ngfAPIv1alpha1.MCPRouteList{},
				&ngfAPIv1alpha1.ClientSettingsPolicyList{},
				&ngfAPIv1alpha2.ObservabilityPolicyList{},
				&ngfAPIv1alpha1.SnippetsFilterList{},
				&ngfAPIv1alpha1.ProxySettingsPolicyList{},
				&ngfAPIv1alpha1.UpstreamSettingsPolicyList{},
				&ngfAPIv1alpha1.AuthenticationFilterList{},
				&ngfAPIv1alpha1.AccessPolicyList{},
				&ngfAPIv1alpha1.RateLimitPolicyList{},
				&gatewayv1.ListenerSetList{},
				&ngfAPIv1alpha1.WAFPolicyList{},
			},
		},
		{
			name: "ClusterTrustBundle list included when the API is discovered",
			cfg: config.Config{
				GatewayClassName: gcName,
			},
			discoveredCRDs: map[string]bool{
				"ReferenceGrant":         true,
				kinds.ClusterTrustBundle: true,
			},
			expectedObjects: []client.Object{
				&gatewayv1.GatewayClass{ObjectMeta: metav1.ObjectMeta{Name: "nginx"}},
			},
			expectedObjectLists: []client.ObjectList{
				&apiv1.ServiceList{},
				&apiv1.SecretList{},
				&apiv1.NamespaceList{},
				&discoveryV1.EndpointSliceList{},
				&gatewayv1.HTTPRouteList{},
				&apiv1.ConfigMapList{},
				&certificatesv1.ClusterTrustBundleList{},
				&gatewayv1.ReferenceGrantList{},
				&ngfAPIv1alpha2.NginxProxyList{},
				&gatewayv1.GRPCRouteList{},
				&ngfAPIv1alpha1.MCPRouteList{},
				&ngfAPIv1alpha1.ClientSettingsPolicyList{},
				&ngfAPIv1alpha2.ObservabilityPolicyList{},
				&ngfAPIv1alpha1.ProxySettingsPolicyList{},
				&ngfAPIv1alpha1.UpstreamSettingsPolicyList{},
				&ngfAPIv1alpha1.AuthenticationFilterList{},
				&ngfAPIv1alpha1.AccessPolicyList{},
				&ngfAPIv1alpha1.RateLimitPolicyList{},
				&ngfAPIv1alpha1.WAFPolicyList{},
				partialObjectMetadataList,
				&gatewayv1.GatewayList{},
			},
		},
		{
			name: "PLM CRDs not included when APPolicy and APLogConf not discovered",
			cfg: config.Config{
				GatewayClassName: gcName,
			},
			discoveredCRDs: map[string]bool{
				"ReferenceGrant": true,
				kinds.APPolicy:   false,
				kinds.APLogConf:  false,
			},
			expectedObjects: []client.Object{
				&gatewayv1.GatewayClass{ObjectMeta: metav1.ObjectMeta{Name: "nginx"}},
			},
			expectedObjectLists: []client.ObjectList{
				&apiv1.ServiceList{},
				&apiv1.SecretList{},
				&apiv1.NamespaceList{},
				&discoveryV1.EndpointSliceList{},
				&gatewayv1.HTTPRouteList{},
				&apiv1.ConfigMapList{},
				&gatewayv1.ReferenceGrantList{},
				&ngfAPIv1alpha2.NginxProxyList{},
				&gatewayv1.GRPCRouteList{},
				&ngfAPIv1alpha1.MCPRouteList{},
				&ngfAPIv1alpha1.ClientSettingsPolicyList{},
				&ngfAPIv1alpha2.ObservabilityPolicyList{},
				&ngfAPIv1alpha1.ProxySettingsPolicyList{},
				&ngfAPIv1alpha1.UpstreamSettingsPolicyList{},
				&ngfAPIv1alpha1.AuthenticationFilterList{},
				&ngfAPIv1alpha1.AccessPolicyList{},
				&ngfAPIv1alpha1.RateLimitPolicyList{},
				&ngfAPIv1alpha1.WAFPolicyList{},
				partialObjectMetadataList,
				&gatewayv1.GatewayList{},
			},
		},
		{
			name: "all features enabled",
			cfg: config.Config{
				GatewayClassName:     gcName,
				ExperimentalFeatures: true,
				InferenceExtension:   true,
				Snippets:             true,
				PayloadProcessor:     true,
			},
			discoveredCRDs: map[string]bool{
				"BackendTLSPolicy": true,
				"ListenerSet":      true,
				"ReferenceGrant":   true,
				"TLSRoute":         true,
				"TCPRoute":         true,
				"UDPRoute":         true,
				"InferencePool":    true,
			},
			expectedObjects: []client.Object{
				&gatewayv1.GatewayClass{ObjectMeta: metav1.ObjectMeta{Name: "nginx"}},
			},
			expectedObjectLists: []client.ObjectList{
				&apiv1.ServiceList{},
				&apiv1.SecretList{},
				&apiv1.NamespaceList{},
				&apiv1.ConfigMapList{},
				&discoveryV1.EndpointSliceList{},
				&gatewayv1.HTTPRouteList{},
				&gatewayv1.GatewayList{},
				&gatewayv1.ReferenceGrantList{},
				&ngfAPIv1alpha2.NginxProxyList{},
				partialObjectMetadataList,
				&inference.InferencePoolList{},
				&gatewayv1.BackendTLSPolicyList{},
				&gatewayv1.TLSRouteList{},
				&gatewayv1.TCPRouteList{},
				&gatewayv1.UDPRouteList{},
				&gatewayv1.GRPCRouteList{},
				&ngfAPIv1alpha1.MCPRouteList{},
				&ngfAPIv1alpha1.ClientSettingsPolicyList{},
				&ngfAPIv1alpha2.ObservabilityPolicyList{},
				&ngfAPIv1alpha1.SnippetsFilterList{},
				&ngfAPIv1alpha1.SnippetsPolicyList{},
				&ngfAPIv1alpha1.ProxySettingsPolicyList{},
				&ngfAPIv1alpha1.UpstreamSettingsPolicyList{},
				&ngfAPIv1alpha1.AuthenticationFilterList{},
				&ngfAPIv1alpha1.AccessPolicyList{},
				&ngfAPIv1alpha1.RateLimitPolicyList{},
				&gatewayv1.ListenerSetList{},
				&ngfAPIv1alpha1.WAFPolicyList{},
				&ngfAPIv1alpha1.PayloadProcessorList{},
			},
		},
		{
			name: "v1beta1 ReferenceGrant fallback",
			cfg: config.Config{
				GatewayClassName: gcName,
			},
			discoveredCRDs: map[string]bool{
				"BackendTLSPolicy": true,
				"ListenerSet":      true,
				"ReferenceGrant":   false,
			},
			expectedObjects: []client.Object{
				&gatewayv1.GatewayClass{ObjectMeta: metav1.ObjectMeta{Name: "nginx"}},
			},
			expectedObjectLists: []client.ObjectList{
				&apiv1.ServiceList{},
				&apiv1.SecretList{},
				&apiv1.NamespaceList{},
				&discoveryV1.EndpointSliceList{},
				&gatewayv1.HTTPRouteList{},
				&gatewayv1.BackendTLSPolicyList{},
				&apiv1.ConfigMapList{},
				&gatewayv1.GatewayList{},
				&gatewayv1beta1.ReferenceGrantList{},
				&ngfAPIv1alpha2.NginxProxyList{},
				&gatewayv1.GRPCRouteList{},
				&ngfAPIv1alpha1.MCPRouteList{},
				partialObjectMetadataList,
				&ngfAPIv1alpha1.ClientSettingsPolicyList{},
				&ngfAPIv1alpha2.ObservabilityPolicyList{},
				&ngfAPIv1alpha1.ProxySettingsPolicyList{},
				&ngfAPIv1alpha1.UpstreamSettingsPolicyList{},
				&ngfAPIv1alpha1.AuthenticationFilterList{},
				&ngfAPIv1alpha1.AccessPolicyList{},
				&ngfAPIv1alpha1.RateLimitPolicyList{},
				&gatewayv1.ListenerSetList{},
				&ngfAPIv1alpha1.WAFPolicyList{},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			objects, objectLists := prepareFirstEventBatchPreparerArgs(test.cfg, test.discoveredCRDs)

			g.Expect(objects).To(ConsistOf(test.expectedObjects))
			g.Expect(objectLists).To(ConsistOf(test.expectedObjectLists))
		})
	}
}

func TestGetMetricsOptions(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name            string
		expectedOptions metricsserver.Options
		metricsConfig   config.MetricsConfig
	}{
		{
			name:            "Metrics disabled",
			metricsConfig:   config.MetricsConfig{Enabled: false},
			expectedOptions: metricsserver.Options{BindAddress: "0"},
		},
		{
			name: "Metrics enabled, not secure",
			metricsConfig: config.MetricsConfig{
				Port:    9113,
				Enabled: true,
				Secure:  false,
			},
			expectedOptions: metricsserver.Options{
				SecureServing: false,
				BindAddress:   ":9113",
			},
		},
		{
			name: "Metrics enabled, secure",
			metricsConfig: config.MetricsConfig{
				Port:    9113,
				Enabled: true,
				Secure:  true,
			},
			expectedOptions: metricsserver.Options{
				SecureServing: true,
				BindAddress:   ":9113",
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			metricsServerOptions := getMetricsOptions(test.metricsConfig)

			g.Expect(metricsServerOptions).To(Equal(test.expectedOptions))
		})
	}
}

func TestCreatePlusSecretMetadata(t *testing.T) {
	t.Parallel()

	// Constants for secret metadata
	const (
		namespace            = "ngf"
		jwtSecretName        = "nplus-license"
		caSecretName         = "ca"
		clientSecretName     = "client"
		proxyCredsSecretName = "proxy-creds"
	)

	// Helper functions to create fresh secret copies for each test to avoid race conditions
	newJWTSecret := func() *apiv1.Secret {
		return &apiv1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: namespace,
				Name:      jwtSecretName,
			},
			Data: map[string][]byte{
				secrets.LicenseJWTKey: []byte("data"),
			},
		}
	}

	newJWTSecretWrongField := func() *apiv1.Secret {
		return &apiv1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: namespace,
				Name:      jwtSecretName,
			},
			Data: map[string][]byte{
				"wrong": []byte("data"),
			},
		}
	}

	newCASecret := func() *apiv1.Secret {
		return &apiv1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: namespace,
				Name:      caSecretName,
			},
			Data: map[string][]byte{
				secrets.CAKey: []byte("data"),
			},
		}
	}

	newCASecretWrongField := func() *apiv1.Secret {
		return &apiv1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: namespace,
				Name:      caSecretName,
			},
			Data: map[string][]byte{
				"wrong": []byte("data"),
			},
		}
	}

	newClientSecret := func() *apiv1.Secret {
		return &apiv1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: namespace,
				Name:      clientSecretName,
			},
			Data: map[string][]byte{
				secrets.TLSCertKey: []byte("data"),
				secrets.TLSKeyKey:  []byte("data"),
			},
		}
	}

	newClientSecretWrongCert := func() *apiv1.Secret {
		return &apiv1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: namespace,
				Name:      clientSecretName,
			},
			Data: map[string][]byte{
				"wrong":            []byte("data"),
				secrets.TLSCertKey: []byte("data"),
			},
		}
	}

	newClientSecretWrongKey := func() *apiv1.Secret {
		return &apiv1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: namespace,
				Name:      clientSecretName,
			},
			Data: map[string][]byte{
				secrets.TLSCertKey: []byte("data"),
				"wrong":            []byte("data"),
			},
		}
	}

	newProxyCredsSecret := func() *apiv1.Secret {
		return &apiv1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: namespace,
				Name:      proxyCredsSecretName,
			},
			Data: map[string][]byte{
				secrets.ProxyUsernameKey: []byte("user"),
				secrets.ProxyPasswordKey: []byte("pass"),
			},
		}
	}

	newProxyCredsSecretMissingPassword := func() *apiv1.Secret {
		return &apiv1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: namespace,
				Name:      proxyCredsSecretName,
			},
			Data: map[string][]byte{
				secrets.ProxyUsernameKey: []byte("user"),
			},
		}
	}

	tests := []struct {
		expSecrets map[types.NamespacedName][]graph.PlusSecretFile
		getSecrets func() []runtime.Object
		name       string
		cfg        config.Config
		expErr     bool
	}{
		{
			name: "plus not enabled",
			cfg: config.Config{
				Plus: false,
			},
			getSecrets: func() []runtime.Object { return nil },
			expSecrets: map[types.NamespacedName][]graph.PlusSecretFile{},
		},
		{
			name:       "only JWT token specified",
			getSecrets: func() []runtime.Object { return []runtime.Object{newJWTSecret()} },
			cfg: config.Config{
				Plus:             true,
				GatewayPodConfig: config.GatewayPodConfig{Namespace: namespace},
				UsageReportConfig: config.UsageReportConfig{
					SecretName: jwtSecretName,
				},
			},
			expSecrets: map[types.NamespacedName][]graph.PlusSecretFile{
				{Name: jwtSecretName, Namespace: namespace}: {
					{
						FieldName: secrets.LicenseJWTKey,
						Type:      graph.PlusReportJWTToken,
					},
				},
			},
		},
		{
			name:       "JWT and CA specified",
			getSecrets: func() []runtime.Object { return []runtime.Object{newJWTSecret(), newCASecret()} },
			cfg: config.Config{
				Plus:             true,
				GatewayPodConfig: config.GatewayPodConfig{Namespace: namespace},
				UsageReportConfig: config.UsageReportConfig{
					SecretName:   jwtSecretName,
					CASecretName: caSecretName,
				},
			},
			expSecrets: map[types.NamespacedName][]graph.PlusSecretFile{
				{Name: jwtSecretName, Namespace: namespace}: {
					{
						FieldName: secrets.LicenseJWTKey,
						Type:      graph.PlusReportJWTToken,
					},
				},
				{Name: caSecretName, Namespace: namespace}: {
					{
						FieldName: secrets.CAKey,
						Type:      graph.PlusReportCACertificate,
					},
				},
			},
		},
		{
			name: "all Secrets specified",
			getSecrets: func() []runtime.Object {
				return []runtime.Object{newJWTSecret(), newCASecret(), newClientSecret()}
			},
			cfg: config.Config{
				Plus:             true,
				GatewayPodConfig: config.GatewayPodConfig{Namespace: namespace},
				UsageReportConfig: config.UsageReportConfig{
					SecretName:          jwtSecretName,
					CASecretName:        caSecretName,
					ClientSSLSecretName: clientSecretName,
				},
			},
			expSecrets: map[types.NamespacedName][]graph.PlusSecretFile{
				{Name: jwtSecretName, Namespace: namespace}: {
					{
						FieldName: secrets.LicenseJWTKey,
						Type:      graph.PlusReportJWTToken,
					},
				},
				{Name: caSecretName, Namespace: namespace}: {
					{
						FieldName: secrets.CAKey,
						Type:      graph.PlusReportCACertificate,
					},
				},
				{Name: clientSecretName, Namespace: namespace}: {
					{
						FieldName: secrets.TLSCertKey,
						Type:      graph.PlusReportClientSSLCertificate,
					},
					{
						FieldName: secrets.TLSKeyKey,
						Type:      graph.PlusReportClientSSLKey,
					},
				},
			},
		},
		{
			name:       "JWT Secret doesn't exist",
			getSecrets: func() []runtime.Object { return nil },
			cfg: config.Config{
				Plus:             true,
				GatewayPodConfig: config.GatewayPodConfig{Namespace: namespace},
				UsageReportConfig: config.UsageReportConfig{
					SecretName: jwtSecretName,
				},
			},
			expSecrets: nil,
			expErr:     true,
		},
		{
			name:       "JWT Secret doesn't have correct field",
			getSecrets: func() []runtime.Object { return []runtime.Object{newJWTSecretWrongField()} },
			cfg: config.Config{
				Plus:             true,
				GatewayPodConfig: config.GatewayPodConfig{Namespace: namespace},
				UsageReportConfig: config.UsageReportConfig{
					SecretName: jwtSecretName,
				},
			},
			expSecrets: nil,
			expErr:     true,
		},
		{
			name:       "CA Secret doesn't exist",
			getSecrets: func() []runtime.Object { return []runtime.Object{newJWTSecret()} },
			cfg: config.Config{
				Plus:             true,
				GatewayPodConfig: config.GatewayPodConfig{Namespace: namespace},
				UsageReportConfig: config.UsageReportConfig{
					SecretName:   jwtSecretName,
					CASecretName: caSecretName,
				},
			},
			expSecrets: nil,
			expErr:     true,
		},
		{
			name: "CA Secret doesn't have correct field",
			getSecrets: func() []runtime.Object {
				return []runtime.Object{newJWTSecretWrongField(), newCASecretWrongField()}
			},
			cfg: config.Config{
				Plus:             true,
				GatewayPodConfig: config.GatewayPodConfig{Namespace: namespace},
				UsageReportConfig: config.UsageReportConfig{
					SecretName:   jwtSecretName,
					CASecretName: caSecretName,
				},
			},
			expSecrets: nil,
			expErr:     true,
		},
		{
			name:       "Client Secret doesn't exist",
			getSecrets: func() []runtime.Object { return []runtime.Object{newJWTSecret(), newCASecret()} },
			cfg: config.Config{
				Plus:             true,
				GatewayPodConfig: config.GatewayPodConfig{Namespace: namespace},
				UsageReportConfig: config.UsageReportConfig{
					SecretName:          jwtSecretName,
					CASecretName:        caSecretName,
					ClientSSLSecretName: clientSecretName,
				},
			},
			expSecrets: nil,
			expErr:     true,
		},
		{
			name: "Client Secret doesn't have correct cert",
			getSecrets: func() []runtime.Object {
				return []runtime.Object{newJWTSecret(), newCASecret(), newClientSecretWrongCert()}
			},
			cfg: config.Config{
				Plus:             true,
				GatewayPodConfig: config.GatewayPodConfig{Namespace: namespace},
				UsageReportConfig: config.UsageReportConfig{
					SecretName:          jwtSecretName,
					CASecretName:        caSecretName,
					ClientSSLSecretName: clientSecretName,
				},
			},
			expSecrets: nil,
			expErr:     true,
		},
		{
			name: "Client Secret doesn't have correct key",
			getSecrets: func() []runtime.Object {
				return []runtime.Object{newJWTSecret(), newCASecret(), newClientSecretWrongKey()}
			},
			cfg: config.Config{
				Plus:             true,
				GatewayPodConfig: config.GatewayPodConfig{Namespace: namespace},
				UsageReportConfig: config.UsageReportConfig{
					SecretName:          jwtSecretName,
					CASecretName:        caSecretName,
					ClientSSLSecretName: clientSecretName,
				},
			},
			expSecrets: nil,
			expErr:     true,
		},
		{
			name: "proxy credentials secret specified",
			getSecrets: func() []runtime.Object {
				return []runtime.Object{newJWTSecret(), newProxyCredsSecret()}
			},
			cfg: config.Config{
				Plus:             true,
				GatewayPodConfig: config.GatewayPodConfig{Namespace: namespace},
				UsageReportConfig: config.UsageReportConfig{
					SecretName:                 jwtSecretName,
					ProxyCredentialsSecretName: proxyCredsSecretName,
				},
			},
			expSecrets: map[types.NamespacedName][]graph.PlusSecretFile{
				{Name: jwtSecretName, Namespace: namespace}: {
					{
						FieldName: secrets.LicenseJWTKey,
						Type:      graph.PlusReportJWTToken,
					},
				},
				{Name: proxyCredsSecretName, Namespace: namespace}: {
					{
						FieldName: secrets.ProxyUsernameKey,
						Type:      graph.PlusReportProxyUsername,
					},
					{
						FieldName: secrets.ProxyPasswordKey,
						Type:      graph.PlusReportProxyPassword,
					},
				},
			},
		},
		{
			name:       "proxy credentials secret doesn't exist",
			getSecrets: func() []runtime.Object { return []runtime.Object{newJWTSecret()} },
			cfg: config.Config{
				Plus:             true,
				GatewayPodConfig: config.GatewayPodConfig{Namespace: namespace},
				UsageReportConfig: config.UsageReportConfig{
					SecretName:                 jwtSecretName,
					ProxyCredentialsSecretName: proxyCredsSecretName,
				},
			},
			expSecrets: nil,
			expErr:     true,
		},
		{
			name: "proxy credentials secret missing password key",
			getSecrets: func() []runtime.Object {
				return []runtime.Object{newJWTSecret(), newProxyCredsSecretMissingPassword()}
			},
			cfg: config.Config{
				Plus:             true,
				GatewayPodConfig: config.GatewayPodConfig{Namespace: namespace},
				UsageReportConfig: config.UsageReportConfig{
					SecretName:                 jwtSecretName,
					ProxyCredentialsSecretName: proxyCredsSecretName,
				},
			},
			expSecrets: nil,
			expErr:     true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			test := test // capture range variable
			g := NewWithT(t)

			fakeClient := fake.NewFakeClient(test.getSecrets()...)

			plusSecrets, err := createPlusSecretMetadata(test.cfg, fakeClient)
			if test.expErr {
				g.Expect(err).To(HaveOccurred())
			} else {
				g.Expect(err).ToNot(HaveOccurred())
			}

			g.Expect(plusSecrets).To(Equal(test.expSecrets))
		})
	}
}

func TestFilterControllersByCRDExistence(t *testing.T) {
	t.Parallel()

	backendTLSPolicyGVK := schema.GroupVersionKind{
		Group:   "gateway.networking.k8s.io",
		Version: "v1",
		Kind:    "BackendTLSPolicy",
	}

	tlsRouteGVK := schema.GroupVersionKind{
		Group:   "gateway.networking.k8s.io",
		Version: "v1",
		Kind:    "TLSRoute",
	}

	tcpRouteGVK := schema.GroupVersionKind{
		Group:   "gateway.networking.k8s.io",
		Version: "v1",
		Kind:    "TCPRoute",
	}

	tests := []struct {
		crdCheckError          error
		crdCheckResults        map[schema.GroupVersionKind]bool
		expectedDiscoveredCRDs map[string]bool
		name                   string
		controllers            []ctlrCfg
		expectedControllerCnt  int
		expectError            bool
	}{
		{
			name: "no controllers require CRD check",
			controllers: []ctlrCfg{
				{
					name:            "HTTPRoute",
					objectType:      &gatewayv1.HTTPRoute{},
					requireCRDCheck: false,
				},
				{
					name:            "Gateway",
					objectType:      &gatewayv1.Gateway{},
					requireCRDCheck: false,
				},
			},
			crdCheckResults:        nil,
			expectedControllerCnt:  2,
			expectedDiscoveredCRDs: map[string]bool{},
			expectError:            false,
		},
		{
			name: "all CRDs exist",
			controllers: []ctlrCfg{
				{
					name:            "HTTPRoute",
					objectType:      &gatewayv1.HTTPRoute{},
					requireCRDCheck: false,
				},
				{
					name:            "BackendTLSPolicy",
					objectType:      &gatewayv1.BackendTLSPolicy{},
					requireCRDCheck: true,
					crdGVK:          &backendTLSPolicyGVK,
				},
				{
					name:            "TLSRoute",
					objectType:      &gatewayv1.TLSRoute{},
					requireCRDCheck: true,
					crdGVK:          &tlsRouteGVK,
				},
			},
			crdCheckResults: map[schema.GroupVersionKind]bool{
				backendTLSPolicyGVK: true,
				tlsRouteGVK:         true,
			},
			expectedControllerCnt: 3,
			expectedDiscoveredCRDs: map[string]bool{
				"BackendTLSPolicy": true,
				"TLSRoute":         true,
			},
			expectError: false,
		},
		{
			name: "some CRDs missing",
			controllers: []ctlrCfg{
				{
					name:            "HTTPRoute",
					objectType:      &gatewayv1.HTTPRoute{},
					requireCRDCheck: false,
				},
				{
					name:            "BackendTLSPolicy",
					objectType:      &gatewayv1.BackendTLSPolicy{},
					requireCRDCheck: true,
					crdGVK:          &backendTLSPolicyGVK,
				},
				{
					name:            "TLSRoute",
					objectType:      &gatewayv1.TLSRoute{},
					requireCRDCheck: true,
					crdGVK:          &tlsRouteGVK,
				},
			},
			crdCheckResults: map[schema.GroupVersionKind]bool{
				backendTLSPolicyGVK: true,
				tlsRouteGVK:         false,
			},
			expectedControllerCnt: 2, // HTTPRoute and BackendTLSPolicy only
			expectedDiscoveredCRDs: map[string]bool{
				"BackendTLSPolicy": true,
				"TLSRoute":         false,
			},
			expectError: false,
		},
		{
			name: "all CRDs missing",
			controllers: []ctlrCfg{
				{
					name:            "HTTPRoute",
					objectType:      &gatewayv1.HTTPRoute{},
					requireCRDCheck: false,
				},
				{
					name:            "BackendTLSPolicy",
					objectType:      &gatewayv1.BackendTLSPolicy{},
					requireCRDCheck: true,
					crdGVK:          &backendTLSPolicyGVK,
				},
				{
					name:            "TLSRoute",
					objectType:      &gatewayv1.TLSRoute{},
					requireCRDCheck: true,
					crdGVK:          &tlsRouteGVK,
				},
			},
			crdCheckResults: map[schema.GroupVersionKind]bool{
				backendTLSPolicyGVK: false,
				tlsRouteGVK:         false,
			},
			expectedControllerCnt: 1, // Only HTTPRoute
			expectedDiscoveredCRDs: map[string]bool{
				"BackendTLSPolicy": false,
				"TLSRoute":         false,
			},
			expectError: false,
		},
		{
			name: "CRD check error",
			controllers: []ctlrCfg{
				{
					name:            "BackendTLSPolicy",
					objectType:      &gatewayv1.BackendTLSPolicy{},
					requireCRDCheck: true,
					crdGVK:          &backendTLSPolicyGVK,
				},
			},
			crdCheckResults:        nil,
			crdCheckError:          errors.New("failed to connect to API server"),
			expectedControllerCnt:  0,
			expectedDiscoveredCRDs: nil,
			expectError:            true,
		},
		{
			name: "multiple controllers with same GVK",
			controllers: []ctlrCfg{
				{
					name:            "TLSRoute-1",
					objectType:      &gatewayv1.TLSRoute{},
					requireCRDCheck: true,
					crdGVK:          &tlsRouteGVK,
				},
				{
					name:            "TLSRoute-2",
					objectType:      &gatewayv1.TLSRoute{},
					requireCRDCheck: true,
					crdGVK:          &tlsRouteGVK,
				},
			},
			crdCheckResults: map[schema.GroupVersionKind]bool{
				tlsRouteGVK: true,
			},
			expectedControllerCnt: 2,
			expectedDiscoveredCRDs: map[string]bool{
				"TLSRoute": true,
			},
			expectError: false,
		},
		{
			name: "controller without crdGVK override uses object type GVK",
			controllers: []ctlrCfg{
				{
					name:            "TCPRoute",
					objectType:      createTypedObject(&tcpRouteGVK),
					requireCRDCheck: true,
					crdGVK:          nil, // No override, should use object's GVK
				},
			},
			crdCheckResults: map[schema.GroupVersionKind]bool{
				tcpRouteGVK: true,
			},
			expectedControllerCnt: 1,
			expectedDiscoveredCRDs: map[string]bool{
				"TCPRoute": true,
			},
			expectError: false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			// Create a fake config provider
			fakeMgr := &fakeManagerForCRDTest{
				config: &rest.Config{},
			}

			// Create fake checker
			fakeChecker := &crdfakes.CheckerMock{
				CheckCRDsExistFunc: func(*rest.Config, []schema.GroupVersionKind) (map[schema.GroupVersionKind]bool, error) {
					return test.crdCheckResults, test.crdCheckError
				},
			}

			// Call the function
			filtered, discoveredCRDs, err := filterControllersByCRDExistence(
				fakeMgr,
				test.controllers,
				fakeChecker,
			)

			// Verify results
			if test.expectError {
				g.Expect(err).To(HaveOccurred())
			} else {
				g.Expect(err).ToNot(HaveOccurred())
				g.Expect(filtered).To(HaveLen(test.expectedControllerCnt))
				g.Expect(discoveredCRDs).To(Equal(test.expectedDiscoveredCRDs))

				// Verify that CheckCRDsExist was called with the right config and GVKs
				if len(test.crdCheckResults) > 0 || test.crdCheckError != nil {
					calls := fakeChecker.CheckCRDsExistCalls()
					g.Expect(calls).To(HaveLen(1))
					g.Expect(calls[0].Config).To(Equal(fakeMgr.config))
					// Verify all expected GVKs were passed
					expectedGVKs := make(map[schema.GroupVersionKind]bool)
					for gvk := range test.crdCheckResults {
						expectedGVKs[gvk] = true
					}
					for _, gvk := range calls[0].Gvks {
						g.Expect(expectedGVKs).To(HaveKey(gvk))
					}
				}
			}
		})
	}
}

// fakeManagerForCRDTest implements only GetConfig() method needed for filterControllersByCRDExistence.
type fakeManagerForCRDTest struct {
	config *rest.Config
}

func (f *fakeManagerForCRDTest) GetConfig() *rest.Config {
	return f.config
}

// createTypedObject creates a typed object with GVK set for testing.
func createTypedObject(gvk *schema.GroupVersionKind) ngftypes.ObjectType {
	obj := &gatewayv1.TCPRoute{}
	obj.SetGroupVersionKind(*gvk)
	return obj
}

func TestParsePLMSecretName(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name             string
		value            string
		defaultNamespace string
		expNamespace     string
		expName          string
	}{
		{
			name:             "plain name uses default namespace",
			value:            "my-secret",
			defaultNamespace: "nginx-gateway",
			expNamespace:     "nginx-gateway",
			expName:          "my-secret",
		},
		{
			name:             "namespaced name overrides default",
			value:            "other-ns/my-secret",
			defaultNamespace: "nginx-gateway",
			expNamespace:     "other-ns",
			expName:          "my-secret",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			ns, name := parsePLMSecretName(test.value, test.defaultNamespace)

			g.Expect(ns).To(Equal(test.expNamespace))
			g.Expect(name).To(Equal(test.expName))
		})
	}
}

func TestBuildPLMSecretNames(t *testing.T) {
	t.Parallel()
	tests := []struct {
		plmCfg   *config.PLMStorageConfig
		expected map[types.NamespacedName][]graph.PLMRole
		name     string
		ns       string
	}{
		{
			name:     "nil config returns nil",
			plmCfg:   nil,
			ns:       "nginx-gateway",
			expected: nil,
		},
		{
			name: "plain names use default namespace",
			plmCfg: &config.PLMStorageConfig{
				URL:                   "http://example.com",
				CredentialsSecretName: "cred-secret",
				CASecretName:          "ca-secret",
			},
			ns: "nginx-gateway",
			expected: map[types.NamespacedName][]graph.PLMRole{
				{Namespace: "nginx-gateway", Name: "cred-secret"}: {graph.PLMRoleCredentials},
				{Namespace: "nginx-gateway", Name: "ca-secret"}:   {graph.PLMRoleCA},
			},
		},
		{
			name: "namespaced names override default",
			plmCfg: &config.PLMStorageConfig{ //nolint:gosec // not hardcoded credentials, these are secret names
				URL:                   "http://example.com",
				CredentialsSecretName: "plm-ns/cred-secret",
				CASecretName:          "plm-ns/ca-secret",
				ClientSSLSecretName:   "plm-ns/client-secret",
			},
			ns: "nginx-gateway",
			expected: map[types.NamespacedName][]graph.PLMRole{
				{Namespace: "plm-ns", Name: "cred-secret"}:   {graph.PLMRoleCredentials},
				{Namespace: "plm-ns", Name: "ca-secret"}:     {graph.PLMRoleCA},
				{Namespace: "plm-ns", Name: "client-secret"}: {graph.PLMRoleClientSSL},
			},
		},
		{
			name: "mixed namespaced and plain names",
			plmCfg: &config.PLMStorageConfig{ //nolint:gosec // not hardcoded credentials, these are secret names
				URL:                   "http://example.com",
				CredentialsSecretName: "other-ns/cred-secret",
				CASecretName:          "ca-secret",
			},
			ns: "nginx-gateway",
			expected: map[types.NamespacedName][]graph.PLMRole{
				{Namespace: "other-ns", Name: "cred-secret"}:    {graph.PLMRoleCredentials},
				{Namespace: "nginx-gateway", Name: "ca-secret"}: {graph.PLMRoleCA},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			result := buildPLMSecretNames(test.plmCfg, test.ns)

			g.Expect(result).To(Equal(test.expected))
		})
	}
}

func TestValidateSecretData(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		secret    *apiv1.Secret
		fields    []string
		expectErr bool
	}{
		{
			name: "all fields present",
			secret: &apiv1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "my-secret"},
				Data: map[string][]byte{
					"key1": []byte("val1"),
					"key2": []byte("val2"),
				},
			},
			fields:    []string{"key1", "key2"},
			expectErr: false,
		},
		{
			name: "missing field",
			secret: &apiv1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "my-secret"},
				Data: map[string][]byte{
					"key1": []byte("val1"),
				},
			},
			fields:    []string{"key1", "missing"},
			expectErr: true,
		},
		{
			name: "no fields requested",
			secret: &apiv1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "my-secret"},
				Data:       map[string][]byte{},
			},
			fields:    []string{},
			expectErr: false,
		},
		{
			name: "nil data map with field requested",
			secret: &apiv1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "my-secret"},
			},
			fields:    []string{"key1"},
			expectErr: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			err := validateSecretData(test.secret, test.fields...)
			if test.expectErr {
				g.Expect(err).To(HaveOccurred())
			} else {
				g.Expect(err).ToNot(HaveOccurred())
			}
		})
	}
}

func TestBuildManagerCache(t *testing.T) {
	t.Parallel()

	tests := []struct {
		expectedNamespaces          map[string]cache.Config
		expectedSecretNamespaces    map[string]cache.Config
		expectedSecretLabelSelector labels.Selector
		name                        string
		cfg                         config.Config
	}{
		{
			name:               "no watch namespaces",
			cfg:                config.Config{},
			expectedNamespaces: nil,
		},
		{
			name: "watch namespaces includes pod namespace",
			cfg: config.Config{
				WatchNamespaces: []string{"ns1", "ns2"},
				GatewayPodConfig: config.GatewayPodConfig{
					Namespace: "ns1",
				},
			},
			expectedNamespaces: map[string]cache.Config{
				"ns1": {},
				"ns2": {},
			},
		},
		{
			name: "watch namespaces does not include pod namespace - gets added",
			cfg: config.Config{
				WatchNamespaces: []string{"ns1"},
				GatewayPodConfig: config.GatewayPodConfig{
					Namespace: "pod-ns",
				},
			},
			expectedNamespaces: map[string]cache.Config{
				"ns1":    {},
				"pod-ns": {},
			},
		},
		{
			name: "secret label selector is set",
			cfg: config.Config{
				SecretLabelSelector: "gateway.nginx.org/watch=true",
				GatewayPodConfig: config.GatewayPodConfig{
					Namespace: "ngf-ns",
				},
			},
			expectedNamespaces:          nil,
			expectedSecretLabelSelector: labels.SelectorFromSet(labels.Set{"gateway.nginx.org/watch": "true"}),
			expectedSecretNamespaces: map[string]cache.Config{
				"ngf-ns":            {LabelSelector: labels.Everything()},
				cache.AllNamespaces: {},
			},
		},
		{
			name: "secret label selector is set with watch namespaces",
			cfg: config.Config{
				SecretLabelSelector: "gateway.nginx.org/watch=true",
				WatchNamespaces:     []string{"ns1"},
				GatewayPodConfig: config.GatewayPodConfig{
					Namespace: "ngf-ns",
				},
			},
			expectedNamespaces: map[string]cache.Config{
				"ns1":    {},
				"ngf-ns": {},
			},
			expectedSecretLabelSelector: labels.SelectorFromSet(labels.Set{"gateway.nginx.org/watch": "true"}),
			expectedSecretNamespaces: map[string]cache.Config{
				"ngf-ns": {LabelSelector: labels.Everything()},
				"ns1":    {},
			},
		},
		{
			name:                        "secret label selector is not set",
			cfg:                         config.Config{},
			expectedNamespaces:          nil,
			expectedSecretLabelSelector: nil,
			expectedSecretNamespaces:    nil,
		},
		{
			name: "secret namespaces are set - pod namespace gets added",
			cfg: config.Config{
				SecretNamespaces: []string{"ns1", "ns2"},
				GatewayPodConfig: config.GatewayPodConfig{
					Namespace: "pod-ns",
				},
			},
			expectedNamespaces: nil,
			expectedSecretNamespaces: map[string]cache.Config{
				"ns1":    {},
				"ns2":    {},
				"pod-ns": {},
			},
		},
		{
			name: "secret namespaces include pod namespace",
			cfg: config.Config{
				SecretNamespaces: []string{"pod-ns"},
				GatewayPodConfig: config.GatewayPodConfig{
					Namespace: "pod-ns",
				},
			},
			expectedNamespaces: nil,
			expectedSecretNamespaces: map[string]cache.Config{
				"pod-ns": {},
			},
		},
		{
			name: "secret namespaces narrow the scope of watch namespaces for Secrets only",
			cfg: config.Config{
				WatchNamespaces:  []string{"ns1", "ns2"},
				SecretNamespaces: []string{"ns1"},
				GatewayPodConfig: config.GatewayPodConfig{
					Namespace: "pod-ns",
				},
			},
			expectedNamespaces: map[string]cache.Config{
				"ns1":    {},
				"ns2":    {},
				"pod-ns": {},
			},
			expectedSecretNamespaces: map[string]cache.Config{
				"ns1":    {},
				"pod-ns": {},
			},
		},
		{
			// The NGF namespace must keep the labels.Everything() exemption even when it is listed
			// in the secret namespaces, otherwise NGF cannot copy its own Secrets again (#6127).
			name: "secret namespaces with secret label selector keep the NGF namespace exempt",
			cfg: config.Config{
				SecretLabelSelector: "gateway.nginx.org/watch=true",
				SecretNamespaces:    []string{"ns1", "ngf-ns"},
				GatewayPodConfig: config.GatewayPodConfig{
					Namespace: "ngf-ns",
				},
			},
			expectedNamespaces:          nil,
			expectedSecretLabelSelector: labels.SelectorFromSet(labels.Set{"gateway.nginx.org/watch": "true"}),
			expectedSecretNamespaces: map[string]cache.Config{
				"ngf-ns": {LabelSelector: labels.Everything()},
				"ns1":    {},
			},
		},
		{
			// An empty key is cache.AllNamespaces, which would turn the Secret watch cluster-wide again.
			name: "secret namespaces with empty pod namespace do not include all namespaces",
			cfg: config.Config{
				SecretNamespaces: []string{"ns1"},
			},
			expectedNamespaces: nil,
			expectedSecretNamespaces: map[string]cache.Config{
				"ns1": {},
			},
		},
		{
			name: "secret label selector with empty pod namespace does not exempt all namespaces",
			cfg: config.Config{
				SecretLabelSelector: "gateway.nginx.org/watch=true",
				WatchNamespaces:     []string{"ns1"},
			},
			expectedNamespaces: map[string]cache.Config{
				"ns1": {},
				"":    {},
			},
			expectedSecretLabelSelector: labels.SelectorFromSet(labels.Set{"gateway.nginx.org/watch": "true"}),
			expectedSecretNamespaces: map[string]cache.Config{
				"ns1": {},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			result, err := buildManagerCache(test.cfg)
			g.Expect(err).ToNot(HaveOccurred())

			g.Expect(result.DefaultNamespaces).To(Equal(test.expectedNamespaces))
			g.Expect(result.ByObject).To(HaveLen(3))
			g.Expect(result.DefaultTransform).ToNot(BeNil())

			var secretByObject *cache.ByObject
			for obj, byObj := range result.ByObject {
				if _, ok := obj.(*apiv1.Secret); ok {
					byObjCopy := byObj
					secretByObject = &byObjCopy
					break
				}
			}
			g.Expect(secretByObject).ToNot(BeNil())
			g.Expect(secretByObject.Namespaces).To(Equal(test.expectedSecretNamespaces))
			if test.expectedSecretLabelSelector != nil {
				g.Expect(secretByObject.Label).ToNot(BeNil())
				g.Expect(secretByObject.Label.String()).To(Equal(test.expectedSecretLabelSelector.String()))
			} else {
				g.Expect(secretByObject.Label).To(BeNil())
			}

			g.Expect(secretByObject.Namespaces).To(HaveLen(len(test.expectedSecretNamespaces)))
			for ns, expectedCfg := range test.expectedSecretNamespaces {
				actualCfg, ok := secretByObject.Namespaces[ns]
				g.Expect(ok).To(BeTrue(), "expected Secret cache config for namespace %q", ns)
				if expectedCfg.LabelSelector != nil {
					g.Expect(actualCfg.LabelSelector.String()).To(Equal(expectedCfg.LabelSelector.String()))
				} else {
					g.Expect(actualCfg.LabelSelector).To(BeNil())
				}
			}
		})
	}
}

func TestSecretLabelsForSelector(t *testing.T) {
	t.Parallel()

	tests := []struct {
		expected    map[string]string
		name        string
		selector    string
		expectError bool
	}{
		{
			name:     "equality",
			selector: "gateway.nginx.org/watch=true",
			expected: map[string]string{"gateway.nginx.org/watch": "true"},
		},
		{
			name:     "multiple equality",
			selector: "a=1,b==2",
			expected: map[string]string{"a": "1", "b": "2"},
		},
		{
			name:     "in picks lowest sorted value",
			selector: "env in (prod,dev)",
			expected: map[string]string{"env": "dev"},
		},
		{
			name:     "exists gets empty value",
			selector: "watched",
			expected: map[string]string{"watched": ""},
		},
		{
			name:     "greater than",
			selector: "tier>5",
			expected: map[string]string{"tier": "6"},
		},
		{
			name:     "less than",
			selector: "tier<5",
			expected: map[string]string{"tier": "4"},
		},
		{
			name:     "negative operators are skipped",
			selector: "a notin (1),b!=2,c",
			expected: map[string]string{"c": ""},
		},
		{
			name:     "mixed operators",
			selector: "a=1,env in (prod,dev),tier>2,w",
			expected: map[string]string{"a": "1", "env": "dev", "tier": "3", "w": ""},
		},
		{
			name:        "unsatisfiable equality conflict",
			selector:    "a=1,a!=1",
			expectError: true,
		},
		{
			name:        "unsatisfiable in conflict",
			selector:    "a in (1),a notin (1)",
			expectError: true,
		},
		{
			name:     "in skips value excluded by same-key rule",
			selector: "env in (dev,prod),env!=dev",
			expected: map[string]string{"env": "prod"},
		},
		{
			name:     "multiple greater than keep satisfying value",
			selector: "tier>5,tier>2",
			expected: map[string]string{"tier": "6"},
		},
		{
			name:     "in combined with greater than",
			selector: "tier in (5),tier>2",
			expected: map[string]string{"tier": "5"},
		},
		{
			name:        "NGF-owned label is rejected",
			selector:    "app.kubernetes.io/instance=shared",
			expectError: true,
		},
		{
			name:        "NGF-owned label is rejected even when negated",
			selector:    "!app.kubernetes.io/managed-by",
			expectError: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			selector, err := labels.Parse(test.selector)
			g.Expect(err).ToNot(HaveOccurred())

			secretLabels, err := secretLabelsForSelector(selector)
			if test.expectError {
				g.Expect(err).To(HaveOccurred())
				return
			}
			g.Expect(err).ToNot(HaveOccurred())
			g.Expect(secretLabels).To(Equal(test.expected))
			g.Expect(selector.Matches(labels.Set(secretLabels))).To(BeTrue())
		})
	}
}

func TestFeatureFlagControllerCfgs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		expectedKinds []string
		cfg           config.Config
		expectedLen   int
	}{
		{
			name:        "no feature flags enabled",
			cfg:         config.Config{},
			expectedLen: 0,
		},
		{
			name: "inference extension enabled",
			cfg: config.Config{
				InferenceExtension: true,
			},
			expectedKinds: []string{"InferencePool"},
		},
		{
			name: "snippets filters enabled",
			cfg: config.Config{
				SnippetsFilters: true,
			},
			expectedKinds: []string{"SnippetsFilter"},
		},
		{
			name: "snippets enabled adds SnippetsFilter and SnippetsPolicy",
			cfg: config.Config{
				Snippets: true,
			},
			expectedKinds: []string{"SnippetsFilter", "SnippetsPolicy"},
		},
		{
			name: "external load balancer enabled",
			cfg: config.Config{
				ExternalLoadBalancer: true,
			},
			expectedKinds: []string{"ExternalLoadBalancer"},
		},
		{
			name: "payload processor enabled",
			cfg: config.Config{
				PayloadProcessor: true,
			},
			expectedKinds: []string{"PayloadProcessor"},
		},
		{
			name: "PLM storage configured adds APPolicy and APLogConf",
			cfg: config.Config{
				PLMStorageConfig: &config.PLMStorageConfig{
					URL: "http://example.com",
				},
			},
			expectedKinds: []string{"APPolicy", "APLogConf"},
		},
		{
			name: "all features enabled",
			cfg: config.Config{
				PLMStorageConfig: &config.PLMStorageConfig{
					URL: "http://example.com",
				},
				InferenceExtension:   true,
				SnippetsFilters:      true,
				Snippets:             true,
				ExternalLoadBalancer: true,
				PayloadProcessor:     true,
			},
			expectedKinds: []string{
				"APPolicy",
				"APLogConf",
				"InferencePool",
				"SnippetsFilter",
				"ExternalLoadBalancer",
				"SnippetsPolicy",
				"PayloadProcessor",
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			result := featureFlagControllerCfgs(test.cfg)
			g.Expect(result).To(HaveLen(len(test.expectedKinds)))
		})
	}
}

// createManagerTestScheme creates a new runtime.Scheme
// with the necessary API schemes registered.
func createManagerTestScheme() *runtime.Scheme {
	scheme := runtime.NewScheme()

	utilruntime.Must(gatewayv1.Install(scheme))
	utilruntime.Must(apiv1.AddToScheme(scheme))
	utilruntime.Must(appsv1.AddToScheme(scheme))
	utilruntime.Must(autoscalingv2.AddToScheme(scheme))
	utilruntime.Must(policyv1.AddToScheme(scheme))
	utilruntime.Must(rbacv1.AddToScheme(scheme))

	return scheme
}

func TestCreateAndRegisterProvisioner(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	mgr, err := manager.New(&rest.Config{}, manager.Options{
		Scheme: createManagerTestScheme(),
		Controller: crconfig.Controller{
			// Skip name validation for the controller.
			// This allows multiple controllers to be created with the same name,
			// which is required for parallel test runs.
			SkipNameValidation: helpers.GetPointer(true),
		},
	})
	g.Expect(err).ToNot(HaveOccurred())

	nginxUpdater := &agent.NginxUpdaterImpl{
		NginxDeployments: agent.NewDeploymentStore(agentgrpc.NewConnectionsTracker()),
	}
	statusQueue := status.NewQueue()
	recorder := &k8sEvents.FakeRecorder{}

	// fullCfg is a config.Config with all fields set to non-default values.
	fullCfg := config.Config{
		GatewayClassName: "test-gc",
		GatewayCtlrName:  "gateway.nginx.org/nginx-gateway-controller",
		GatewayPodConfig: config.GatewayPodConfig{
			InstanceName: "test-instance",
			Namespace:    "nginx-gateway",
		},
		RuntimeLogger:      config.RuntimeLogger{Logger: logr.Discard()},
		AgentTLSSecretName: "agent-tls-secret",
		NGINXSCCName:       "nginx-scc",
		Plus:               true,
		UsageReportConfig: config.UsageReportConfig{
			SecretName:          "jwt-secret",
			CASecretName:        "ca-secret",
			ClientSSLSecretName: "client-secret",
		},
		NginxDockerSecretNames: []string{"docker-secret"},
		NginxOneConsoleTelemetryConfig: config.ManagementPlaneTelemetryConfig{
			DataplaneKeySecretName: "n1c-key",
			EndpointHost:           "agent.connect.nginx.com",
			EndpointPort:           443,
		},
		NginxInstanceManagerTelemetryConfig: config.ManagementPlaneTelemetryConfig{
			EndpointHost: "nim.example.com",
			EndpointPort: 4317,
		},
		InferenceExtension:          true,
		EndpointPickerDisableTLS:    true,
		EndpointPickerTLSSkipVerify: true,
		EPPResponsePhase:            "headers",
		ServerTLSDomain:             "custom.domain",
		ExternalLoadBalancer:        true,
	}

	tests := []struct {
		name string
		cfg  config.Config
	}{
		{
			name: "all config fields set",
			cfg:  fullCfg,
		},
		{
			name: "defaults serverTLSDomain to svc when empty",
			cfg: func() config.Config {
				cfg := fullCfg
				cfg.ServerTLSDomain = ""
				return cfg
			}(),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			secretFilter, err := newSecretLabelFilter(tt.cfg)
			g.Expect(err).ToNot(HaveOccurred())

			prov, err := createAndRegisterProvisioner(
				t.Context(),
				tt.cfg,
				mgr,
				nginxUpdater,
				statusQueue,
				recorder,
				secretFilter,
			)
			g.Expect(err).ToNot(HaveOccurred())
			g.Expect(prov).ToNot(BeNil())
		})
	}
}
