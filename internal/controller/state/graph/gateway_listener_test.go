package graph

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	. "github.com/onsi/gomega"
	certificatesv1 "k8s.io/api/certificates/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	v1 "sigs.k8s.io/gateway-api/apis/v1"

	ngfAPIv1alpha1 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/conditions"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/resolver"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/resolver/resolverfakes"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/kinds"
)

func TestValidateHTTPListener(t *testing.T) {
	t.Parallel()
	protectedPorts := ProtectedPorts{9113: "MetricsPort"}

	tests := []struct {
		l        v1.Listener
		name     string
		expected []conditions.Condition
	}{
		{
			l: v1.Listener{
				Port: 80,
			},
			expected: nil,
			name:     "valid",
		},
		{
			l: v1.Listener{
				Port: 0,
			},
			expected: conditions.NewListenerUnsupportedValue(`port: Invalid value: 0: port must be between 1-65535`),
			name:     "invalid port",
		},
		{
			l: v1.Listener{
				Port: 80,
				TLS: &v1.ListenerTLSConfig{
					Mode: helpers.GetPointer(v1.TLSModeTerminate),
				},
				Name: "http-listener",
			},
			expected: conditions.NewListenerUnsupportedValue(`tls: Forbidden: tls is not supported for HTTP listener`),
			name:     "invalid HTTP listener with TLS",
		},
		{
			l: v1.Listener{
				Port: 9113,
			},
			expected: conditions.NewListenerUnsupportedValue(
				`port: Invalid value: 9113: port is already in use as MetricsPort`,
			),
			name: "invalid protected port",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			v := createHTTPListenerValidator(protectedPorts)

			result, attachable := v(test.l)

			g.Expect(result).To(Equal(test.expected))
			g.Expect(attachable).To(BeTrue())
		})
	}
}

func TestValidateHTTPSListener(t *testing.T) {
	t.Parallel()
	secretNs := "secret-ns"

	validSecretRef := v1.SecretObjectReference{
		Kind:      (*v1.Kind)(helpers.GetPointer("Secret")),
		Name:      "secret",
		Namespace: (*v1.Namespace)(helpers.GetPointer(secretNs)),
	}

	protectedPorts := ProtectedPorts{9113: "MetricsPort"}

	tests := []struct {
		l        v1.Listener
		name     string
		expected []conditions.Condition
	}{
		{
			l: v1.Listener{
				Port: 443,
				TLS: &v1.ListenerTLSConfig{
					Mode:            helpers.GetPointer(v1.TLSModeTerminate),
					CertificateRefs: []v1.SecretObjectReference{validSecretRef},
				},
			},
			expected: nil,
			name:     "valid",
		},
		{
			l: v1.Listener{
				Port: 0,
				TLS: &v1.ListenerTLSConfig{
					Mode:            helpers.GetPointer(v1.TLSModeTerminate),
					CertificateRefs: []v1.SecretObjectReference{validSecretRef},
				},
			},
			expected: conditions.NewListenerUnsupportedValue(`port: Invalid value: 0: port must be between 1-65535`),
			name:     "invalid port",
		},
		{
			l: v1.Listener{
				Port: 9113,
				TLS: &v1.ListenerTLSConfig{
					Mode:            helpers.GetPointer(v1.TLSModeTerminate),
					CertificateRefs: []v1.SecretObjectReference{validSecretRef},
				},
			},
			expected: conditions.NewListenerUnsupportedValue(
				`port: Invalid value: 9113: port is already in use as MetricsPort`,
			),
			name: "invalid protected port",
		},
		{
			l: v1.Listener{
				Port: 443,
				TLS: &v1.ListenerTLSConfig{
					Mode:            helpers.GetPointer(v1.TLSModePassthrough),
					CertificateRefs: []v1.SecretObjectReference{validSecretRef},
				},
			},
			expected: conditions.NewListenerUnsupportedValue(
				`tls.mode: Unsupported value: "Passthrough": supported values: "Terminate"`,
			),
			name: "invalid tls mode",
		},
		{
			l: v1.Listener{
				Port: 443,
				TLS: &v1.ListenerTLSConfig{
					Mode:            nil,
					CertificateRefs: []v1.SecretObjectReference{validSecretRef},
				},
			},
			expected: nil,
			name:     "nil tls mode defaults to terminate",
		},
		{
			l: v1.Listener{
				Port: 443,
				TLS:  nil,
			},
			expected: conditions.NewListenerUnsupportedValue(
				`TLS: Required value: tls must be defined for HTTPS listener`,
			),
			name: "nil tls",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			v := createHTTPSListenerValidator(protectedPorts)

			result, attachable := v(test.l)
			g.Expect(result).To(Equal(test.expected))
			g.Expect(attachable).To(BeTrue())
		})
	}
}

func TestValidateListenerHostname(t *testing.T) {
	t.Parallel()
	tests := []struct {
		hostname  *v1.Hostname
		name      string
		expectErr bool
	}{
		{
			hostname:  nil,
			expectErr: false,
			name:      "nil hostname",
		},
		{
			hostname:  (*v1.Hostname)(helpers.GetPointer("")),
			expectErr: false,
			name:      "empty hostname",
		},
		{
			hostname:  (*v1.Hostname)(helpers.GetPointer("foo.example.com")),
			expectErr: false,
			name:      "valid hostname",
		},
		{
			hostname:  (*v1.Hostname)(helpers.GetPointer("*.example.com")),
			expectErr: false,
			name:      "wildcard hostname",
		},
		{
			hostname:  (*v1.Hostname)(helpers.GetPointer("example$com")),
			expectErr: true,
			name:      "invalid hostname",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			conds, attachable := validateListenerHostname(v1.Listener{Hostname: test.hostname})

			if test.expectErr {
				g.Expect(conds).ToNot(BeEmpty())
				g.Expect(attachable).To(BeFalse())
			} else {
				g.Expect(conds).To(BeEmpty())
				g.Expect(attachable).To(BeTrue())
			}
		})
	}
}

func TestGetAndValidateListenerSupportedKinds(t *testing.T) {
	t.Parallel()
	HTTPRouteGroupKind := v1.RouteGroupKind{
		Kind:  kinds.HTTPRoute,
		Group: helpers.GetPointer[v1.Group](v1.GroupName),
	}
	GRPCRouteGroupKind := v1.RouteGroupKind{
		Kind:  kinds.GRPCRoute,
		Group: helpers.GetPointer[v1.Group](v1.GroupName),
	}
	MCPRouteGroupKind := v1.RouteGroupKind{
		Kind:  kinds.MCPRoute,
		Group: helpers.GetPointer[v1.Group](ngfAPIv1alpha1.GroupName),
	}
	TCPRouteGroupKind := []v1.RouteGroupKind{
		{
			Kind:  "TCPRoute",
			Group: helpers.GetPointer[v1.Group](v1.GroupName),
		},
	}
	TLSRouteGroupKind := v1.RouteGroupKind{
		Kind:  kinds.TLSRoute,
		Group: helpers.GetPointer[v1.Group](v1.GroupName),
	}

	tests := []struct {
		protocol  v1.ProtocolType
		tls       *v1.ListenerTLSConfig
		name      string
		kind      []v1.RouteGroupKind
		expected  []v1.RouteGroupKind
		expectErr bool
	}{
		{
			protocol:  v1.TCPProtocolType,
			expectErr: false,
			name:      "valid TCP protocol",
			expected: []v1.RouteGroupKind{
				{
					Kind:  kinds.TCPRoute,
					Group: helpers.GetPointer[v1.Group](v1.GroupName),
				},
			},
		},
		{
			protocol:  v1.UDPProtocolType,
			expectErr: false,
			name:      "valid UDP protocol",
			expected: []v1.RouteGroupKind{
				{
					Kind:  kinds.UDPRoute,
					Group: helpers.GetPointer[v1.Group](v1.GroupName),
				},
			},
		},
		{
			protocol:  v1.ProtocolType("INVALID"),
			expectErr: false,
			name:      "unsupported protocol returns empty slice",
			expected:  []v1.RouteGroupKind{},
		},
		{
			protocol: v1.HTTPProtocolType,
			kind: []v1.RouteGroupKind{
				{
					Kind:  kinds.HTTPRoute,
					Group: helpers.GetPointer[v1.Group]("bad-group"),
				},
			},
			expectErr: true,
			name:      "invalid group",
			expected:  []v1.RouteGroupKind{},
		},
		{
			protocol:  v1.HTTPProtocolType,
			kind:      TCPRouteGroupKind,
			expectErr: true,
			name:      "invalid kind",
			expected:  []v1.RouteGroupKind{},
		},
		{
			protocol:  v1.HTTPProtocolType,
			kind:      []v1.RouteGroupKind{HTTPRouteGroupKind},
			expectErr: false,
			name:      "valid HTTP",
			expected:  []v1.RouteGroupKind{HTTPRouteGroupKind},
		},
		{
			protocol:  v1.HTTPSProtocolType,
			kind:      []v1.RouteGroupKind{HTTPRouteGroupKind},
			expectErr: false,
			name:      "valid HTTPS",
			expected:  []v1.RouteGroupKind{HTTPRouteGroupKind},
		},
		{
			protocol:  v1.HTTPSProtocolType,
			expectErr: false,
			name:      "valid HTTPS no kind specified",
			expected: []v1.RouteGroupKind{
				HTTPRouteGroupKind, GRPCRouteGroupKind, MCPRouteGroupKind,
			},
		},
		{
			protocol:  v1.HTTPProtocolType,
			kind:      []v1.RouteGroupKind{MCPRouteGroupKind},
			expectErr: false,
			name:      "valid MCPRoute in the gateway.nginx.org group",
			expected:  []v1.RouteGroupKind{MCPRouteGroupKind},
		},
		{
			protocol: v1.HTTPProtocolType,
			kind: []v1.RouteGroupKind{
				{Kind: kinds.MCPRoute, Group: helpers.GetPointer[v1.Group](v1.GroupName)},
			},
			expectErr: true,
			name:      "MCPRoute in the Gateway API group is invalid",
			expected:  []v1.RouteGroupKind{},
		},
		{
			protocol:  v1.HTTPProtocolType,
			kind:      []v1.RouteGroupKind{{Kind: kinds.MCPRoute}},
			expectErr: true,
			name:      "MCPRoute with an omitted group is invalid (omitted group is the Gateway API group)",
			expected:  []v1.RouteGroupKind{},
		},
		{
			protocol: v1.HTTPProtocolType,
			kind: []v1.RouteGroupKind{
				{Kind: kinds.HTTPRoute, Group: helpers.GetPointer[v1.Group](ngfAPIv1alpha1.GroupName)},
			},
			expectErr: true,
			name:      "HTTPRoute in the gateway.nginx.org group is invalid",
			expected:  []v1.RouteGroupKind{},
		},
		{
			protocol:  v1.HTTPProtocolType,
			kind:      []v1.RouteGroupKind{{Kind: kinds.HTTPRoute}},
			expectErr: false,
			name:      "HTTPRoute with an omitted group is valid",
			expected:  []v1.RouteGroupKind{{Kind: kinds.HTTPRoute}},
		},
		{
			protocol: v1.HTTPProtocolType,
			kind: []v1.RouteGroupKind{
				{Kind: kinds.HTTPRoute},
				HTTPRouteGroupKind,
			},
			expectErr: false,
			name:      "omitted group and explicit Gateway API group are the same kind",
			expected:  []v1.RouteGroupKind{{Kind: kinds.HTTPRoute}},
		},
		{
			protocol: v1.TLSProtocolType,
			kind:     []v1.RouteGroupKind{MCPRouteGroupKind},
			tls: &v1.ListenerTLSConfig{
				Mode: helpers.GetPointer(v1.TLSModePassthrough),
			},
			expectErr: true,
			name:      "MCPRoute is invalid for TLS protocol",
			expected:  []v1.RouteGroupKind{},
		},

		{
			protocol: v1.HTTPProtocolType,
			kind: []v1.RouteGroupKind{
				HTTPRouteGroupKind,
				{
					Kind:  "bad-kind",
					Group: helpers.GetPointer[v1.Group](v1.GroupName),
				},
				TLSRouteGroupKind,
			},
			expectErr: true,
			name:      "valid and invalid kinds",
			expected:  []v1.RouteGroupKind{HTTPRouteGroupKind},
		},
		{
			protocol: v1.HTTPProtocolType,
			kind: []v1.RouteGroupKind{
				HTTPRouteGroupKind,
				GRPCRouteGroupKind,
				GRPCRouteGroupKind,
			},
			expectErr: false,
			name:      "handle duplicate kinds",
			expected: []v1.RouteGroupKind{
				HTTPRouteGroupKind,
				GRPCRouteGroupKind,
			},
		},
		{
			protocol: v1.TLSProtocolType,
			kind: []v1.RouteGroupKind{
				HTTPRouteGroupKind,
				{
					Kind:  "bad-kind",
					Group: helpers.GetPointer[v1.Group](v1.GroupName),
				},
				TLSRouteGroupKind,
				GRPCRouteGroupKind,
			},
			tls: &v1.ListenerTLSConfig{
				Mode: helpers.GetPointer(v1.TLSModePassthrough),
			},
			expectErr: true,
			name:      "valid and invalid kinds for TLS protocol",
			expected:  []v1.RouteGroupKind{TLSRouteGroupKind},
		},
		{
			protocol: v1.TLSProtocolType,
			kind: []v1.RouteGroupKind{
				HTTPRouteGroupKind,
				{
					Kind:  "bad-kind",
					Group: helpers.GetPointer[v1.Group](v1.GroupName),
				},
				GRPCRouteGroupKind,
			},
			tls: &v1.ListenerTLSConfig{
				Mode: helpers.GetPointer(v1.TLSModePassthrough),
			},
			expectErr: true,
			name:      "invalid kinds for TLS protocol",
			expected:  []v1.RouteGroupKind{},
		},
		{
			protocol: v1.TLSProtocolType,
			kind: []v1.RouteGroupKind{
				TLSRouteGroupKind,
			},
			tls: &v1.ListenerTLSConfig{
				Mode: helpers.GetPointer(v1.TLSModeTerminate),
			},
			expectErr: false,
			name:      "valid kinds for TLS protocol with terminate mode",
			expected:  []v1.RouteGroupKind{TLSRouteGroupKind},
		},
		{
			protocol: v1.TLSProtocolType,
			kind: []v1.RouteGroupKind{
				TLSRouteGroupKind,
			},
			tls:       &v1.ListenerTLSConfig{},
			expectErr: false,
			name:      "valid kinds for TLS protocol with nil mode defaults to terminate",
			expected:  []v1.RouteGroupKind{TLSRouteGroupKind},
		},
		{
			protocol: v1.TLSProtocolType,
			kind: []v1.RouteGroupKind{
				TLSRouteGroupKind,
			},
			tls: &v1.ListenerTLSConfig{
				Mode: helpers.GetPointer(v1.TLSModePassthrough),
			},
			name:     "valid kinds for TLS protocol",
			expected: []v1.RouteGroupKind{TLSRouteGroupKind},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			listener := v1.Listener{
				Protocol: test.protocol,
			}

			if test.kind != nil {
				listener.AllowedRoutes = &v1.AllowedRoutes{
					Kinds: test.kind,
				}
			}

			if test.tls != nil {
				listener.TLS = test.tls
			}

			conds, kinds := getAndValidateListenerSupportedKinds(listener)
			g.Expect(helpers.Diff(test.expected, kinds)).To(BeEmpty())
			if test.expectErr {
				g.Expect(conds).ToNot(BeEmpty())
			} else {
				g.Expect(conds).To(BeEmpty())
			}
		})
	}
}

func TestValidateListenerLabelSelector(t *testing.T) {
	t.Parallel()
	tests := []struct {
		selector  *metav1.LabelSelector
		from      v1.FromNamespaces
		name      string
		expectErr bool
	}{
		{
			from:      v1.NamespacesFromSelector,
			selector:  &metav1.LabelSelector{},
			expectErr: false,
			name:      "valid spec",
		},
		{
			from:      v1.NamespacesFromSelector,
			selector:  nil,
			expectErr: true,
			name:      "invalid spec",
		},
		{
			from:      v1.NamespacesFromAll,
			selector:  nil,
			expectErr: false,
			name:      "ignored from type",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			// create iteration variable inside the loop to fix implicit memory aliasing
			from := test.from

			listener := v1.Listener{
				AllowedRoutes: &v1.AllowedRoutes{
					Namespaces: &v1.RouteNamespaces{
						From:     &from,
						Selector: test.selector,
					},
				},
			}

			conds, attachable := validateListenerLabelSelector(listener)
			if test.expectErr {
				g.Expect(conds).ToNot(BeEmpty())
				g.Expect(attachable).To(BeFalse())
			} else {
				g.Expect(conds).To(BeEmpty())
				g.Expect(attachable).To(BeTrue())
			}
		})
	}
}

func TestValidateListenerPort(t *testing.T) {
	t.Parallel()
	validPorts := []v1.PortNumber{1, 80, 443, 1000, 50000, 65535}
	invalidPorts := []v1.PortNumber{-1, 0, 65536, 80000, 9113}
	protectedPorts := ProtectedPorts{9113: "MetricsPort"}

	for _, p := range validPorts {
		t.Run(fmt.Sprintf("valid port %d", p), func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			g.Expect(validateListenerPort(p, protectedPorts)).To(Succeed())
		})
	}

	for _, p := range invalidPorts {
		t.Run(fmt.Sprintf("invalid port %d", p), func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			g.Expect(validateListenerPort(p, protectedPorts)).ToNot(Succeed())
		})
	}
}

func TestListenerNamesHaveOverlap(t *testing.T) {
	t.Parallel()
	tests := []struct {
		hostname1    *v1.Hostname
		hostname2    *v1.Hostname
		msg          string
		expectResult bool
	}{
		{
			hostname1:    (*v1.Hostname)(helpers.GetPointer("*.example.com")),
			hostname2:    (*v1.Hostname)(helpers.GetPointer("*.example.com")),
			expectResult: true,
			msg:          "same hostnames with wildcard",
		},
		{
			hostname1:    nil,
			hostname2:    nil,
			expectResult: true,
			msg:          "two nil hostnames",
		},
		{
			hostname1:    (*v1.Hostname)(helpers.GetPointer("cafe.example.com")),
			hostname2:    (*v1.Hostname)(helpers.GetPointer("app.example.com")),
			expectResult: false,
			msg:          "two different hostnames no wildcard",
		},
		{
			hostname1:    (*v1.Hostname)(helpers.GetPointer("cafe.example.com")),
			hostname2:    nil,
			expectResult: true,
			msg:          "hostname1 is nil",
		},
		{
			hostname1:    nil,
			hostname2:    (*v1.Hostname)(helpers.GetPointer("cafe.example.com")),
			expectResult: true,
			msg:          "hostname2 is nil",
		},
		{
			hostname1:    (*v1.Hostname)(helpers.GetPointer("*.example.com")),
			hostname2:    (*v1.Hostname)(helpers.GetPointer("*.example.org")),
			expectResult: false,
			msg:          "wildcard hostnames that do not overlap",
		},
		{
			hostname1:    (*v1.Hostname)(helpers.GetPointer("*.example.com")),
			hostname2:    (*v1.Hostname)(helpers.GetPointer("cafe.example.com")),
			expectResult: true,
			msg:          "one wildcard hostname and one hostname that overlap",
		},
		{
			hostname1:    (*v1.Hostname)(helpers.GetPointer("example.com")),
			hostname2:    (*v1.Hostname)(helpers.GetPointer("*.example.com")),
			expectResult: false,
			msg:          "one wildcard hostname and one hostname that does not overlap",
		},
	}

	for _, test := range tests {
		t.Run(test.msg, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			g.Expect(haveOverlap(test.hostname1, test.hostname2)).To(Equal(test.expectResult))
		})
	}
}

func TestValidateTLSFieldOnTLSListener(t *testing.T) {
	t.Parallel()
	tests := []struct {
		listener     v1.Listener
		msg          string
		expectedCond []conditions.Condition
		expectValid  bool
	}{
		{
			listener: v1.Listener{},
			expectedCond: conditions.NewListenerUnsupportedValue(
				"tls: Required value: tls must be defined for TLS listener",
			),
			expectValid: false,
			msg:         "TLS listener without tls field",
		},
		{
			listener: v1.Listener{TLS: nil},
			expectedCond: conditions.NewListenerUnsupportedValue(
				"tls: Required value: tls must be defined for TLS listener",
			),
			expectValid: false,
			msg:         "TLS listener with TLS field nil",
		},
		{
			listener: v1.Listener{
				TLS: &v1.ListenerTLSConfig{
					Mode: helpers.GetPointer(v1.TLSModeTerminate),
				},
			},
			expectValid: true,
			msg:         "TLS listener with TLS mode terminate (cert validation handled by shared validator)",
		},
		{
			listener:    v1.Listener{TLS: &v1.ListenerTLSConfig{}},
			expectValid: true,
			msg:         "TLS listener with nil TLS mode defaults to terminate",
		},
		{
			listener:    v1.Listener{TLS: &v1.ListenerTLSConfig{Mode: helpers.GetPointer(v1.TLSModePassthrough)}},
			expectValid: true,
			msg:         "TLS listener with TLS mode passthrough",
		},
		{
			listener: v1.Listener{
				TLS: &v1.ListenerTLSConfig{
					Mode: helpers.GetPointer(v1.TLSModeType("SomeUnsupportedMode")),
				},
			},
			expectedCond: conditions.NewListenerUnsupportedValue(
				`tls.mode: Unsupported value: "SomeUnsupportedMode": supported values: "Passthrough", "Terminate"`,
			),
			expectValid: false,
			msg:         "TLS listener with unsupported TLS mode",
		},
	}
	for _, test := range tests {
		t.Run(test.msg, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			cond, valid := validateTLSFieldOnTLSListener(test.listener)

			g.Expect(cond).To(BeEquivalentTo(test.expectedCond))
			g.Expect(valid).To(BeEquivalentTo(test.expectValid))
		})
	}
}

func TestValidateListenerTLSTerminateFields(t *testing.T) {
	t.Parallel()

	validSecretRef := v1.SecretObjectReference{
		Kind:      (*v1.Kind)(helpers.GetPointer("Secret")),
		Name:      "secret",
		Namespace: (*v1.Namespace)(helpers.GetPointer("secret-ns")),
	}

	tests := []struct {
		listener v1.Listener
		name     string
		expected []conditions.Condition
	}{
		{
			listener: v1.Listener{
				TLS: &v1.ListenerTLSConfig{
					Mode:            helpers.GetPointer(v1.TLSModeTerminate),
					CertificateRefs: []v1.SecretObjectReference{validSecretRef},
				},
			},
			expected: nil,
			name:     "valid terminate with cert ref",
		},
		{
			listener: v1.Listener{
				TLS: &v1.ListenerTLSConfig{
					Mode:            helpers.GetPointer(v1.TLSModePassthrough),
					CertificateRefs: []v1.SecretObjectReference{validSecretRef},
				},
			},
			expected: nil,
			name:     "passthrough mode is skipped",
		},
		{
			listener: v1.Listener{
				TLS: nil,
			},
			expected: nil,
			name:     "nil TLS is skipped",
		},
		{
			listener: v1.Listener{
				TLS: &v1.ListenerTLSConfig{
					Mode: helpers.GetPointer(v1.TLSModeTerminate),
				},
			},
			expected: conditions.NewListenerInvalidCertificateRefNotAccepted(
				"tls.certificateRefs: Required value: certificateRefs must be defined for TLS mode terminate",
			),
			name: "zero cert refs",
		},
		{
			listener: v1.Listener{
				TLS: &v1.ListenerTLSConfig{
					Mode:            helpers.GetPointer(v1.TLSModeTerminate),
					CertificateRefs: []v1.SecretObjectReference{},
				},
			},
			expected: conditions.NewListenerInvalidCertificateRefNotAccepted(
				"tls.certificateRefs: Required value: certificateRefs must be defined for TLS mode terminate",
			),
			name: "empty cert refs",
		},
		{
			listener: v1.Listener{
				TLS: &v1.ListenerTLSConfig{
					Mode: helpers.GetPointer(v1.TLSModeTerminate),
					CertificateRefs: []v1.SecretObjectReference{
						{
							Name:  "secret",
							Kind:  helpers.GetPointer[v1.Kind]("ConfigMap"),
							Group: helpers.GetPointer[v1.Group](""),
						},
					},
				},
			},
			expected: conditions.NewListenerInvalidCertificateRefNotAccepted(
				`tls.certificateRefs[0].kind: Unsupported value: "ConfigMap": supported values: "Secret"`,
			),
			name: "invalid cert ref kind",
		},
		{
			listener: v1.Listener{
				TLS: &v1.ListenerTLSConfig{
					Mode: helpers.GetPointer(v1.TLSModeTerminate),
					CertificateRefs: []v1.SecretObjectReference{
						{
							Name:  "secret",
							Group: helpers.GetPointer[v1.Group]("some-group"),
						},
					},
				},
			},
			expected: conditions.NewListenerInvalidCertificateRefNotAccepted(
				`tls.certificateRefs[0].group: Unsupported value: "some-group": supported values: ""`,
			),
			name: "invalid cert ref group",
		},
		{
			listener: v1.Listener{
				TLS: &v1.ListenerTLSConfig{
					Mode:            helpers.GetPointer(v1.TLSModeTerminate),
					CertificateRefs: []v1.SecretObjectReference{validSecretRef, validSecretRef},
				},
			},
			expected: nil,
			name:     "multiple cert refs",
		},
		{
			listener: v1.Listener{
				TLS: &v1.ListenerTLSConfig{
					Mode:            helpers.GetPointer(v1.TLSModeTerminate),
					CertificateRefs: []v1.SecretObjectReference{validSecretRef},
					Options:         map[v1.AnnotationKey]v1.AnnotationValue{"unsupported-key": "val"},
				},
			},
			expected: conditions.NewListenerUnsupportedValue(
				`tls.options[unsupported-key]: Unsupported value: "unsupported-key": ` +
					`supported values: "nginx.org/ssl-protocols", "nginx.org/ssl-ciphers", "nginx.org/ssl-prefer-server-ciphers", ` +
					`"nginx.org/ssl-session-cache", "nginx.org/ssl-session-timeout", "nginx.org/ssl-ecdh-curve", ` +
					`"nginx.org/ssl-certificate-cache"`,
			),
			name: "unsupported options",
		},
		{
			listener: v1.Listener{
				TLS: &v1.ListenerTLSConfig{
					Mode:            helpers.GetPointer(v1.TLSModeTerminate),
					CertificateRefs: []v1.SecretObjectReference{validSecretRef},
					Options: map[v1.AnnotationKey]v1.AnnotationValue{
						"nginx.org/ssl-protocols":             "TLSv1.2 TLSv1.3",
						"nginx.org/ssl-ciphers":               "HIGH:!aNULL:!MD5",
						"nginx.org/ssl-prefer-server-ciphers": "on",
						"nginx.org/ssl-session-cache":         "10m",
						"nginx.org/ssl-session-timeout":       "1d",
						"nginx.org/ssl-ecdh-curve":            "secp384r1:prime256v1",
						"nginx.org/ssl-certificate-cache":     "max=1000 inactive=20s valid=1m",
					},
				},
			},
			expected: nil,
			name:     "valid supported options",
		},
		{
			listener: v1.Listener{
				TLS: &v1.ListenerTLSConfig{
					Mode:            helpers.GetPointer(v1.TLSModeTerminate),
					CertificateRefs: []v1.SecretObjectReference{validSecretRef},
					Options: map[v1.AnnotationKey]v1.AnnotationValue{
						"nginx.org/ssl-session-cache": "off",
					},
				},
			},
			expected: nil,
			name:     "valid nginx.org/ssl-session-cache off value",
		},
		{
			listener: v1.Listener{
				TLS: &v1.ListenerTLSConfig{
					Mode:            helpers.GetPointer(v1.TLSModeTerminate),
					CertificateRefs: []v1.SecretObjectReference{validSecretRef},
					Options: map[v1.AnnotationKey]v1.AnnotationValue{
						"nginx.org/ssl-session-cache": "shared:SSL:10m",
					},
				},
			},
			expected: conditions.NewListenerUnsupportedValue(
				`tls.options[nginx.org/ssl-session-cache]: Invalid value: "shared:SSL:10m": ` +
					`must be 'off', 'none', or an NGINX size such as '10m'`,
			),
			name: "invalid nginx.org/ssl-session-cache value",
		},
		{
			listener: v1.Listener{
				TLS: &v1.ListenerTLSConfig{
					Mode:            helpers.GetPointer(v1.TLSModeTerminate),
					CertificateRefs: []v1.SecretObjectReference{validSecretRef},
					Options: map[v1.AnnotationKey]v1.AnnotationValue{
						"nginx.org/ssl-session-timeout": "5x",
					},
				},
			},
			expected: conditions.NewListenerUnsupportedValue(
				`tls.options[nginx.org/ssl-session-timeout]: Invalid value: "5x": ` +
					`must be an NGINX time such as '300', '5m', '1h', or '1d'`,
			),
			name: "invalid nginx.org/ssl-session-timeout value",
		},
		{
			listener: v1.Listener{
				TLS: &v1.ListenerTLSConfig{
					Mode:            helpers.GetPointer(v1.TLSModeTerminate),
					CertificateRefs: []v1.SecretObjectReference{validSecretRef},
					Options: map[v1.AnnotationKey]v1.AnnotationValue{
						"nginx.org/ssl-ecdh-curve": "secp384r1;",
					},
				},
			},
			expected: conditions.NewListenerUnsupportedValue(
				`tls.options[nginx.org/ssl-ecdh-curve]: Invalid value: "secp384r1;": ` +
					`must be 'auto' or a colon-separated list of curve names`,
			),
			name: "invalid nginx.org/ssl-ecdh-curve value",
		},
		{
			listener: v1.Listener{
				TLS: &v1.ListenerTLSConfig{
					Mode:            helpers.GetPointer(v1.TLSModeTerminate),
					CertificateRefs: []v1.SecretObjectReference{validSecretRef},
					Options: map[v1.AnnotationKey]v1.AnnotationValue{
						"nginx.org/ssl-certificate-cache": "off",
					},
				},
			},
			expected: nil,
			name:     "valid nginx.org/ssl-certificate-cache off value",
		},
		{
			listener: v1.Listener{
				TLS: &v1.ListenerTLSConfig{
					Mode:            helpers.GetPointer(v1.TLSModeTerminate),
					CertificateRefs: []v1.SecretObjectReference{validSecretRef},
					Options: map[v1.AnnotationKey]v1.AnnotationValue{
						"nginx.org/ssl-certificate-cache": "max=1000",
					},
				},
			},
			expected: nil,
			name:     "valid nginx.org/ssl-certificate-cache max only",
		},
		{
			listener: v1.Listener{
				TLS: &v1.ListenerTLSConfig{
					Mode:            helpers.GetPointer(v1.TLSModeTerminate),
					CertificateRefs: []v1.SecretObjectReference{validSecretRef},
					Options: map[v1.AnnotationKey]v1.AnnotationValue{
						"nginx.org/ssl-certificate-cache": "max=1000 inactive=20s valid=1m",
					},
				},
			},
			expected: nil,
			name:     "valid nginx.org/ssl-certificate-cache with all params",
		},
		{
			listener: v1.Listener{
				TLS: &v1.ListenerTLSConfig{
					Mode:            helpers.GetPointer(v1.TLSModeTerminate),
					CertificateRefs: []v1.SecretObjectReference{validSecretRef},
					Options: map[v1.AnnotationKey]v1.AnnotationValue{
						"nginx.org/ssl-certificate-cache": "invalid",
					},
				},
			},
			expected: conditions.NewListenerUnsupportedValue(
				`tls.options[nginx.org/ssl-certificate-cache]: Invalid value: "invalid": ` +
					`must be 'off' or 'max=N' with optional 'inactive=TIME' and 'valid=TIME' parameters`,
			),
			name: "invalid nginx.org/ssl-certificate-cache value",
		},
		{
			listener: v1.Listener{
				TLS: &v1.ListenerTLSConfig{
					Mode:            helpers.GetPointer(v1.TLSModeTerminate),
					CertificateRefs: []v1.SecretObjectReference{validSecretRef},
					Options: map[v1.AnnotationKey]v1.AnnotationValue{
						"nginx.org/ssl-protocols": "unknown",
					},
				},
			},
			expected: conditions.NewListenerUnsupportedValue(
				`tls.options[nginx.org/ssl-protocols]: Unsupported value: "unknown": ` +
					`supported values: "SSLv2", "SSLv3", "TLSv1", "TLSv1.1", "TLSv1.2", "TLSv1.3"`,
			),
			name: "invalid nginx.org/ssl-protocols value",
		},
		{
			listener: v1.Listener{
				TLS: &v1.ListenerTLSConfig{
					Mode:            helpers.GetPointer(v1.TLSModeTerminate),
					CertificateRefs: []v1.SecretObjectReference{validSecretRef},
					Options: map[v1.AnnotationKey]v1.AnnotationValue{
						"nginx.org/ssl-ciphers": "unknown!",
					},
				},
			},
			expected: conditions.NewListenerUnsupportedValue(
				`tls.options[nginx.org/ssl-ciphers]: Invalid value: "unknown!": invalid ssl ciphers`,
			),
			name: "invalid nginx.org/ssl-ciphers value",
		},
		{
			listener: v1.Listener{
				TLS: &v1.ListenerTLSConfig{
					Mode:            helpers.GetPointer(v1.TLSModeTerminate),
					CertificateRefs: []v1.SecretObjectReference{validSecretRef},
					Options: map[v1.AnnotationKey]v1.AnnotationValue{
						"nginx.org/ssl-prefer-server-ciphers": "unknown",
					},
				},
			},
			expected: conditions.NewListenerUnsupportedValue(
				`tls.options[nginx.org/ssl-prefer-server-ciphers]: Unsupported value: "unknown": supported values: "on", "off"`,
			),
			name: "invalid nginx.org/ssl-prefer-server-ciphers value",
		},
		{
			listener: v1.Listener{
				Protocol: v1.HTTPSProtocolType,
				TLS: &v1.ListenerTLSConfig{
					Mode:            nil, // defaults to Terminate for HTTPS
					CertificateRefs: []v1.SecretObjectReference{validSecretRef},
				},
			},
			expected: nil,
			name:     "HTTPS nil mode defaults to terminate with valid cert refs",
		},
		{
			listener: v1.Listener{
				Protocol: v1.HTTPSProtocolType,
				TLS: &v1.ListenerTLSConfig{
					Mode: nil, // defaults to Terminate for HTTPS
				},
			},
			expected: conditions.NewListenerInvalidCertificateRefNotAccepted(
				"tls.certificateRefs: Required value: certificateRefs must be defined for TLS mode terminate",
			),
			name: "HTTPS nil mode defaults to terminate missing cert refs",
		},
		{
			listener: v1.Listener{
				Protocol: v1.TLSProtocolType,
				TLS: &v1.ListenerTLSConfig{
					Mode: nil, // nil mode defaults to Terminate
				},
			},
			expected: conditions.NewListenerInvalidCertificateRefNotAccepted(
				"tls.certificateRefs: Required value: certificateRefs must be defined for TLS mode terminate",
			),
			name: "TLS nil mode defaults to terminate missing cert refs",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			result, attachable := validateListenerTLSTerminateFields(test.listener)
			g.Expect(result).To(Equal(test.expected))
			g.Expect(attachable).To(BeTrue())
		})
	}
}

func TestOverlappingTLSConfigCondition(t *testing.T) {
	t.Parallel()

	protectedPorts := ProtectedPorts{9113: "MetricsPort"}

	tests := []struct {
		gateway           *v1.Gateway
		name              string
		conditionReason   v1.ListenerConditionReason
		expectedCondition bool
	}{
		{
			name: "overlapping hostnames on same port",
			gateway: &v1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "gateway",
					Namespace: "test-ns",
				},
				Spec: v1.GatewaySpec{
					Listeners: []v1.Listener{
						{
							Name:     "listener1",
							Port:     443,
							Protocol: v1.HTTPSProtocolType,
							Hostname: helpers.GetPointer[v1.Hostname]("*.example.com"),
							TLS: &v1.ListenerTLSConfig{
								Mode: helpers.GetPointer(v1.TLSModeTerminate),
								CertificateRefs: []v1.SecretObjectReference{
									{Name: "secret1"},
								},
							},
						},
						{
							Name:     "listener2",
							Port:     443,
							Protocol: v1.HTTPSProtocolType,
							Hostname: helpers.GetPointer[v1.Hostname]("app.example.com"),
							TLS: &v1.ListenerTLSConfig{
								Mode: helpers.GetPointer(v1.TLSModeTerminate),
								CertificateRefs: []v1.SecretObjectReference{
									{Name: "secret2"},
								},
							},
						},
					},
				},
			},
			expectedCondition: true,
			conditionReason:   v1.ListenerReasonOverlappingHostnames,
		},
		{
			name: "no overlap - different ports",
			gateway: &v1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "gateway",
					Namespace: "test-ns",
				},
				Spec: v1.GatewaySpec{
					Listeners: []v1.Listener{
						{
							Name:     "listener1",
							Port:     443,
							Protocol: v1.HTTPSProtocolType,
							Hostname: helpers.GetPointer[v1.Hostname]("*.example.com"),
							TLS: &v1.ListenerTLSConfig{
								Mode: helpers.GetPointer(v1.TLSModeTerminate),
								CertificateRefs: []v1.SecretObjectReference{
									{Name: "secret1"},
								},
							},
						},
						{
							Name:     "listener2",
							Port:     8443,
							Protocol: v1.HTTPSProtocolType,
							Hostname: helpers.GetPointer[v1.Hostname]("app.example.com"),
							TLS: &v1.ListenerTLSConfig{
								Mode: helpers.GetPointer(v1.TLSModeTerminate),
								CertificateRefs: []v1.SecretObjectReference{
									{Name: "secret2"},
								},
							},
						},
					},
				},
			},
			expectedCondition: false,
		},
		{
			name: "no overlap - different hostnames same port",
			gateway: &v1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "gateway",
					Namespace: "test-ns",
				},
				Spec: v1.GatewaySpec{
					Listeners: []v1.Listener{
						{
							Name:     "listener1",
							Port:     443,
							Protocol: v1.HTTPSProtocolType,
							Hostname: helpers.GetPointer[v1.Hostname]("app.example.com"),
							TLS: &v1.ListenerTLSConfig{
								Mode: helpers.GetPointer(v1.TLSModeTerminate),
								CertificateRefs: []v1.SecretObjectReference{
									{Name: "secret1"},
								},
							},
						},
						{
							Name:     "listener2",
							Port:     443,
							Protocol: v1.HTTPSProtocolType,
							Hostname: helpers.GetPointer[v1.Hostname]("cafe.example.org"),
							TLS: &v1.ListenerTLSConfig{
								Mode: helpers.GetPointer(v1.TLSModeTerminate),
								CertificateRefs: []v1.SecretObjectReference{
									{Name: "secret2"},
								},
							},
						},
					},
				},
			},
			expectedCondition: false,
		},
		{
			name: "overlap between HTTPS and TLS listeners",
			gateway: &v1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "gateway",
					Namespace: "test-ns",
				},
				Spec: v1.GatewaySpec{
					Listeners: []v1.Listener{
						{
							Name:     "listener1",
							Port:     443,
							Protocol: v1.HTTPSProtocolType,
							Hostname: helpers.GetPointer[v1.Hostname]("*.example.com"),
							TLS: &v1.ListenerTLSConfig{
								Mode: helpers.GetPointer(v1.TLSModeTerminate),
								CertificateRefs: []v1.SecretObjectReference{
									{Name: "secret1"},
								},
							},
						},
						{
							Name:     "listener2",
							Port:     443,
							Protocol: v1.TLSProtocolType,
							Hostname: helpers.GetPointer[v1.Hostname]("app.example.com"),
							TLS: &v1.ListenerTLSConfig{
								Mode: helpers.GetPointer(v1.TLSModePassthrough),
							},
						},
					},
				},
			},
			expectedCondition: true,
			conditionReason:   v1.ListenerReasonOverlappingHostnames,
		},
		{
			name: "overlap with nil hostnames",
			gateway: &v1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "gateway",
					Namespace: "test-ns",
				},
				Spec: v1.GatewaySpec{
					Listeners: []v1.Listener{
						{
							Name:     "listener1",
							Port:     443,
							Protocol: v1.HTTPSProtocolType,
							Hostname: nil, // nil hostname matches everything
							TLS: &v1.ListenerTLSConfig{
								Mode: helpers.GetPointer(v1.TLSModeTerminate),
								CertificateRefs: []v1.SecretObjectReference{
									{Name: "secret1"},
								},
							},
						},
						{
							Name:     "listener2",
							Port:     443,
							Protocol: v1.HTTPSProtocolType,
							Hostname: helpers.GetPointer[v1.Hostname]("app.example.com"),
							TLS: &v1.ListenerTLSConfig{
								Mode: helpers.GetPointer(v1.TLSModeTerminate),
								CertificateRefs: []v1.SecretObjectReference{
									{Name: "secret2"},
								},
							},
						},
					},
				},
			},
			expectedCondition: true,
			conditionReason:   v1.ListenerReasonOverlappingHostnames,
		},
		{
			name: "no overlap - HTTP listener excluded",
			gateway: &v1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "gateway",
					Namespace: "test-ns",
				},
				Spec: v1.GatewaySpec{
					Listeners: []v1.Listener{
						{
							Name:     "listener1",
							Port:     80,
							Protocol: v1.HTTPProtocolType,
							Hostname: helpers.GetPointer[v1.Hostname]("*.example.com"),
						},
						{
							Name:     "listener2",
							Port:     80,
							Protocol: v1.HTTPProtocolType,
							Hostname: helpers.GetPointer[v1.Hostname]("app.example.com"),
						},
					},
				},
			},
			expectedCondition: false,
		},
		{
			name: "no overlap - HTTP and HTTPS listeners with same hostname and port",
			gateway: &v1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "gateway",
					Namespace: "test-ns",
				},
				Spec: v1.GatewaySpec{
					Listeners: []v1.Listener{
						{
							Name:     "listener1",
							Port:     80,
							Protocol: v1.HTTPProtocolType,
							Hostname: helpers.GetPointer[v1.Hostname]("app.example.com"),
						},
						{
							Name:     "listener2",
							Port:     80,
							Protocol: v1.HTTPSProtocolType,
							Hostname: helpers.GetPointer[v1.Hostname]("app.example.com"),
							TLS: &v1.ListenerTLSConfig{
								Mode: helpers.GetPointer(v1.TLSModeTerminate),
								CertificateRefs: []v1.SecretObjectReference{
									{Name: "secret1"},
								},
							},
						},
					},
				},
			},
			expectedCondition: false,
		},
		{
			name: "no overlap between two TLS listeners",
			gateway: &v1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "gateway",
					Namespace: "test-ns",
				},
				Spec: v1.GatewaySpec{
					Listeners: []v1.Listener{
						{
							Name:     "listener1",
							Port:     443,
							Protocol: v1.HTTPSProtocolType,
							Hostname: helpers.GetPointer[v1.Hostname]("*.example.com"),
							TLS: &v1.ListenerTLSConfig{
								Mode: helpers.GetPointer(v1.TLSModePassthrough),
							},
						},
						{
							Name:     "listener2",
							Port:     443,
							Protocol: v1.TLSProtocolType,
							Hostname: helpers.GetPointer[v1.Hostname]("example.com"),
							TLS: &v1.ListenerTLSConfig{
								Mode: helpers.GetPointer(v1.TLSModePassthrough),
							},
						},
					},
				},
			},
			expectedCondition: false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			// Create mock resolvers
			refGrantResolver := newReferenceGrantResolver(nil)

			listenerFactory := newListenerConfiguratorFactory(
				test.gateway,
				&resolverfakes.ResolverMock{
					ResolveFunc: func(resolver.ResourceType, types.NamespacedName, ...resolver.ResolveOption) error {
						return nil
					},
				},
				refGrantResolver,
				protectedPorts,
				true,
			)
			// Build listeners
			listeners := buildListeners(
				&Gateway{
					Source:          test.gateway,
					ListenerFactory: listenerFactory,
				},
				test.gateway.Spec.Listeners,
				types.NamespacedName{Namespace: test.gateway.Namespace, Name: test.gateway.Name},
				types.NamespacedName{},
			)

			if test.expectedCondition {
				// Check that the expected listeners have the OverlappingTLSConfig condition
				listenersWithCondition := 0
				for _, listener := range listeners {
					found := false
					for _, cond := range listener.Conditions {
						if cond.Type == string(v1.ListenerConditionOverlappingTLSConfig) {
							g.Expect(cond.Status).To(Equal(metav1.ConditionTrue))
							g.Expect(cond.Reason).To(Equal(string(test.conditionReason)))
							found = true
							break
						}
					}
					if found {
						listenersWithCondition++
					}
				}
				// At least 2 listeners should have the condition when there's overlap
				g.Expect(listenersWithCondition).To(
					BeNumerically(">=", 2),
					"at least 2 listeners should have OverlappingTLSConfig condition",
				)
			} else {
				// No listener should have the OverlappingTLSConfig condition
				for i, listener := range listeners {
					for _, cond := range listener.Conditions {
						g.Expect(cond.Type).ToNot(Equal(string(v1.ListenerConditionOverlappingTLSConfig)),
							"listener %d should not have OverlappingTLSConfig condition", i)
					}
				}
			}
		})
	}
}

func TestMatchesWildcard(t *testing.T) {
	t.Parallel()
	tests := []struct {
		hostname    string
		wildcard    string
		expectMatch bool
	}{
		// Basic wildcard matching
		{
			hostname:    "www.example.com",
			wildcard:    "*.example.com",
			expectMatch: true,
		},
		// Apex domain should NOT match wildcard
		{
			hostname:    "example.com",
			wildcard:    "*.example.com",
			expectMatch: false,
		},
		// Multi-level subdomains should match
		{
			hostname:    "foo.bar.example.com",
			wildcard:    "*.example.com",
			expectMatch: true,
		},
		// Different domains should NOT match
		{
			hostname:    "www.other.com",
			wildcard:    "*.example.com",
			expectMatch: false,
		},
		// Nested wildcard matching
		{
			hostname:    "api.prod.example.com",
			wildcard:    "*.prod.example.com",
			expectMatch: true,
		},
		// Both wildcards - should match if they overlap
		{
			hostname:    "*.api.example.com",
			wildcard:    "*.example.com",
			expectMatch: true,
		},
		{
			hostname:    "*.example.com",
			wildcard:    "*.example.com",
			expectMatch: true,
		},
		// reverse order
		{
			hostname:    "*.example.com",
			wildcard:    "www.example.com",
			expectMatch: true,
		},
	}

	for _, test := range tests {
		t.Run(fmt.Sprintf("hostname: %s, wildcard: %s", test.hostname, test.wildcard), func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			g.Expect(matchesWildcard(test.hostname, test.wildcard)).To(Equal(test.expectMatch))
		})
	}
}

func TestCreateFrontendTLSCaCertReferenceResolver(t *testing.T) {
	t.Parallel()
	gwNamespace := "default"
	listenerName := v1.SectionName("https")
	listenerPort := v1.PortNumber(443)
	caCertName := "ca-cert"

	tests := []struct {
		listener               *Listener
		gateway                *Gateway
		name                   string
		expectedValidationMode v1.FrontendValidationModeType
		expectedCACertRefNames []string
		expectedGatewayCondLen int
		expectedCACertRefs     bool
		expectedListenerValid  bool
	}{
		{
			name: "Gateway with no TLS spec",
			listener: &Listener{
				Source: v1.Listener{
					Name: listenerName,
					Port: listenerPort,
					TLS: &v1.ListenerTLSConfig{
						Mode: helpers.GetPointer(v1.TLSModeTerminate),
					},
				},
				Valid:      true,
				Conditions: []conditions.Condition{},
			},
			gateway: &Gateway{
				Source: &v1.Gateway{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-gw",
						Namespace: gwNamespace,
					},
					Spec: v1.GatewaySpec{},
				},
				Conditions: []conditions.Condition{},
			},
			expectedCACertRefs:     false,
			expectedValidationMode: "",
			expectedGatewayCondLen: 0,
			expectedListenerValid:  true,
		},
		{
			name: "Gateway with TLS and no Frontend",
			listener: &Listener{
				Source: v1.Listener{
					Name: listenerName,
					Port: listenerPort,
					TLS: &v1.ListenerTLSConfig{
						Mode: helpers.GetPointer(v1.TLSModeTerminate),
					},
				},
				Valid:      true,
				Conditions: []conditions.Condition{},
			},
			gateway: &Gateway{
				Source: &v1.Gateway{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-gw",
						Namespace: gwNamespace,
					},
					Spec: v1.GatewaySpec{
						TLS: &v1.GatewayTLSConfig{},
					},
				},
				Conditions: []conditions.Condition{},
			},
			expectedCACertRefs:     false,
			expectedValidationMode: "",
			expectedGatewayCondLen: 0,
			expectedListenerValid:  true,
		},
		{
			name: "Listener with no TLS",
			listener: &Listener{
				Source: v1.Listener{
					Name: listenerName,
					Port: listenerPort,
				},
				Valid:      true,
				Conditions: []conditions.Condition{},
			},
			gateway: &Gateway{
				Source: &v1.Gateway{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-gw",
						Namespace: gwNamespace,
					},
					Spec: v1.GatewaySpec{
						TLS: &v1.GatewayTLSConfig{
							Frontend: &v1.FrontendTLSConfig{
								Default: v1.TLSConfig{
									Validation: &v1.FrontendTLSValidation{
										Mode: v1.AllowValidOnly,
										CACertificateRefs: []v1.ObjectReference{
											{
												Name: v1.ObjectName(caCertName),
												Kind: v1.Kind("Secret"),
											},
										},
									},
								},
							},
						},
					},
				},
				Conditions: []conditions.Condition{},
			},
			expectedCACertRefs:     false,
			expectedValidationMode: "",
			expectedGatewayCondLen: 0,
			expectedListenerValid:  true,
		},
		{
			name: "Listener TLS mode Passthrough",
			listener: &Listener{
				Source: v1.Listener{
					Name: listenerName,
					Port: listenerPort,
					TLS: &v1.ListenerTLSConfig{
						Mode: helpers.GetPointer(v1.TLSModePassthrough),
					},
				},
				Valid:      true,
				Conditions: []conditions.Condition{},
			},
			gateway: &Gateway{
				Source: &v1.Gateway{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-gw",
						Namespace: gwNamespace,
					},
					Spec: v1.GatewaySpec{
						TLS: &v1.GatewayTLSConfig{
							Frontend: &v1.FrontendTLSConfig{
								Default: v1.TLSConfig{
									Validation: &v1.FrontendTLSValidation{
										Mode: v1.AllowValidOnly,
										CACertificateRefs: []v1.ObjectReference{
											{
												Name: v1.ObjectName(caCertName),
												Kind: v1.Kind("Secret"),
											},
										},
									},
								},
							},
						},
					},
				},
				Conditions: []conditions.Condition{},
			},
			expectedCACertRefs:     false,
			expectedValidationMode: "",
			expectedGatewayCondLen: 0,
			expectedListenerValid:  true,
		},
		{
			name: "TLS Terminate listener with default FrontendTLS",
			listener: &Listener{
				Source: v1.Listener{
					Name: v1.SectionName("tls-terminate"),
					Port: v1.PortNumber(8443),
					TLS: &v1.ListenerTLSConfig{
						Mode: helpers.GetPointer(v1.TLSModeTerminate),
					},
				},
				Valid:      true,
				Conditions: []conditions.Condition{},
			},
			gateway: &Gateway{
				Source: &v1.Gateway{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-gw",
						Namespace: gwNamespace,
					},
					Spec: v1.GatewaySpec{
						TLS: &v1.GatewayTLSConfig{
							Frontend: &v1.FrontendTLSConfig{
								Default: v1.TLSConfig{
									Validation: &v1.FrontendTLSValidation{
										Mode: v1.AllowValidOnly,
										CACertificateRefs: []v1.ObjectReference{
											{
												Name: v1.ObjectName(caCertName),
												Kind: v1.Kind("Secret"),
											},
										},
									},
								},
							},
						},
					},
				},
				Conditions: []conditions.Condition{},
			},
			expectedCACertRefs:     true,
			expectedCACertRefNames: []string{caCertName},
			expectedValidationMode: v1.AllowValidOnly,
			expectedGatewayCondLen: 0,
			expectedListenerValid:  true,
		},
		{
			name: "TLS Terminate listener with per-port FrontendTLS",
			listener: &Listener{
				Source: v1.Listener{
					Name: v1.SectionName("tls-terminate"),
					Port: v1.PortNumber(8443),
					TLS: &v1.ListenerTLSConfig{
						Mode: helpers.GetPointer(v1.TLSModeTerminate),
					},
				},
				Valid:      true,
				Conditions: []conditions.Condition{},
			},
			gateway: &Gateway{
				Source: &v1.Gateway{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-gw",
						Namespace: gwNamespace,
					},
					Spec: v1.GatewaySpec{
						TLS: &v1.GatewayTLSConfig{
							Frontend: &v1.FrontendTLSConfig{
								PerPort: []v1.TLSPortConfig{
									{
										Port: v1.PortNumber(8443),
										TLS: v1.TLSConfig{
											Validation: &v1.FrontendTLSValidation{
												Mode: v1.AllowValidOnly,
												CACertificateRefs: []v1.ObjectReference{
													{
														Name: v1.ObjectName(caCertName),
														Kind: v1.Kind("Secret"),
													},
												},
											},
										},
									},
								},
								Default: v1.TLSConfig{
									Validation: &v1.FrontendTLSValidation{
										Mode: v1.AllowInsecureFallback,
									},
								},
							},
						},
					},
				},
				Conditions: []conditions.Condition{},
			},
			expectedCACertRefs:     true,
			expectedCACertRefNames: []string{caCertName},
			expectedValidationMode: v1.AllowValidOnly,
			expectedGatewayCondLen: 0,
			expectedListenerValid:  true,
		},
		{
			name: "TLS Passthrough listener skips FrontendTLS",
			listener: &Listener{
				Source: v1.Listener{
					Name: v1.SectionName("tls-passthrough"),
					Port: v1.PortNumber(8443),
					TLS: &v1.ListenerTLSConfig{
						Mode: helpers.GetPointer(v1.TLSModePassthrough),
					},
				},
				Valid:      true,
				Conditions: []conditions.Condition{},
			},
			gateway: &Gateway{
				Source: &v1.Gateway{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-gw",
						Namespace: gwNamespace,
					},
					Spec: v1.GatewaySpec{
						TLS: &v1.GatewayTLSConfig{
							Frontend: &v1.FrontendTLSConfig{
								Default: v1.TLSConfig{
									Validation: &v1.FrontendTLSValidation{
										Mode: v1.AllowValidOnly,
										CACertificateRefs: []v1.ObjectReference{
											{
												Name: v1.ObjectName(caCertName),
												Kind: v1.Kind("Secret"),
											},
										},
									},
								},
							},
						},
					},
				},
				Conditions: []conditions.Condition{},
			},
			expectedCACertRefs:     false,
			expectedValidationMode: "",
			expectedGatewayCondLen: 0,
			expectedListenerValid:  true,
		},
		{
			name: "TLS Terminate listener with AllowInsecureFallback sets gateway condition",
			listener: &Listener{
				Source: v1.Listener{
					Name: v1.SectionName("tls-terminate"),
					Port: v1.PortNumber(8443),
					TLS: &v1.ListenerTLSConfig{
						Mode: helpers.GetPointer(v1.TLSModeTerminate),
					},
				},
				Valid:      true,
				Conditions: []conditions.Condition{},
			},
			gateway: &Gateway{
				Source: &v1.Gateway{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-gw",
						Namespace: gwNamespace,
					},
					Spec: v1.GatewaySpec{
						TLS: &v1.GatewayTLSConfig{
							Frontend: &v1.FrontendTLSConfig{
								Default: v1.TLSConfig{
									Validation: &v1.FrontendTLSValidation{
										Mode: v1.AllowInsecureFallback,
										CACertificateRefs: []v1.ObjectReference{
											{
												Name: v1.ObjectName(caCertName),
												Kind: v1.Kind("Secret"),
											},
										},
									},
								},
							},
						},
					},
				},
				Conditions: []conditions.Condition{},
			},
			expectedCACertRefs:     true,
			expectedCACertRefNames: []string{caCertName},
			expectedValidationMode: v1.AllowInsecureFallback,
			expectedGatewayCondLen: 1,
			expectedListenerValid:  true,
		},
		{
			name: "Per-port configuration where port matches",
			listener: &Listener{
				Source: v1.Listener{
					Name: listenerName,
					Port: listenerPort,
					TLS: &v1.ListenerTLSConfig{
						Mode: helpers.GetPointer(v1.TLSModeTerminate),
					},
				},
				Valid:      true,
				Conditions: []conditions.Condition{},
			},
			gateway: &Gateway{
				Source: &v1.Gateway{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-gw",
						Namespace: gwNamespace,
					},
					Spec: v1.GatewaySpec{
						TLS: &v1.GatewayTLSConfig{
							Frontend: &v1.FrontendTLSConfig{
								PerPort: []v1.TLSPortConfig{
									{
										Port: listenerPort,
										TLS: v1.TLSConfig{
											Validation: &v1.FrontendTLSValidation{
												Mode: v1.AllowValidOnly,
												CACertificateRefs: []v1.ObjectReference{
													{
														Name: v1.ObjectName(caCertName),
														Kind: v1.Kind("Secret"),
													},
												},
											},
										},
									},
								},
								Default: v1.TLSConfig{
									Validation: &v1.FrontendTLSValidation{
										Mode: v1.AllowInsecureFallback,
									},
								},
							},
						},
					},
				},
				Conditions: []conditions.Condition{},
			},
			expectedCACertRefs:     true,
			expectedValidationMode: v1.AllowValidOnly,
			expectedGatewayCondLen: 0,
			expectedListenerValid:  true,
		},
		{
			name: "Uses Default when Per-port port doesn't match",
			listener: &Listener{
				Source: v1.Listener{
					Name: listenerName,
					Port: v1.PortNumber(444), // Different port
					TLS: &v1.ListenerTLSConfig{
						Mode: helpers.GetPointer(v1.TLSModeTerminate),
					},
				},
				Valid:      true,
				Conditions: []conditions.Condition{},
			},
			gateway: &Gateway{
				Source: &v1.Gateway{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-gw",
						Namespace: gwNamespace,
					},
					Spec: v1.GatewaySpec{
						TLS: &v1.GatewayTLSConfig{
							Frontend: &v1.FrontendTLSConfig{
								PerPort: []v1.TLSPortConfig{
									{
										Port: listenerPort,
										TLS: v1.TLSConfig{
											Validation: &v1.FrontendTLSValidation{
												Mode: v1.AllowValidOnly,
												CACertificateRefs: []v1.ObjectReference{
													{
														Name: v1.ObjectName(caCertName),
														Kind: v1.Kind("Secret"),
													},
												},
											},
										},
									},
								},
								Default: v1.TLSConfig{
									Validation: &v1.FrontendTLSValidation{
										Mode: v1.AllowInsecureFallback,
										CACertificateRefs: []v1.ObjectReference{
											{
												Name: v1.ObjectName("default-ca-cert"),
												Kind: v1.Kind("Secret"),
											},
										},
									},
								},
							},
						},
					},
				},
				Conditions: []conditions.Condition{},
			},
			expectedCACertRefs:     true,
			expectedValidationMode: v1.AllowInsecureFallback,
			expectedGatewayCondLen: 1,
			expectedListenerValid:  true,
		},
		{
			name: "Uses Default when no Per-port config",
			listener: &Listener{
				Source: v1.Listener{
					Name: listenerName,
					Port: listenerPort,
					TLS: &v1.ListenerTLSConfig{
						Mode: helpers.GetPointer(v1.TLSModeTerminate),
					},
				},
				Valid:      true,
				Conditions: []conditions.Condition{},
			},
			gateway: &Gateway{
				Source: &v1.Gateway{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-gw",
						Namespace: gwNamespace,
					},
					Spec: v1.GatewaySpec{
						TLS: &v1.GatewayTLSConfig{
							Frontend: &v1.FrontendTLSConfig{
								Default: v1.TLSConfig{
									Validation: &v1.FrontendTLSValidation{
										Mode: v1.AllowValidOnly,
										CACertificateRefs: []v1.ObjectReference{
											{
												Name: v1.ObjectName(caCertName),
												Kind: v1.Kind("Secret"),
											},
										},
									},
								},
							},
						},
					},
				},
				Conditions: []conditions.Condition{},
			},
			expectedCACertRefs:     true,
			expectedValidationMode: v1.AllowValidOnly,
			expectedGatewayCondLen: 0,
			expectedListenerValid:  true,
		},
		{
			name: "Adds gateway condition when validation mode is AllowInsecureFallback",
			listener: &Listener{
				Source: v1.Listener{
					Name: listenerName,
					Port: listenerPort,
					TLS: &v1.ListenerTLSConfig{
						Mode: helpers.GetPointer(v1.TLSModeTerminate),
					},
				},
				Valid:      true,
				Conditions: []conditions.Condition{},
			},
			gateway: &Gateway{
				Source: &v1.Gateway{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-gw",
						Namespace: gwNamespace,
					},
					Spec: v1.GatewaySpec{
						TLS: &v1.GatewayTLSConfig{
							Frontend: &v1.FrontendTLSConfig{
								Default: v1.TLSConfig{
									Validation: &v1.FrontendTLSValidation{
										Mode: v1.AllowInsecureFallback,
										CACertificateRefs: []v1.ObjectReference{
											{
												Name: v1.ObjectName(caCertName),
												Kind: v1.Kind("Secret"),
											},
										},
									},
								},
							},
						},
					},
				},
				Conditions: []conditions.Condition{},
			},
			expectedCACertRefs:     true,
			expectedValidationMode: v1.AllowInsecureFallback,
			expectedGatewayCondLen: 1,
			expectedListenerValid:  true,
		},
		{
			name: "Uses Default when no CA cert refs in Per-port",
			listener: &Listener{
				Source: v1.Listener{
					Name: listenerName,
					Port: listenerPort,
					TLS: &v1.ListenerTLSConfig{
						Mode: helpers.GetPointer(v1.TLSModeTerminate),
					},
				},
				Valid:      true,
				Conditions: []conditions.Condition{},
			},
			gateway: &Gateway{
				Source: &v1.Gateway{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-gw",
						Namespace: gwNamespace,
					},
					Spec: v1.GatewaySpec{
						TLS: &v1.GatewayTLSConfig{
							Frontend: &v1.FrontendTLSConfig{
								PerPort: []v1.TLSPortConfig{
									{
										Port: listenerPort,
										TLS: v1.TLSConfig{
											Validation: &v1.FrontendTLSValidation{
												Mode: v1.AllowValidOnly,
											},
										},
									},
								},
								Default: v1.TLSConfig{
									Validation: &v1.FrontendTLSValidation{
										Mode: v1.AllowInsecureFallback,
										CACertificateRefs: []v1.ObjectReference{
											{
												Name: v1.ObjectName("default-ca-cert"),
												Kind: v1.Kind("Secret"),
											},
										},
									},
								},
							},
						},
					},
				},
				Conditions: []conditions.Condition{},
			},
			expectedCACertRefs:     true,
			expectedValidationMode: v1.AllowInsecureFallback,
			expectedGatewayCondLen: 1,
			expectedListenerValid:  true,
		},
		{
			name: "Uses Default when Per-port validation is nil",
			listener: &Listener{
				Source: v1.Listener{
					Name: listenerName,
					Port: listenerPort,
					TLS: &v1.ListenerTLSConfig{
						Mode: helpers.GetPointer(v1.TLSModeTerminate),
					},
				},
				Valid:      true,
				Conditions: []conditions.Condition{},
			},
			gateway: &Gateway{
				Source: &v1.Gateway{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-gw",
						Namespace: gwNamespace,
					},
					Spec: v1.GatewaySpec{
						TLS: &v1.GatewayTLSConfig{
							Frontend: &v1.FrontendTLSConfig{
								PerPort: []v1.TLSPortConfig{
									{
										Port: listenerPort,
										TLS:  v1.TLSConfig{},
									},
								},
								Default: v1.TLSConfig{
									Validation: &v1.FrontendTLSValidation{
										Mode: v1.AllowInsecureFallback,
										CACertificateRefs: []v1.ObjectReference{
											{
												Name: v1.ObjectName("default-ca-cert"),
												Kind: v1.Kind("Secret"),
											},
										},
									},
								},
							},
						},
					},
				},
				Conditions: []conditions.Condition{},
			},
			expectedCACertRefs:     true,
			expectedValidationMode: v1.AllowInsecureFallback,
			expectedGatewayCondLen: 1,
			expectedListenerValid:  true,
		},
		{
			name: "Default and Per-port config: 443 uses Default",
			listener: &Listener{
				Source: v1.Listener{
					Name: v1.SectionName("https-443"),
					Port: v1.PortNumber(443),
					TLS: &v1.ListenerTLSConfig{
						Mode: helpers.GetPointer(v1.TLSModeTerminate),
					},
				},
				Valid:      true,
				Conditions: []conditions.Condition{},
			},
			gateway: &Gateway{
				Source: &v1.Gateway{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-gw",
						Namespace: gwNamespace,
					},
					Spec: v1.GatewaySpec{
						TLS: &v1.GatewayTLSConfig{
							Frontend: &v1.FrontendTLSConfig{
								Default: v1.TLSConfig{
									Validation: &v1.FrontendTLSValidation{
										Mode: v1.AllowValidOnly,
										CACertificateRefs: []v1.ObjectReference{
											{
												Name: v1.ObjectName("default-ca-cert"),
												Kind: v1.Kind("Secret"),
											},
										},
									},
								},
								PerPort: []v1.TLSPortConfig{
									{
										Port: v1.PortNumber(8443),
										TLS: v1.TLSConfig{
											Validation: &v1.FrontendTLSValidation{
												Mode: v1.AllowInsecureFallback,
												CACertificateRefs: []v1.ObjectReference{
													{
														Name: v1.ObjectName("8443-secret-ca"),
														Kind: v1.Kind("Secret"),
													},
													{
														Name: v1.ObjectName("8443-configmap-ca"),
														Kind: v1.Kind("ConfigMap"),
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
				Conditions: []conditions.Condition{},
			},
			expectedCACertRefs:     true,
			expectedCACertRefNames: []string{"default-ca-cert"},
			expectedValidationMode: v1.AllowValidOnly,
			expectedGatewayCondLen: 0,
			expectedListenerValid:  true,
		},
		{
			name: "Uses Default and Per-port config",
			listener: &Listener{
				Source: v1.Listener{
					Name: v1.SectionName("https-8443"),
					Port: v1.PortNumber(8443),
					TLS: &v1.ListenerTLSConfig{
						Mode: helpers.GetPointer(v1.TLSModeTerminate),
					},
				},
				Valid:      true,
				Conditions: []conditions.Condition{},
			},
			gateway: &Gateway{
				Source: &v1.Gateway{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-gw",
						Namespace: gwNamespace,
					},
					Spec: v1.GatewaySpec{
						TLS: &v1.GatewayTLSConfig{
							Frontend: &v1.FrontendTLSConfig{
								Default: v1.TLSConfig{
									Validation: &v1.FrontendTLSValidation{
										Mode: v1.AllowValidOnly,
										CACertificateRefs: []v1.ObjectReference{
											{
												Name: v1.ObjectName("default-ca-cert"),
												Kind: v1.Kind("Secret"),
											},
										},
									},
								},
								PerPort: []v1.TLSPortConfig{
									{
										Port: v1.PortNumber(8443),
										TLS: v1.TLSConfig{
											Validation: &v1.FrontendTLSValidation{
												Mode: v1.AllowInsecureFallback,
												CACertificateRefs: []v1.ObjectReference{
													{
														Name: v1.ObjectName("8443-secret-ca"),
														Kind: v1.Kind("Secret"),
													},
													{
														Name: v1.ObjectName("8443-configmap-ca"),
														Kind: v1.Kind("ConfigMap"),
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
				Conditions: []conditions.Condition{},
			},
			expectedCACertRefs:     true,
			expectedCACertRefNames: []string{"8443-secret-ca", "8443-configmap-ca"},
			expectedValidationMode: v1.AllowInsecureFallback,
			expectedGatewayCondLen: 1,
			expectedListenerValid:  true,
		},
		{
			name: "Listener TLS mode is nil (no mode specified - should default to Terminate behavior)",
			listener: &Listener{
				Source: v1.Listener{
					Name: listenerName,
					Port: listenerPort,
					TLS:  &v1.ListenerTLSConfig{}, // No Mode specified.
				},
				Valid:      true,
				Conditions: []conditions.Condition{},
			},
			gateway: &Gateway{
				Source: &v1.Gateway{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-gw",
						Namespace: gwNamespace,
					},
					Spec: v1.GatewaySpec{
						TLS: &v1.GatewayTLSConfig{
							Frontend: &v1.FrontendTLSConfig{
								Default: v1.TLSConfig{
									Validation: &v1.FrontendTLSValidation{
										Mode: v1.AllowValidOnly,
										CACertificateRefs: []v1.ObjectReference{
											{
												Name: v1.ObjectName(caCertName),
												Kind: v1.Kind("Secret"),
											},
										},
									},
								},
							},
						},
					},
				},
				Conditions: []conditions.Condition{},
			},
			expectedCACertRefs:     true,
			expectedValidationMode: v1.AllowValidOnly,
			expectedGatewayCondLen: 0,
			expectedListenerValid:  true,
		},
		{
			name: "Default validation is nil and Per-port validation is nil",
			listener: &Listener{
				Source: v1.Listener{
					Name: listenerName,
					Port: listenerPort,
					TLS: &v1.ListenerTLSConfig{
						Mode: helpers.GetPointer(v1.TLSModeTerminate),
					},
				},
				Valid:      true,
				Conditions: []conditions.Condition{},
			},
			gateway: &Gateway{
				Source: &v1.Gateway{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-gw",
						Namespace: gwNamespace,
					},
					Spec: v1.GatewaySpec{
						TLS: &v1.GatewayTLSConfig{
							Frontend: &v1.FrontendTLSConfig{
								Default: v1.TLSConfig{},       // No Validation specified
								PerPort: []v1.TLSPortConfig{}, // No Per-port configs
							},
						},
					},
				},
				Conditions: []conditions.Condition{},
			},
			expectedCACertRefs:     false,
			expectedValidationMode: "",
			expectedGatewayCondLen: 0,
			expectedListenerValid:  true,
		},
		{
			name: "Multiple Per-port configs",
			listener: &Listener{
				Source: v1.Listener{
					Name: listenerName,
					Port: v1.PortNumber(8443),
					TLS: &v1.ListenerTLSConfig{
						Mode: helpers.GetPointer(v1.TLSModeTerminate),
					},
				},
				Valid:      true,
				Conditions: []conditions.Condition{},
			},
			gateway: &Gateway{
				Source: &v1.Gateway{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "test-gw",
						Namespace: gwNamespace,
					},
					Spec: v1.GatewaySpec{
						TLS: &v1.GatewayTLSConfig{
							Frontend: &v1.FrontendTLSConfig{
								PerPort: []v1.TLSPortConfig{
									{
										Port: v1.PortNumber(443),
										TLS: v1.TLSConfig{
											Validation: &v1.FrontendTLSValidation{
												Mode: v1.AllowValidOnly,
											},
										},
									},
									{
										Port: v1.PortNumber(8443),
										TLS: v1.TLSConfig{
											Validation: &v1.FrontendTLSValidation{
												Mode: v1.AllowInsecureFallback,
												CACertificateRefs: []v1.ObjectReference{
													{
														Name: v1.ObjectName("8443-ca-cert"),
														Kind: v1.Kind("Secret"),
													},
												},
											},
										},
									},
								},
								Default: v1.TLSConfig{
									Validation: nil,
								},
							},
						},
					},
				},
				Conditions: []conditions.Condition{},
			},
			expectedCACertRefs:     true,
			expectedValidationMode: v1.AllowInsecureFallback,
			expectedGatewayCondLen: 1,
			expectedListenerValid:  true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			fakeResolver := &resolverfakes.ResolverMock{
				ResolveFunc: func(resolver.ResourceType, types.NamespacedName, ...resolver.ResolveOption) error {
					return nil
				},
			}
			refGrantResolver := &referenceGrantResolver{}

			resolverFunc := createFrontendTLSCaCertReferenceResolver(fakeResolver, refGrantResolver, true)
			resolverFunc(test.listener, test.gateway)

			if test.expectedCACertRefs {
				g.Expect(test.listener.CACertificateRefs).ToNot(BeEmpty())
			} else {
				g.Expect(test.listener.CACertificateRefs).To(BeNil())
			}

			if len(test.expectedCACertRefNames) > 0 {
				g.Expect(test.listener.CACertificateRefs).To(HaveLen(len(test.expectedCACertRefNames)))
				actualRefNames := make([]string, 0, len(test.listener.CACertificateRefs))
				for _, ref := range test.listener.CACertificateRefs {
					actualRefNames = append(actualRefNames, string(ref.Name))
				}
				g.Expect(actualRefNames).To(Equal(test.expectedCACertRefNames))
			}

			g.Expect(test.listener.ValidationMode).To(Equal(test.expectedValidationMode))
			g.Expect(test.gateway.Conditions).To(HaveLen(test.expectedGatewayCondLen))
			g.Expect(test.listener.Valid).To(Equal(test.expectedListenerValid))
		})
	}
}

func TestCreateFrontendTLSCaCertReferenceResolverConditions(t *testing.T) {
	t.Parallel()

	namespace := func(ns string) *v1.Namespace {
		n := v1.Namespace(ns)
		return &n
	}

	secretRef := func(name string, ns *v1.Namespace) v1.ObjectReference {
		return v1.ObjectReference{
			Name:      v1.ObjectName(name),
			Kind:      v1.Kind(kinds.Secret),
			Namespace: ns,
		}
	}

	configMapRef := func(name string, ns *v1.Namespace) v1.ObjectReference {
		return v1.ObjectReference{
			Name:      v1.ObjectName(name),
			Kind:      v1.Kind(kinds.ConfigMap),
			Namespace: ns,
		}
	}

	invalidKindRef := func(name string) v1.ObjectReference {
		return v1.ObjectReference{
			Name: v1.ObjectName(name),
			Kind: v1.Kind("Service"),
		}
	}

	clusterTrustBundleRef := func(name string, group v1.Group) v1.ObjectReference {
		return v1.ObjectReference{
			Name:  v1.ObjectName(name),
			Kind:  v1.Kind(kinds.ClusterTrustBundle),
			Group: group,
		}
	}

	defaultValidation := func(refs ...v1.ObjectReference) v1.FrontendTLSConfig {
		return v1.FrontendTLSConfig{
			Default: v1.TLSConfig{
				Validation: &v1.FrontendTLSValidation{
					Mode:              v1.AllowValidOnly,
					CACertificateRefs: refs,
				},
			},
		}
	}

	tests := []struct {
		resolveErrByNN          map[string]error
		name                    string
		frontendTLS             v1.FrontendTLSConfig
		expectedCACertRefs      []v1.ObjectReference
		expectedListenerReasons []string
		expectedGatewayReasons  []string
		listenerPort            v1.PortNumber
		expectedListenerValid   bool
	}{
		{
			name:         "Default Secret valid",
			listenerPort: v1.PortNumber(443),
			frontendTLS: v1.FrontendTLSConfig{
				Default: v1.TLSConfig{
					Validation: &v1.FrontendTLSValidation{
						Mode:              v1.AllowValidOnly,
						CACertificateRefs: []v1.ObjectReference{secretRef("default-secret", namespace("default"))},
					},
				},
			},
			expectedCACertRefs:    []v1.ObjectReference{secretRef("default-secret", namespace("default"))},
			expectedListenerValid: true,
		},
		{
			name:         "Per-port Secret valid",
			listenerPort: v1.PortNumber(443),
			frontendTLS: v1.FrontendTLSConfig{
				PerPort: []v1.TLSPortConfig{
					{
						Port: v1.PortNumber(443),
						TLS: v1.TLSConfig{
							Validation: &v1.FrontendTLSValidation{
								Mode:              v1.AllowValidOnly,
								CACertificateRefs: []v1.ObjectReference{secretRef("per-port-secret", namespace("default"))},
							},
						},
					},
				},
			},
			expectedListenerValid: true,
		},
		{
			name:         "Default Secret with AllowInsecureFallback",
			listenerPort: v1.PortNumber(443),
			frontendTLS: v1.FrontendTLSConfig{
				Default: v1.TLSConfig{
					Validation: &v1.FrontendTLSValidation{
						Mode:              v1.AllowInsecureFallback,
						CACertificateRefs: []v1.ObjectReference{secretRef("default-secret", namespace("default"))},
					},
				},
			},
			expectedGatewayReasons: []string{string(v1.GatewayReasonConfigurationChanged)},
			expectedListenerValid:  true,
		},
		{
			name:         "Per-port ConfigMap with AllowInsecureFallback",
			listenerPort: v1.PortNumber(8443),
			frontendTLS: v1.FrontendTLSConfig{
				Default: v1.TLSConfig{
					Validation: &v1.FrontendTLSValidation{
						Mode:              v1.AllowValidOnly,
						CACertificateRefs: []v1.ObjectReference{secretRef("default-secret", namespace("default"))},
					},
				},
				PerPort: []v1.TLSPortConfig{
					{
						Port: v1.PortNumber(8443),
						TLS: v1.TLSConfig{
							Validation: &v1.FrontendTLSValidation{
								Mode:              v1.AllowInsecureFallback,
								CACertificateRefs: []v1.ObjectReference{configMapRef("per-port-cm", namespace("default"))},
							},
						},
					},
				},
			},
			expectedGatewayReasons: []string{string(v1.GatewayReasonConfigurationChanged)},
			expectedListenerValid:  true,
		},
		{
			name:         "Default ClusterTrustBundle valid without ReferenceGrant",
			listenerPort: v1.PortNumber(443),
			frontendTLS:  defaultValidation(clusterTrustBundleRef("corp-root", certificatesv1.GroupName)),
			expectedCACertRefs: []v1.ObjectReference{
				clusterTrustBundleRef("corp-root", certificatesv1.GroupName),
			},
			expectedListenerValid: true,
		},
		{
			name:         "Default ClusterTrustBundle when API is not available",
			listenerPort: v1.PortNumber(443),
			frontendTLS:  defaultValidation(clusterTrustBundleRef("corp-root", certificatesv1.GroupName)),
			resolveErrByNN: map[string]error{
				"/corp-root": fmt.Errorf("ClusterTrustBundle corp-root: %w", resolver.ErrUnsupportedKind),
			},
			expectedListenerReasons: []string{
				string(v1.ListenerReasonInvalidCACertificateKind),
				string(v1.ListenerReasonNoValidCACertificate),
			},
			expectedListenerValid: false,
		},
		{
			name:         "Default ClusterTrustBundle does not exist",
			listenerPort: v1.PortNumber(443),
			frontendTLS:  defaultValidation(clusterTrustBundleRef("missing", certificatesv1.GroupName)),
			resolveErrByNN: map[string]error{
				"/missing": errors.New("ClusterTrustBundle missing does not exist"),
			},
			expectedListenerReasons: []string{
				string(v1.ListenerReasonInvalidCACertificateRef),
				string(v1.ListenerReasonNoValidCACertificate),
			},
			expectedListenerValid: false,
		},
		{
			name:         "Default ClusterTrustBundle with namespace is rejected",
			listenerPort: v1.PortNumber(443),
			frontendTLS: defaultValidation(v1.ObjectReference{
				Name:      "corp-root",
				Kind:      v1.Kind(kinds.ClusterTrustBundle),
				Group:     certificatesv1.GroupName,
				Namespace: namespace("other-ns"),
			}),
			expectedListenerReasons: []string{
				string(v1.ListenerReasonInvalidCACertificateRef),
				string(v1.ListenerReasonNoValidCACertificate),
			},
			expectedListenerValid: false,
		},
		{
			name:         "Default ClusterTrustBundle with core group",
			listenerPort: v1.PortNumber(443),
			frontendTLS:  defaultValidation(clusterTrustBundleRef("corp-root", "")),
			expectedListenerReasons: []string{
				string(v1.ListenerReasonInvalidCACertificateKind),
				string(v1.ListenerReasonNoValidCACertificate),
			},
			expectedListenerValid: false,
		},
		{
			name:         "Default invalid kind",
			listenerPort: v1.PortNumber(443),
			frontendTLS: v1.FrontendTLSConfig{
				Default: v1.TLSConfig{
					Validation: &v1.FrontendTLSValidation{
						Mode:              v1.AllowValidOnly,
						CACertificateRefs: []v1.ObjectReference{invalidKindRef("bad-kind")},
					},
				},
			},
			expectedListenerReasons: []string{
				string(v1.ListenerReasonInvalidCACertificateKind),
				string(v1.ListenerReasonNoValidCACertificate),
			},
			expectedListenerValid: false,
		},
		{
			name:         "Per-port invalid kind",
			listenerPort: v1.PortNumber(443),
			frontendTLS: v1.FrontendTLSConfig{
				PerPort: []v1.TLSPortConfig{
					{
						Port: v1.PortNumber(443),
						TLS: v1.TLSConfig{
							Validation: &v1.FrontendTLSValidation{
								Mode:              v1.AllowValidOnly,
								CACertificateRefs: []v1.ObjectReference{invalidKindRef("bad-kind")},
							},
						},
					},
				},
			},
			expectedListenerReasons: []string{
				string(v1.ListenerReasonInvalidCACertificateKind),
				string(v1.ListenerReasonNoValidCACertificate),
			},
			expectedListenerValid: false,
		},
		{
			name:         "Default Secret without ca.crt key",
			listenerPort: v1.PortNumber(443),
			frontendTLS: v1.FrontendTLSConfig{
				Default: v1.TLSConfig{
					Validation: &v1.FrontendTLSValidation{
						Mode:              v1.AllowValidOnly,
						CACertificateRefs: []v1.ObjectReference{secretRef("default-secret-no-ca", nil)},
					},
				},
			},
			resolveErrByNN: map[string]error{"default/default-secret-no-ca": errors.New("missing key ca.crt")},
			expectedListenerReasons: []string{
				string(v1.ListenerReasonInvalidCACertificateRef),
				string(v1.ListenerReasonNoValidCACertificate),
			},
			expectedListenerValid: false,
		},
		{
			name:         "Per-port Secret without ca.crt key",
			listenerPort: v1.PortNumber(443),
			frontendTLS: v1.FrontendTLSConfig{
				PerPort: []v1.TLSPortConfig{
					{
						Port: v1.PortNumber(443),
						TLS: v1.TLSConfig{
							Validation: &v1.FrontendTLSValidation{
								Mode:              v1.AllowValidOnly,
								CACertificateRefs: []v1.ObjectReference{secretRef("per-port-secret-no-ca", nil)},
							},
						},
					},
				},
			},
			resolveErrByNN: map[string]error{"default/per-port-secret-no-ca": errors.New("missing key ca.crt")},
			expectedListenerReasons: []string{
				string(v1.ListenerReasonInvalidCACertificateRef),
				string(v1.ListenerReasonNoValidCACertificate),
			},
			expectedListenerValid: false,
		},
		{
			name:         "Default Secret without ca.crt key with Per-port valid resource",
			listenerPort: v1.PortNumber(8443),
			frontendTLS: v1.FrontendTLSConfig{
				Default: v1.TLSConfig{
					Validation: &v1.FrontendTLSValidation{
						Mode:              v1.AllowValidOnly,
						CACertificateRefs: []v1.ObjectReference{secretRef("default-secret-no-ca", nil)},
					},
				},
				PerPort: []v1.TLSPortConfig{
					{
						Port: v1.PortNumber(8443),
						TLS: v1.TLSConfig{
							Validation: &v1.FrontendTLSValidation{
								Mode:              v1.AllowValidOnly,
								CACertificateRefs: []v1.ObjectReference{secretRef("per-port-valid-secret", nil)},
							},
						},
					},
				},
			},
			resolveErrByNN:          map[string]error{"default/default-secret-no-ca": errors.New("missing key ca.crt")},
			expectedListenerReasons: nil,
			expectedListenerValid:   true,
		},
		{
			name:         "Per-port Secret without ca.crt key with Default valid resource",
			listenerPort: v1.PortNumber(8443),
			frontendTLS: v1.FrontendTLSConfig{
				Default: v1.TLSConfig{
					Validation: &v1.FrontendTLSValidation{
						Mode:              v1.AllowValidOnly,
						CACertificateRefs: []v1.ObjectReference{secretRef("default-valid-secret", nil)},
					},
				},
				PerPort: []v1.TLSPortConfig{
					{
						Port: v1.PortNumber(8443),
						TLS: v1.TLSConfig{
							Validation: &v1.FrontendTLSValidation{
								Mode:              v1.AllowValidOnly,
								CACertificateRefs: []v1.ObjectReference{secretRef("per-port-secret-no-ca", nil)},
							},
						},
					},
				},
			},
			resolveErrByNN: map[string]error{"default/per-port-secret-no-ca": errors.New("missing key ca.crt")},
			expectedListenerReasons: []string{
				string(v1.ListenerReasonInvalidCACertificateRef),
				string(v1.ListenerReasonNoValidCACertificate),
			},
			expectedListenerValid: false,
		},
		{
			name:         "Default ConfigMap without ca.crt key",
			listenerPort: v1.PortNumber(443),
			frontendTLS: v1.FrontendTLSConfig{
				Default: v1.TLSConfig{
					Validation: &v1.FrontendTLSValidation{
						Mode:              v1.AllowValidOnly,
						CACertificateRefs: []v1.ObjectReference{configMapRef("default-cm-no-ca", nil)},
					},
				},
			},
			resolveErrByNN: map[string]error{"default/default-cm-no-ca": errors.New("missing key ca.crt")},
			expectedListenerReasons: []string{
				string(v1.ListenerReasonInvalidCACertificateRef),
				string(v1.ListenerReasonNoValidCACertificate),
			},
			expectedListenerValid: false,
		},
		{
			name:         "Per-port ConfigMap without ca.crt key",
			listenerPort: v1.PortNumber(443),
			frontendTLS: v1.FrontendTLSConfig{
				PerPort: []v1.TLSPortConfig{
					{
						Port: v1.PortNumber(443),
						TLS: v1.TLSConfig{
							Validation: &v1.FrontendTLSValidation{
								Mode:              v1.AllowValidOnly,
								CACertificateRefs: []v1.ObjectReference{configMapRef("per-port-cm-no-ca", nil)},
							},
						},
					},
				},
			},
			resolveErrByNN: map[string]error{"default/per-port-cm-no-ca": errors.New("missing key ca.crt")},
			expectedListenerReasons: []string{
				string(v1.ListenerReasonInvalidCACertificateRef),
				string(v1.ListenerReasonNoValidCACertificate),
			},
			expectedListenerValid: false,
		},
		{
			name:         "Default ConfigMap without ca.crt key with Per-port valid resource",
			listenerPort: v1.PortNumber(8443),
			frontendTLS: v1.FrontendTLSConfig{
				Default: v1.TLSConfig{
					Validation: &v1.FrontendTLSValidation{
						Mode:              v1.AllowValidOnly,
						CACertificateRefs: []v1.ObjectReference{configMapRef("default-cm-no-ca", nil)},
					},
				},
				PerPort: []v1.TLSPortConfig{
					{
						Port: v1.PortNumber(8443),
						TLS: v1.TLSConfig{
							Validation: &v1.FrontendTLSValidation{
								Mode:              v1.AllowValidOnly,
								CACertificateRefs: []v1.ObjectReference{secretRef("per-port-valid-secret", nil)},
							},
						},
					},
				},
			},
			resolveErrByNN:          map[string]error{"default/default-cm-no-ca": errors.New("missing key ca.crt")},
			expectedListenerReasons: nil,
			expectedListenerValid:   true,
		},
		{
			name:         "Per-port ConfigMap without ca.crt key with Default valid resource",
			listenerPort: v1.PortNumber(8443),
			frontendTLS: v1.FrontendTLSConfig{
				Default: v1.TLSConfig{
					Validation: &v1.FrontendTLSValidation{
						Mode:              v1.AllowValidOnly,
						CACertificateRefs: []v1.ObjectReference{secretRef("default-valid-secret", nil)},
					},
				},
				PerPort: []v1.TLSPortConfig{
					{
						Port: v1.PortNumber(8443),
						TLS: v1.TLSConfig{
							Validation: &v1.FrontendTLSValidation{
								Mode:              v1.AllowValidOnly,
								CACertificateRefs: []v1.ObjectReference{configMapRef("per-port-cm-no-ca", nil)},
							},
						},
					},
				},
			},
			resolveErrByNN: map[string]error{"default/per-port-cm-no-ca": errors.New("missing key ca.crt")},
			expectedListenerReasons: []string{
				string(v1.ListenerReasonInvalidCACertificateRef),
				string(v1.ListenerReasonNoValidCACertificate),
			},
			expectedListenerValid: false,
		},
		{
			name:         "Default with valid secret. Per-port with missing Secret and valid ConfigMap",
			listenerPort: v1.PortNumber(8443),
			frontendTLS: v1.FrontendTLSConfig{
				Default: v1.TLSConfig{
					Validation: &v1.FrontendTLSValidation{
						Mode:              v1.AllowValidOnly,
						CACertificateRefs: []v1.ObjectReference{secretRef("default-secret", nil)},
					},
				},
				PerPort: []v1.TLSPortConfig{
					{
						Port: v1.PortNumber(8443),
						TLS: v1.TLSConfig{
							Validation: &v1.FrontendTLSValidation{
								Mode: v1.AllowValidOnly,
								CACertificateRefs: []v1.ObjectReference{
									secretRef("missing-secret", nil),
									configMapRef("good-cm", nil),
								},
							},
						},
					},
				},
			},
			resolveErrByNN: map[string]error{"default/missing-secret": errors.New("not found")},
			expectedListenerReasons: []string{
				string(v1.ListenerReasonInvalidCACertificateRef),
			},
			expectedListenerValid: true,
		},
		{
			name:         "Per-port precedence: valid Per-port refs ignore Default missing Secret",
			listenerPort: v1.PortNumber(8443),
			frontendTLS: v1.FrontendTLSConfig{
				Default: v1.TLSConfig{
					Validation: &v1.FrontendTLSValidation{
						Mode: v1.AllowValidOnly,
						CACertificateRefs: []v1.ObjectReference{
							secretRef("missing-secret", nil),
							configMapRef("good-cm", nil),
						},
					},
				},
				PerPort: []v1.TLSPortConfig{
					{
						Port: v1.PortNumber(8443),
						TLS: v1.TLSConfig{
							Validation: &v1.FrontendTLSValidation{
								Mode: v1.AllowValidOnly,
								CACertificateRefs: []v1.ObjectReference{
									secretRef("default-secret", nil),
								},
							},
						},
					},
				},
			},
			resolveErrByNN:          map[string]error{"default/missing-secret": errors.New("not found")},
			expectedListenerReasons: nil,
			expectedListenerValid:   true,
		},
		{
			name:         "Default cross-namespace Secret without ReferenceGrant",
			listenerPort: v1.PortNumber(443),
			frontendTLS: v1.FrontendTLSConfig{
				Default: v1.TLSConfig{
					Validation: &v1.FrontendTLSValidation{
						Mode:              v1.AllowValidOnly,
						CACertificateRefs: []v1.ObjectReference{secretRef("xns-secret", namespace("other"))},
					},
				},
			},
			expectedListenerReasons: []string{
				string(v1.ListenerReasonRefNotPermitted),
				string(v1.ListenerReasonNoValidCACertificate),
			},
			expectedGatewayReasons: []string{string(v1.GatewayReasonRefNotPermitted)},
			expectedListenerValid:  false,
		},
		{
			name:         "Per-port cross-namespace Secret without ReferenceGrant",
			listenerPort: v1.PortNumber(443),
			frontendTLS: v1.FrontendTLSConfig{
				PerPort: []v1.TLSPortConfig{
					{
						Port: v1.PortNumber(443),
						TLS: v1.TLSConfig{
							Validation: &v1.FrontendTLSValidation{
								Mode:              v1.AllowValidOnly,
								CACertificateRefs: []v1.ObjectReference{secretRef("xns-secret", namespace("other"))},
							},
						},
					},
				},
			},
			expectedListenerReasons: []string{
				string(v1.ListenerReasonRefNotPermitted),
				string(v1.ListenerReasonNoValidCACertificate),
			},
			expectedGatewayReasons: []string{string(v1.GatewayReasonRefNotPermitted)},
			expectedListenerValid:  false,
		},
		{
			name:         "Per-port precedence: valid Per-port secret ignores Default cross-namespace ConfigMap",
			listenerPort: v1.PortNumber(8443),
			frontendTLS: v1.FrontendTLSConfig{
				Default: v1.TLSConfig{
					Validation: &v1.FrontendTLSValidation{
						Mode: v1.AllowValidOnly,
						CACertificateRefs: []v1.ObjectReference{
							secretRef("local-secret", nil),
							configMapRef("xns-cm", namespace("other")),
						},
					},
				},
				PerPort: []v1.TLSPortConfig{
					{
						Port: v1.PortNumber(8443),
						TLS: v1.TLSConfig{
							Validation: &v1.FrontendTLSValidation{
								Mode: v1.AllowValidOnly,
								CACertificateRefs: []v1.ObjectReference{
									secretRef("default-secret", nil),
								},
							},
						},
					},
				},
			},
			expectedListenerReasons: nil,
			expectedListenerValid:   true,
		},
		{
			name:         "Per-port Secret in same ns + cross-namespace ConfigMap without ReferenceGrant",
			listenerPort: v1.PortNumber(8443),
			frontendTLS: v1.FrontendTLSConfig{
				Default: v1.TLSConfig{
					Validation: &v1.FrontendTLSValidation{
						Mode:              v1.AllowValidOnly,
						CACertificateRefs: []v1.ObjectReference{secretRef("default-secret", nil)},
					},
				},
				PerPort: []v1.TLSPortConfig{
					{
						Port: v1.PortNumber(8443),
						TLS: v1.TLSConfig{
							Validation: &v1.FrontendTLSValidation{
								Mode: v1.AllowValidOnly,
								CACertificateRefs: []v1.ObjectReference{
									secretRef("local-secret", nil),
									configMapRef("xns-cm", namespace("other")),
								},
							},
						},
					},
				},
			},
			expectedCACertRefs:      []v1.ObjectReference{secretRef("local-secret", nil)},
			expectedListenerReasons: []string{string(v1.ListenerReasonRefNotPermitted)},
			expectedGatewayReasons:  []string{string(v1.GatewayReasonRefNotPermitted)},
			expectedListenerValid:   true,
		},
		{
			name:         "Denied cross-namespace ref excluded even when resolvable elsewhere",
			listenerPort: v1.PortNumber(443),
			frontendTLS: v1.FrontendTLSConfig{
				Default: v1.TLSConfig{
					Validation: &v1.FrontendTLSValidation{
						Mode: v1.AllowValidOnly,
						CACertificateRefs: []v1.ObjectReference{
							secretRef("local-ca", nil),
							secretRef("shared-ca", namespace("other")),
						},
					},
				},
			},
			// shared-ca is resolvable (no resolve error) but denied by ReferenceGrant.
			// It must NOT appear in CACertificateRefs — only local-ca should.
			expectedCACertRefs:      []v1.ObjectReference{secretRef("local-ca", nil)},
			expectedListenerReasons: []string{string(v1.ListenerReasonRefNotPermitted)},
			expectedGatewayReasons:  []string{string(v1.GatewayReasonRefNotPermitted)},
			expectedListenerValid:   true,
		},
		{
			name:         "Default invalid kind with per-port valid",
			listenerPort: v1.PortNumber(8443),
			frontendTLS: v1.FrontendTLSConfig{
				Default: v1.TLSConfig{
					Validation: &v1.FrontendTLSValidation{
						Mode:              v1.AllowValidOnly,
						CACertificateRefs: []v1.ObjectReference{secretRef("default-secret", nil)},
					},
				},
				PerPort: []v1.TLSPortConfig{
					{
						Port: v1.PortNumber(8443),
						TLS: v1.TLSConfig{
							Validation: &v1.FrontendTLSValidation{
								Mode:              v1.AllowValidOnly,
								CACertificateRefs: []v1.ObjectReference{invalidKindRef("bad-kind")},
							},
						},
					},
				},
			},
			expectedListenerReasons: []string{
				string(v1.ListenerReasonInvalidCACertificateKind),
				string(v1.ListenerReasonNoValidCACertificate),
			},
			expectedListenerValid: false,
		},
		{
			name:         "Per-port invalid kind with Default valid",
			listenerPort: v1.PortNumber(8443),
			frontendTLS: v1.FrontendTLSConfig{
				Default: v1.TLSConfig{
					Validation: &v1.FrontendTLSValidation{
						Mode:              v1.AllowValidOnly,
						CACertificateRefs: []v1.ObjectReference{secretRef("default-secret", nil)},
					},
				},
				PerPort: []v1.TLSPortConfig{
					{
						Port: v1.PortNumber(8443),
						TLS: v1.TLSConfig{
							Validation: &v1.FrontendTLSValidation{
								Mode:              v1.AllowValidOnly,
								CACertificateRefs: []v1.ObjectReference{invalidKindRef("bad-kind")},
							},
						},
					},
				},
			},
			expectedListenerReasons: []string{
				string(v1.ListenerReasonInvalidCACertificateKind),
				string(v1.ListenerReasonNoValidCACertificate),
			},
			expectedListenerValid: false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			gw := &Gateway{
				Source: &v1.Gateway{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "gw",
						Namespace: "default",
					},
					Spec: v1.GatewaySpec{
						TLS: &v1.GatewayTLSConfig{
							Frontend: &test.frontendTLS,
						},
					},
				},
			}

			listener := &Listener{
				Name: fmt.Sprintf("https-%d", test.listenerPort),
				Source: v1.Listener{
					Name: v1.SectionName(fmt.Sprintf("https-%d", test.listenerPort)),
					Port: test.listenerPort,
					TLS: &v1.ListenerTLSConfig{
						Mode: helpers.GetPointer(v1.TLSModeTerminate),
					},
				},
				Valid:      true,
				Conditions: []conditions.Condition{},
			}

			fakeResolver := &resolverfakes.ResolverMock{
				ResolveFunc: func(
					_ resolver.ResourceType,
					nsName types.NamespacedName,
					_ ...resolver.ResolveOption,
				) error {
					if err, exists := test.resolveErrByNN[nsName.String()]; exists {
						return err
					}
					return nil
				},
			}

			resolverFunc := createFrontendTLSCaCertReferenceResolver(fakeResolver, newReferenceGrantResolver(nil), true)
			resolverFunc(listener, gw)

			listenerReasons := make([]string, 0, len(listener.Conditions))
			for _, cond := range listener.Conditions {
				listenerReasons = append(listenerReasons, cond.Reason)
			}

			gatewayReasons := make([]string, 0, len(gw.Conditions))
			for _, cond := range gw.Conditions {
				gatewayReasons = append(gatewayReasons, cond.Reason)
			}

			for _, expectedReason := range test.expectedListenerReasons {
				g.Expect(listenerReasons).To(ContainElement(expectedReason))
			}

			for _, expectedReason := range test.expectedGatewayReasons {
				g.Expect(gatewayReasons).To(ContainElement(expectedReason))
			}

			if len(test.expectedListenerReasons) == 0 {
				g.Expect(listener.Conditions).To(BeEmpty())
			}

			if len(test.expectedGatewayReasons) == 0 {
				g.Expect(gw.Conditions).To(BeEmpty())
			}

			g.Expect(listener.Valid).To(Equal(test.expectedListenerValid))
			if test.expectedCACertRefs != nil {
				g.Expect(listener.CACertificateRefs).To(Equal(test.expectedCACertRefs))
			}
		})
	}
}

func TestCreateFrontendTLSCaCertReferenceResolverExperimentalGating(t *testing.T) {
	t.Parallel()

	frontendTLS := v1.FrontendTLSConfig{
		Default: v1.TLSConfig{
			Validation: &v1.FrontendTLSValidation{
				Mode: v1.AllowValidOnly,
				CACertificateRefs: []v1.ObjectReference{
					{
						Name:  v1.ObjectName("corp-root"),
						Kind:  v1.Kind(kinds.ClusterTrustBundle),
						Group: certificatesv1.GroupName,
					},
				},
			},
		},
	}

	tests := []struct {
		name                  string
		experimentalEnabled   bool
		expectedListenerValid bool
	}{
		{
			name:                  "rejected when experimental features are disabled",
			experimentalEnabled:   false,
			expectedListenerValid: false,
		},
		{
			name:                  "accepted when experimental features are enabled",
			experimentalEnabled:   true,
			expectedListenerValid: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			gw := &Gateway{
				Source: &v1.Gateway{
					ObjectMeta: metav1.ObjectMeta{Name: "gw", Namespace: "default"},
					Spec: v1.GatewaySpec{
						TLS: &v1.GatewayTLSConfig{
							Frontend: &frontendTLS,
						},
					},
				},
			}

			listener := &Listener{
				Name: "https-443",
				Source: v1.Listener{
					Name: v1.SectionName("https-443"),
					Port: v1.PortNumber(443),
					TLS: &v1.ListenerTLSConfig{
						Mode: helpers.GetPointer(v1.TLSModeTerminate),
					},
				},
				Valid:      true,
				Conditions: []conditions.Condition{},
			}

			fakeResolver := &resolverfakes.ResolverMock{
				ResolveFunc: func(resolver.ResourceType, types.NamespacedName, ...resolver.ResolveOption) error {
					return nil
				},
			}

			resolverFunc := createFrontendTLSCaCertReferenceResolver(
				fakeResolver,
				newReferenceGrantResolver(nil),
				test.experimentalEnabled,
			)
			resolverFunc(listener, gw)

			g.Expect(listener.Valid).To(Equal(test.expectedListenerValid))

			if test.expectedListenerValid {
				g.Expect(listener.Conditions).To(BeEmpty())
				return
			}

			// When experimental features are disabled, the ClusterTrustBundle ref is rejected with
			// InvalidCACertificateKind / NoValidCACertificate and the resolver is never invoked.
			g.Expect(fakeResolver.ResolveCalls()).To(BeEmpty())
			listenerReasons := make([]string, 0, len(listener.Conditions))
			for _, cond := range listener.Conditions {
				listenerReasons = append(listenerReasons, cond.Reason)
			}
			g.Expect(listenerReasons).To(ContainElement(string(v1.ListenerReasonInvalidCACertificateKind)))
			g.Expect(listenerReasons).To(ContainElement(string(v1.ListenerReasonNoValidCACertificate)))

			experimentalMentioned := false
			for _, cond := range listener.Conditions {
				if strings.Contains(cond.Message, "experimental") {
					experimentalMentioned = true
				}
			}
			g.Expect(experimentalMentioned).To(BeTrue())
		})
	}
}

func TestCreateFrontendTLSCaCertReferenceResolverTLSListenerClusterTrustBundle(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	frontendTLS := v1.FrontendTLSConfig{
		Default: v1.TLSConfig{
			Validation: &v1.FrontendTLSValidation{
				Mode: v1.AllowValidOnly,
				CACertificateRefs: []v1.ObjectReference{
					{
						Name:  v1.ObjectName("corp-root"),
						Kind:  v1.Kind(kinds.ClusterTrustBundle),
						Group: certificatesv1.GroupName,
					},
				},
			},
		},
	}

	gw := &Gateway{
		Source: &v1.Gateway{
			ObjectMeta: metav1.ObjectMeta{Name: "gw", Namespace: "default"},
			Spec: v1.GatewaySpec{
				TLS: &v1.GatewayTLSConfig{
					Frontend: &frontendTLS,
				},
			},
		},
	}

	listener := &Listener{
		Name: "tls-8443",
		Source: v1.Listener{
			Name:     v1.SectionName("tls-8443"),
			Port:     v1.PortNumber(8443),
			Protocol: v1.TLSProtocolType,
			TLS: &v1.ListenerTLSConfig{
				Mode: helpers.GetPointer(v1.TLSModeTerminate),
			},
		},
		Valid:      true,
		Conditions: []conditions.Condition{},
	}

	var resolvedType resolver.ResourceType
	fakeResolver := &resolverfakes.ResolverMock{
		ResolveFunc: func(rt resolver.ResourceType, _ types.NamespacedName, _ ...resolver.ResolveOption) error {
			resolvedType = rt
			return nil
		},
	}

	resolverFunc := createFrontendTLSCaCertReferenceResolver(
		fakeResolver,
		newReferenceGrantResolver(nil),
		true,
	)
	resolverFunc(listener, gw)

	g.Expect(listener.Valid).To(BeTrue())
	g.Expect(listener.Conditions).To(BeEmpty())
	g.Expect(fakeResolver.ResolveCalls()).To(HaveLen(1))
	g.Expect(resolvedType).To(Equal(resolver.ResourceTypeClusterTrustBundle))
	g.Expect(listener.CACertificateRefs).To(ContainElement(v1.ObjectReference{
		Name:  v1.ObjectName("corp-root"),
		Kind:  v1.Kind(kinds.ClusterTrustBundle),
		Group: certificatesv1.GroupName,
	}))
}

func TestGetFrontendTLSCertReferences(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		ref            v1.ObjectReference
		expectedNsName types.NamespacedName
	}{
		{
			name:           "defaults empty namespace to gateway namespace",
			ref:            v1.ObjectReference{Name: v1.ObjectName("ca-secret"), Kind: v1.Kind(kinds.Secret)},
			expectedNsName: types.NamespacedName{Namespace: "gateway-ns", Name: "ca-secret"},
		},
		{
			name: "preserves explicit namespace",
			ref: v1.ObjectReference{
				Name:      v1.ObjectName("ca-secret"),
				Kind:      v1.Kind(kinds.Secret),
				Namespace: helpers.GetPointer(v1.Namespace("other-ns")),
			},
			expectedNsName: types.NamespacedName{Namespace: "other-ns", Name: "ca-secret"},
		},
		{
			name: "ClusterTrustBundle is cluster-scoped and ignores namespace",
			ref: v1.ObjectReference{
				Name:      v1.ObjectName("corp-root"),
				Kind:      v1.Kind(kinds.ClusterTrustBundle),
				Group:     certificatesv1.GroupName,
				Namespace: helpers.GetPointer(v1.Namespace("other-ns")),
			},
			expectedNsName: types.NamespacedName{Name: "corp-root"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			nsName := getFrontendTLSCertRefNsName(test.ref, &v1.Gateway{
				ObjectMeta: metav1.ObjectMeta{Namespace: "gateway-ns"},
			})
			g.Expect(nsName).To(Equal(&test.expectedNsName))
		})
	}
}
