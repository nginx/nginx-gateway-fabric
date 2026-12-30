package graph

import (
	"fmt"
	"testing"

	. "github.com/onsi/gomega"
	apiv1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"sigs.k8s.io/controller-runtime/pkg/client"
	v1 "sigs.k8s.io/gateway-api/apis/v1"

	ngfAPIv1alpha1 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	ngfAPIv1alpha2 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha2"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/conditions"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/resolver"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/controller"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/kinds"
)

var (
	secretSameNs = &apiv1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "test",
			Name:      "secret",
		},
		Data: map[string][]byte{
			apiv1.TLSCertKey:       cert,
			apiv1.TLSPrivateKeyKey: key,
		},
		Type: apiv1.SecretTypeTLS,
	}

	secretDiffNamespace = &apiv1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "diff-ns",
			Name:      "secret-diff-ns",
		},
		Data: map[string][]byte{
			apiv1.TLSCertKey:       cert,
			apiv1.TLSPrivateKeyKey: key,
		},
		Type: apiv1.SecretTypeTLS,
	}
)

func TestProcessGateways(t *testing.T) {
	t.Parallel()
	const gcName = "test-gc"

	gw1 := &v1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "test",
			Name:      "gateway-1",
		},
		Spec: v1.GatewaySpec{
			GatewayClassName: gcName,
		},
	}
	gw2 := &v1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "test",
			Name:      "gateway-2",
		},
		Spec: v1.GatewaySpec{
			GatewayClassName: gcName,
		},
	}

	tests := []struct {
		gws      map[types.NamespacedName]*v1.Gateway
		expected map[types.NamespacedName]*v1.Gateway
		name     string
	}{
		{
			gws:      nil,
			expected: nil,
			name:     "no gateways",
		},
		{
			gws: map[types.NamespacedName]*v1.Gateway{
				{Namespace: "test", Name: "some-gateway"}: {
					Spec: v1.GatewaySpec{GatewayClassName: "some-class"},
				},
			},
			expected: nil,
			name:     "unrelated gateway",
		},
		{
			gws: map[types.NamespacedName]*v1.Gateway{
				{Namespace: "test", Name: "gateway-1"}: gw1,
			},
			expected: map[types.NamespacedName]*v1.Gateway{
				{Namespace: "test", Name: "gateway-1"}: gw1,
			},
			name: "one gateway",
		},
		{
			gws: map[types.NamespacedName]*v1.Gateway{
				{Namespace: "test", Name: "gateway-1"}: gw1,
				{Namespace: "test", Name: "gateway-2"}: gw2,
			},
			expected: map[types.NamespacedName]*v1.Gateway{
				{Namespace: "test", Name: "gateway-1"}: gw1,
				{Namespace: "test", Name: "gateway-2"}: gw2,
			},
			name: "multiple gateways",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			result := processGateways(test.gws, gcName)
			g.Expect(helpers.Diff(test.expected, result)).To(BeEmpty())
		})
	}
}

func TestBuildGateway(t *testing.T) {
	const gcName = "my-gateway-class"

	labelSet := map[string]string{
		"key": "value",
	}
	listenerAllowedRoutes := v1.Listener{
		Name:     "listener-with-allowed-routes",
		Hostname: helpers.GetPointer[v1.Hostname]("foo.example.com"),
		Port:     80,
		Protocol: v1.HTTPProtocolType,
		AllowedRoutes: &v1.AllowedRoutes{
			Kinds: []v1.RouteGroupKind{
				{Kind: kinds.HTTPRoute, Group: helpers.GetPointer[v1.Group](v1.GroupName)},
			},
			Namespaces: &v1.RouteNamespaces{
				From:     helpers.GetPointer(v1.NamespacesFromSelector),
				Selector: &metav1.LabelSelector{MatchLabels: labelSet},
			},
		},
	}
	listenerInvalidSelector := *listenerAllowedRoutes.DeepCopy()
	listenerInvalidSelector.Name = "listener-with-invalid-selector"
	listenerInvalidSelector.AllowedRoutes.Namespaces.Selector.MatchExpressions = []metav1.LabelSelectorRequirement{
		{
			Operator: "invalid",
		},
	}

	secretSameNs := &apiv1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "test",
			Name:      "secret",
		},
		Data: map[string][]byte{
			apiv1.TLSCertKey:       cert,
			apiv1.TLSPrivateKeyKey: key,
		},
		Type: apiv1.SecretTypeTLS,
	}

	listenerTLSConfigSameNs := &v1.ListenerTLSConfig{
		Mode: helpers.GetPointer(v1.TLSModeTerminate),
		CertificateRefs: []v1.SecretObjectReference{
			{
				Kind:      helpers.GetPointer[v1.Kind]("Secret"),
				Name:      v1.ObjectName(secretSameNs.Name),
				Namespace: (*v1.Namespace)(&secretSameNs.Namespace),
			},
		},
	}

	tlsConfigInvalidSecret := &v1.ListenerTLSConfig{
		Mode: helpers.GetPointer(v1.TLSModeTerminate),
		CertificateRefs: []v1.SecretObjectReference{
			{
				Kind:      helpers.GetPointer[v1.Kind]("Secret"),
				Name:      "does-not-exist",
				Namespace: helpers.GetPointer[v1.Namespace]("test"),
			},
		},
	}

	secretDiffNamespace := &apiv1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "diff-ns",
			Name:      "secret",
		},
		Data: map[string][]byte{
			apiv1.TLSCertKey:       cert,
			apiv1.TLSPrivateKeyKey: key,
		},
		Type: apiv1.SecretTypeTLS,
	}

	listenerTLSConfigDiffNs := &v1.ListenerTLSConfig{
		Mode: helpers.GetPointer(v1.TLSModeTerminate),
		CertificateRefs: []v1.SecretObjectReference{
			{
				Kind:      helpers.GetPointer[v1.Kind]("Secret"),
				Name:      v1.ObjectName(secretDiffNamespace.Name),
				Namespace: (*v1.Namespace)(&secretDiffNamespace.Namespace),
			},
		},
	}

	// TLS config with two invalid certs (both do not exist).
	tlsConfigTwoInvalidSecrets := &v1.ListenerTLSConfig{
		Mode: helpers.GetPointer(v1.TLSModeTerminate),
		CertificateRefs: []v1.SecretObjectReference{
			{
				Kind:      helpers.GetPointer[v1.Kind]("Secret"),
				Name:      "does-not-exist-1",
				Namespace: helpers.GetPointer[v1.Namespace]("test"),
			},
			{
				Kind:      helpers.GetPointer[v1.Kind]("Secret"),
				Name:      "does-not-exist-2",
				Namespace: helpers.GetPointer[v1.Namespace]("test"),
			},
		},
	}

	// TLS config with one valid cert (same-ns secret) and one invalid cert (does not exist).
	tlsConfigOneValidOneInvalid := &v1.ListenerTLSConfig{
		Mode: helpers.GetPointer(v1.TLSModeTerminate),
		CertificateRefs: []v1.SecretObjectReference{
			{
				Kind:      helpers.GetPointer[v1.Kind]("Secret"),
				Name:      v1.ObjectName(secretSameNs.Name),
				Namespace: (*v1.Namespace)(&secretSameNs.Namespace),
			},
			{
				Kind:      helpers.GetPointer[v1.Kind]("Secret"),
				Name:      "does-not-exist",
				Namespace: helpers.GetPointer[v1.Namespace]("test"),
			},
		},
	}

	// TLS config with one valid cert (same-ns secret) and one cross-namespace cert without reference grant.
	tlsConfigOneValidOneRefNotPermitted := &v1.ListenerTLSConfig{
		Mode: helpers.GetPointer(v1.TLSModeTerminate),
		CertificateRefs: []v1.SecretObjectReference{
			{
				Kind:      helpers.GetPointer[v1.Kind]("Secret"),
				Name:      v1.ObjectName(secretSameNs.Name),
				Namespace: (*v1.Namespace)(&secretSameNs.Namespace),
			},
			{
				Kind:      helpers.GetPointer[v1.Kind]("Secret"),
				Name:      v1.ObjectName(secretDiffNamespace.Name),
				Namespace: (*v1.Namespace)(&secretDiffNamespace.Namespace),
			},
		},
	}

	createListener := func(
		name string,
		hostname string,
		port int,
		protocol v1.ProtocolType,
		tls *v1.ListenerTLSConfig,
	) v1.Listener {
		return v1.Listener{
			Name:     v1.SectionName(name),
			Hostname: (*v1.Hostname)(helpers.GetPointer(hostname)),
			Port:     v1.PortNumber(port), //nolint:gosec // port number will not overflow int32
			Protocol: protocol,
			TLS:      tls,
		}
	}
	createHTTPListener := func(name, hostname string, port int) v1.Listener {
		return createListener(name, hostname, port, v1.HTTPProtocolType, nil)
	}
	createTCPListener := func(name, hostname string, port int) v1.Listener {
		return createListener(name, hostname, port, v1.TCPProtocolType, nil)
	}
	createTLSListener := func(name, hostname string, port int) v1.Listener {
		return createListener(
			name,
			hostname,
			port,
			v1.TLSProtocolType,
			&v1.ListenerTLSConfig{Mode: helpers.GetPointer(v1.TLSModePassthrough)},
		)
	}
	createHTTPSListener := func(name, hostname string, port int, tls *v1.ListenerTLSConfig) v1.Listener {
		return createListener(name, hostname, port, v1.HTTPSProtocolType, tls)
	}

	// foo http listeners
	foo80Listener1 := createHTTPListener("foo-80-1", "foo.example.com", 80)
	foo8080Listener := createHTTPListener("foo-8080", "foo.example.com", 8080)
	foo8081Listener := createHTTPListener("foo-8081", "foo.example.com", 8081)
	foo443HTTPListener := createHTTPListener("foo-443-http", "foo.example.com", 443)

	// foo https listeners
	foo80HTTPSListener := createHTTPSListener("foo-80-https", "foo.example.com", 80, listenerTLSConfigSameNs)
	foo443HTTPSListener1 := createHTTPSListener("foo-443-https-1", "foo.example.com", 443, listenerTLSConfigSameNs)
	foo8443HTTPSListener := createHTTPSListener("foo-8443-https", "foo.example.com", 8443, listenerTLSConfigSameNs)
	splat443HTTPSListener := createHTTPSListener("splat-443-https", "*.example.com", 443, listenerTLSConfigSameNs)

	// bar http listener
	bar80Listener := createHTTPListener("bar-80", "bar.example.com", 80)

	// bar https listeners
	bar443HTTPSListener := createHTTPSListener("bar-443-https", "bar.example.com", 443, listenerTLSConfigSameNs)
	bar8443HTTPSListener := createHTTPSListener("bar-8443-https", "bar.example.com", 8443, listenerTLSConfigSameNs)

	// https listener that references secret in different namespace
	crossNamespaceSecretListener := createHTTPSListener(
		"listener-cross-ns-secret",
		"foo.example.com",
		443,
		listenerTLSConfigDiffNs,
	)

	// tls listeners
	foo443TLSListener := createTLSListener("foo-443-tls", "foo.example.com", 443)

	// invalid listeners
	// TCP listener with hostname is invalid because TCP doesn't support hostname
	invalidProtocolListener := createTCPListener("invalid-protocol", "bar.example.com", 80)
	invalidPortListener := createHTTPListener("invalid-port", "invalid-port", 0)
	invalidProtectedPortListener := createHTTPListener("invalid-protected-port", "invalid-protected-port", 9113)
	invalidHostnameListener := createHTTPListener("invalid-hostname", "$example.com", 80)
	invalidHTTPSHostnameListener := createHTTPSListener(
		"invalid-https-hostname",
		"$example.com",
		443,
		listenerTLSConfigDiffNs,
	)
	invalidTLSConfigListener := createHTTPSListener(
		"invalid-tls-config",
		"foo.example.com",
		443,
		tlsConfigInvalidSecret,
	)
	partialInvalidCertListener := createHTTPSListener(
		"partial-invalid-cert",
		"foo.example.com",
		443,
		tlsConfigOneValidOneInvalid,
	)
	partialRefNotPermittedListener := createHTTPSListener(
		"partial-ref-not-permitted",
		"foo.example.com",
		443,
		tlsConfigOneValidOneRefNotPermitted,
	)
	allInvalidCertsListener := createHTTPSListener(
		"all-invalid-certs",
		"foo.example.com",
		443,
		tlsConfigTwoInvalidSecrets,
	)
	invalidHTTPSPortListener := createHTTPSListener(
		"invalid-https-port",
		"foo.example.com",
		65536,
		listenerTLSConfigDiffNs,
	)

	const (
		invalidHostnameMsg = `hostname: Invalid value: "$example.com": a lowercase RFC 1123 subdomain ` +
			"must consist of lower case alphanumeric characters, '-' or '.', and must start and end " +
			"with an alphanumeric character (e.g. 'example.com', regex used for validation is " +
			`'[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*')`

		conflict80PortMsg = "Multiple listeners for the same port 80 specify incompatible protocols; " +
			"ensure only one protocol per port"

		conflict443PortMsg = "Multiple listeners for the same port 443 specify incompatible protocols; " +
			"ensure only one protocol per port"

		conflict443HostnameMsg = "HTTPS and TLS listeners for the same port 443 specify overlapping hostnames; " +
			"ensure no overlapping hostnames for HTTPS and TLS listeners for the same port"
	)

	type gatewayCfg struct {
		ref              *v1.LocalParametersReference
		allowedListeners *v1.AllowedListeners
		TLS              *v1.GatewayTLSConfig
		name             string
		defaultScope     v1.GatewayDefaultScope
		listeners        []v1.Listener
		addresses        []v1.GatewaySpecAddress
	}

	var lastCreatedGateway *v1.Gateway
	createGateway := func(cfg gatewayCfg) map[types.NamespacedName]*v1.Gateway {
		gatewayMap := make(map[types.NamespacedName]*v1.Gateway)
		lastCreatedGateway = &v1.Gateway{
			ObjectMeta: metav1.ObjectMeta{
				Name:      cfg.name,
				Namespace: "test",
			},
			Spec: v1.GatewaySpec{
				GatewayClassName: gcName,
				Listeners:        cfg.listeners,
				Addresses:        cfg.addresses,
				AllowedListeners: cfg.allowedListeners,
				TLS:              cfg.TLS,
				DefaultScope:     cfg.defaultScope,
			},
		}

		if cfg.ref != nil {
			lastCreatedGateway.Spec.Infrastructure = &v1.GatewayInfrastructure{
				ParametersRef: cfg.ref,
			}
		}

		gatewayMap[types.NamespacedName{
			Namespace: lastCreatedGateway.Namespace,
			Name:      lastCreatedGateway.Name,
		}] = lastCreatedGateway
		return gatewayMap
	}

	getLastCreatedGateway := func() *v1.Gateway {
		return lastCreatedGateway
	}

	validGwNp := &ngfAPIv1alpha2.NginxProxy{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "test",
			Name:      "valid-gw-np",
		},
		Spec: ngfAPIv1alpha2.NginxProxySpec{
			Logging: &ngfAPIv1alpha2.NginxLogging{ErrorLevel: helpers.GetPointer(ngfAPIv1alpha2.NginxLogLevelError)},
			Metrics: &ngfAPIv1alpha2.Metrics{
				Disable: helpers.GetPointer(false),
				Port:    helpers.GetPointer(int32(90)),
			},
		},
	}
	validGwNpRef := &v1.LocalParametersReference{
		Group: ngfAPIv1alpha2.GroupName,
		Kind:  kinds.NginxProxy,
		Name:  validGwNp.Name,
	}
	invalidGwNp := &ngfAPIv1alpha2.NginxProxy{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "test",
			Name:      "invalid-gw-np",
		},
	}
	invalidGwNpRef := &v1.LocalParametersReference{
		Group: ngfAPIv1alpha2.GroupName,
		Kind:  kinds.NginxProxy,
		Name:  invalidGwNp.Name,
	}
	invalidKindRef := &v1.LocalParametersReference{
		Group: ngfAPIv1alpha2.GroupName,
		Kind:  "Invalid",
		Name:  "invalid-kind",
	}
	npDoesNotExistRef := &v1.LocalParametersReference{
		Group: ngfAPIv1alpha2.GroupName,
		Kind:  kinds.NginxProxy,
		Name:  "does-not-exist",
	}

	validGcNp := &ngfAPIv1alpha2.NginxProxy{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "test",
			Name:      "valid-gc-np",
		},
		Spec: ngfAPIv1alpha2.NginxProxySpec{
			IPFamily: helpers.GetPointer(ngfAPIv1alpha2.Dual),
		},
	}

	validGC := &GatewayClass{
		Valid: true,
	}
	invalidGC := &GatewayClass{
		Valid: false,
	}

	validGCWithNp := &GatewayClass{
		Valid: true,
		NginxProxy: &NginxProxy{
			Source: validGcNp,
			Valid:  true,
		},
	}

	supportedKindsForListeners := []v1.RouteGroupKind{
		{Kind: v1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
		{Kind: v1.Kind(kinds.GRPCRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
		{Kind: v1.Kind(kinds.MCPRoute), Group: helpers.GetPointer[v1.Group](ngfAPIGroup)},
	}

	tests := []struct {
		gateway      map[types.NamespacedName]*v1.Gateway
		gatewayClass *GatewayClass
		refGrants    map[types.NamespacedName]*v1.ReferenceGrant
		expected     map[types.NamespacedName]*Gateway
		name         string
	}{
		{
			gateway:      createGateway(gatewayCfg{name: "gateway1", listeners: []v1.Listener{foo80Listener1, foo8080Listener}}),
			gatewayClass: validGC,
			expected: map[types.NamespacedName]*Gateway{
				{Namespace: "test", Name: "gateway1"}: {
					Source: getLastCreatedGateway(),
					Listeners: []*Listener{
						{
							Name:           "foo-80-1",
							GatewayName:    client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:         foo80Listener1,
							Valid:          true,
							Attachable:     true,
							Routes:         map[RouteKey]*L7Route{},
							L4Routes:       map[L4RouteKey]*L4Route{},
							SupportedKinds: supportedKindsForListeners,
						},
						{
							Name:           "foo-8080",
							GatewayName:    client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:         foo8080Listener,
							Valid:          true,
							Attachable:     true,
							Routes:         map[RouteKey]*L7Route{},
							L4Routes:       map[L4RouteKey]*L4Route{},
							SupportedKinds: supportedKindsForListeners,
						},
					},
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway1", gcName),
					},
					Valid: true,
				},
			},
			name: "valid http listeners",
		},
		{
			gateway: createGateway(
				gatewayCfg{name: "gateway-https", listeners: []v1.Listener{foo443HTTPSListener1, foo8443HTTPSListener}},
			),
			gatewayClass: validGC,
			expected: map[types.NamespacedName]*Gateway{
				{Namespace: "test", Name: "gateway-https"}: {
					Source: getLastCreatedGateway(),
					Listeners: []*Listener{
						{
							Name:            "foo-443-https-1",
							GatewayName:     client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:          foo443HTTPSListener1,
							Valid:           true,
							Attachable:      true,
							Routes:          map[RouteKey]*L7Route{},
							L4Routes:        map[L4RouteKey]*L4Route{},
							ResolvedSecrets: []types.NamespacedName{client.ObjectKeyFromObject(secretSameNs)},
							SupportedKinds:  supportedKindsForListeners,
						},
						{
							Name:            "foo-8443-https",
							GatewayName:     client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:          foo8443HTTPSListener,
							Valid:           true,
							Attachable:      true,
							Routes:          map[RouteKey]*L7Route{},
							L4Routes:        map[L4RouteKey]*L4Route{},
							ResolvedSecrets: []types.NamespacedName{client.ObjectKeyFromObject(secretSameNs)},
							SupportedKinds:  supportedKindsForListeners,
						},
					},
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway-https", gcName),
					},
					Valid: true,
				},
			},
			name: "valid https listeners",
		},
		{
			gateway:      createGateway(gatewayCfg{name: "gateway1", listeners: []v1.Listener{listenerAllowedRoutes}}),
			gatewayClass: validGC,
			expected: map[types.NamespacedName]*Gateway{
				{Namespace: "test", Name: "gateway1"}: {
					Source: getLastCreatedGateway(),
					Listeners: []*Listener{
						{
							Name:                      "listener-with-allowed-routes",
							GatewayName:               client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:                    listenerAllowedRoutes,
							Valid:                     true,
							Attachable:                true,
							AllowedRouteLabelSelector: labels.SelectorFromSet(labels.Set(labelSet)),
							Routes:                    map[RouteKey]*L7Route{},
							L4Routes:                  map[L4RouteKey]*L4Route{},
							SupportedKinds: []v1.RouteGroupKind{
								{Kind: kinds.HTTPRoute, Group: helpers.GetPointer[v1.Group](v1.GroupName)},
							},
						},
					},
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway1", gcName),
					},
					Valid: true,
				},
			},
			name: "valid http listener with allowed routes label selector",
		},
		{
			gateway:      createGateway(gatewayCfg{name: "gateway1", listeners: []v1.Listener{crossNamespaceSecretListener}}),
			gatewayClass: validGC,
			refGrants: map[types.NamespacedName]*v1.ReferenceGrant{
				{Name: "ref-grant", Namespace: "diff-ns"}: {
					ObjectMeta: metav1.ObjectMeta{
						Name:      "ref-grant",
						Namespace: "diff-ns",
					},
					Spec: v1.ReferenceGrantSpec{
						From: []v1.ReferenceGrantFrom{
							{
								Group:     v1.GroupName,
								Kind:      kinds.Gateway,
								Namespace: "test",
							},
						},
						To: []v1.ReferenceGrantTo{
							{
								Group: "core",
								Kind:  "Secret",
								Name:  helpers.GetPointer(v1.ObjectName(secretDiffNamespace.Name)),
							},
						},
					},
				},
			},
			expected: map[types.NamespacedName]*Gateway{
				{Namespace: "test", Name: "gateway1"}: {
					Source: getLastCreatedGateway(),
					Listeners: []*Listener{
						{
							Name:            "listener-cross-ns-secret",
							GatewayName:     client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:          crossNamespaceSecretListener,
							Valid:           true,
							Attachable:      true,
							Routes:          map[RouteKey]*L7Route{},
							L4Routes:        map[L4RouteKey]*L4Route{},
							ResolvedSecrets: []types.NamespacedName{client.ObjectKeyFromObject(secretDiffNamespace)},
							SupportedKinds:  supportedKindsForListeners,
						},
					},
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway1", gcName),
					},
					Valid: true,
				},
			},
			name: "valid https listener with cross-namespace secret; allowed by reference grant",
		},
		{
			gateway: createGateway(gatewayCfg{
				name:      "gateway-valid-np",
				listeners: []v1.Listener{foo80Listener1},
				ref:       validGwNpRef,
			}),
			gatewayClass: validGC,
			expected: map[types.NamespacedName]*Gateway{
				{Namespace: validGwNp.Namespace, Name: "gateway-valid-np"}: {
					Source: getLastCreatedGateway(),
					Listeners: []*Listener{
						{
							Name:           "foo-80-1",
							GatewayName:    client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:         foo80Listener1,
							Valid:          true,
							Attachable:     true,
							Routes:         map[RouteKey]*L7Route{},
							L4Routes:       map[L4RouteKey]*L4Route{},
							SupportedKinds: supportedKindsForListeners,
						},
					},
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway-valid-np", gcName),
					},
					Valid: true,
					NginxProxy: &NginxProxy{
						Source: validGwNp,
						Valid:  true,
					},
					EffectiveNginxProxy: &EffectiveNginxProxy{
						Logging: &ngfAPIv1alpha2.NginxLogging{
							ErrorLevel: helpers.GetPointer(ngfAPIv1alpha2.NginxLogLevelError),
						},
						Metrics: &ngfAPIv1alpha2.Metrics{
							Disable: helpers.GetPointer(false),
							Port:    helpers.GetPointer(int32(90)),
						},
					},
					Conditions: []conditions.Condition{conditions.NewGatewayResolvedRefs()},
				},
			},
			name: "valid http listener with valid NginxProxy; GatewayClass has no NginxProxy",
		},
		{
			gateway: createGateway(gatewayCfg{
				name:      "gateway-valid-np",
				listeners: []v1.Listener{foo80Listener1},
				ref:       validGwNpRef,
			}),
			gatewayClass: validGCWithNp,
			expected: map[types.NamespacedName]*Gateway{
				{Namespace: validGwNp.Namespace, Name: "gateway-valid-np"}: {
					Source: getLastCreatedGateway(),
					Listeners: []*Listener{
						{
							Name:           "foo-80-1",
							GatewayName:    client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:         foo80Listener1,
							Valid:          true,
							Attachable:     true,
							Routes:         map[RouteKey]*L7Route{},
							L4Routes:       map[L4RouteKey]*L4Route{},
							SupportedKinds: supportedKindsForListeners,
						},
					},
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway-valid-np", gcName),
					},
					Valid: true,
					NginxProxy: &NginxProxy{
						Source: validGwNp,
						Valid:  true,
					},
					EffectiveNginxProxy: &EffectiveNginxProxy{
						Logging: &ngfAPIv1alpha2.NginxLogging{
							ErrorLevel: helpers.GetPointer(ngfAPIv1alpha2.NginxLogLevelError),
						},
						IPFamily: helpers.GetPointer(ngfAPIv1alpha2.Dual),
						Metrics: &ngfAPIv1alpha2.Metrics{
							Disable: helpers.GetPointer(false),
							Port:    helpers.GetPointer(int32(90)),
						},
					},
					Conditions: []conditions.Condition{conditions.NewGatewayResolvedRefs()},
				},
			},
			name: "valid http listener with valid NginxProxy; GatewayClass has valid NginxProxy too",
		},
		{
			gateway:      createGateway(gatewayCfg{name: "gateway1", listeners: []v1.Listener{foo80Listener1}}),
			gatewayClass: validGCWithNp,
			expected: map[types.NamespacedName]*Gateway{
				{Namespace: "test", Name: "gateway1"}: {
					Source: getLastCreatedGateway(),
					Listeners: []*Listener{
						{
							Name:           "foo-80-1",
							GatewayName:    client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:         foo80Listener1,
							Valid:          true,
							Attachable:     true,
							Routes:         map[RouteKey]*L7Route{},
							L4Routes:       map[L4RouteKey]*L4Route{},
							SupportedKinds: supportedKindsForListeners,
						},
					},
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway1", gcName),
					},
					Valid: true,
					EffectiveNginxProxy: &EffectiveNginxProxy{
						IPFamily: helpers.GetPointer(ngfAPIv1alpha2.Dual),
					},
				},
			},
			name: "valid http listener; GatewayClass has valid NginxProxy",
		},
		{
			gateway:      createGateway(gatewayCfg{name: "gateway1", listeners: []v1.Listener{crossNamespaceSecretListener}}),
			gatewayClass: validGC,
			expected: map[types.NamespacedName]*Gateway{
				{Namespace: "test", Name: "gateway1"}: {
					Source: getLastCreatedGateway(),
					Listeners: []*Listener{
						{
							Name:        "listener-cross-ns-secret",
							GatewayName: client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:      crossNamespaceSecretListener,
							Valid:       false,
							Attachable:  true,
							Conditions: conditions.NewListenerAllInvalidCertificateRefs(
								`Certificate ref to secret diff-ns/secret not permitted by any ReferenceGrant`,
								string(v1.ListenerReasonRefNotPermitted),
							),
							Routes:         map[RouteKey]*L7Route{},
							L4Routes:       map[L4RouteKey]*L4Route{},
							SupportedKinds: supportedKindsForListeners,
						},
					},
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway1", gcName),
					},
					Valid: true,
				},
			},
			name: "invalid attachable https listener with cross-namespace secret; no reference grant",
		},
		{
			gateway:      createGateway(gatewayCfg{name: "gateway1", listeners: []v1.Listener{listenerInvalidSelector}}),
			gatewayClass: validGC,
			expected: map[types.NamespacedName]*Gateway{
				{Namespace: "test", Name: "gateway1"}: {
					Source: getLastCreatedGateway(),
					Listeners: []*Listener{
						{
							Name:        "listener-with-invalid-selector",
							GatewayName: client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:      listenerInvalidSelector,
							Valid:       false,
							Attachable:  true,
							Conditions: conditions.NewListenerUnsupportedValue(
								`Invalid label selector: "invalid" is not a valid label selector operator`,
							),
							Routes:   map[RouteKey]*L7Route{},
							L4Routes: map[L4RouteKey]*L4Route{},
							SupportedKinds: []v1.RouteGroupKind{
								{Kind: kinds.HTTPRoute, Group: helpers.GetPointer[v1.Group](v1.GroupName)},
							},
						},
					},
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway1", gcName),
					},
					Valid: true,
				},
			},
			name: "attachable http listener with invalid label selector",
		},
		{
			gateway:      createGateway(gatewayCfg{name: "gateway1", listeners: []v1.Listener{invalidProtocolListener}}),
			gatewayClass: validGC,
			expected: map[types.NamespacedName]*Gateway{
				{Namespace: "test", Name: "gateway1"}: {
					Source: getLastCreatedGateway(),
					Listeners: []*Listener{
						{
							Name:        "invalid-protocol",
							GatewayName: client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:      invalidProtocolListener,
							Valid:       false,
							Attachable:  true,
							Conditions: conditions.NewListenerUnsupportedValue(
								`hostname: Forbidden: hostname is not supported for TCP listener`,
							),
							SupportedKinds: []v1.RouteGroupKind{
								{Kind: kinds.TCPRoute, Group: helpers.GetPointer[v1.Group](v1.GroupName)},
							},
							Routes:   map[RouteKey]*L7Route{},
							L4Routes: map[L4RouteKey]*L4Route{},
						},
					},
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway1", gcName),
					},
					Valid: true,
				},
			},
			name: "invalid listener protocol", // Actually tests TCP listener with invalid hostname
		},
		{
			gateway: createGateway(
				gatewayCfg{
					name: "gateway1",
					listeners: []v1.Listener{
						invalidPortListener,
						invalidHTTPSPortListener,
						invalidProtectedPortListener,
					},
				},
			),
			gatewayClass: validGC,
			expected: map[types.NamespacedName]*Gateway{
				{Namespace: "test", Name: "gateway1"}: {
					Source: getLastCreatedGateway(),
					Listeners: []*Listener{
						{
							Name:        "invalid-port",
							GatewayName: client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:      invalidPortListener,
							Valid:       false,
							Attachable:  true,
							Conditions: conditions.NewListenerUnsupportedValue(
								`port: Invalid value: 0: port must be between 1-65535`,
							),
							Routes:         map[RouteKey]*L7Route{},
							L4Routes:       map[L4RouteKey]*L4Route{},
							SupportedKinds: supportedKindsForListeners,
						},
						{
							Name:        "invalid-https-port",
							GatewayName: client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:      invalidHTTPSPortListener,
							Valid:       false,
							Attachable:  true,
							Conditions: conditions.NewListenerUnsupportedValue(
								`port: Invalid value: 65536: port must be between 1-65535`,
							),
							Routes:         map[RouteKey]*L7Route{},
							L4Routes:       map[L4RouteKey]*L4Route{},
							SupportedKinds: supportedKindsForListeners,
						},
						{
							Name:        "invalid-protected-port",
							GatewayName: client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:      invalidProtectedPortListener,
							Valid:       false,
							Attachable:  true,
							Conditions: conditions.NewListenerUnsupportedValue(
								`port: Invalid value: 9113: port is already in use as MetricsPort`,
							),
							SupportedKinds: supportedKindsForListeners,
							Routes:         map[RouteKey]*L7Route{},
							L4Routes:       map[L4RouteKey]*L4Route{},
						},
					},
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway1", gcName),
					},
					Valid: true,
				},
			},
			name: "invalid ports",
		},
		{
			gateway: createGateway(
				gatewayCfg{name: "gateway1", listeners: []v1.Listener{invalidHostnameListener, invalidHTTPSHostnameListener}},
			),
			gatewayClass: validGC,
			expected: map[types.NamespacedName]*Gateway{
				{Namespace: "test", Name: "gateway1"}: {
					Source: getLastCreatedGateway(),
					Listeners: []*Listener{
						{
							Name:           "invalid-hostname",
							GatewayName:    client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:         invalidHostnameListener,
							Valid:          false,
							Conditions:     conditions.NewListenerUnsupportedValue(invalidHostnameMsg),
							Routes:         map[RouteKey]*L7Route{},
							L4Routes:       map[L4RouteKey]*L4Route{},
							SupportedKinds: supportedKindsForListeners,
						},
						{
							Name:           "invalid-https-hostname",
							GatewayName:    client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:         invalidHTTPSHostnameListener,
							Valid:          false,
							Conditions:     conditions.NewListenerUnsupportedValue(invalidHostnameMsg),
							Routes:         map[RouteKey]*L7Route{},
							L4Routes:       map[L4RouteKey]*L4Route{},
							SupportedKinds: supportedKindsForListeners,
						},
					},
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway1", gcName),
					},
					Valid: true,
				},
			},
			name: "invalid hostnames",
		},
		{
			gateway:      createGateway(gatewayCfg{name: "gateway1", listeners: []v1.Listener{invalidTLSConfigListener}}),
			gatewayClass: validGC,
			expected: map[types.NamespacedName]*Gateway{
				{Namespace: "test", Name: "gateway1"}: {
					Source: getLastCreatedGateway(),
					Listeners: []*Listener{
						{
							Name:        "invalid-tls-config",
							GatewayName: client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:      invalidTLSConfigListener,
							Valid:       false,
							Attachable:  true,
							Routes:      map[RouteKey]*L7Route{},
							L4Routes:    map[L4RouteKey]*L4Route{},
							Conditions: conditions.NewListenerAllInvalidCertificateRefs(
								"tls.certificateRefs[0]: Invalid value: {\"Namespace\":\"test\",\"Name\":\"does-not-exist\"}: "+
									"Secret test/does-not-exist does not exist",
								string(v1.ListenerReasonInvalidCertificateRef),
							),
							SupportedKinds: supportedKindsForListeners,
						},
					},
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway1", gcName),
					},
					Valid: true,
				},
			},
			name: "invalid https listener (secret does not exist)",
		},
		{
			gateway:      createGateway(gatewayCfg{name: "gateway1", listeners: []v1.Listener{allInvalidCertsListener}}),
			gatewayClass: validGC,
			expected: map[types.NamespacedName]*Gateway{
				{Namespace: "test", Name: "gateway1"}: {
					Source: getLastCreatedGateway(),
					Listeners: []*Listener{
						{
							Name:        "all-invalid-certs",
							GatewayName: client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:      allInvalidCertsListener,
							Valid:       false,
							Attachable:  true,
							Routes:      map[RouteKey]*L7Route{},
							L4Routes:    map[L4RouteKey]*L4Route{},
							Conditions: conditions.NewListenerAllInvalidCertificateRefs(
								"tls.certificateRefs[0]: Invalid value: "+
									"{\"Namespace\":\"test\",\"Name\":\"does-not-exist-1\"}: "+
									"Secret test/does-not-exist-1 does not exist; "+
									"tls.certificateRefs[1]: Invalid value: "+
									"{\"Namespace\":\"test\",\"Name\":\"does-not-exist-2\"}: "+
									"Secret test/does-not-exist-2 does not exist",
								string(v1.ListenerReasonInvalidCertificateRef),
							),
							SupportedKinds: supportedKindsForListeners,
						},
					},
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway1", gcName),
					},
					Valid: true,
				},
			},
			name: "https listener with multiple invalid cert refs (all fail, aggregated)",
		},
		{
			gateway: createGateway(
				gatewayCfg{name: "gateway1", listeners: []v1.Listener{partialInvalidCertListener}},
			),
			gatewayClass: validGC,
			expected: map[types.NamespacedName]*Gateway{
				{Namespace: "test", Name: "gateway1"}: {
					Source: getLastCreatedGateway(),
					Listeners: []*Listener{
						{
							Name:        "partial-invalid-cert",
							GatewayName: client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:      partialInvalidCertListener,
							Valid:       true,
							Attachable:  true,
							Routes:      map[RouteKey]*L7Route{},
							L4Routes:    map[L4RouteKey]*L4Route{},
							ResolvedSecrets: []types.NamespacedName{
								client.ObjectKeyFromObject(secretSameNs),
							},
							Conditions: []conditions.Condition{
								conditions.NewListenerUnresolvedCertificateRef(
									"tls.certificateRefs[1]: Invalid value: "+
										"{\"Namespace\":\"test\",\"Name\":\"does-not-exist\"}: "+
										"Secret test/does-not-exist does not exist",
									string(v1.ListenerReasonInvalidCertificateRef),
								),
							},
							SupportedKinds: supportedKindsForListeners,
						},
					},
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway1", gcName),
					},
					Valid: true,
				},
			},
			name: "https listener with one valid and one invalid cert ref (partial failure)",
		},
		{
			gateway: createGateway(
				gatewayCfg{name: "gateway1", listeners: []v1.Listener{partialRefNotPermittedListener}},
			),
			gatewayClass: validGC,
			expected: map[types.NamespacedName]*Gateway{
				{Namespace: "test", Name: "gateway1"}: {
					Source: getLastCreatedGateway(),
					Listeners: []*Listener{
						{
							Name:        "partial-ref-not-permitted",
							GatewayName: client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:      partialRefNotPermittedListener,
							Valid:       true,
							Attachable:  true,
							Routes:      map[RouteKey]*L7Route{},
							L4Routes:    map[L4RouteKey]*L4Route{},
							ResolvedSecrets: []types.NamespacedName{
								client.ObjectKeyFromObject(secretSameNs),
							},
							Conditions: []conditions.Condition{
								conditions.NewListenerUnresolvedCertificateRef(
									"Certificate ref to secret diff-ns/secret not permitted by any ReferenceGrant",
									string(v1.ListenerReasonRefNotPermitted),
								),
							},
							SupportedKinds: supportedKindsForListeners,
						},
					},
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway1", gcName),
					},
					Valid: true,
				},
			},
			name: "https listener with one valid cert and one cross-namespace cert not permitted (partial failure)",
		},
		{
			gateway: createGateway(
				gatewayCfg{
					name: "gateway1",
					listeners: []v1.Listener{
						foo80Listener1,
						foo8080Listener,
						foo8081Listener,
						foo443HTTPSListener1,
						foo8443HTTPSListener,
						bar80Listener,
						bar443HTTPSListener,
						bar8443HTTPSListener,
					},
				},
			),
			gatewayClass: validGC,
			expected: map[types.NamespacedName]*Gateway{
				{Namespace: "test", Name: "gateway1"}: {
					Source: getLastCreatedGateway(),
					Listeners: []*Listener{
						{
							Name:           "foo-80-1",
							GatewayName:    client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:         foo80Listener1,
							Valid:          true,
							Attachable:     true,
							Routes:         map[RouteKey]*L7Route{},
							L4Routes:       map[L4RouteKey]*L4Route{},
							SupportedKinds: supportedKindsForListeners,
						},
						{
							Name:           "foo-8080",
							GatewayName:    client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:         foo8080Listener,
							Valid:          true,
							Attachable:     true,
							Routes:         map[RouteKey]*L7Route{},
							L4Routes:       map[L4RouteKey]*L4Route{},
							SupportedKinds: supportedKindsForListeners,
						},
						{
							Name:           "foo-8081",
							GatewayName:    client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:         foo8081Listener,
							Valid:          true,
							Attachable:     true,
							Routes:         map[RouteKey]*L7Route{},
							L4Routes:       map[L4RouteKey]*L4Route{},
							SupportedKinds: supportedKindsForListeners,
						},
						{
							Name:            "foo-443-https-1",
							GatewayName:     client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:          foo443HTTPSListener1,
							Valid:           true,
							Attachable:      true,
							Routes:          map[RouteKey]*L7Route{},
							L4Routes:        map[L4RouteKey]*L4Route{},
							ResolvedSecrets: []types.NamespacedName{client.ObjectKeyFromObject(secretSameNs)},
							SupportedKinds:  supportedKindsForListeners,
						},
						{
							Name:            "foo-8443-https",
							GatewayName:     client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:          foo8443HTTPSListener,
							Valid:           true,
							Attachable:      true,
							Routes:          map[RouteKey]*L7Route{},
							L4Routes:        map[L4RouteKey]*L4Route{},
							ResolvedSecrets: []types.NamespacedName{client.ObjectKeyFromObject(secretSameNs)},
							SupportedKinds:  supportedKindsForListeners,
						},
						{
							Name:           "bar-80",
							GatewayName:    client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:         bar80Listener,
							Valid:          true,
							Attachable:     true,
							Routes:         map[RouteKey]*L7Route{},
							L4Routes:       map[L4RouteKey]*L4Route{},
							SupportedKinds: supportedKindsForListeners,
						},
						{
							Name:            "bar-443-https",
							GatewayName:     client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:          bar443HTTPSListener,
							Valid:           true,
							Attachable:      true,
							Routes:          map[RouteKey]*L7Route{},
							L4Routes:        map[L4RouteKey]*L4Route{},
							ResolvedSecrets: []types.NamespacedName{client.ObjectKeyFromObject(secretSameNs)},
							SupportedKinds:  supportedKindsForListeners,
						},
						{
							Name:            "bar-8443-https",
							GatewayName:     client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:          bar8443HTTPSListener,
							Valid:           true,
							Attachable:      true,
							Routes:          map[RouteKey]*L7Route{},
							L4Routes:        map[L4RouteKey]*L4Route{},
							ResolvedSecrets: []types.NamespacedName{client.ObjectKeyFromObject(secretSameNs)},
							SupportedKinds:  supportedKindsForListeners,
						},
					},
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway1", gcName),
					},
					Valid: true,
				},
			},
			name: "multiple valid http/https listeners",
		},
		{
			gateway: createGateway(
				gatewayCfg{
					name: "gateway1",
					listeners: []v1.Listener{
						foo80Listener1,
						bar80Listener,
						foo443HTTPListener,
						foo80HTTPSListener,
						foo443HTTPSListener1,
						bar443HTTPSListener,
					},
				},
			),
			gatewayClass: validGC,
			expected: map[types.NamespacedName]*Gateway{
				{Namespace: "test", Name: "gateway1"}: {
					Source: getLastCreatedGateway(),
					Listeners: []*Listener{
						{
							Name:           "foo-80-1",
							GatewayName:    client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:         foo80Listener1,
							Valid:          false,
							Attachable:     true,
							Routes:         map[RouteKey]*L7Route{},
							L4Routes:       map[L4RouteKey]*L4Route{},
							Conditions:     conditions.NewListenerProtocolConflict(conflict80PortMsg),
							SupportedKinds: supportedKindsForListeners,
						},
						{
							Name:           "bar-80",
							GatewayName:    client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:         bar80Listener,
							Valid:          false,
							Attachable:     true,
							Routes:         map[RouteKey]*L7Route{},
							L4Routes:       map[L4RouteKey]*L4Route{},
							Conditions:     conditions.NewListenerProtocolConflict(conflict80PortMsg),
							SupportedKinds: supportedKindsForListeners,
						},
						{
							Name:           "foo-443-http",
							GatewayName:    client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:         foo443HTTPListener,
							Valid:          false,
							Attachable:     true,
							Routes:         map[RouteKey]*L7Route{},
							L4Routes:       map[L4RouteKey]*L4Route{},
							Conditions:     conditions.NewListenerProtocolConflict(conflict443PortMsg),
							SupportedKinds: supportedKindsForListeners,
						},
						{
							Name:           "foo-80-https",
							GatewayName:    client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:         foo80HTTPSListener,
							Valid:          false,
							Attachable:     true,
							Routes:         map[RouteKey]*L7Route{},
							L4Routes:       map[L4RouteKey]*L4Route{},
							Conditions:     conditions.NewListenerProtocolConflict(conflict80PortMsg),
							SupportedKinds: supportedKindsForListeners,
						},
						{
							Name:           "foo-443-https-1",
							GatewayName:    client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:         foo443HTTPSListener1,
							Valid:          false,
							Attachable:     true,
							Routes:         map[RouteKey]*L7Route{},
							L4Routes:       map[L4RouteKey]*L4Route{},
							Conditions:     conditions.NewListenerProtocolConflict(conflict443PortMsg),
							SupportedKinds: supportedKindsForListeners,
						},
						{
							Name:           "bar-443-https",
							GatewayName:    client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:         bar443HTTPSListener,
							Valid:          false,
							Attachable:     true,
							Routes:         map[RouteKey]*L7Route{},
							L4Routes:       map[L4RouteKey]*L4Route{},
							Conditions:     conditions.NewListenerProtocolConflict(conflict443PortMsg),
							SupportedKinds: supportedKindsForListeners,
						},
					},
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway1", gcName),
					},
					Valid: true,
				},
			},
			name: "port/protocol collisions",
		},
		{
			gateway:  nil,
			expected: nil,
			name:     "nil gateway",
		},
		{
			gateway: createGateway(
				gatewayCfg{name: "gateway1", listeners: []v1.Listener{foo80Listener1, invalidProtocolListener}},
			),
			gatewayClass: invalidGC,
			expected: map[types.NamespacedName]*Gateway{
				{Namespace: "test", Name: "gateway1"}: {
					Source: getLastCreatedGateway(),
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway1", gcName),
					},
					Valid:      false,
					Conditions: conditions.NewGatewayInvalid("The GatewayClass is invalid"),
				},
			},
			name: "invalid gatewayclass",
		},
		{
			gateway: createGateway(
				gatewayCfg{name: "gateway1", listeners: []v1.Listener{foo80Listener1, invalidProtocolListener}},
			),
			gatewayClass: nil,
			expected: map[types.NamespacedName]*Gateway{
				{Namespace: "test", Name: "gateway1"}: {
					Source: getLastCreatedGateway(),
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway1", gcName),
					},
					Valid:      false,
					Conditions: conditions.NewGatewayInvalid("The GatewayClass doesn't exist"),
				},
			},
			name: "nil gatewayclass",
		},
		{
			gateway: createGateway(
				gatewayCfg{name: "gateway1", listeners: []v1.Listener{foo443TLSListener, foo443HTTPListener}},
			),
			gatewayClass: validGC,
			expected: map[types.NamespacedName]*Gateway{
				{Namespace: "test", Name: "gateway1"}: {
					Source: getLastCreatedGateway(),
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway1", gcName),
					},
					Valid: true,
					Listeners: []*Listener{
						{
							Name:        "foo-443-tls",
							GatewayName: client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:      foo443TLSListener,
							Valid:       false,
							Attachable:  true,
							Routes:      map[RouteKey]*L7Route{},
							L4Routes:    map[L4RouteKey]*L4Route{},
							Conditions:  conditions.NewListenerProtocolConflict(conflict443PortMsg),
							SupportedKinds: []v1.RouteGroupKind{
								{Kind: kinds.TLSRoute, Group: helpers.GetPointer[v1.Group](v1.GroupName)},
							},
						},
						{
							Name:           "foo-443-http",
							GatewayName:    client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:         foo443HTTPListener,
							Valid:          false,
							Attachable:     true,
							Routes:         map[RouteKey]*L7Route{},
							L4Routes:       map[L4RouteKey]*L4Route{},
							Conditions:     conditions.NewListenerProtocolConflict(conflict443PortMsg),
							SupportedKinds: supportedKindsForListeners,
						},
					},
				},
			},
			name: "http listener and tls listener port conflicting",
		},
		{
			gateway: createGateway(
				gatewayCfg{name: "gateway1", listeners: []v1.Listener{foo443TLSListener, splat443HTTPSListener}},
			),
			gatewayClass: validGC,
			expected: map[types.NamespacedName]*Gateway{
				{Namespace: "test", Name: "gateway1"}: {
					Source: getLastCreatedGateway(),
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway1", gcName),
					},
					Valid: true,
					Listeners: []*Listener{
						{
							Name:        "foo-443-tls",
							GatewayName: client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:      foo443TLSListener,
							Valid:       false,
							Attachable:  true,
							Routes:      map[RouteKey]*L7Route{},
							L4Routes:    map[L4RouteKey]*L4Route{},
							Conditions: append(
								conditions.NewListenerHostnameConflict(conflict443HostnameMsg),
								conditions.NewListenerOverlappingTLSConfig(
									v1.ListenerReasonOverlappingHostnames,
									"Listener hostname overlaps with hostname(s) of other Listener(s) on the same port",
								),
							),
							SupportedKinds: []v1.RouteGroupKind{
								{Kind: kinds.TLSRoute, Group: helpers.GetPointer[v1.Group](v1.GroupName)},
							},
						},
						{
							Name:        "splat-443-https",
							GatewayName: client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:      splat443HTTPSListener,
							Valid:       false,
							Attachable:  true,
							Routes:      map[RouteKey]*L7Route{},
							L4Routes:    map[L4RouteKey]*L4Route{},
							Conditions: append(
								conditions.NewListenerHostnameConflict(conflict443HostnameMsg),
								conditions.NewListenerOverlappingTLSConfig(
									v1.ListenerReasonOverlappingHostnames,
									"Listener hostname overlaps with hostname(s) of other Listener(s) on the same port",
								),
							),
							SupportedKinds: supportedKindsForListeners,
						},
					},
				},
			},
			name: "https listener and tls listener with overlapping hostnames",
		},
		{
			gateway: createGateway(
				gatewayCfg{name: "gateway1", listeners: []v1.Listener{foo443TLSListener, bar443HTTPSListener}},
			),
			gatewayClass: validGC,
			expected: map[types.NamespacedName]*Gateway{
				{Namespace: "test", Name: "gateway1"}: {
					Source: getLastCreatedGateway(),
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway1", gcName),
					},
					Valid: true,
					Listeners: []*Listener{
						{
							Name:        "foo-443-tls",
							GatewayName: client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:      foo443TLSListener,
							Valid:       true,
							Attachable:  true,
							Routes:      map[RouteKey]*L7Route{},
							L4Routes:    map[L4RouteKey]*L4Route{},
							SupportedKinds: []v1.RouteGroupKind{
								{Kind: kinds.TLSRoute, Group: helpers.GetPointer[v1.Group](v1.GroupName)},
							},
						},
						{
							Name:            "bar-443-https",
							GatewayName:     client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:          bar443HTTPSListener,
							Valid:           true,
							Attachable:      true,
							ResolvedSecrets: []types.NamespacedName{client.ObjectKeyFromObject(secretSameNs)},
							Routes:          map[RouteKey]*L7Route{},
							L4Routes:        map[L4RouteKey]*L4Route{},
							SupportedKinds:  supportedKindsForListeners,
						},
					},
				},
			},
			name: "https listener and tls listener with non overlapping hostnames",
		},
		{
			gateway: createGateway(
				gatewayCfg{
					name:      "gateway1",
					listeners: []v1.Listener{foo80Listener1},
					ref:       invalidKindRef,
				},
			),
			gatewayClass: validGC,
			expected: map[types.NamespacedName]*Gateway{
				{Namespace: "test", Name: "gateway1"}: {
					Source: getLastCreatedGateway(),
					Listeners: []*Listener{
						{
							Name:           "foo-80-1",
							GatewayName:    client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:         foo80Listener1,
							Valid:          true,
							Attachable:     true,
							Routes:         map[RouteKey]*L7Route{},
							L4Routes:       map[L4RouteKey]*L4Route{},
							SupportedKinds: supportedKindsForListeners,
						},
					},
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway1", gcName),
					},
					Valid: true, // invalid parametersRef does not invalidate Gateway.
					Conditions: []conditions.Condition{
						conditions.NewGatewayInvalidParameters(
							"Spec.infrastructure.parametersRef.kind: Unsupported value: \"Invalid\": " +
								"supported values: \"NginxProxy\"",
						),
						conditions.NewGatewayRefInvalid(
							"Spec.infrastructure.parametersRef.kind: Unsupported value: \"Invalid\": " +
								"supported values: \"NginxProxy\"",
						),
					},
				},
			},
			name: "invalid parameters ref kind",
		},
		{
			gateway: createGateway(
				gatewayCfg{
					name:      "gateway1",
					listeners: []v1.Listener{foo80Listener1},
					ref:       npDoesNotExistRef,
				},
			),
			gatewayClass: validGC,
			expected: map[types.NamespacedName]*Gateway{
				{Namespace: "test", Name: "gateway1"}: {
					Source: getLastCreatedGateway(),
					Listeners: []*Listener{
						{
							Name:           "foo-80-1",
							GatewayName:    client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:         foo80Listener1,
							Valid:          true,
							Attachable:     true,
							Routes:         map[RouteKey]*L7Route{},
							L4Routes:       map[L4RouteKey]*L4Route{},
							SupportedKinds: supportedKindsForListeners,
						},
					},
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway1", gcName),
					},
					Valid: true, // invalid parametersRef does not invalidate Gateway.
					Conditions: []conditions.Condition{
						conditions.NewGatewayInvalidParameters(
							"Spec.infrastructure.parametersRef.name: Not found: \"does-not-exist\"",
						),
						conditions.NewGatewayRefInvalid(
							"Spec.infrastructure.parametersRef.name: Not found: \"does-not-exist\"",
						),
					},
				},
			},
			name: "referenced NginxProxy doesn't exist",
		},
		{
			gateway: createGateway(
				gatewayCfg{
					name:      "gateway1",
					listeners: []v1.Listener{foo80Listener1},
					ref:       invalidGwNpRef,
				},
			),
			gatewayClass: validGC,
			expected: map[types.NamespacedName]*Gateway{
				{Namespace: "test", Name: "gateway1"}: {
					Source: getLastCreatedGateway(),
					Listeners: []*Listener{
						{
							Name:           "foo-80-1",
							GatewayName:    client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:         foo80Listener1,
							Valid:          true,
							Attachable:     true,
							Routes:         map[RouteKey]*L7Route{},
							L4Routes:       map[L4RouteKey]*L4Route{},
							SupportedKinds: supportedKindsForListeners,
						},
					},
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway1", gcName),
					},
					Valid: true, // invalid NginxProxy does not invalidate Gateway.
					NginxProxy: &NginxProxy{
						Source: invalidGwNp,
						ErrMsgs: field.ErrorList{
							field.Required(field.NewPath("somePath"), "someField"), // fake error
						},
						Valid: false,
					},
					Conditions: []conditions.Condition{
						conditions.NewGatewayInvalidParameters("SomePath: Required value: someField"),
						conditions.NewGatewayRefInvalid("SomePath: Required value: someField"),
					},
				},
			},
			name: "invalid NginxProxy",
		},
		{
			gateway: createGateway(
				gatewayCfg{
					name:      "gateway1",
					listeners: []v1.Listener{foo80Listener1, invalidProtocolListener}, ref: invalidGwNpRef,
				},
			),
			gatewayClass: invalidGC,
			expected: map[types.NamespacedName]*Gateway{
				{Namespace: "test", Name: "gateway1"}: {
					Source: getLastCreatedGateway(),
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway1", gcName),
					},
					Valid: false,
					NginxProxy: &NginxProxy{
						Source: invalidGwNp,
						ErrMsgs: field.ErrorList{
							field.Required(field.NewPath("somePath"), "someField"), // fake error
						},
						Valid: false,
					},
					Conditions: append(
						conditions.NewGatewayInvalid("The GatewayClass is invalid"),
						conditions.NewGatewayInvalidParameters("SomePath: Required value: someField"),
						conditions.NewGatewayRefInvalid("SomePath: Required value: someField"),
					),
				},
			},
			name: "invalid gatewayclass and invalid NginxProxy",
		},
		{
			name: "invalid gateway; gateway addresses type unspecified",
			gateway: createGateway(gatewayCfg{
				name:      "gateway-addr-unspecified",
				listeners: []v1.Listener{foo80Listener1},
				addresses: []v1.GatewaySpecAddress{
					{
						Value: "198.0.0.1",
					},
				},
			}),
			gatewayClass: validGC,
			expected: map[types.NamespacedName]*Gateway{
				{Namespace: "test", Name: "gateway-addr-unspecified"}: {
					Source: getLastCreatedGateway(),
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway-addr-unspecified", gcName),
					},
					Valid: false,
					Conditions: []conditions.Condition{
						conditions.NewGatewayUnsupportedAddress("The AddressType must be specified"),
					},
				},
			},
		},
		{
			name: "invalid gateway; gateway addresses type unsupported",
			gateway: createGateway(gatewayCfg{
				name:      "gateway-addr-unsupported",
				listeners: []v1.Listener{foo80Listener1},
				addresses: []v1.GatewaySpecAddress{
					{
						Type:  helpers.GetPointer(v1.HostnameAddressType),
						Value: "example.com",
					},
				},
			}),
			gatewayClass: validGC,
			expected: map[types.NamespacedName]*Gateway{
				{Namespace: "test", Name: "gateway-addr-unsupported"}: {
					Source: getLastCreatedGateway(),
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway-addr-unsupported", gcName),
					},
					Valid: false,
					Conditions: []conditions.Condition{
						conditions.NewGatewayUnsupportedAddress("Only AddressType IPAddress is supported"),
					},
				},
			},
		},
		{
			name: "One unsupported field + supported fields (valid)",
			gateway: createGateway(gatewayCfg{
				name:         "gateway-valid-np",
				listeners:    []v1.Listener{foo80Listener1},
				ref:          validGwNpRef,
				defaultScope: v1.GatewayDefaultScopeAll,
			}),
			gatewayClass: validGCWithNp,
			expected: map[types.NamespacedName]*Gateway{
				{Namespace: validGwNp.Namespace, Name: "gateway-valid-np"}: {
					Source: getLastCreatedGateway(),
					Listeners: []*Listener{
						{
							Name:           "foo-80-1",
							GatewayName:    client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:         foo80Listener1,
							Valid:          true,
							Attachable:     true,
							Routes:         map[RouteKey]*L7Route{},
							L4Routes:       map[L4RouteKey]*L4Route{},
							SupportedKinds: supportedKindsForListeners,
						},
					},
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway-valid-np", gcName),
					},
					Valid: true,
					NginxProxy: &NginxProxy{
						Source: validGwNp,
						Valid:  true,
					},
					EffectiveNginxProxy: &EffectiveNginxProxy{
						Logging: &ngfAPIv1alpha2.NginxLogging{
							ErrorLevel: helpers.GetPointer(ngfAPIv1alpha2.NginxLogLevelError),
						},
						IPFamily: helpers.GetPointer(ngfAPIv1alpha2.Dual),
						Metrics: &ngfAPIv1alpha2.Metrics{
							Disable: helpers.GetPointer(false),
							Port:    helpers.GetPointer(int32(90)),
						},
					},
					Conditions: []conditions.Condition{
						conditions.NewGatewayAcceptedUnsupportedField("spec.defaultScope: Forbidden: DefaultScope"),
						conditions.NewGatewayResolvedRefs(),
					},
				},
			},
		},
		{
			name: "One unsupported field + NewGatewayRefInvalid (invalid)",
			gateway: createGateway(gatewayCfg{
				name:      "gateway-valid-np",
				listeners: []v1.Listener{foo80Listener1},
				ref: &v1.LocalParametersReference{
					Kind: "wrong-kind", // Invalid reference
					Name: "invalid-ref",
				},
				allowedListeners: &v1.AllowedListeners{},
				defaultScope:     v1.GatewayDefaultScopeAll,
			}),
			gatewayClass: validGCWithNp,
			expected: map[types.NamespacedName]*Gateway{
				{Namespace: validGwNp.Namespace, Name: "gateway-valid-np"}: {
					Source: getLastCreatedGateway(),
					Listeners: []*Listener{
						{
							Name:           "foo-80-1",
							GatewayName:    client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:         foo80Listener1,
							Valid:          true,
							Attachable:     true,
							Routes:         map[RouteKey]*L7Route{},
							L4Routes:       map[L4RouteKey]*L4Route{},
							SupportedKinds: supportedKindsForListeners,
						},
					},
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway-valid-np", gcName),
					},
					Valid: true,
					EffectiveNginxProxy: &EffectiveNginxProxy{
						IPFamily: helpers.GetPointer(ngfAPIv1alpha2.Dual),
					},
					Conditions: []conditions.Condition{
						conditions.NewGatewayAcceptedUnsupportedField("spec.defaultScope: Forbidden: DefaultScope"),
						conditions.NewGatewayInvalidParameters(
							"Spec.infrastructure.parametersRef.kind: Unsupported value: \"wrong-kind\": supported values: \"NginxProxy\"",
						),
						conditions.NewGatewayRefInvalid(
							"Spec.infrastructure.parametersRef.kind: Unsupported value: \"wrong-kind\": supported values: \"NginxProxy\"",
						),
					},
				},
			},
		},
		{
			gateway: createGateway(
				gatewayCfg{
					name:      "gateway-with-allowed-listeners",
					listeners: []v1.Listener{foo80Listener1},
					allowedListeners: &v1.AllowedListeners{
						Namespaces: &v1.ListenerNamespaces{
							From: helpers.GetPointer(v1.NamespacesFromSelector),
							Selector: &metav1.LabelSelector{
								MatchLabels: map[string]string{
									"listenersets": "allowed",
								},
							},
						},
					},
				},
			),
			gatewayClass: validGC,
			expected: map[types.NamespacedName]*Gateway{
				{Namespace: "test", Name: "gateway-with-allowed-listeners"}: {
					Source: getLastCreatedGateway(),
					Listeners: []*Listener{
						{
							Name:           "foo-80-1",
							GatewayName:    client.ObjectKeyFromObject(getLastCreatedGateway()),
							Source:         foo80Listener1,
							Valid:          true,
							Attachable:     true,
							Routes:         map[RouteKey]*L7Route{},
							L4Routes:       map[L4RouteKey]*L4Route{},
							SupportedKinds: supportedKindsForListeners,
						},
					},
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway-with-allowed-listeners", gcName),
					},
					Valid: true,
					ListenerNamespaces: &v1.ListenerNamespaces{
						From: helpers.GetPointer(v1.NamespacesFromSelector),
						Selector: &metav1.LabelSelector{
							MatchLabels: map[string]string{
								"listenersets": "allowed",
							},
						},
					},
				},
			},
			name: "gateway with allowed listeners configuration",
		},
		{
			gateway: createGateway(gatewayCfg{
				name: "gateway-unique-listener-conflicts",
				listeners: []v1.Listener{
					{
						Name:     "http-80-1",
						Port:     80,
						Protocol: v1.HTTPProtocolType,
						Hostname: helpers.GetPointer[v1.Hostname]("example.com"),
					},
					{
						Name:     "http-80-2",
						Port:     80,
						Protocol: v1.HTTPProtocolType,
						Hostname: helpers.GetPointer[v1.Hostname]("example.com"),
					},
				},
			}),
			gatewayClass: validGC,
			expected: map[types.NamespacedName]*Gateway{
				{Namespace: "test", Name: "gateway-unique-listener-conflicts"}: {
					Source: getLastCreatedGateway(),
					Listeners: []*Listener{
						{
							Name:            "http-80-1",
							GatewayName:     client.ObjectKeyFromObject(getLastCreatedGateway()),
							ListenerSetName: types.NamespacedName{},
							Source: v1.Listener{
								Name:     "http-80-1",
								Port:     80,
								Protocol: v1.HTTPProtocolType,
								Hostname: helpers.GetPointer[v1.Hostname]("example.com"),
							},
							Valid:          true, // First listener stays valid
							Attachable:     true,
							Routes:         map[RouteKey]*L7Route{},
							L4Routes:       map[L4RouteKey]*L4Route{},
							SupportedKinds: supportedKindsForListeners,
						},
						{
							Name:            "http-80-2",
							GatewayName:     client.ObjectKeyFromObject(getLastCreatedGateway()),
							ListenerSetName: types.NamespacedName{},
							Source: v1.Listener{
								Name:     "http-80-2",
								Port:     80,
								Protocol: v1.HTTPProtocolType,
								Hostname: helpers.GetPointer[v1.Hostname]("example.com"),
							},
							Valid:      false, // Second listener becomes invalid
							Attachable: true,
							Routes:     map[RouteKey]*L7Route{},
							L4Routes:   map[L4RouteKey]*L4Route{},
							Conditions: conditions.NewListenerHostnameConflict(
								"Multiple listeners with the same port 80 and protocol HTTP " +
									"have overlapping hostnames"),
							SupportedKinds: supportedKindsForListeners,
						},
					},
					DeploymentName: types.NamespacedName{
						Namespace: "test",
						Name:      controller.CreateNginxResourceName("gateway-unique-listener-conflicts", gcName),
					},
					Valid: true,
				},
			},
			name: "duplicate listeners test uniqueListenerConflictResolver behavior",
		},
	}

	resourceResolver := resolver.NewResourceResolver(
		map[resolver.ResourceKey]client.Object{
			{
				ResourceType:   resolver.ResourceTypeSecret,
				NamespacedName: client.ObjectKeyFromObject(secretSameNs),
			}: secretSameNs,
			{
				ResourceType:   resolver.ResourceTypeSecret,
				NamespacedName: client.ObjectKeyFromObject(secretDiffNamespace),
			}: secretDiffNamespace,
		})

	nginxProxies := map[types.NamespacedName]*NginxProxy{
		client.ObjectKeyFromObject(validGwNp): {Valid: true, Source: validGwNp},
		client.ObjectKeyFromObject(validGcNp): {Valid: true, Source: validGcNp},
		client.ObjectKeyFromObject(invalidGwNp): {
			Source:  invalidGwNp,
			ErrMsgs: append(field.ErrorList{}, field.Required(field.NewPath("somePath"), "someField")),
			Valid:   false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			g := NewWithT(t)
			resolver := newReferenceGrantResolver(test.refGrants)
			result := buildGateways(test.gateway, resourceResolver, test.gatewayClass, resolver, nginxProxies, true)

			// Verify ListenerFactory field separately since it's a complex internal struct
			// Directly comparing the ListenerFactory internal fields is unnecessary as it is tested
			// in the test file of where the ListenerFactory is defined.
			for gwKey, expectedGw := range test.expected {
				actualGw, exists := result[gwKey]
				g.Expect(exists).To(BeTrue())

				if expectedGw.Valid {
					g.Expect(actualGw.ListenerFactory).ToNot(BeNil())
				} else {
					g.Expect(actualGw.ListenerFactory).To(BeNil())
				}

				// Clear ListenerFactory from actual result for struct comparison
				actualGw.ListenerFactory = nil
			}

			g.Expect(helpers.Diff(test.expected, result)).To(BeEmpty())
		})
	}
}

func TestValidateGatewayParametersRef(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		np       *NginxProxy
		gw       *v1.Gateway
		expConds []conditions.Condition
	}{
		{
			name: "unsupported parameter ref kind",
			gw: &v1.Gateway{
				Spec: v1.GatewaySpec{
					Infrastructure: &v1.GatewayInfrastructure{
						ParametersRef: &v1.LocalParametersReference{
							Kind: "wrong-kind",
						},
					},
				},
			},
			expConds: []conditions.Condition{
				conditions.NewGatewayInvalidParameters(
					"Spec.infrastructure.parametersRef.kind: Unsupported value: \"wrong-kind\": " +
						"supported values: \"NginxProxy\"",
				),
				conditions.NewGatewayRefInvalid(
					"Spec.infrastructure.parametersRef.kind: Unsupported value: \"wrong-kind\": " +
						"supported values: \"NginxProxy\"",
				),
			},
		},
		{
			name: "nil nginx proxy",
			gw: &v1.Gateway{
				Spec: v1.GatewaySpec{
					Infrastructure: &v1.GatewayInfrastructure{
						ParametersRef: &v1.LocalParametersReference{
							Group: ngfAPIv1alpha2.GroupName,
							Kind:  kinds.NginxProxy,
							Name:  "np",
						},
					},
				},
			},
			expConds: []conditions.Condition{
				conditions.NewGatewayInvalidParameters("Spec.infrastructure.parametersRef.name: Not found: \"np\""),
				conditions.NewGatewayRefInvalid("Spec.infrastructure.parametersRef.name: Not found: \"np\""),
			},
		},
		{
			name: "invalid nginx proxy",
			np: &NginxProxy{
				Source: &ngfAPIv1alpha2.NginxProxy{},
				ErrMsgs: field.ErrorList{
					field.Required(field.NewPath("somePath"), "someField"), // fake error
				},
				Valid: false,
			},
			gw: &v1.Gateway{
				Spec: v1.GatewaySpec{
					Infrastructure: &v1.GatewayInfrastructure{
						ParametersRef: &v1.LocalParametersReference{
							Group: ngfAPIv1alpha2.GroupName,
							Kind:  kinds.NginxProxy,
							Name:  "np",
						},
					},
				},
			},
			expConds: []conditions.Condition{
				conditions.NewGatewayInvalidParameters("SomePath: Required value: someField"),
				conditions.NewGatewayRefInvalid("SomePath: Required value: someField"),
			},
		},
		{
			name: "valid",
			np: &NginxProxy{
				Source: &ngfAPIv1alpha2.NginxProxy{},
				Valid:  true,
			},
			gw: &v1.Gateway{
				Spec: v1.GatewaySpec{
					Infrastructure: &v1.GatewayInfrastructure{
						ParametersRef: &v1.LocalParametersReference{
							Group: ngfAPIv1alpha2.GroupName,
							Kind:  kinds.NginxProxy,
							Name:  "np",
						},
					},
				},
			},
			expConds: []conditions.Condition{
				conditions.NewGatewayResolvedRefs(),
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			conds, _ := validateGatewayRefs(test.gw, test.np, nil, nil)
			g.Expect(conds).To(BeEquivalentTo(test.expConds))
		})
	}
}

func TestGetReferencedSnippetsFilters(t *testing.T) {
	t.Parallel()

	listenerSetNsName := types.NamespacedName{Namespace: "gateway-ns", Name: "test-listenerset"}

	gw := &Gateway{
		Source: &v1.Gateway{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "gateway-ns",
				Name:      "test-gateway",
			},
		},
		AttachedListenerSets: map[types.NamespacedName]*ListenerSet{
			listenerSetNsName: {
				Source: &v1.ListenerSet{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "gateway-ns",
						Name:      "test-listenerset",
					},
				},
				Valid: true,
			},
		},
	}

	sf1 := &SnippetsFilter{
		Source: &ngfAPIv1alpha1.SnippetsFilter{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "app1",
				Name:      "app1-logging",
			},
		},
		Valid: true,
	}

	sf2 := &SnippetsFilter{
		Source: &ngfAPIv1alpha1.SnippetsFilter{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "app2",
				Name:      "app2-logging",
			},
		},
		Valid: true,
	}

	sf3Invalid := &SnippetsFilter{
		Source: &ngfAPIv1alpha1.SnippetsFilter{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "app3",
				Name:      "invalid-filter",
			},
		},
		Valid: false,
	}

	sf4 := &SnippetsFilter{
		Source: &ngfAPIv1alpha1.SnippetsFilter{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "app4",
				Name:      "listenerset-route-filter",
			},
		},
		Valid: true,
	}

	routeAttachedToGateway := &L7Route{
		Source: &v1.HTTPRoute{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "app1",
				Name:      "attached-route",
			},
		},
		Valid: true,
		ParentRefs: []ParentRef{
			{
				Kind:           kinds.Gateway,
				NamespacedName: types.NamespacedName{Namespace: "gateway-ns", Name: "test-gateway"},
				Attachment:     &ParentRefAttachmentStatus{Attached: true},
			},
		},
		Spec: L7RouteSpec{
			Rules: []RouteRule{
				{
					Filters: RouteRuleFilters{
						Valid: true,
						Filters: []Filter{
							{
								FilterType: FilterExtensionRef,
								ResolvedExtensionRef: &ExtensionRefFilter{
									SnippetsFilter: sf1,
									Valid:          true,
								},
							},
						},
					},
				},
			},
		},
	}

	routeNotAttachedToGateway := &L7Route{
		Source: &v1.HTTPRoute{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "app2",
				Name:      "not-attached-route",
			},
		},
		Valid: true,
		ParentRefs: []ParentRef{
			{
				Kind:           kinds.Gateway,
				NamespacedName: types.NamespacedName{Namespace: "other-gateway-ns", Name: "other-gateway"},
				Attachment:     &ParentRefAttachmentStatus{Attached: true},
			},
		},
		Spec: L7RouteSpec{
			Rules: []RouteRule{
				{
					Filters: RouteRuleFilters{
						Valid: true,
						Filters: []Filter{
							{
								FilterType: FilterExtensionRef,
								ResolvedExtensionRef: &ExtensionRefFilter{
									SnippetsFilter: sf2,
									Valid:          true,
								},
							},
						},
					},
				},
			},
		},
	}

	routeWithInvalidFilter := &L7Route{
		Source: &v1.HTTPRoute{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "app3",
				Name:      "route-with-invalid-filter",
			},
		},
		Valid: true,
		ParentRefs: []ParentRef{
			{
				Kind:           kinds.Gateway,
				NamespacedName: types.NamespacedName{Namespace: "gateway-ns", Name: "test-gateway"},
				Attachment:     &ParentRefAttachmentStatus{Attached: true},
			},
		},
		Spec: L7RouteSpec{
			Rules: []RouteRule{
				{
					Filters: RouteRuleFilters{
						Valid: true,
						Filters: []Filter{
							{
								FilterType: FilterExtensionRef,
								ResolvedExtensionRef: &ExtensionRefFilter{
									SnippetsFilter: sf3Invalid,
									Valid:          false,
								},
							},
						},
					},
				},
			},
		},
	}

	// Route attached via ListenerSet (not directly to the Gateway).
	routeAttachedViaListenerSet := &L7Route{
		Source: &v1.HTTPRoute{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "app4",
				Name:      "listenerset-route",
			},
		},
		Valid: true,
		ParentRefs: []ParentRef{
			{
				Kind:           kinds.ListenerSet,
				NamespacedName: listenerSetNsName,
				Attachment:     &ParentRefAttachmentStatus{Attached: true},
			},
		},
		Spec: L7RouteSpec{
			Rules: []RouteRule{
				{
					Filters: RouteRuleFilters{
						Valid: true,
						Filters: []Filter{
							{
								FilterType: FilterExtensionRef,
								ResolvedExtensionRef: &ExtensionRefFilter{
									SnippetsFilter: sf4,
									Valid:          true,
								},
							},
						},
					},
				},
			},
		},
	}

	// Route that names this Gateway as a parent but was rejected by it, for example because a listener's
	// allowedRoutes excludes the route's namespace. Its snippets must not reach this Gateway's data plane.
	sfRejected := &SnippetsFilter{
		Source: &ngfAPIv1alpha1.SnippetsFilter{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "app5",
				Name:      "rejected-route-filter",
			},
		},
		Valid: true,
	}
	routeRejectedByGateway := &L7Route{
		Source: &v1.HTTPRoute{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "app5",
				Name:      "rejected-route",
			},
		},
		Valid: true,
		ParentRefs: []ParentRef{
			{
				Kind:           kinds.Gateway,
				NamespacedName: types.NamespacedName{Namespace: "gateway-ns", Name: "test-gateway"},
				Attachment:     &ParentRefAttachmentStatus{Attached: false},
			},
		},
		Spec: L7RouteSpec{
			Rules: []RouteRule{
				{
					Filters: RouteRuleFilters{
						Valid: true,
						Filters: []Filter{
							{
								FilterType: FilterExtensionRef,
								ResolvedExtensionRef: &ExtensionRefFilter{
									SnippetsFilter: sfRejected,
									Valid:          true,
								},
							},
						},
					},
				},
			},
		},
	}

	routes := map[RouteKey]*L7Route{
		{
			NamespacedName: types.NamespacedName{Namespace: "app5", Name: "rejected-route"},
			RouteType:      RouteTypeHTTP,
		}: routeRejectedByGateway,
		{
			NamespacedName: types.NamespacedName{Namespace: "app1", Name: "attached-route"},
			RouteType:      RouteTypeHTTP,
		}: routeAttachedToGateway,
		{
			NamespacedName: types.NamespacedName{Namespace: "app2", Name: "not-attached-route"},
			RouteType:      RouteTypeHTTP,
		}: routeNotAttachedToGateway,
		{
			NamespacedName: types.NamespacedName{Namespace: "app3", Name: "route-with-invalid-filter"},
			RouteType:      RouteTypeHTTP,
		}: routeWithInvalidFilter,
		{
			NamespacedName: types.NamespacedName{Namespace: "app4", Name: "listenerset-route"},
			RouteType:      RouteTypeHTTP,
		}: routeAttachedViaListenerSet,
	}

	allSnippetsFilters := map[types.NamespacedName]*SnippetsFilter{
		{Namespace: "app1", Name: "app1-logging"}:             sf1,
		{Namespace: "app2", Name: "app2-logging"}:             sf2,
		{Namespace: "app3", Name: "invalid-filter"}:           sf3Invalid,
		{Namespace: "app4", Name: "listenerset-route-filter"}: sf4,
		{Namespace: "app5", Name: "rejected-route-filter"}:    sfRejected,
	}

	g := NewWithT(t)

	result := gw.GetReferencedSnippetsFilters(routes, allSnippetsFilters)

	// Should include sf1 (valid filter from route attached directly to gateway)
	// and sf4 (valid filter from route attached via ListenerSet).
	// sf2 is excluded (route not attached to this gateway).
	// sf3Invalid is excluded (invalid filter).
	// sfRejected is excluded (route rejected by this gateway).
	expectedResult := map[types.NamespacedName]*SnippetsFilter{
		{Namespace: "app1", Name: "app1-logging"}:             sf1,
		{Namespace: "app4", Name: "listenerset-route-filter"}: sf4,
	}

	g.Expect(result).To(Equal(expectedResult))

	// Test with no routes
	emptyResult := gw.GetReferencedSnippetsFilters(map[RouteKey]*L7Route{}, allSnippetsFilters)
	g.Expect(emptyResult).To(BeEmpty())

	// Test with routes but no snippets filters
	emptyFilterResult := gw.GetReferencedSnippetsFilters(routes, map[types.NamespacedName]*SnippetsFilter{})
	g.Expect(emptyFilterResult).To(BeEmpty())
}

func TestGetReferencedAuthenticationFilters(t *testing.T) {
	t.Parallel()

	listenerSetNsName := types.NamespacedName{Namespace: "gateway-ns", Name: "test-listenerset"}
	gwNsName := types.NamespacedName{Namespace: "gateway-ns", Name: "test-gateway"}
	otherGwNsName := types.NamespacedName{Namespace: "other-gateway-ns", Name: "other-gateway"}

	gw := &Gateway{
		Source: &v1.Gateway{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: gwNsName.Namespace,
				Name:      gwNsName.Name,
			},
		},
		AttachedListenerSets: map[types.NamespacedName]*ListenerSet{
			listenerSetNsName: {
				Source: &v1.ListenerSet{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: listenerSetNsName.Namespace,
						Name:      listenerSetNsName.Name,
					},
				},
				Valid: true,
			},
		},
	}

	filterNsName := types.NamespacedName{Namespace: "app", Name: "basic-auth"}

	newFilter := func() *AuthenticationFilter {
		return &AuthenticationFilter{
			Source: &ngfAPIv1alpha1.AuthenticationFilter{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: filterNsName.Namespace,
					Name:      filterNsName.Name,
				},
				Spec: ngfAPIv1alpha1.AuthenticationFilterSpec{
					Type: ngfAPIv1alpha1.AuthTypeBasic,
					Basic: &ngfAPIv1alpha1.BasicAuth{
						SecretRef: ngfAPIv1alpha1.LocalObjectReference{Name: "basic-auth-secret"},
					},
				},
			},
			Valid:      true,
			Referenced: true,
		}
	}

	accepted := &ParentRefAttachmentStatus{Attached: true}
	gwParentRef := ParentRef{Kind: kinds.Gateway, NamespacedName: gwNsName, Attachment: accepted}
	otherGwParentRef := ParentRef{Kind: kinds.Gateway, NamespacedName: otherGwNsName, Attachment: accepted}
	listenerSetParentRef := ParentRef{Kind: kinds.ListenerSet, NamespacedName: listenerSetNsName, Attachment: accepted}
	// The route names this Gateway as a parent, but the Gateway did not accept it, for example because a
	// listener's allowedRoutes excludes the route's namespace.
	notAcceptedGwParentRef := ParentRef{
		Kind:           kinds.Gateway,
		NamespacedName: gwNsName,
		Attachment:     &ParentRefAttachmentStatus{Attached: false},
	}
	notAttemptedGwParentRef := ParentRef{Kind: kinds.Gateway, NamespacedName: gwNsName}

	// newRoute returns a valid route in the filter's namespace whose single rule uses filter.
	newRoute := func(routeType RouteType, filter *AuthenticationFilter, parentRefs ...ParentRef) *L7Route {
		var source client.Object = &v1.HTTPRoute{
			ObjectMeta: metav1.ObjectMeta{Namespace: filterNsName.Namespace, Name: "route"},
		}
		if routeType == RouteTypeGRPC {
			source = &v1.GRPCRoute{
				ObjectMeta: metav1.ObjectMeta{Namespace: filterNsName.Namespace, Name: "route"},
			}
		}

		return &L7Route{
			RouteType:  routeType,
			Source:     source,
			Valid:      true,
			ParentRefs: parentRefs,
			Spec: L7RouteSpec{
				Rules: []RouteRule{
					{
						Filters: RouteRuleFilters{
							Valid: true,
							Filters: []Filter{
								{
									FilterType: FilterExtensionRef,
									ResolvedExtensionRef: &ExtensionRefFilter{
										AuthenticationFilter: filter,
										Valid:                true,
									},
								},
							},
						},
					},
				},
			},
		}
	}

	tests := []struct {
		modify   func(route *L7Route, filter *AuthenticationFilter, allFilters map[types.NamespacedName]*AuthenticationFilter)
		route    func(filter *AuthenticationFilter) *L7Route
		name     string
		included bool
	}{
		{
			name: "HTTPRoute attached to this gateway",
			route: func(f *AuthenticationFilter) *L7Route {
				return newRoute(RouteTypeHTTP, f, gwParentRef)
			},
			included: true,
		},
		{
			name: "GRPCRoute attached to this gateway",
			route: func(f *AuthenticationFilter) *L7Route {
				return newRoute(RouteTypeGRPC, f, gwParentRef)
			},
			included: true,
		},
		{
			name: "route attached through a ListenerSet of this gateway",
			route: func(f *AuthenticationFilter) *L7Route {
				return newRoute(RouteTypeHTTP, f, listenerSetParentRef)
			},
			included: true,
		},
		{
			name: "route attached to another gateway",
			route: func(f *AuthenticationFilter) *L7Route {
				return newRoute(RouteTypeHTTP, f, otherGwParentRef)
			},
		},
		{
			name: "route not accepted by this gateway",
			route: func(f *AuthenticationFilter) *L7Route {
				return newRoute(RouteTypeHTTP, f, notAcceptedGwParentRef)
			},
		},
		{
			name: "route whose attachment to this gateway was not attempted",
			route: func(f *AuthenticationFilter) *L7Route {
				return newRoute(RouteTypeHTTP, f, notAttemptedGwParentRef)
			},
		},
		{
			name: "route accepted by another gateway and not by this one",
			route: func(f *AuthenticationFilter) *L7Route {
				return newRoute(RouteTypeHTTP, f, otherGwParentRef, notAcceptedGwParentRef)
			},
		},
		{
			name: "invalid route",
			route: func(f *AuthenticationFilter) *L7Route {
				return newRoute(RouteTypeHTTP, f, gwParentRef)
			},
			modify: func(route *L7Route, _ *AuthenticationFilter, _ map[types.NamespacedName]*AuthenticationFilter) {
				route.Valid = false
			},
		},
		{
			name: "rule with invalid filters",
			route: func(f *AuthenticationFilter) *L7Route {
				return newRoute(RouteTypeHTTP, f, gwParentRef)
			},
			modify: func(route *L7Route, _ *AuthenticationFilter, _ map[types.NamespacedName]*AuthenticationFilter) {
				route.Spec.Rules[0].Filters.Valid = false
			},
		},
		{
			name: "invalid filter",
			route: func(f *AuthenticationFilter) *L7Route {
				return newRoute(RouteTypeHTTP, f, gwParentRef)
			},
			modify: func(_ *L7Route, filter *AuthenticationFilter, _ map[types.NamespacedName]*AuthenticationFilter) {
				filter.Valid = false
			},
		},
		{
			name: "filter no longer in the cluster",
			route: func(f *AuthenticationFilter) *L7Route {
				return newRoute(RouteTypeHTTP, f, gwParentRef)
			},
			modify: func(_ *L7Route, _ *AuthenticationFilter, allFilters map[types.NamespacedName]*AuthenticationFilter) {
				delete(allFilters, filterNsName)
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			filter := newFilter()
			allFilters := map[types.NamespacedName]*AuthenticationFilter{filterNsName: filter}
			route := test.route(filter)
			if test.modify != nil {
				test.modify(route, filter, allFilters)
			}

			routes := map[RouteKey]*L7Route{
				{NamespacedName: client.ObjectKeyFromObject(route.Source), RouteType: route.RouteType}: route,
			}

			result := gw.GetReferencedAuthenticationFilters(routes, allFilters)

			if test.included {
				g.Expect(result).To(Equal(map[types.NamespacedName]*AuthenticationFilter{filterNsName: filter}))
			} else {
				g.Expect(result).To(BeEmpty())
			}
		})
	}

	t.Run("filters are collected per route", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		// Two routes in the same namespace, each using its own filter, attached to different gateways.
		attachedFilter := newFilter()
		otherFilter := newFilter()
		otherFilter.Source.Name = "other-basic-auth"
		otherFilterNsName := client.ObjectKeyFromObject(otherFilter.Source)

		attachedRoute := newRoute(RouteTypeHTTP, attachedFilter, gwParentRef)
		otherRoute := newRoute(RouteTypeHTTP, otherFilter, otherGwParentRef)
		otherRoute.Source.SetName("other-route")

		routes := map[RouteKey]*L7Route{
			{NamespacedName: client.ObjectKeyFromObject(attachedRoute.Source), RouteType: RouteTypeHTTP}: attachedRoute,
			{NamespacedName: client.ObjectKeyFromObject(otherRoute.Source), RouteType: RouteTypeHTTP}:    otherRoute,
		}
		allFilters := map[types.NamespacedName]*AuthenticationFilter{
			filterNsName:      attachedFilter,
			otherFilterNsName: otherFilter,
		}

		result := gw.GetReferencedAuthenticationFilters(routes, allFilters)
		g.Expect(result).To(Equal(map[types.NamespacedName]*AuthenticationFilter{filterNsName: attachedFilter}))
	})

	t.Run("no routes or no filters", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		filter := newFilter()
		allFilters := map[types.NamespacedName]*AuthenticationFilter{filterNsName: filter}
		route := newRoute(RouteTypeHTTP, filter, gwParentRef)
		routes := map[RouteKey]*L7Route{
			{NamespacedName: client.ObjectKeyFromObject(route.Source), RouteType: RouteTypeHTTP}: route,
		}

		g.Expect(gw.GetReferencedAuthenticationFilters(map[RouteKey]*L7Route{}, allFilters)).To(BeEmpty())
		g.Expect(gw.GetReferencedAuthenticationFilters(routes, nil)).To(BeEmpty())
	})
}

func TestGetReferencedRateLimitPolicies(t *testing.T) {
	t.Parallel()

	listenerSetNsName := types.NamespacedName{Namespace: "gateway-ns", Name: "test-listenerset"}

	gw := &Gateway{
		Source: &v1.Gateway{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "gateway-ns",
				Name:      "test-gateway",
			},
		},
		AttachedListenerSets: map[types.NamespacedName]*ListenerSet{
			listenerSetNsName: {
				Source: &v1.ListenerSet{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "gateway-ns",
						Name:      "test-listenerset",
					},
				},
				Valid: true,
			},
		},
	}

	rlp1 := &Policy{
		Source: &ngfAPIv1alpha1.RateLimitPolicy{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "app1",
				Name:      "app1-rate-limit",
			},
		},
		Valid: true,
		TargetRefs: []PolicyTargetRef{
			{
				Kind:   kinds.HTTPRoute,
				Nsname: types.NamespacedName{Namespace: "app1", Name: "attached-route"},
			},
		},
	}

	rlpNotAttachedRoute := &Policy{
		Source: &ngfAPIv1alpha1.RateLimitPolicy{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "app2",
				Name:      "app2-rate-limit",
			},
		},
		Valid: true,
		TargetRefs: []PolicyTargetRef{
			{
				Kind:   kinds.HTTPRoute,
				Nsname: types.NamespacedName{Namespace: "app2", Name: "not-attached-route"},
			},
		},
	}

	rlpAttachedInvalid := &Policy{
		Source: &ngfAPIv1alpha1.RateLimitPolicy{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "app3",
				Name:      "invalid-rate-limit",
			},
		},
		Valid: false,
		TargetRefs: []PolicyTargetRef{
			{
				Kind:   kinds.HTTPRoute,
				Nsname: types.NamespacedName{Namespace: "app1", Name: "attached-route"},
			},
		},
	}

	rlpGateway := &Policy{
		Source: &ngfAPIv1alpha1.RateLimitPolicy{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "gateway-ns",
				Name:      "gateway-rate-limit",
			},
		},
		Valid: true,
		TargetRefs: []PolicyTargetRef{
			{
				Kind:   kinds.Gateway,
				Nsname: types.NamespacedName{Namespace: "gateway-ns", Name: "test-gateway"},
			},
		},
	}

	rlpGatewayAndRoute := &Policy{
		Source: &ngfAPIv1alpha1.RateLimitPolicy{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "app4",
				Name:      "gateway-and-route-rate-limit",
			},
		},
		Valid: true,
		TargetRefs: []PolicyTargetRef{
			{
				Kind:   kinds.Gateway,
				Nsname: types.NamespacedName{Namespace: "gateway-ns", Name: "test-gateway"},
			},
			{
				Kind:   kinds.HTTPRoute,
				Nsname: types.NamespacedName{Namespace: "app1", Name: "attached-route"},
			},
		},
	}

	rlpGRPC := &Policy{
		Source: &ngfAPIv1alpha1.RateLimitPolicy{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "app5",
				Name:      "grpc-rate-limit",
			},
		},
		Valid: true,
		TargetRefs: []PolicyTargetRef{
			{
				Kind:   kinds.GRPCRoute,
				Nsname: types.NamespacedName{Namespace: "app1", Name: "attached-grpc-route"},
			},
		},
	}

	// Policy that is marked as invalid for this gateway
	rlpInvalidForGateway := &Policy{
		Source: &ngfAPIv1alpha1.RateLimitPolicy{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "app6",
				Name:      "invalid-for-gateway",
			},
		},
		Valid: true,
		InvalidForGateways: map[types.NamespacedName]struct{}{
			{Namespace: "gateway-ns", Name: "test-gateway"}: {},
		},
		TargetRefs: []PolicyTargetRef{
			{
				Kind:   kinds.HTTPRoute,
				Nsname: types.NamespacedName{Namespace: "app1", Name: "attached-route"},
			},
		},
	}

	// Policy targeting a route that is attached via ListenerSet.
	rlpListenerSetRoute := &Policy{
		Source: &ngfAPIv1alpha1.RateLimitPolicy{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "app8",
				Name:      "listenerset-route-rate-limit",
			},
		},
		Valid: true,
		TargetRefs: []PolicyTargetRef{
			{
				Kind:   kinds.HTTPRoute,
				Nsname: types.NamespacedName{Namespace: "app8", Name: "listenerset-route"},
			},
		},
	}

	routeAttachedToGateway := &L7Route{
		Source: &v1.HTTPRoute{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "app1",
				Name:      "attached-route",
			},
		},
		Valid: true,
		ParentRefs: []ParentRef{
			{
				Kind:           kinds.Gateway,
				NamespacedName: types.NamespacedName{Namespace: "gateway-ns", Name: "test-gateway"},
				Attachment:     &ParentRefAttachmentStatus{Attached: true},
			},
		},
	}

	grpcRouteAttachedToGateway := &L7Route{
		Source: &v1.GRPCRoute{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "app1",
				Name:      "attached-grpc-route",
			},
		},
		Valid: true,
		ParentRefs: []ParentRef{
			{
				Kind:           kinds.Gateway,
				NamespacedName: types.NamespacedName{Namespace: "gateway-ns", Name: "test-gateway"},
				Attachment:     &ParentRefAttachmentStatus{Attached: true},
			},
		},
	}

	mcpRouteAttachedToGateway := &L7Route{
		Source: &ngfAPIv1alpha1.MCPRoute{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "app9",
				Name:      "attached-mcp-route",
			},
		},
		Valid:     true,
		RouteType: RouteTypeMCP,
		ParentRefs: []ParentRef{
			{
				Kind:           kinds.Gateway,
				NamespacedName: types.NamespacedName{Namespace: "gateway-ns", Name: "test-gateway"},
				Attachment:     &ParentRefAttachmentStatus{Attached: true},
			},
		},
	}

	rlpMCP := &Policy{
		Source: &ngfAPIv1alpha1.RateLimitPolicy{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "app9",
				Name:      "mcp-rate-limit",
			},
		},
		Valid: true,
		TargetRefs: []PolicyTargetRef{
			{
				Kind:   kinds.MCPRoute,
				Group:  ngfAPIv1alpha1.GroupName,
				Nsname: types.NamespacedName{Namespace: "app9", Name: "attached-mcp-route"},
			},
		},
	}

	routeNotAttachedToGateway := &L7Route{
		Source: &v1.HTTPRoute{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "app2",
				Name:      "not-attached-route",
			},
		},
		Valid: true,
		ParentRefs: []ParentRef{
			{
				Kind:           kinds.Gateway,
				NamespacedName: types.NamespacedName{Namespace: "secondary-gateway-ns", Name: "secondary-gateway"},
				Attachment:     &ParentRefAttachmentStatus{Attached: true},
			},
		},
	}

	// Route attached via ListenerSet (not directly to the Gateway).
	routeAttachedViaListenerSet := &L7Route{
		Source: &v1.HTTPRoute{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "app8",
				Name:      "listenerset-route",
			},
		},
		Valid: true,
		ParentRefs: []ParentRef{
			{
				Kind:           kinds.ListenerSet,
				NamespacedName: listenerSetNsName,
				Attachment:     &ParentRefAttachmentStatus{Attached: true},
			},
		},
	}

	routes := map[RouteKey]*L7Route{
		{
			NamespacedName: types.NamespacedName{Namespace: "app1", Name: "attached-route"},
			RouteType:      RouteTypeHTTP,
		}: routeAttachedToGateway,
		{
			NamespacedName: types.NamespacedName{Namespace: "app1", Name: "attached-grpc-route"},
			RouteType:      RouteTypeGRPC,
		}: grpcRouteAttachedToGateway,
		{
			NamespacedName: types.NamespacedName{Namespace: "app9", Name: "attached-mcp-route"},
			RouteType:      RouteTypeMCP,
		}: mcpRouteAttachedToGateway,
		{
			NamespacedName: types.NamespacedName{Namespace: "app2", Name: "not-attached-route"},
			RouteType:      RouteTypeHTTP,
		}: routeNotAttachedToGateway,
		{
			NamespacedName: types.NamespacedName{Namespace: "app8", Name: "listenerset-route"},
			RouteType:      RouteTypeHTTP,
		}: routeAttachedViaListenerSet,
	}

	allPolicies := map[PolicyKey]*Policy{
		{
			NsName: types.NamespacedName{Namespace: "app1", Name: "app1-rate-limit"},
			GVK:    schema.GroupVersionKind{Kind: kinds.RateLimitPolicy},
		}: rlp1,
		{
			NsName: types.NamespacedName{Namespace: "app2", Name: "app2-rate-limit"},
			GVK:    schema.GroupVersionKind{Kind: kinds.RateLimitPolicy},
		}: rlpNotAttachedRoute,
		{
			NsName: types.NamespacedName{Namespace: "app3", Name: "invalid-rate-limit"},
			GVK:    schema.GroupVersionKind{Kind: kinds.RateLimitPolicy},
		}: rlpAttachedInvalid,
		{
			NsName: types.NamespacedName{Namespace: "gateway-ns", Name: "gateway-rate-limit"},
			GVK:    schema.GroupVersionKind{Kind: kinds.RateLimitPolicy},
		}: rlpGateway,
		{
			NsName: types.NamespacedName{Namespace: "app4", Name: "gateway-and-route-rate-limit"},
			GVK:    schema.GroupVersionKind{Kind: kinds.RateLimitPolicy},
		}: rlpGatewayAndRoute,
		{
			NsName: types.NamespacedName{Namespace: "app5", Name: "grpc-rate-limit"},
			GVK:    schema.GroupVersionKind{Kind: kinds.RateLimitPolicy},
		}: rlpGRPC,
		{
			NsName: types.NamespacedName{Namespace: "app6", Name: "invalid-for-gateway"},
			GVK:    schema.GroupVersionKind{Kind: kinds.RateLimitPolicy},
		}: rlpInvalidForGateway,
		// Add a non-RateLimitPolicy to ensure it's filtered out
		{
			NsName: types.NamespacedName{Namespace: "app7", Name: "other-policy"},
			GVK:    schema.GroupVersionKind{Kind: "SomeOtherPolicy"},
		}: {
			Valid: true,
			TargetRefs: []PolicyTargetRef{
				{
					Kind:   kinds.HTTPRoute,
					Nsname: types.NamespacedName{Namespace: "app1", Name: "attached-route"},
				},
			},
		},
		{
			NsName: types.NamespacedName{Namespace: "app8", Name: "listenerset-route-rate-limit"},
			GVK:    schema.GroupVersionKind{Kind: kinds.RateLimitPolicy},
		}: rlpListenerSetRoute,
		{
			NsName: types.NamespacedName{Namespace: "app9", Name: "mcp-rate-limit"},
			GVK:    schema.GroupVersionKind{Kind: kinds.RateLimitPolicy},
		}: rlpMCP,
	}

	g := NewWithT(t)

	result := gw.GetReferencedRateLimitPolicies(routes, allPolicies)

	// Should include rlp1 (valid RateLimitPolicy targeting attached route, not gateway),
	// rlpGRPC (valid RateLimitPolicy targeting attached GRPC route), and
	// rlpListenerSetRoute (valid RateLimitPolicy targeting route attached via ListenerSet), and
	// rlpMCP (valid RateLimitPolicy targeting attached MCP route).
	expectedResult := map[PolicyKey]*Policy{
		{
			NsName: types.NamespacedName{Namespace: "app9", Name: "mcp-rate-limit"},
			GVK:    schema.GroupVersionKind{Kind: kinds.RateLimitPolicy},
		}: rlpMCP,
		{
			NsName: types.NamespacedName{Namespace: "app1", Name: "app1-rate-limit"},
			GVK:    schema.GroupVersionKind{Kind: kinds.RateLimitPolicy},
		}: rlp1,
		{
			NsName: types.NamespacedName{Namespace: "app5", Name: "grpc-rate-limit"},
			GVK:    schema.GroupVersionKind{Kind: kinds.RateLimitPolicy},
		}: rlpGRPC,
		{
			NsName: types.NamespacedName{Namespace: "app8", Name: "listenerset-route-rate-limit"},
			GVK:    schema.GroupVersionKind{Kind: kinds.RateLimitPolicy},
		}: rlpListenerSetRoute,
	}

	g.Expect(result).To(Equal(expectedResult))

	// Test with no routes
	emptyResult := gw.GetReferencedRateLimitPolicies(map[RouteKey]*L7Route{}, allPolicies)
	g.Expect(emptyResult).To(BeEmpty())

	// Test with no policies
	emptyPolicyResult := gw.GetReferencedRateLimitPolicies(routes, map[PolicyKey]*Policy{})
	g.Expect(emptyPolicyResult).To(BeEmpty())

	// Test with routes but no attached routes
	emptyRoutesGateway := &Gateway{
		Source: &v1.Gateway{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "no-routes-targeting-ns",
				Name:      "no-routes-targeting-gateway",
			},
		},
	}
	noAttachedResult := emptyRoutesGateway.GetReferencedRateLimitPolicies(routes, allPolicies)
	g.Expect(noAttachedResult).To(BeEmpty())
}

func TestValidateUnsupportedGatewayFields(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		gateway       *v1.Gateway
		expectedConds []conditions.Condition
	}{
		{
			name: "No unsupported fields",
			gateway: &v1.Gateway{
				Spec: v1.GatewaySpec{},
			},
			expectedConds: nil,
		},
		{
			name: "One unsupported field: defaultScope",
			gateway: &v1.Gateway{
				Spec: v1.GatewaySpec{
					DefaultScope: v1.GatewayDefaultScopeAll,
				},
			},
			expectedConds: []conditions.Condition{
				conditions.NewGatewayAcceptedUnsupportedField("spec.defaultScope: Forbidden: DefaultScope"),
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			conds := validateUnsupportedGatewayFields(test.gateway)
			g.Expect(conds).To(Equal(test.expectedConds))
		})
	}
}

func TestGateway_BackendTLSConfig(t *testing.T) {
	t.Parallel()

	secretSameNsKey := client.ObjectKeyFromObject(secretSameNs)
	secretDiffNsKey := client.ObjectKeyFromObject(secretDiffNamespace)

	resourceResolver := resolver.NewResourceResolver(
		map[resolver.ResourceKey]client.Object{
			{
				ResourceType:   resolver.ResourceTypeSecret,
				NamespacedName: secretSameNsKey,
			}: secretSameNs,
			{
				ResourceType:   resolver.ResourceTypeSecret,
				NamespacedName: secretDiffNsKey,
			}: secretDiffNamespace,
		},
	)

	gcName := "nginx"
	deploymentName := types.NamespacedName{
		Namespace: "test",
		Name:      "test-gateway-nginx",
	}

	invalidSecret := &apiv1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "test",
			Name:      "invalid-secret",
		},
		Data: map[string][]byte{
			apiv1.TLSCertKey:       []byte("invalid-cert"),
			apiv1.TLSPrivateKeyKey: []byte("invalid-key"),
		},
		Type: apiv1.SecretTypeTLS,
	}
	invalidSecretNsKey := client.ObjectKeyFromObject(invalidSecret)

	createNewGatewayMap := func(
		secretRef types.NamespacedName,
		kind *v1.Kind,
		group *v1.Group,
	) map[types.NamespacedName]*v1.Gateway {
		return map[types.NamespacedName]*v1.Gateway{
			{Namespace: "test", Name: "test-gateway"}: {
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-gateway",
					Namespace: "test",
				},
				Spec: v1.GatewaySpec{
					GatewayClassName: v1.ObjectName(gcName),
					TLS: &v1.GatewayTLSConfig{
						Backend: &v1.GatewayBackendTLS{
							ClientCertificateRef: &v1.SecretObjectReference{
								Kind:      kind,
								Group:     group,
								Name:      v1.ObjectName(secretRef.Name),
								Namespace: (*v1.Namespace)(&secretRef.Namespace),
							},
						},
					},
				},
			},
		}
	}

	expectedGatewayMap := func(
		secretRef types.NamespacedName,
		kind *v1.Kind,
		group *v1.Group,
		cond []conditions.Condition,
		setSecretRef bool,
	) map[types.NamespacedName]*Gateway {
		gwNsName := types.NamespacedName{Namespace: "test", Name: "test-gateway"}
		gatewayMap := map[types.NamespacedName]*Gateway{
			gwNsName: {
				Source: &v1.Gateway{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-gateway",
						Namespace: "test",
					},
					Spec: v1.GatewaySpec{
						GatewayClassName: v1.ObjectName(gcName),
						TLS: &v1.GatewayTLSConfig{
							Backend: &v1.GatewayBackendTLS{
								ClientCertificateRef: &v1.SecretObjectReference{
									Kind:      kind,
									Group:     group,
									Name:      v1.ObjectName(secretRef.Name),
									Namespace: (*v1.Namespace)(&secretRef.Namespace),
								},
							},
						},
					},
				},
				Listeners:      []*Listener{},
				DeploymentName: deploymentName,
				Conditions:     cond,
				Valid:          true,
			},
		}

		if setSecretRef {
			gatewayMap[gwNsName].SecretRef = &secretRef
		}

		return gatewayMap
	}

	secretKind := helpers.GetPointer[v1.Kind]("Secret")
	configMapKind := helpers.GetPointer[v1.Kind]("ConfigMap")
	notCoreGroup := helpers.GetPointer[v1.Group]("not-core")
	nilGroup := (*v1.Group)(nil)

	tests := []struct {
		gw        map[types.NamespacedName]*v1.Gateway
		refGrants map[types.NamespacedName]*v1.ReferenceGrant
		expected  map[types.NamespacedName]*Gateway
		name      string
	}{
		{
			name: "tls.backend is not specified",
			gw: map[types.NamespacedName]*v1.Gateway{
				{Namespace: "test", Name: "test-gateway"}: {
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-gateway",
						Namespace: "test",
					},
					Spec: v1.GatewaySpec{
						GatewayClassName: v1.ObjectName(gcName),
					},
				},
			},
			expected: map[types.NamespacedName]*Gateway{
				{Namespace: "test", Name: "test-gateway"}: {
					Source: &v1.Gateway{
						ObjectMeta: metav1.ObjectMeta{
							Name:      "test-gateway",
							Namespace: "test",
						},
						Spec: v1.GatewaySpec{
							GatewayClassName: v1.ObjectName(gcName),
						},
					},
					DeploymentName: deploymentName,
					Listeners:      []*Listener{},
					Valid:          true,
				},
			},
		},
		{
			name: "ClientCertificateRef has wrong kind",
			gw:   createNewGatewayMap(secretSameNsKey, configMapKind, nilGroup),
			expected: expectedGatewayMap(
				secretSameNsKey,
				configMapKind,
				nilGroup,
				[]conditions.Condition{conditions.NewGatewaySecretRefInvalid(
					"Spec.tls.backend.clientCertificateRef.kind: Unsupported value: \"ConfigMap\": supported values: \"Secret\"",
				)},
				false,
			),
		},
		{
			name: "ClientCertificateRef has wrong group",
			gw:   createNewGatewayMap(secretSameNsKey, secretKind, notCoreGroup),
			expected: expectedGatewayMap(
				secretSameNsKey,
				secretKind,
				notCoreGroup,
				[]conditions.Condition{conditions.NewGatewaySecretRefInvalid(
					"Spec.tls.backend.clientCertificateRef.group: Unsupported value: \"not-core\": supported values: \"core\", \"\"",
				)},
				false,
			),
		},
		{
			name: "secret reference is invalid",
			gw:   createNewGatewayMap(invalidSecretNsKey, secretKind, nilGroup),
			expected: expectedGatewayMap(
				invalidSecretNsKey,
				secretKind,
				nilGroup,
				[]conditions.Condition{conditions.NewGatewaySecretRefInvalid(
					"Spec.tls.backend.clientCertificateRef: " +
						"Invalid value: {\"Namespace\":\"test\",\"Name\":\"invalid-secret\"}: Secret test/invalid-secret does not exist",
				)},
				false,
			),
		},
		{
			name: "secret is not permitted by reference grant",
			gw:   createNewGatewayMap(secretDiffNsKey, secretKind, nilGroup),
			expected: expectedGatewayMap(
				secretDiffNsKey,
				secretKind,
				nilGroup,
				[]conditions.Condition{
					conditions.NewGatewayRefNotPermitted(
						fmt.Sprintf("secret ref %s not permitted by any ReferenceGrant", secretDiffNsKey),
					),
				},
				false,
			),
		},
		{
			name: "secret in different namespace is permitted by reference grant",
			gw:   createNewGatewayMap(secretDiffNsKey, secretKind, nilGroup),
			expected: expectedGatewayMap(
				secretDiffNsKey,
				secretKind,
				nilGroup,
				[]conditions.Condition{conditions.NewGatewayResolvedRefs()},
				true,
			),
			refGrants: map[types.NamespacedName]*v1.ReferenceGrant{
				{Namespace: "diff-ns", Name: "allow-secret-diff-ns"}: {
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "diff-ns",
						Name:      "allow-secret-diff-ns",
					},
					Spec: v1.ReferenceGrantSpec{
						From: []v1.ReferenceGrantFrom{
							{
								Group:     v1.GroupName,
								Kind:      kinds.Gateway,
								Namespace: "test",
							},
						},
						To: []v1.ReferenceGrantTo{
							{
								Group: "",
								Kind:  "Secret",
								Name:  helpers.GetPointer(v1.ObjectName(secretDiffNsKey.Name)),
							},
						},
					},
				},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			validGC := &GatewayClass{
				Valid: true,
			}

			refGrantResolver := newReferenceGrantResolver(test.refGrants)
			gateways := buildGateways(test.gw, resourceResolver, validGC, refGrantResolver, nil, true)

			// Verify ListenerFactory field separately since it's a complex internal struct
			// Directly comparing the ListenerFactory internal fields is unnecessary as it is tested
			// in the test file of where the ListenerFactory is defined.
			for gwKey, expectedGw := range test.expected {
				actualGw, exists := gateways[gwKey]
				g.Expect(exists).To(BeTrue())

				if expectedGw.Valid {
					g.Expect(actualGw.ListenerFactory).ToNot(BeNil())
				} else {
					g.Expect(actualGw.ListenerFactory).To(BeNil())
				}

				// Clear ListenerFactory from actual result for struct comparison
				actualGw.ListenerFactory = nil
			}

			g.Expect(helpers.Diff(test.expected, gateways)).To(BeEmpty())
		})
	}
}
