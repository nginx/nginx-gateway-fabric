package graph

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/go-logr/logr"
	. "github.com/onsi/gomega"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
	apisx "sigs.k8s.io/gateway-api/apisx/v1alpha1"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/conditions"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/resolver"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/validation/validationfakes"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/kinds"
)

// emptyMockValidator is a zero-value HTTP fields validator mock used in tests that do not exercise
// session persistence — all methods return their zero values.
var emptyMockValidator = &validationfakes.HTTPFieldsValidatorMock{}

var backendNsName = types.NamespacedName{Namespace: "test", Name: "xbackend"}

func createBackend(
	nsname types.NamespacedName,
	backendType apisx.BackendType,
	matchLabels map[gatewayv1.LabelKey]gatewayv1.LabelValue,
) *apisx.XBackend {
	backend := &apisx.XBackend{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:  nsname.Namespace,
			Name:       nsname.Name,
			Generation: 1,
		},
		Spec: apisx.BackendSpec{
			Type: backendType,
		},
	}

	if matchLabels != nil {
		backend.Spec.EndpointSelector = &apisx.EndpointSelectorBackend{
			LabelSelector: apisx.LabelSelector{
				MatchLabels: matchLabels,
			},
		}
	}

	return backend
}

func createBackendResourceRef(
	namespace *gatewayv1.Namespace,
	group *string,
	kind *string,
) RouteBackendRef {
	ref := RouteBackendRef{}
	ref.Name = gatewayv1.ObjectName(backendNsName.Name)
	ref.Namespace = namespace

	if group != nil {
		ref.Group = helpers.GetPointer(gatewayv1.Group(*group))
	}

	if kind != nil {
		ref.Kind = helpers.GetPointer(gatewayv1.Kind(*kind))
	}

	return ref
}

func createBackendHTTPRoute(
	nsname types.NamespacedName,
	gwNsName types.NamespacedName,
	refs ...RouteBackendRef,
) map[RouteKey]*L7Route {
	return map[RouteKey]*L7Route{
		{
			NamespacedName: nsname,
			RouteType:      RouteTypeHTTP,
		}: {
			Source: &gatewayv1.HTTPRoute{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: nsname.Namespace,
					Name:      nsname.Name,
				},
			},
			RouteType: RouteTypeHTTP,
			ParentRefs: []ParentRef{
				{
					Kind:           kinds.Gateway,
					NamespacedName: gwNsName,
					GatewayNsName:  gwNsName,
				},
			},
			Valid: true,
			Spec: L7RouteSpec{
				Rules: []RouteRule{
					{
						RouteBackendRefs: refs,
						ValidMatches:     true,
						Filters:          RouteRuleFilters{Valid: true},
					},
				},
			},
		},
	}
}

func createBackendTestGateway(nsname types.NamespacedName) map[types.NamespacedName]*Gateway {
	return map[types.NamespacedName]*Gateway{
		nsname: {
			Source: &gatewayv1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: nsname.Namespace,
					Name:      nsname.Name,
				},
			},
		},
	}
}

func TestBuildReferencedBackends(t *testing.T) {
	t.Parallel()

	gwNsName := types.NamespacedName{Namespace: "test", Name: "gw"}
	routeNsName := types.NamespacedName{Namespace: "test", Name: "route"}

	appLabel := map[gatewayv1.LabelKey]gatewayv1.LabelValue{
		"app": "app1",
	}

	backendRef := createBackendResourceRef(
		nil,
		helpers.GetPointer(apisx.GroupName),
		helpers.GetPointer(kinds.Backend),
	)

	otherNamespaceBackendName := types.NamespacedName{Namespace: "other", Name: "xbackend"}

	backendWith := func(mutate func(*apisx.XBackend)) map[types.NamespacedName]*apisx.XBackend {
		backend := createBackend(backendNsName, apisx.BackendTypeEndpointSelector, appLabel)
		mutate(backend)

		return map[types.NamespacedName]*apisx.XBackend{backendNsName: backend}
	}

	caConfigMap := &v1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "ca-configmap"},
		Data: map[string]string{
			"ca.crt": `-----BEGIN CERTIFICATE-----
MIIDSDCCAjACCQDKWvrpwiIyCDANBgkqhkiG9w0BAQsFADBmMQswCQYDVQQGEwJV
UzELMAkGA1UECAwCQ0ExFjAUBgNVBAcMDVNhbiBGcmFuc2lzY28xDjAMBgNVBAoM
BU5HSU5YMQwwCgYDVQQLDANLSUMxFDASBgNVBAMMC2V4YW1wbGUuY29tMB4XDTIw
MTExMjIxMjg0MloXDTMwMTExMDIxMjg0MlowZjELMAkGA1UEBhMCVVMxCzAJBgNV
BAgMAkNBMRYwFAYDVQQHDA1TYW4gRnJhbnNpc2NvMQ4wDAYDVQQKDAVOR0lOWDEM
MAoGA1UECwwDS0lDMRQwEgYDVQQDDAtleGFtcGxlLmNvbTCCASIwDQYJKoZIhvcN
AQEBBQADggEPADCCAQoCggEBAMrlKMqrHfMR4mgaL2zZG2DYYfKCFVmINjlYuOeC
FDTcRgQKtu2YcCxZYBADwHZxEf6NIKtVsMWLhSNS/Nc0BmtiQM/IExhlCiDC6Sl8
ONrI3w7qJzN6IUERB6tVlQt07rgM0V26UTYu0Ikv1Y8trfLYPZckzBkorQjpcium
qoP2BJf4yyc9LqpxtlWKxelkunVL5ijMEzpj9gEE26TEHbsdEbhoR8g0OeHZqH7e
mXCnSIBR0A/o/s6noGNX+F19lY7Tgw77jOuQQ5Ysi+7nhN2lKvcC819RX7oMpgvt
V5B3nI0mF6BaznjeTs4yQcr1Sm3UTVBwX9ZuvL7RbIXkUm8CAwEAATANBgkqhkiG
9w0BAQsFAAOCAQEAgm04w6OIWGj6tka9ccccnblF0oZzeEAIywjvR5sDcPdvLIeM
eesJy6rFH4DBmMygpcIxJGrSOzZlF3LMvw7zK4stqNtm1HiprF8bzxfTffVYncg6
hVKErHtZ2FZRj/2TMJ01aRDZSuVbL6UJiokpU6xxT7yy0dFZkKrjUR349gKxRqJw
Am2as0bhi51EqK1GEx3m4c0un2vNh5qP2hv6e/Qze6P96vefNaSk9QMFfuB1kSAk
fGpkiL7bjmjnhKwAmf8jDWDZltB6S56Qy2QjPR8JoOusbYxar4c6EcIwVHv6mdgP
yZxWqQsgtSfFx+Pwon9IPKuq0jQYgeZPSxRMLA==
-----END CERTIFICATE-----
`,
		},
	}
	caConfigMapResources := map[resolver.ResourceKey]client.Object{
		{
			NamespacedName: types.NamespacedName{Namespace: "test", Name: "ca-configmap"},
			ResourceType:   resolver.ResourceTypeConfigMap,
		}: caConfigMap,
	}

	tests := []struct {
		backends       map[types.NamespacedName]*apisx.XBackend
		resources      map[resolver.ResourceKey]client.Object
		expectSelector map[string]string
		expectTLS      *BackendTLSConfig
		name           string
		expectMessage  string
		routeRefs      []RouteBackendRef
		expectNilMap   bool
		expectSource   bool
		expectValid    bool
	}{
		{
			name:      "existing endpoint selector XBackend",
			routeRefs: []RouteBackendRef{backendRef},
			backends: map[types.NamespacedName]*apisx.XBackend{
				backendNsName: createBackend(backendNsName, apisx.BackendTypeEndpointSelector, appLabel),
			},
			expectSource:   true,
			expectValid:    true,
			expectSelector: map[string]string{"app": "app1"},
		},
		{
			name:         "nonexistent XBackend",
			routeRefs:    []RouteBackendRef{backendRef},
			backends:     nil,
			expectSource: false,
		},
		{
			name:      "endpoint selector XBackend without match labels",
			routeRefs: []RouteBackendRef{backendRef},
			backends: map[types.NamespacedName]*apisx.XBackend{
				backendNsName: createBackend(backendNsName, apisx.BackendTypeEndpointSelector, nil),
			},
			expectSource: true,
		},
		{
			name:      "external hostname XBackend",
			routeRefs: []RouteBackendRef{backendRef},
			backends: map[types.NamespacedName]*apisx.XBackend{
				backendNsName: createBackend(backendNsName, apisx.BackendTypeExternalHostname, appLabel),
			},
			expectSource: true,
		},
		{
			name:      "reference without group is not an XBackend",
			routeRefs: []RouteBackendRef{createBackendResourceRef(nil, nil, helpers.GetPointer(kinds.Backend))},
			backends: map[types.NamespacedName]*apisx.XBackend{
				backendNsName: createBackend(backendNsName, apisx.BackendTypeEndpointSelector, appLabel),
			},
			expectNilMap: true,
		},
		{
			name:      "reference without kind is not an XBackend",
			routeRefs: []RouteBackendRef{createBackendResourceRef(nil, helpers.GetPointer(apisx.GroupName), nil)},
			backends: map[types.NamespacedName]*apisx.XBackend{
				backendNsName: createBackend(backendNsName, apisx.BackendTypeEndpointSelector, appLabel),
			},
			expectNilMap: true,
		},
		{
			name: "reference to an XBackend in another namespace",
			routeRefs: []RouteBackendRef{
				createBackendResourceRef(
					helpers.GetPointer(gatewayv1.Namespace("other")),
					helpers.GetPointer(apisx.GroupName),
					helpers.GetPointer(kinds.Backend),
				),
			},
			backends: map[types.NamespacedName]*apisx.XBackend{
				otherNamespaceBackendName: createBackend(
					otherNamespaceBackendName,
					apisx.BackendTypeEndpointSelector,
					appLabel,
				),
			},
			expectNilMap: true,
		},
		{
			name:      "XBackend with TLS mode None is accepted",
			routeRefs: []RouteBackendRef{backendRef},
			backends: backendWith(func(b *apisx.XBackend) {
				b.Spec.TLS = &apisx.BackendTLS{Mode: apisx.BackendTLSModeNone}
			}),
			expectSource:   true,
			expectValid:    true,
			expectSelector: map[string]string{"app": "app1"},
		},
		{
			name:      "XBackend with TLS ServerOnly without validation is not accepted",
			routeRefs: []RouteBackendRef{backendRef},
			backends: backendWith(func(b *apisx.XBackend) {
				b.Spec.TLS = &apisx.BackendTLS{Mode: apisx.BackendTLSModeServerOnly}
			}),
			expectSource:   true,
			expectSelector: map[string]string{"app": "app1"},
			expectMessage:  "spec.tls.validation must be set when TLS mode is ServerOnly or ClientAndServer",
		},
		{
			name:      "XBackend with unsupported protocol is not accepted",
			routeRefs: []RouteBackendRef{backendRef},
			backends: backendWith(func(b *apisx.XBackend) {
				b.Spec.Protocol = helpers.GetPointer(apisx.BackendProtocolH2C)
			}),
			expectSource:   true,
			expectSelector: map[string]string{"app": "app1"},
			expectMessage:  "The Backend sets fields that are not supported: spec.protocol",
		},
		{
			name:      "XBackend with protocol GRPC is accepted",
			routeRefs: []RouteBackendRef{backendRef},
			backends: backendWith(func(b *apisx.XBackend) {
				b.Spec.Protocol = helpers.GetPointer(apisx.BackendProtocolGRPC)
			}),
			expectSource:   true,
			expectValid:    true,
			expectSelector: map[string]string{"app": "app1"},
		},
		{
			name:      "XBackend with protocol HTTP is accepted",
			routeRefs: []RouteBackendRef{backendRef},
			backends: backendWith(func(b *apisx.XBackend) {
				b.Spec.Protocol = helpers.GetPointer(apisx.BackendProtocolHTTP)
			}),
			expectSource:   true,
			expectValid:    true,
			expectSelector: map[string]string{"app": "app1"},
		},
		{
			name:      "XBackend with session persistence is accepted",
			routeRefs: []RouteBackendRef{backendRef},
			backends: backendWith(func(b *apisx.XBackend) {
				cookieType := gatewayv1.CookieBasedSessionPersistence
				b.Spec.SessionPersistence = &gatewayv1.SessionPersistence{Type: &cookieType}
			}),
			expectSource:   true,
			expectValid:    true,
			expectSelector: map[string]string{"app": "app1"},
		},
		{
			name:      "XBackend with valid ServerOnly TLS populates TLS config",
			routeRefs: []RouteBackendRef{backendRef},
			backends: backendWith(func(b *apisx.XBackend) {
				b.Spec.TLS = &apisx.BackendTLS{
					Mode: apisx.BackendTLSModeServerOnly,
					Validation: &gatewayv1.BackendTLSPolicyValidation{
						Hostname: "backend.example.com",
						CACertificateRefs: []gatewayv1.LocalObjectReference{
							{Kind: "ConfigMap", Name: "ca-configmap"},
						},
					},
				}
			}),
			resources:      caConfigMapResources,
			expectSource:   true,
			expectValid:    true,
			expectSelector: map[string]string{"app": "app1"},
			expectTLS: &BackendTLSConfig{
				CaCertRef: types.NamespacedName{Namespace: "test", Name: "ca-configmap"},
				Hostname:  "backend.example.com",
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			routes := createBackendHTTPRoute(routeNsName, gwNsName, test.routeRefs...)
			gws := createBackendTestGateway(gwNsName)

			referenced := buildReferencedBackends(
				routes, gws, test.backends, nil, resolver.NewResourceResolver(test.resources), emptyMockValidator, logr.Discard(),
			)

			if test.expectNilMap {
				g.Expect(referenced).To(BeNil())
				return
			}

			nsname := backendNsName
			if ref := test.routeRefs[0]; ref.Namespace != nil {
				nsname.Namespace = string(*ref.Namespace)
			}

			g.Expect(referenced).To(HaveKey(nsname))

			refBackend := referenced[nsname]

			if test.expectSource {
				g.Expect(refBackend.Source).ToNot(BeNil())
				g.Expect(refBackend.Gateways).To(HaveLen(1))
				g.Expect(refBackend.Gateways[0].NsName).To(Equal(gwNsName))
				g.Expect(refBackend.Routes).To(HaveLen(1))
			} else {
				g.Expect(refBackend.Source).To(BeNil())
				g.Expect(refBackend.Gateways).To(BeEmpty())
				g.Expect(refBackend.Routes).To(BeEmpty())
			}

			g.Expect(refBackend.Valid).To(Equal(test.expectValid))
			g.Expect(refBackend.PodSelector).To(Equal(test.expectSelector))
			g.Expect(refBackend.TLS).To(Equal(test.expectTLS))

			if !test.expectSource {
				g.Expect(refBackend.Conditions).To(BeEmpty())
			} else {
				g.Expect(refBackend.Conditions).To(HaveLen(1))

				if test.expectValid {
					g.Expect(refBackend.Conditions[0].Type).To(Equal(string(apisx.BackendConditionAccepted)))
					g.Expect(refBackend.Conditions[0].Status).To(Equal(metav1.ConditionTrue))
					g.Expect(refBackend.Conditions[0].Reason).To(Equal(string(apisx.BackendReasonAccepted)))
				} else {
					g.Expect(refBackend.Conditions[0].Type).To(Equal(string(apisx.BackendConditionAccepted)))
					g.Expect(refBackend.Conditions[0].Status).To(Equal(metav1.ConditionFalse))
					g.Expect(refBackend.Conditions[0].Reason).To(
						Equal(string(conditions.BackendReasonUnsupportedValue)),
					)
					g.Expect(refBackend.Conditions[0].Message).ToNot(BeEmpty())

					if test.expectMessage != "" {
						g.Expect(refBackend.Conditions[0].Message).To(Equal(test.expectMessage))
					}
				}
			}
		})
	}
}

func TestBuildReferencedBackendsSessionPersistence(t *testing.T) {
	t.Parallel()

	gwNsName := types.NamespacedName{Namespace: "test", Name: "gw"}
	routeNsName := types.NamespacedName{Namespace: "test", Name: "route"}
	appLabel := map[gatewayv1.LabelKey]gatewayv1.LabelValue{"app": "app1"}

	cookieName := gatewayv1.CookieName("my-cookie")
	cookiePath := "/api"
	sessionType := gatewayv1.CookieBasedSessionPersistence
	headerType := gatewayv1.HeaderBasedSessionPersistence

	backendRef := createBackendResourceRef(
		nil,
		helpers.GetPointer(apisx.GroupName),
		helpers.GetPointer(kinds.Backend),
	)

	backendWith := func(sp *gatewayv1.SessionPersistence) map[types.NamespacedName]*apisx.XBackend {
		backend := createBackend(backendNsName, apisx.BackendTypeEndpointSelector, appLabel)
		backend.Spec.SessionPersistence = sp
		return map[types.NamespacedName]*apisx.XBackend{backendNsName: backend}
	}

	validDuration := gatewayv1.Duration("1h")
	invalidDuration := gatewayv1.Duration("10000h")
	invalidCookieName := gatewayv1.CookieName("#affinity")
	invalidCookiePath := `/api\`

	validValidator := &validationfakes.HTTPFieldsValidatorMock{
		ValidateDurationFunc:   func(duration string) (string, error) { return duration, nil },
		ValidatePathFunc:       func(string) error { return nil },
		ValidateCookieNameFunc: func(string) error { return nil },
	}

	tests := []struct {
		validator        *validationfakes.HTTPFieldsValidatorMock
		sp               *gatewayv1.SessionPersistence
		expectedSPConfig *SessionPersistenceConfig
		name             string
		expectValid      bool
		expectAccepted   bool
	}{
		{
			name:             "no session persistence — SP config is nil",
			sp:               nil,
			expectedSPConfig: nil,
			expectValid:      true,
			expectAccepted:   true,
			validator:        validValidator,
		},
		{
			name: "cookie SP with no name — name is auto-generated",
			sp:   &gatewayv1.SessionPersistence{Type: &sessionType},
			expectedSPConfig: &SessionPersistenceConfig{
				Name:        "sp_xbackend_test_backend",
				Idx:         "xbackend_test_backend",
				Path:        "/",
				SessionType: gatewayv1.CookieBasedSessionPersistence,
				Valid:       true,
			},
			expectValid:    true,
			expectAccepted: true,
			validator:      validValidator,
		},
		{
			name: "cookie SP with explicit name and path",
			sp: &gatewayv1.SessionPersistence{
				Type: &sessionType,
				Cookie: &gatewayv1.CookieConfig{
					Name: &cookieName,
					Path: &cookiePath,
				},
			},
			expectedSPConfig: &SessionPersistenceConfig{
				Name:        "my-cookie",
				Idx:         "xbackend_test_backend",
				Path:        "/api",
				SessionType: gatewayv1.CookieBasedSessionPersistence,
				Valid:       true,
			},
			expectValid:    true,
			expectAccepted: true,
			validator:      validValidator,
		},
		{
			name: "cookie SP with absoluteTimeout on permanent cookie",
			sp: &gatewayv1.SessionPersistence{
				Type:            &sessionType,
				AbsoluteTimeout: &validDuration,
				Cookie: &gatewayv1.CookieConfig{
					LifetimeType: helpers.GetPointer(gatewayv1.PermanentCookieLifetimeType),
				},
			},
			expectedSPConfig: &SessionPersistenceConfig{
				Name:        "sp_xbackend_test_backend",
				Idx:         "xbackend_test_backend",
				Expiry:      "1h",
				Path:        "/",
				SessionType: gatewayv1.CookieBasedSessionPersistence,
				Valid:       true,
			},
			expectValid:    true,
			expectAccepted: true,
			validator:      validValidator,
		},
		{
			name:             "header SP — not supported, Backend rejected with Accepted=False",
			sp:               &gatewayv1.SessionPersistence{Type: &headerType},
			expectedSPConfig: nil,
			expectValid:      false,
			expectAccepted:   false,
			validator:        validValidator,
		},
		{
			name: "invalid cookie name — Backend rejected with Accepted=False",
			sp: &gatewayv1.SessionPersistence{
				Type: &sessionType,
				Cookie: &gatewayv1.CookieConfig{
					Name: &invalidCookieName,
				},
			},
			expectedSPConfig: nil,
			expectValid:      false,
			expectAccepted:   false,
			validator: &validationfakes.HTTPFieldsValidatorMock{
				ValidateDurationFunc: func(string) (string, error) { return "", nil },
				ValidatePathFunc:     func(string) error { return nil },
				ValidateCookieNameFunc: func(string) error {
					return errors.New("must not contain '#'")
				},
			},
		},
		{
			name: "invalid cookie path — Backend rejected with Accepted=False",
			sp: &gatewayv1.SessionPersistence{
				Type: &sessionType,
				Cookie: &gatewayv1.CookieConfig{
					Path: &invalidCookiePath,
				},
			},
			expectedSPConfig: nil,
			expectValid:      false,
			expectAccepted:   false,
			validator: &validationfakes.HTTPFieldsValidatorMock{
				ValidateDurationFunc:   func(string) (string, error) { return "", nil },
				ValidateCookieNameFunc: func(string) error { return nil },
				ValidatePathFunc: func(string) error {
					return errors.New(`cannot contain \`)
				},
			},
		},
		{
			name: "invalid absoluteTimeout — Backend rejected with Accepted=False",
			sp: &gatewayv1.SessionPersistence{
				Type:            &sessionType,
				AbsoluteTimeout: &invalidDuration,
				Cookie: &gatewayv1.CookieConfig{
					LifetimeType: helpers.GetPointer(gatewayv1.PermanentCookieLifetimeType),
				},
			},
			expectedSPConfig: nil,
			expectValid:      false,
			expectAccepted:   false,
			validator: &validationfakes.HTTPFieldsValidatorMock{
				ValidateCookieNameFunc: func(string) error { return nil },
				ValidatePathFunc:       func(string) error { return nil },
				ValidateDurationFunc: func(string) (string, error) {
					return "", errors.New("duration is too large for NGINX format (exceeds 9999h)")
				},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			routes := createBackendHTTPRoute(routeNsName, gwNsName, backendRef)
			gws := createBackendTestGateway(gwNsName)

			referenced := buildReferencedBackends(
				routes,
				gws,
				backendWith(test.sp),
				nil,
				resolver.NewResourceResolver(nil),
				test.validator,
				logr.Discard(),
			)

			g.Expect(referenced).To(HaveKey(backendNsName))
			refBackend := referenced[backendNsName]

			g.Expect(refBackend.Valid).To(Equal(test.expectValid))
			g.Expect(refBackend.SessionPersistenceConfig).To(Equal(test.expectedSPConfig))

			// The last condition in the slice is the effective one (DeduplicateConditions
			// is applied later in status prep; here we check the raw slice).
			g.Expect(refBackend.Conditions).NotTo(BeEmpty())
			lastCond := refBackend.Conditions[len(refBackend.Conditions)-1]
			if test.expectAccepted {
				g.Expect(lastCond.Status).To(Equal(metav1.ConditionTrue))
				g.Expect(lastCond.Reason).To(Equal(string(apisx.BackendReasonAccepted)))
			} else {
				g.Expect(lastCond.Status).To(Equal(metav1.ConditionFalse))
				g.Expect(lastCond.Reason).To(Equal(string(conditions.BackendReasonUnsupportedValue)))
				g.Expect(lastCond.Message).NotTo(BeEmpty())
			}
		})
	}
}

func TestBuildReferencedBackendsWithoutGatewaysAndRoutes(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	gwNsName := types.NamespacedName{Namespace: "test", Name: "gw"}
	routeNsName := types.NamespacedName{Namespace: "test", Name: "route"}

	routes := createBackendHTTPRoute(
		routeNsName,
		gwNsName,
		createBackendResourceRef(nil, helpers.GetPointer(apisx.GroupName), helpers.GetPointer(kinds.Backend)),
	)

	g.Expect(
		buildReferencedBackends(routes, nil, nil, nil, resolver.NewResourceResolver(nil), emptyMockValidator, logr.Discard()),
	).To(BeNil())
	g.Expect(
		buildReferencedBackends(
			nil, createBackendTestGateway(gwNsName), nil, nil,
			resolver.NewResourceResolver(nil), emptyMockValidator, logr.Discard(),
		),
	).To(BeNil())
}

func TestBuildReferencedBackendsRouteNotBelongingToGateway(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	routeNsName := types.NamespacedName{Namespace: "test", Name: "route"}

	routes := createBackendHTTPRoute(
		routeNsName,
		types.NamespacedName{Namespace: "test", Name: "another-gw"},
		createBackendResourceRef(nil, helpers.GetPointer(apisx.GroupName), helpers.GetPointer(kinds.Backend)),
	)

	referenced := buildReferencedBackends(
		routes,
		createBackendTestGateway(types.NamespacedName{Namespace: "test", Name: "gw"}),
		map[types.NamespacedName]*apisx.XBackend{
			backendNsName: createBackend(
				backendNsName,
				apisx.BackendTypeEndpointSelector,
				map[gatewayv1.LabelKey]gatewayv1.LabelValue{"app": "app1"},
			),
		},
		nil,
		resolver.NewResourceResolver(nil),
		emptyMockValidator,
		logr.Discard(),
	)

	g.Expect(referenced).To(BeNil())
}

func TestBuildReferencedBackendsRouteWithoutUpstreams(t *testing.T) {
	t.Parallel()

	gwNsName := types.NamespacedName{Namespace: "test", Name: "gw"}
	routeNsName := types.NamespacedName{Namespace: "test", Name: "route"}

	tests := []struct {
		invalidate func(*L7Route)
		name       string
	}{
		{
			name:       "invalid route",
			invalidate: func(r *L7Route) { r.Valid = false },
		},
		{
			name:       "rule with invalid matches",
			invalidate: func(r *L7Route) { r.Spec.Rules[0].ValidMatches = false },
		},
		{
			name:       "rule with invalid filters",
			invalidate: func(r *L7Route) { r.Spec.Rules[0].Filters.Valid = false },
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			routes := createBackendHTTPRoute(
				routeNsName,
				gwNsName,
				createBackendResourceRef(nil, helpers.GetPointer(apisx.GroupName), helpers.GetPointer(kinds.Backend)),
			)
			test.invalidate(routes[RouteKey{NamespacedName: routeNsName, RouteType: RouteTypeHTTP}])

			referenced := buildReferencedBackends(
				routes,
				createBackendTestGateway(gwNsName),
				map[types.NamespacedName]*apisx.XBackend{
					backendNsName: createBackend(
						backendNsName,
						apisx.BackendTypeEndpointSelector,
						map[gatewayv1.LabelKey]gatewayv1.LabelValue{"app": "app1"},
					),
				},
				nil,
				resolver.NewResourceResolver(nil),
				emptyMockValidator,
				logr.Discard(),
			)

			g.Expect(referenced).To(BeNil())
		})
	}
}

func TestUniqueGatewayAncestors(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	baseTime := time.Date(2024, time.January, 1, 0, 0, 0, 0, time.UTC)

	gwNsName := types.NamespacedName{Namespace: "test", Name: "gw"}

	createGateway := func(name string, offset time.Duration) *Gateway {
		return &Gateway{
			Source: &gatewayv1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Namespace:         backendNsName.Namespace,
					Name:              name,
					CreationTimestamp: metav1.NewTime(baseTime.Add(offset)),
				},
			},
		}
	}

	gws := map[types.NamespacedName]*Gateway{
		gwNsName: createGateway(gwNsName.Name, time.Minute),
	}
	newGwNsName := types.NamespacedName{Namespace: "test", Name: "new-gw"}
	gws[newGwNsName] = createGateway(newGwNsName.Name, 2*time.Minute)

	toEntries := func(names ...types.NamespacedName) []BackendAncestor {
		entries := make([]BackendAncestor, len(names))
		for i, n := range names {
			entries[i] = BackendAncestor{NsName: n}
		}
		return entries
	}
	entryNames := func(entries []BackendAncestor) []types.NamespacedName {
		names := make([]types.NamespacedName, len(entries))
		for i, e := range entries {
			names[i] = e.NsName
		}
		return names
	}

	ancestors := uniqueGatewayAncestors(
		toEntries(newGwNsName, gwNsName, newGwNsName, gwNsName),
		gws,
		backendNsName,
		logr.Discard(),
	)
	g.Expect(entryNames(ancestors)).To(Equal([]types.NamespacedName{gwNsName, newGwNsName}))

	unknownGwNsName := types.NamespacedName{Namespace: "test", Name: "unknown-gw"}
	ancestors = uniqueGatewayAncestors(
		toEntries(newGwNsName, unknownGwNsName),
		gws,
		backendNsName,
		logr.Discard(),
	)
	g.Expect(ancestors).To(HaveLen(2))

	manyGws := make(map[types.NamespacedName]*Gateway, MaxBackendAncestors+3)
	manyNames := make([]types.NamespacedName, 0, MaxBackendAncestors+3)

	for i := range MaxBackendAncestors + 3 {
		nsname := types.NamespacedName{Namespace: "test", Name: fmt.Sprintf("gw-%02d", i)}
		manyGws[nsname] = createGateway(nsname.Name, time.Duration(i)*time.Minute)
		manyNames = append(manyNames, nsname)
	}

	slices.Reverse(manyNames)

	ancestors = uniqueGatewayAncestors(toEntries(manyNames...), manyGws, backendNsName, logr.Discard())
	g.Expect(ancestors).To(HaveLen(MaxBackendAncestors))
	g.Expect(ancestors[0].NsName).To(Equal(types.NamespacedName{Namespace: "test", Name: "gw-00"}))
	g.Expect(ancestors[MaxBackendAncestors-1].NsName).To(Equal(
		types.NamespacedName{Namespace: "test", Name: fmt.Sprintf("gw-%02d", MaxBackendAncestors-1)},
	))
	g.Expect(entryNames(ancestors)).ToNot(ContainElement(
		types.NamespacedName{Namespace: "test", Name: fmt.Sprintf("gw-%02d", MaxBackendAncestors+2)},
	))
}

func TestReferencedBackendMatchesPod(t *testing.T) {
	t.Parallel()

	backend := createBackend(
		backendNsName,
		apisx.BackendTypeEndpointSelector,
		map[gatewayv1.LabelKey]gatewayv1.LabelValue{
			"app":     "app1",
			"version": "v1",
		},
	)

	createPod := func(namespace string, labels map[string]string) *v1.Pod {
		return &v1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: namespace,
				Name:      "pod",
				Labels:    labels,
			},
		}
	}

	tests := []struct {
		source   *apisx.XBackend
		selector map[string]string
		pod      *v1.Pod
		name     string
		invalid  bool
		expect   bool
	}{
		{
			name:     "pod matches",
			source:   backend,
			selector: map[string]string{"app": "app1"},
			pod:      createPod("test", map[string]string{"app": "app1"}),
			expect:   true,
		},
		{
			name:     "pod with extra labels matches",
			source:   backend,
			selector: map[string]string{"app": "app1", "version": "v1"},
			pod:      createPod("test", map[string]string{"app": "app1", "version": "v1", "extra": "label"}),
			expect:   true,
		},
		{
			name:     "pod with some of the labels does not match",
			source:   backend,
			selector: map[string]string{"app": "app1", "version": "v1"},
			pod:      createPod("test", map[string]string{"app": "app1"}),
			expect:   false,
		},
		{
			name:     "pod with other labels does not match",
			source:   backend,
			selector: map[string]string{"app": "app2"},
			pod:      createPod("test", map[string]string{"app": "app1"}),
			expect:   false,
		},
		{
			name:     "pod in another namespace does not match",
			source:   backend,
			selector: map[string]string{"app": "app1"},
			pod:      createPod("other", map[string]string{"app": "app1"}),
			expect:   false,
		},
		{
			name:     "pod without labels does not match",
			source:   backend,
			selector: map[string]string{"app": "app1"},
			pod:      createPod("test", nil),
			expect:   false,
		},
		{
			name:     "empty selector matches nothing",
			source:   backend,
			selector: nil,
			pod:      createPod("test", map[string]string{"app": "app1"}),
			expect:   false,
		},
		{
			name:     "nonexistent XBackend matches nothing",
			source:   nil,
			selector: map[string]string{"app": "app1"},
			pod:      createPod("test", map[string]string{"app": "app1"}),
			expect:   false,
		},
		{
			name:     "invalid XBackend matches nothing",
			source:   backend,
			selector: map[string]string{"app": "app1"},
			pod:      createPod("test", map[string]string{"app": "app1"}),
			invalid:  true,
			expect:   false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			refBackend := &ReferencedBackend{
				Source:      test.source,
				PodSelector: test.selector,
				Valid:       !test.invalid,
			}

			g.Expect(refBackend.matchesPod(test.pod)).To(Equal(test.expect))
		})
	}
}

func TestGraphPodIsReferenced(t *testing.T) {
	t.Parallel()

	g := NewWithT(t)

	backend := createBackend(
		backendNsName,
		apisx.BackendTypeEndpointSelector,
		map[gatewayv1.LabelKey]gatewayv1.LabelValue{"app": "app1"},
	)

	graph := &Graph{
		ReferencedBackends: map[types.NamespacedName]*ReferencedBackend{
			backendNsName: {
				Source:      backend,
				PodSelector: map[string]string{"app": "app1"},
				Valid:       true,
			},
		},
	}

	pod := &v1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "test",
			Name:      "pod",
			Labels:    map[string]string{"app": "app1"},
		},
	}

	g.Expect(graph.IsReferenced(pod, types.NamespacedName{Namespace: "test", Name: "pod"})).To(
		BeTrue(),
		"pod selected by a referenced XBackend should be referenced",
	)

	unselectedPod := pod.DeepCopy()
	unselectedPod.Labels = map[string]string{"app": "app2"}

	g.Expect(graph.IsReferenced(unselectedPod, types.NamespacedName{Namespace: "test", Name: "pod"})).To(
		BeFalse(),
		"pod that the XBackend does not select should not be referenced",
	)

	g.Expect(graph.IsReferenced(backend, backendNsName)).To(
		BeTrue(),
		"XBackend that a route references should be referenced",
	)

	g.Expect(
		graph.IsReferenced(
			&apisx.XBackend{},
			types.NamespacedName{Namespace: "test", Name: "another-xbackend"},
		),
	).To(BeFalse(), "XBackend that no route references should not be referenced")

	ownership := resolver.NewPodOwnership()
	ownership.Replace(backendNsName, []v1.Pod{{
		ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "pod"},
	}})
	graph.PodOwnership = ownership

	g.Expect(graph.IsReferenced(&v1.Pod{}, types.NamespacedName{Namespace: "test", Name: "pod"})).To(
		BeTrue(),
		"deleted pod that a referenced XBackend was routing to should be referenced",
	)

	g.Expect(graph.IsReferenced(&v1.Pod{}, types.NamespacedName{Namespace: "other", Name: "pod"})).To(
		BeFalse(),
		"deleted pod that no referenced XBackend was routing to should not be referenced",
	)

	graph.PodOwnership = nil

	g.Expect(graph.IsReferenced(&v1.Pod{}, types.NamespacedName{Namespace: "test", Name: "pod"})).To(
		BeFalse(),
		"deleted pod with no ownership records should not be referenced",
	)
}

func TestValidateRouteBackendRefForBackend(t *testing.T) {
	t.Parallel()

	alwaysTrueRefGrantResolver := func(_ toResource) bool { return true }
	backendGroupAndKind := helpers.GetPointer(apisx.GroupName)
	backendKind := helpers.GetPointer(kinds.Backend)

	tests := []struct {
		expectedCondition conditions.Condition
		name              string
		routeType         RouteType
		ref               RouteBackendRef
		expectedValid     bool
	}{
		{
			name:          "http route accepts an XBackend reference without a port",
			routeType:     RouteTypeHTTP,
			ref:           createBackendResourceRef(nil, backendGroupAndKind, backendKind),
			expectedValid: true,
		},
		{
			name:          "grpc route accepts an XBackend reference without a port",
			routeType:     RouteTypeGRPC,
			ref:           createBackendResourceRef(nil, backendGroupAndKind, backendKind),
			expectedValid: true,
		},
		{
			name:      "group is rejected when kind is not XBackend",
			routeType: RouteTypeHTTP,
			ref:       createBackendResourceRef(nil, backendGroupAndKind, helpers.GetPointer(kinds.Service)),
			expectedCondition: conditions.NewRouteBackendRefInvalidKind(
				`test.kind: Invalid value: "Service": kind must be XBackend when group is gateway.networking.x-k8s.io`,
			),
		},
		{
			name:      "kind is rejected when group is not the x-k8s API group",
			routeType: RouteTypeHTTP,
			ref:       createBackendResourceRef(nil, helpers.GetPointer("core"), backendKind),
			expectedCondition: conditions.NewRouteBackendRefInvalidKind(
				`test.group: Invalid value: "core": group must be gateway.networking.x-k8s.io when kind is XBackend`,
			),
		},
		{
			name:      "cross-namespace reference is not permitted",
			routeType: RouteTypeHTTP,
			ref: createBackendResourceRef(
				helpers.GetPointer(gatewayv1.Namespace("other")),
				backendGroupAndKind,
				backendKind,
			),
			expectedCondition: conditions.NewRouteBackendRefRefNotPermitted(
				`test.namespace: Forbidden: Cross-namespace backend ref to XBackend other/xbackend is not supported`,
			),
		},
		{
			name:      "cross-namespace reference is not permitted on a grpc route either",
			routeType: RouteTypeGRPC,
			ref: createBackendResourceRef(
				helpers.GetPointer(gatewayv1.Namespace("other")),
				backendGroupAndKind,
				backendKind,
			),
			expectedCondition: conditions.NewRouteBackendRefRefNotPermitted(
				`test.namespace: Forbidden: Cross-namespace backend ref to XBackend other/xbackend is not supported`,
			),
		},
		{
			name:      "invalid weight is rejected on a grpc route",
			routeType: RouteTypeGRPC,
			ref: func() RouteBackendRef {
				ref := createBackendResourceRef(nil, backendGroupAndKind, backendKind)
				ref.Weight = helpers.GetPointer[int32](-1)
				return ref
			}(),
			expectedCondition: conditions.NewRouteBackendRefUnsupportedValue(
				"test.weight: Invalid value: -1: must be in the range [0, 1000000]",
			),
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			valid, cond := validateRouteBackendRef(
				test.routeType,
				test.ref,
				backendNsName.Namespace,
				alwaysTrueRefGrantResolver,
				field.NewPath("test"),
				FeatureFlags{Experimental: true},
			)

			g.Expect(valid).To(Equal(test.expectedValid))
			g.Expect(cond).To(Equal(test.expectedCondition))
		})
	}
}

func TestAddBackendRefsToRulesWithBackends(t *testing.T) {
	t.Parallel()

	appLabel := map[gatewayv1.LabelKey]gatewayv1.LabelValue{
		"app": "app1",
	}

	backend := createBackend(backendNsName, apisx.BackendTypeEndpointSelector, appLabel)
	backend.Spec.Port = apisx.BackendPort{Number: 8080}

	refGrantResolver := newReferenceGrantResolver(nil)

	backendGroupAndKind := helpers.GetPointer(apisx.GroupName)
	backendKind := helpers.GetPointer(kinds.Backend)

	validBackend := &ReferencedBackend{
		Source:      backend,
		PodSelector: map[string]string{"app": "app1"},
		Valid:       true,
	}

	backendRef := createBackendResourceRef(nil, backendGroupAndKind, backendKind)
	portConflictRef := createBackendResourceRef(nil, backendGroupAndKind, backendKind)
	portConflictRef.Port = helpers.GetPointer(gatewayv1.PortNumber(9000))

	crossNamespaceRef := createBackendResourceRef(
		helpers.GetPointer(gatewayv1.Namespace("other")),
		backendGroupAndKind,
		backendKind,
	)

	invalidWeightRef := createBackendResourceRef(nil, backendGroupAndKind, backendKind)
	invalidWeightRef.Weight = helpers.GetPointer[int32](-1)

	tests := []struct {
		referencedBackends map[types.NamespacedName]*ReferencedBackend
		name               string
		expectedPortRef    string
		expectedConditions []conditions.Condition
		ref                RouteBackendRef
		expectedBackend    BackendRef
	}{
		{
			name:               "resolved XBackend carries the selector and the port from the XBackend",
			ref:                backendRef,
			referencedBackends: map[types.NamespacedName]*ReferencedBackend{backendNsName: validBackend},
			expectedBackend: BackendRef{
				BackendNsName: backendNsName,
				PodSelector:   map[string]string{"app": "app1"},
				BackendPort:   8080,
				Valid:         true,
				Weight:        1,
				IsBackend:     true,
			},
			expectedPortRef: "test_xbackend_8080_backend",
		},
		{
			name: "a deleted XBackend is reported as not found",
			ref:  backendRef,
			referencedBackends: map[types.NamespacedName]*ReferencedBackend{
				backendNsName: {Source: nil, Valid: false},
			},
			expectedBackend: BackendRef{
				BackendNsName:      backendNsName,
				Valid:              false,
				Weight:             1,
				IsBackend:          true,
				InvalidForGateways: map[types.NamespacedName]conditions.Condition{},
			},
			expectedConditions: []conditions.Condition{
				conditions.NewRouteBackendRefRefBackendNotFound(
					`spec.rules[0].backendRefs[0].name: Not found: "Backend ref to XBackend test/xbackend not found"`,
				),
			},
		},
		{
			name:               "an XBackend reference with no entry in the Graph is reported as not found",
			ref:                backendRef,
			referencedBackends: map[types.NamespacedName]*ReferencedBackend{},
			expectedBackend: BackendRef{
				BackendNsName:      backendNsName,
				Valid:              false,
				Weight:             1,
				IsBackend:          true,
				InvalidForGateways: map[types.NamespacedName]conditions.Condition{},
			},
			expectedConditions: []conditions.Condition{
				conditions.NewRouteBackendRefRefBackendNotFound(
					`spec.rules[0].backendRefs[0].name: Not found: "Backend ref to XBackend test/xbackend not found"`,
				),
			},
		},
		{
			name: "an XBackend of an unsupported type is reported as an unsupported value",
			ref:  backendRef,
			referencedBackends: map[types.NamespacedName]*ReferencedBackend{
				backendNsName: {
					Source: createBackend(backendNsName, apisx.BackendTypeExternalHostname, nil),
					Valid:  false,
				},
			},
			expectedBackend: BackendRef{
				BackendNsName:      backendNsName,
				Valid:              false,
				Weight:             1,
				IsBackend:          true,
				InvalidForGateways: map[types.NamespacedName]conditions.Condition{},
			},
			expectedConditions: []conditions.Condition{
				conditions.NewRouteBackendRefUnsupportedValue(
					"XBackend test/xbackend is invalid and cannot be used as a backendRef",
				),
			},
		},
		{
			name:               "a backendRef port that differs from the XBackend port is rejected",
			ref:                portConflictRef,
			referencedBackends: map[types.NamespacedName]*ReferencedBackend{backendNsName: validBackend},
			expectedBackend: BackendRef{
				BackendNsName:      backendNsName,
				Valid:              false,
				Weight:             1,
				IsBackend:          true,
				InvalidForGateways: map[types.NamespacedName]conditions.Condition{},
			},
			expectedConditions: []conditions.Condition{
				conditions.NewRouteBackendRefUnsupportedValue(
					`spec.rules[0].backendRefs[0].port: Forbidden: Backend ref to XBackend test/xbackend sets port 9000` +
						", which differs from the XBackend port 8080",
				),
			},
		},
		{
			name:               "a cross-namespace XBackend reference is only reported as not permitted",
			ref:                crossNamespaceRef,
			referencedBackends: map[types.NamespacedName]*ReferencedBackend{},
			expectedBackend: BackendRef{
				Valid:              false,
				Weight:             1,
				IsBackend:          true,
				InvalidForGateways: map[types.NamespacedName]conditions.Condition{},
			},
			expectedConditions: []conditions.Condition{
				conditions.NewRouteBackendRefRefNotPermitted(
					`spec.rules[0].backendRefs[0].namespace: Forbidden: Cross-namespace backend ref to XBackend ` +
						"other/xbackend is not supported",
				),
			},
		},
		{
			name:               "an invalid backendRef to a missing XBackend only reports the validation error",
			ref:                invalidWeightRef,
			referencedBackends: map[types.NamespacedName]*ReferencedBackend{},
			expectedBackend: BackendRef{
				Valid:              false,
				Weight:             0,
				IsBackend:          true,
				InvalidForGateways: map[types.NamespacedName]conditions.Condition{},
			},
			expectedConditions: []conditions.Condition{
				conditions.NewRouteBackendRefUnsupportedValue(
					"spec.rules[0].backendRefs[0].weight: Invalid value: -1: must be in the range [0, 1000000]",
				),
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			routes := createBackendHTTPRoute(
				types.NamespacedName{Namespace: "test", Name: "route"},
				types.NamespacedName{Namespace: "test", Name: "gw"},
				test.ref,
			)
			route := routes[RouteKey{
				NamespacedName: types.NamespacedName{Namespace: "test", Name: "route"},
				RouteType:      RouteTypeHTTP,
			}]
			route.Spec.Rules[0].ValidMatches = true
			route.Spec.Rules[0].Filters.Valid = true

			addBackendRefsToRules(route, refGrantResolver, map[types.NamespacedName]*v1.Service{}, nil,
				test.referencedBackends, nil, FeatureFlags{Experimental: true})

			g.Expect(route.Spec.Rules[0].BackendRefs).To(HaveLen(1))
			g.Expect(helpers.Diff(test.expectedBackend, route.Spec.Rules[0].BackendRefs[0])).To(BeEmpty())
			g.Expect(route.Conditions).To(Equal(test.expectedConditions))
			g.Expect(route.Spec.Rules[0].BackendRefs[0].ServicePortReference()).To(Equal(test.expectedPortRef))
		})
	}
}

func TestAddBackendRefsToRulesWithBackendsWithoutExperimentalFeatures(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	backendGroupAndKind := helpers.GetPointer(apisx.GroupName)
	backendKind := helpers.GetPointer(kinds.Backend)

	routes := createBackendHTTPRoute(
		types.NamespacedName{Namespace: "test", Name: "route"},
		types.NamespacedName{Namespace: "test", Name: "gw"},
		createBackendResourceRef(nil, backendGroupAndKind, backendKind),
	)
	route := routes[RouteKey{
		NamespacedName: types.NamespacedName{Namespace: "test", Name: "route"},
		RouteType:      RouteTypeHTTP,
	}]
	route.Spec.Rules[0].ValidMatches = true
	route.Spec.Rules[0].Filters.Valid = true

	addBackendRefsToRules(route, newReferenceGrantResolver(nil), map[types.NamespacedName]*v1.Service{}, nil,
		map[types.NamespacedName]*ReferencedBackend{}, nil, FeatureFlags{})

	backend := route.Spec.Rules[0].BackendRefs[0]
	g.Expect(backend.Valid).To(BeFalse())
	g.Expect(backend.IsBackend).To(BeTrue())
	g.Expect(backend.ServicePortReference()).To(BeEmpty())
	g.Expect(route.Conditions).To(HaveLen(1))
	g.Expect(route.Conditions[0].Type).To(Equal(string(gatewayv1.RouteConditionResolvedRefs)))
	g.Expect(route.Conditions[0].Reason).To(Equal(string(gatewayv1.RouteReasonInvalidKind)))
}

func TestBuildL4RoutesRejectBackendRefs(t *testing.T) {
	t.Parallel()

	gwNsName := types.NamespacedName{Namespace: "test", Name: "gateway"}
	gws := map[types.NamespacedName]*Gateway{
		gwNsName: {
			Source: &gatewayv1.Gateway{
				ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "gateway"},
			},
			Valid: true,
		},
	}

	parentRefs := []gatewayv1.ParentReference{{
		Namespace:   helpers.GetPointer(gatewayv1.Namespace(gwNsName.Namespace)),
		Name:        gatewayv1.ObjectName(gwNsName.Name),
		SectionName: helpers.GetPointer[gatewayv1.SectionName]("l1"),
		Kind:        helpers.GetPointer[gatewayv1.Kind](kinds.Gateway),
	}}

	refGrantResolver := func(_ toResource) bool { return true }

	backendRef := gatewayv1.BackendRef{
		BackendObjectReference: gatewayv1.BackendObjectReference{
			Name:  gatewayv1.ObjectName(backendNsName.Name),
			Group: helpers.GetPointer[gatewayv1.Group](apisx.GroupName),
			Kind:  helpers.GetPointer[gatewayv1.Kind](kinds.Backend),
		},
	}

	services := map[types.NamespacedName]*v1.Service{
		backendNsName: {
			ObjectMeta: metav1.ObjectMeta{Namespace: backendNsName.Namespace, Name: backendNsName.Name},
			Spec:       v1.ServiceSpec{Ports: []v1.ServicePort{{Port: 80}}},
		},
	}

	expectedBackendRef := BackendRef{
		Valid:              false,
		InvalidForGateways: map[types.NamespacedName]conditions.Condition{},
	}
	expectedCond := conditions.NewRouteBackendRefInvalidKind(
		`spec.rules[0].backendRefs[0].group: Unsupported value: "gateway.networking.x-k8s.io": supported values: "core", ""`,
	)

	assertRejected := func(g *WithT, route *L4Route) {
		g.Expect(route).ToNot(BeNil())
		g.Expect(route.Spec.BackendRefs).To(HaveLen(1))
		g.Expect(route.Spec.BackendRefs[0]).To(Equal(expectedBackendRef))
		g.Expect(route.Conditions).To(ContainElement(expectedCond))
	}

	t.Run("TLSRoute", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		tr := &gatewayv1.TLSRoute{
			ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "tlsroute"},
			Spec: gatewayv1.TLSRouteSpec{
				CommonRouteSpec: gatewayv1.CommonRouteSpec{ParentRefs: parentRefs},
				Rules: []gatewayv1.TLSRouteRule{
					{BackendRefs: []gatewayv1.BackendRef{backendRef}},
				},
			},
		}

		assertRejected(g, buildTLSRoute(tr, gws, services, nil, refGrantResolver, nil))
	})

	t.Run("TCPRoute", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		tr := &gatewayv1.TCPRoute{
			ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "tcproute"},
			Spec: gatewayv1.TCPRouteSpec{
				CommonRouteSpec: gatewayv1.CommonRouteSpec{ParentRefs: parentRefs},
				Rules: []gatewayv1.TCPRouteRule{
					{BackendRefs: []gatewayv1.BackendRef{backendRef}},
				},
			},
		}

		assertRejected(g, buildTCPRoute(tr, gws, services, refGrantResolver, nil))
	})

	t.Run("UDPRoute", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		ur := &gatewayv1.UDPRoute{
			ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "udproute"},
			Spec: gatewayv1.UDPRouteSpec{
				CommonRouteSpec: gatewayv1.CommonRouteSpec{ParentRefs: parentRefs},
				Rules: []gatewayv1.UDPRouteRule{
					{BackendRefs: []gatewayv1.BackendRef{backendRef}},
				},
			},
		}

		assertRejected(g, buildUDPRoute(ur, gws, services, refGrantResolver, nil))
	})
}

func TestValidateBackendTLS(t *testing.T) {
	t.Parallel()

	caCertPEM := []byte(`-----BEGIN CERTIFICATE-----
MIIDSDCCAjACCQDKWvrpwiIyCDANBgkqhkiG9w0BAQsFADBmMQswCQYDVQQGEwJV
UzELMAkGA1UECAwCQ0ExFjAUBgNVBAcMDVNhbiBGcmFuc2lzY28xDjAMBgNVBAoM
BU5HSU5YMQwwCgYDVQQLDANLSUMxFDASBgNVBAMMC2V4YW1wbGUuY29tMB4XDTIw
MTExMjIxMjg0MloXDTMwMTExMDIxMjg0MlowZjELMAkGA1UEBhMCVVMxCzAJBgNV
BAgMAkNBMRYwFAYDVQQHDA1TYW4gRnJhbnNpc2NvMQ4wDAYDVQQKDAVOR0lOWDEM
MAoGA1UECwwDS0lDMRQwEgYDVQQDDAtleGFtcGxlLmNvbTCCASIwDQYJKoZIhvcN
AQEBBQADggEPADCCAQoCggEBAMrlKMqrHfMR4mgaL2zZG2DYYfKCFVmINjlYuOeC
FDTcRgQKtu2YcCxZYBADwHZxEf6NIKtVsMWLhSNS/Nc0BmtiQM/IExhlCiDC6Sl8
ONrI3w7qJzN6IUERB6tVlQt07rgM0V26UTYu0Ikv1Y8trfLYPZckzBkorQjpcium
qoP2BJf4yyc9LqpxtlWKxelkunVL5ijMEzpj9gEE26TEHbsdEbhoR8g0OeHZqH7e
mXCnSIBR0A/o/s6noGNX+F19lY7Tgw77jOuQQ5Ysi+7nhN2lKvcC819RX7oMpgvt
V5B3nI0mF6BaznjeTs4yQcr1Sm3UTVBwX9ZuvL7RbIXkUm8CAwEAATANBgkqhkiG
9w0BAQsFAAOCAQEAgm04w6OIWGj6tka9ccccnblF0oZzeEAIywjvR5sDcPdvLIeM
eesJy6rFH4DBmMygpcIxJGrSOzZlF3LMvw7zK4stqNtm1HiprF8bzxfTffVYncg6
hVKErHtZ2FZRj/2TMJ01aRDZSuVbL6UJiokpU6xxT7yy0dFZkKrjUR349gKxRqJw
Am2as0bhi51EqK1GEx3m4c0un2vNh5qP2hv6e/Qze6P96vefNaSk9QMFfuB1kSAk
fGpkiL7bjmjnhKwAmf8jDWDZltB6S56Qy2QjPR8JoOusbYxar4c6EcIwVHv6mdgP
yZxWqQsgtSfFx+Pwon9IPKuq0jQYgeZPSxRMLA==
-----END CERTIFICATE-----
`)

	caConfigMap := &v1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "ca-configmap"},
		Data:       map[string]string{"ca.crt": string(caCertPEM)},
	}
	tlsKeyPEM := []byte(`-----BEGIN RSA PRIVATE KEY-----
MIIEowIBAAKCAQEAqeip+7MvNadI7if3MpPrwgJpbH47RTNprmTStCrXnKhtn41k
G+ecUNWBQNlzksBwGL0ncCNo2a7lvKl1wi9q2+AmQhccKVRAq3MXY5t7XlYkV1bG
CJpiRzz0skIKYqG7Pcew5S3OiAQNGY1DspdD6hvUiXsTFe91iCGuaw1Uhdq+JEpG
wI+A3I+y13hZVVx9iOV8FwqbQp+uyQoONn/pPMIM3EVafF2ZGVmVY8KvUVCg15hQ
dmMjdVxFnWdHsEbimFCZbJuvdrJDqykI9L5KD5+NRBP/k2lRKai00aFGN684Ow5H
c33QYsxTtnbDzRcdgltI15DS7yqNuQmazoVwBwIDAQABAoIBAQCPSdSYnQtSPyql
FfVFpTOsoOYRhf8sI+ibFxIOuRauWehhJxdm5RORpAzmCLyL5VhjtJme223gLrw2
N99EjUKb/VOmZuDsBc6oCF6QNR58dz8cnORTewcotsJR1pn1hhlnR5HqJJBJask1
ZEnUQfcXZrL94lo9JH3E+Uqjo1FFs8xxE8woPBqjZsV7pRUZgC3LhxnwLSExyFo4
cxb9SOG5OmAJozStFoQ2GJOes8rJ5qfdvytgg9xbLaQL/x0kpQ62BoFMBDdqOePW
KfP5zZ6/07/vpj48yA1Q32PzobubsBLd3Kcn32jfm1E7prtWl+JeOFiOznBQFJbN
4qPVRz5hAoGBANtWyxhNCSLu4P+XgKyckljJ6F5668fNj5CzgFRqJ09zn0TlsNro
FTLZcxDqnR3HPYM42JERh2J/qDFZynRQo3cg3oeivUdBVGY8+FI1W0qdub/L9+yu
edOZTQ5XmGGp6r6jexymcJim/OsB3ZnYOpOrlD7SPmBvzNLk4MF6gxbXAoGBAMZO
0p6HbBmcP0tjFXfcKE77ImLm0sAG4uHoUx0ePj/2qrnTnOBBNE4MvgDuTJzy+caU
k8RqmdHCbHzTe6fzYq/9it8sZ77KVN1qkbIcuc+RTxA9nNh1TjsRne74Z0j1FCLk
hHcqH0ri7PYSKHTE8FvFCxZYdbuB84CmZihvxbpRAoGAIbjqaMYPTYuklCda5S79
YSFJ1JzZe1Kja//tDw1zFcgVCKa31jAwciz0f/lSRq3HS1GGGmezhPVTiqLfeZqc
R0iKbhgbOcVVkJJ3K0yAyKwPTumxKHZ6zImZS0c0am+RY9YGq5T7YrzpzcfvpiOU
ffe3RyFT7cfCmfoOhDCtzukCgYB30oLC1RLFOrqn43vCS51zc5zoY44uBzspwwYN
TwvP/ExWMf3VJrDjBCH+T/6sysePbJEImlzM+IwytFpANfiIXEt/48Xf60Nx8gWM
uHyxZZx/NKtDw0V8vX1POnq2A5eiKa+8jRARYKJLYNdfDuwolxvG6bZhkPi/4EtT
3Y18sQKBgHtKbk+7lNJVeswXE5cUG6EDUsDe/2Ua7fXp7FcjqBEoap1LSw+6TXp0
ZgrmKE8ARzM47+EJHUviiq/nupE15g0kJW3syhpU9zZLO7ltB0KIkO9ZRcmUjo8Q
cpLlHMAqbLJ8WYGJCkhiWxyal6hYTyWY4cVkC0xtTl/hUE9IeNKo
-----END RSA PRIVATE KEY-----`)

	tlsCertPEM := []byte(`-----BEGIN CERTIFICATE-----
MIIDLjCCAhYCCQDAOF9tLsaXWjANBgkqhkiG9w0BAQsFADBaMQswCQYDVQQGEwJV
UzELMAkGA1UECAwCQ0ExITAfBgNVBAoMGEludGVybmV0IFdpZGdpdHMgUHR5IEx0
ZDEbMBkGA1UEAwwSY2FmZS5leGFtcGxlLmNvbSAgMB4XDTE4MDkxMjE2MTUzNVoX
DTIzMDkxMTE2MTUzNVowWDELMAkGA1UEBhMCVVMxCzAJBgNVBAgMAkNBMSEwHwYD
VQQKDBhJbnRlcm5ldCBXaWRnaXRzIFB0eSBMdGQxGTAXBgNVBAMMEGNhZmUuZXhh
bXBsZS5jb20wggEiMA0GCSqGSIb3DQEBAQUAA4IBDwAwggEKAoIBAQCp6Kn7sy81
p0juJ/cyk+vCAmlsfjtFM2muZNK0KtecqG2fjWQb55xQ1YFA2XOSwHAYvSdwI2jZ
ruW8qXXCL2rb4CZCFxwpVECrcxdjm3teViRXVsYImmJHPPSyQgpiobs9x7DlLc6I
BA0ZjUOyl0PqG9SJexMV73WIIa5rDVSF2r4kSkbAj4Dcj7LXeFlVXH2I5XwXCptC
n67JCg42f+k8wgzcRVp8XZkZWZVjwq9RUKDXmFB2YyN1XEWdZ0ewRuKYUJlsm692
skOrKQj0vkoPn41EE/+TaVEpqLTRoUY3rzg7DkdzfdBizFO2dsPNFx2CW0jXkNLv
Ko25CZrOhXAHAgMBAAEwDQYJKoZIhvcNAQELBQADggEBAKHFCcyOjZvoHswUBMdL
RdHIb383pWFynZq/LuUovsVA58B0Cg7BEfy5vWVVrq5RIkv4lZ81N29x21d1JH6r
jSnQx+DXCO/TJEV5lSCUpIGzEUYaUPgRyjsM/NUdCJ8uHVhZJ+S6FA+CnOD9rn2i
ZBePCI5rHwEXwnnl8ywij3vvQ5zHIuyBglWr/Qyui9fjPpwWUvUm4nv5SMG9zCV7
PpuwvuatqjO1208BjfE/cZHIg8Hw9mvW9x9C+IQMIMDE7b/g6OcK7LGTLwlFxvA8
7WjEequnayIphMhKRXVf1N349eN98Ez38fOTHTPbdJjFA/PcC+Gyme+iGt5OQdFh
yRE=
-----END CERTIFICATE-----`)

	clientSecret := &v1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "client-secret"},
		Type:       v1.SecretTypeTLS,
		Data: map[string][]byte{
			v1.TLSCertKey:       tlsCertPEM,
			v1.TLSPrivateKeyKey: tlsKeyPEM,
		},
	}

	caSecret := &v1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "ca-secret"},
		Type:       v1.SecretTypeOpaque,
		Data:       map[string][]byte{"ca.crt": caCertPEM},
	}

	caResources := map[resolver.ResourceKey]client.Object{
		{
			NamespacedName: types.NamespacedName{Namespace: "test", Name: "ca-configmap"},
			ResourceType:   resolver.ResourceTypeConfigMap,
		}: caConfigMap,
	}
	caSecretResources := map[resolver.ResourceKey]client.Object{
		{
			NamespacedName: types.NamespacedName{Namespace: "test", Name: "ca-secret"},
			ResourceType:   resolver.ResourceTypeSecret,
		}: caSecret,
	}
	caAndClientResources := map[resolver.ResourceKey]client.Object{
		{
			NamespacedName: types.NamespacedName{Namespace: "test", Name: "ca-configmap"},
			ResourceType:   resolver.ResourceTypeConfigMap,
		}: caConfigMap,
		{
			NamespacedName: types.NamespacedName{Namespace: "test", Name: "client-secret"},
			ResourceType:   resolver.ResourceTypeSecret,
		}: clientSecret,
	}

	tests := []struct {
		name             string
		backend          *apisx.XBackend
		res              resolver.Resolver
		expectTLS        *BackendTLSConfig
		expectErrMsg     string
		expectErrContain string
	}{
		{
			name:    "nil TLS returns no config",
			backend: createBackend(backendNsName, apisx.BackendTypeEndpointSelector, nil),
			res:     resolver.NewResourceResolver(nil),
		},
		{
			name: "mode None returns no config",
			backend: func() *apisx.XBackend {
				b := createBackend(backendNsName, apisx.BackendTypeEndpointSelector, nil)
				b.Spec.TLS = &apisx.BackendTLS{Mode: apisx.BackendTLSModeNone}
				return b
			}(),
			res: resolver.NewResourceResolver(nil),
		},
		{
			name: "ServerOnly without Validation",
			backend: func() *apisx.XBackend {
				b := createBackend(backendNsName, apisx.BackendTypeEndpointSelector, nil)
				b.Spec.TLS = &apisx.BackendTLS{Mode: apisx.BackendTLSModeServerOnly}
				return b
			}(),
			res:          resolver.NewResourceResolver(nil),
			expectErrMsg: "spec.tls.validation must be set when TLS mode is ServerOnly or ClientAndServer",
		},
		{
			name: "ServerOnly with empty hostname",
			backend: func() *apisx.XBackend {
				b := createBackend(backendNsName, apisx.BackendTypeEndpointSelector, nil)
				b.Spec.TLS = &apisx.BackendTLS{
					Mode: apisx.BackendTLSModeServerOnly,
					Validation: &gatewayv1.BackendTLSPolicyValidation{
						Hostname:          "",
						CACertificateRefs: []gatewayv1.LocalObjectReference{{Kind: "ConfigMap", Name: "ca-configmap"}},
					},
				}
				return b
			}(),
			res:              resolver.NewResourceResolver(caResources),
			expectErrContain: "Invalid Backend TLS hostname",
		},
		{
			name: "ServerOnly with valid CA ConfigMap ref",
			backend: func() *apisx.XBackend {
				b := createBackend(backendNsName, apisx.BackendTypeEndpointSelector, nil)
				b.Spec.TLS = &apisx.BackendTLS{
					Mode: apisx.BackendTLSModeServerOnly,
					Validation: &gatewayv1.BackendTLSPolicyValidation{
						Hostname:          "backend.example.com",
						CACertificateRefs: []gatewayv1.LocalObjectReference{{Kind: "ConfigMap", Name: "ca-configmap"}},
					},
				}
				return b
			}(),
			res: resolver.NewResourceResolver(caResources),
			expectTLS: &BackendTLSConfig{
				CaCertRef: types.NamespacedName{Namespace: "test", Name: "ca-configmap"},
				Hostname:  "backend.example.com",
			},
		},
		{
			name: "ServerOnly with valid CA Secret ref",
			backend: func() *apisx.XBackend {
				b := createBackend(backendNsName, apisx.BackendTypeEndpointSelector, nil)
				b.Spec.TLS = &apisx.BackendTLS{
					Mode: apisx.BackendTLSModeServerOnly,
					Validation: &gatewayv1.BackendTLSPolicyValidation{
						Hostname:          "backend.example.com",
						CACertificateRefs: []gatewayv1.LocalObjectReference{{Kind: "Secret", Name: "ca-secret"}},
					},
				}
				return b
			}(),
			res: resolver.NewResourceResolver(caSecretResources),
			expectTLS: &BackendTLSConfig{
				CaCertRef: types.NamespacedName{Namespace: "test", Name: "ca-secret"},
				Hostname:  "backend.example.com",
			},
		},
		{
			name: "ServerOnly with missing CA Secret",
			backend: func() *apisx.XBackend {
				b := createBackend(backendNsName, apisx.BackendTypeEndpointSelector, nil)
				b.Spec.TLS = &apisx.BackendTLS{
					Mode: apisx.BackendTLSModeServerOnly,
					Validation: &gatewayv1.BackendTLSPolicyValidation{
						Hostname:          "backend.example.com",
						CACertificateRefs: []gatewayv1.LocalObjectReference{{Kind: "Secret", Name: "missing"}},
					},
				}
				return b
			}(),
			res:              resolver.NewResourceResolver(nil),
			expectErrContain: "Invalid Backend TLS CA certificate",
		},
		{
			name: "ServerOnly with wellKnownCACertificates System",
			backend: func() *apisx.XBackend {
				b := createBackend(backendNsName, apisx.BackendTypeEndpointSelector, nil)
				sys := gatewayv1.WellKnownCACertificatesSystem
				b.Spec.TLS = &apisx.BackendTLS{
					Mode: apisx.BackendTLSModeServerOnly,
					Validation: &gatewayv1.BackendTLSPolicyValidation{
						Hostname:                "backend.example.com",
						WellKnownCACertificates: &sys,
					},
				}
				return b
			}(),
			res: resolver.NewResourceResolver(nil),
			expectTLS: &BackendTLSConfig{
				Hostname:         "backend.example.com",
				WellKnownCACerts: true,
			},
		},
		{
			name: "ServerOnly without CA refs or wellKnown",
			backend: func() *apisx.XBackend {
				b := createBackend(backendNsName, apisx.BackendTypeEndpointSelector, nil)
				b.Spec.TLS = &apisx.BackendTLS{
					Mode:       apisx.BackendTLSModeServerOnly,
					Validation: &gatewayv1.BackendTLSPolicyValidation{Hostname: "backend.example.com"},
				}
				return b
			}(),
			res:          resolver.NewResourceResolver(nil),
			expectErrMsg: "spec.tls.validation: Either CACertificateRefs or WellKnownCACertificates must be specified",
		},
		{
			name: "ServerOnly with missing CA ConfigMap",
			backend: func() *apisx.XBackend {
				b := createBackend(backendNsName, apisx.BackendTypeEndpointSelector, nil)
				b.Spec.TLS = &apisx.BackendTLS{
					Mode: apisx.BackendTLSModeServerOnly,
					Validation: &gatewayv1.BackendTLSPolicyValidation{
						Hostname:          "backend.example.com",
						CACertificateRefs: []gatewayv1.LocalObjectReference{{Kind: "ConfigMap", Name: "missing"}},
					},
				}
				return b
			}(),
			res:              resolver.NewResourceResolver(nil),
			expectErrContain: "Invalid Backend TLS CA certificate",
		},
		{
			name: "ClientAndServer with valid config",
			backend: func() *apisx.XBackend {
				b := createBackend(backendNsName, apisx.BackendTypeEndpointSelector, nil)
				b.Spec.TLS = &apisx.BackendTLS{
					Mode: apisx.BackendTLSModeClientAndServer,
					Validation: &gatewayv1.BackendTLSPolicyValidation{
						Hostname:          "backend.example.com",
						CACertificateRefs: []gatewayv1.LocalObjectReference{{Kind: "ConfigMap", Name: "ca-configmap"}},
					},
					ClientCertificateRef: &gatewayv1.SecretObjectReference{Name: "client-secret"},
				}
				return b
			}(),
			res: resolver.NewResourceResolver(caAndClientResources),
			expectTLS: &BackendTLSConfig{
				CaCertRef:     types.NamespacedName{Namespace: "test", Name: "ca-configmap"},
				ClientCertRef: types.NamespacedName{Namespace: "test", Name: "client-secret"},
				Hostname:      "backend.example.com",
			},
		},
		{
			name: "caCertificateRefs with unsupported kind",
			backend: func() *apisx.XBackend {
				b := createBackend(backendNsName, apisx.BackendTypeEndpointSelector, nil)
				b.Spec.TLS = &apisx.BackendTLS{
					Mode: apisx.BackendTLSModeServerOnly,
					Validation: &gatewayv1.BackendTLSPolicyValidation{
						Hostname:          "backend.example.com",
						CACertificateRefs: []gatewayv1.LocalObjectReference{{Kind: "Deployment", Name: "ca-configmap"}},
					},
				}
				return b
			}(),
			res:              resolver.NewResourceResolver(nil),
			expectErrContain: "Invalid Backend TLS config",
		},
		{
			name: "caCertificateRefs with unsupported group",
			backend: func() *apisx.XBackend {
				b := createBackend(backendNsName, apisx.BackendTypeEndpointSelector, nil)
				b.Spec.TLS = &apisx.BackendTLS{
					Mode: apisx.BackendTLSModeServerOnly,
					Validation: &gatewayv1.BackendTLSPolicyValidation{
						Hostname:          "backend.example.com",
						CACertificateRefs: []gatewayv1.LocalObjectReference{{Kind: "ConfigMap", Group: "apps", Name: "ca-configmap"}},
					},
				}
				return b
			}(),
			res:              resolver.NewResourceResolver(nil),
			expectErrContain: "Invalid Backend TLS config",
		},
		{
			name: "clientCertificateRef with unsupported kind",
			backend: func() *apisx.XBackend {
				b := createBackend(backendNsName, apisx.BackendTypeEndpointSelector, nil)
				b.Spec.TLS = &apisx.BackendTLS{
					Mode: apisx.BackendTLSModeClientAndServer,
					Validation: &gatewayv1.BackendTLSPolicyValidation{
						Hostname:          "backend.example.com",
						CACertificateRefs: []gatewayv1.LocalObjectReference{{Kind: "ConfigMap", Name: "ca-configmap"}},
					},
					ClientCertificateRef: &gatewayv1.SecretObjectReference{
						Kind: helpers.GetPointer[gatewayv1.Kind]("Deployment"),
						Name: "client-secret",
					},
				}
				return b
			}(),
			res:              resolver.NewResourceResolver(caResources),
			expectErrContain: "Invalid Backend TLS client certificate",
		},
		{
			name: "clientCertificateRef with unsupported group",
			backend: func() *apisx.XBackend {
				b := createBackend(backendNsName, apisx.BackendTypeEndpointSelector, nil)
				b.Spec.TLS = &apisx.BackendTLS{
					Mode: apisx.BackendTLSModeClientAndServer,
					Validation: &gatewayv1.BackendTLSPolicyValidation{
						Hostname:          "backend.example.com",
						CACertificateRefs: []gatewayv1.LocalObjectReference{{Kind: "ConfigMap", Name: "ca-configmap"}},
					},
					ClientCertificateRef: &gatewayv1.SecretObjectReference{
						Group: helpers.GetPointer[gatewayv1.Group]("apps"),
						Name:  "client-secret",
					},
				}
				return b
			}(),
			res:              resolver.NewResourceResolver(caResources),
			expectErrContain: "Invalid Backend TLS client certificate",
		},
		{
			name: "ClientAndServer with cross-namespace clientCertificateRef",
			backend: func() *apisx.XBackend {
				b := createBackend(backendNsName, apisx.BackendTypeEndpointSelector, nil)
				b.Spec.TLS = &apisx.BackendTLS{
					Mode: apisx.BackendTLSModeClientAndServer,
					Validation: &gatewayv1.BackendTLSPolicyValidation{
						Hostname:          "backend.example.com",
						CACertificateRefs: []gatewayv1.LocalObjectReference{{Kind: "ConfigMap", Name: "ca-configmap"}},
					},
					ClientCertificateRef: &gatewayv1.SecretObjectReference{
						Namespace: helpers.GetPointer[gatewayv1.Namespace]("other-namespace"),
						Name:      "client-secret",
					},
				}
				return b
			}(),
			res:              resolver.NewResourceResolver(caResources),
			expectErrContain: "cross-namespace secret references are not supported",
		},
		{
			name: "ClientAndServer without clientCertificateRef",
			backend: func() *apisx.XBackend {
				b := createBackend(backendNsName, apisx.BackendTypeEndpointSelector, nil)
				b.Spec.TLS = &apisx.BackendTLS{
					Mode: apisx.BackendTLSModeClientAndServer,
					Validation: &gatewayv1.BackendTLSPolicyValidation{
						Hostname:          "backend.example.com",
						CACertificateRefs: []gatewayv1.LocalObjectReference{{Kind: "ConfigMap", Name: "ca-configmap"}},
					},
				}
				return b
			}(),
			res:          resolver.NewResourceResolver(caResources),
			expectErrMsg: "spec.tls.clientCertificateRef must be set when TLS mode is ClientAndServer",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			tlsCfg, errMsg := validateBackendTLS(test.backend, test.res)

			if test.expectErrMsg != "" {
				g.Expect(errMsg).To(Equal(test.expectErrMsg))
				g.Expect(tlsCfg).To(BeNil())
				return
			}
			if test.expectErrContain != "" {
				g.Expect(errMsg).To(ContainSubstring(test.expectErrContain))
				g.Expect(tlsCfg).To(BeNil())
				return
			}

			g.Expect(errMsg).To(BeEmpty())
			if test.expectTLS == nil {
				g.Expect(tlsCfg).To(BeNil())
			} else {
				g.Expect(tlsCfg).To(Equal(test.expectTLS))
			}
		})
	}
}
