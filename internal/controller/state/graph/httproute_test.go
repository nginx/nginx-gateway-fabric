package graph

import (
	"errors"
	"fmt"
	"testing"

	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"sigs.k8s.io/controller-runtime/pkg/client"
	inference "sigs.k8s.io/gateway-api-inference-extension/api/v1"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	ngfAPI "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	ngfvalidation "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/validation"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/conditions"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/mirror"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/validation"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/validation/validationfakes"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/kinds"
)

func TestValidateExternalAuthConflicts(t *testing.T) {
	t.Parallel()

	maxSize := ngfAPI.Size("1024")
	port := gatewayv1.PortNumber(80)

	createRoute := func(filters []Filter, filtersValid bool, policies []*Policy) map[RouteKey]*L7Route {
		return map[RouteKey]*L7Route{
			{NamespacedName: types.NamespacedName{Namespace: "default", Name: "route1"}}: {
				Spec: L7RouteSpec{
					Rules: []RouteRule{
						{
							Filters: RouteRuleFilters{
								Valid:   filtersValid,
								Filters: filters,
							},
						},
					},
				},
				Policies: policies,
			},
		}
	}

	extAuthFilterWithBody := Filter{
		FilterType: FilterExternalAuth,
		ExternalAuth: &gatewayv1.HTTPExternalAuthFilter{
			ExternalAuthProtocol: gatewayv1.HTTPRouteExternalAuthHTTPProtocol,
			BackendRef: gatewayv1.BackendObjectReference{
				Name: "auth-svc",
				Port: &port,
			},
			ForwardBody: &gatewayv1.ForwardBodyConfig{
				MaxSize: 1024,
			},
		},
	}

	extAuthFilterWithoutBody := Filter{
		FilterType: FilterExternalAuth,
		ExternalAuth: &gatewayv1.HTTPExternalAuthFilter{
			ExternalAuthProtocol: gatewayv1.HTTPRouteExternalAuthHTTPProtocol,
			BackendRef: gatewayv1.BackendObjectReference{
				Name: "auth-svc",
				Port: &port,
			},
		},
	}

	cspWithBodyMaxSize := &Policy{
		Source: &ngfAPI.ClientSettingsPolicy{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "default",
				Name:      "csp1",
			},
			Spec: ngfAPI.ClientSettingsPolicySpec{
				Body: &ngfAPI.ClientBody{
					MaxSize: &maxSize,
				},
			},
		},
		Valid: true,
	}

	cspWithoutBodyMaxSize := &Policy{
		Source: &ngfAPI.ClientSettingsPolicy{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "default",
				Name:      "csp2",
			},
			Spec: ngfAPI.ClientSettingsPolicySpec{},
		},
		Valid: true,
	}

	tests := []struct {
		routes               map[RouteKey]*L7Route
		name                 string
		expectConditionCount int
		expectFiltersValid   bool
	}{
		{
			name: "no conflict when ExternalAuth has forwardBody but no ClientSettingsPolicy with body.maxSize",
			routes: createRoute(
				[]Filter{extAuthFilterWithBody},
				true,
				[]*Policy{cspWithoutBodyMaxSize},
			),
			expectFiltersValid:   true,
			expectConditionCount: 0,
		},
		{
			name: "no conflict when ExternalAuth has no forwardBody and ClientSettingsPolicy has body.maxSize",
			routes: createRoute(
				[]Filter{extAuthFilterWithoutBody},
				true,
				[]*Policy{cspWithBodyMaxSize},
			),
			expectFiltersValid:   true,
			expectConditionCount: 0,
		},
		{
			name: "conflict when ExternalAuth has forwardBody.maxSize and ClientSettingsPolicy has body.maxSize",
			routes: createRoute(
				[]Filter{extAuthFilterWithBody},
				true,
				[]*Policy{cspWithBodyMaxSize},
			),
			expectFiltersValid:   false,
			expectConditionCount: 1,
		},
		{
			name: "skips rules with already invalid filters",
			routes: createRoute(
				[]Filter{extAuthFilterWithBody},
				false,
				[]*Policy{cspWithBodyMaxSize},
			),
			expectFiltersValid:   false,
			expectConditionCount: 0,
		},
		{
			name: "invalid ClientSettingsPolicy does not trigger conflict even with forwardBody.maxSize",
			routes: createRoute(
				[]Filter{extAuthFilterWithBody},
				true,
				[]*Policy{
					{
						Source: &ngfAPI.ClientSettingsPolicy{
							ObjectMeta: metav1.ObjectMeta{
								Namespace: "default",
								Name:      "invalid-csp",
							},
							Spec: ngfAPI.ClientSettingsPolicySpec{
								Body: &ngfAPI.ClientBody{
									MaxSize: &maxSize,
								},
							},
						},
						Valid: false,
					},
				},
			),
			expectFiltersValid:   true,
			expectConditionCount: 0,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			g := NewWithT(t)
			validateExternalAuthConflicts(test.routes)

			if len(test.routes) == 0 {
				return
			}

			for _, route := range test.routes {
				g.Expect(route.Spec.Rules[0].Filters.Valid).To(Equal(test.expectFiltersValid))
				g.Expect(route.Conditions).To(HaveLen(test.expectConditionCount))
			}
		})
	}
}

const (
	sectionNameOfCreateHTTPRoute = "test-section"
	emptyPathType                = "/empty-type"
	emptyPathValue               = "/empty-value"
)

func createHTTPRoute(
	name string,
	refName string,
	hostname gatewayv1.Hostname,
	parentRefKind gatewayv1.Kind,
	paths ...string,
) *gatewayv1.HTTPRoute {
	rules := make([]gatewayv1.HTTPRouteRule, 0, len(paths))
	pathType := helpers.GetPointer(gatewayv1.PathMatchPathPrefix)

	for _, path := range paths {
		if path == emptyPathType {
			pathType = nil
		}
		pathValue := helpers.GetPointer(path)
		if path == emptyPathValue {
			pathValue = nil
		}
		rules = append(rules, gatewayv1.HTTPRouteRule{
			Matches: []gatewayv1.HTTPRouteMatch{
				{
					Path: &gatewayv1.HTTPPathMatch{
						Type:  pathType,
						Value: pathValue,
					},
				},
			},
			BackendRefs: []gatewayv1.HTTPBackendRef{
				{
					BackendRef: gatewayv1.BackendRef{
						BackendObjectReference: gatewayv1.BackendObjectReference{
							Kind: helpers.GetPointer[gatewayv1.Kind](kinds.Service),
							Name: "backend",
							Port: helpers.GetPointer[gatewayv1.PortNumber](80),
						},
					},
					Filters: []gatewayv1.HTTPRouteFilter{
						{
							Type: gatewayv1.HTTPRouteFilterExtensionRef,
						},
					},
				},
			},
		})
	}

	return &gatewayv1.HTTPRoute{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "test",
			Name:      name,
		},
		Spec: gatewayv1.HTTPRouteSpec{
			CommonRouteSpec: gatewayv1.CommonRouteSpec{
				ParentRefs: []gatewayv1.ParentReference{
					{
						Namespace:   helpers.GetPointer[gatewayv1.Namespace]("test"),
						Name:        gatewayv1.ObjectName(refName),
						SectionName: helpers.GetPointer[gatewayv1.SectionName](sectionNameOfCreateHTTPRoute),
						Kind:        helpers.GetPointer(parentRefKind),
					},
				},
			},
			Hostnames: []gatewayv1.Hostname{hostname},
			Rules:     rules,
		},
	}
}

func addElementsToPath(
	hr *gatewayv1.HTTPRoute,
	path string,
	filter gatewayv1.HTTPRouteFilter,
	sp *gatewayv1.SessionPersistence,
) {
	for i := range hr.Spec.Rules {
		for _, match := range hr.Spec.Rules[i].Matches {
			if match.Path == nil {
				panic("unexpected nil path")
			}
			if *match.Path.Value == path {
				hr.Spec.Rules[i].Filters = append(hr.Spec.Rules[i].Filters, filter)

				if sp != nil {
					//nolint:staticcheck // deprecated field, GEP-4894
					hr.Spec.Rules[i].SessionPersistence = sp
				}
			}
		}
	}
}

var expRouteBackendRef = RouteBackendRef{
	BackendRef: gatewayv1.BackendRef{
		BackendObjectReference: gatewayv1.BackendObjectReference{
			Kind: helpers.GetPointer[gatewayv1.Kind](kinds.Service),
			Name: "backend",
			Port: helpers.GetPointer[gatewayv1.PortNumber](80),
		},
	},
	Filters: []any{
		gatewayv1.HTTPRouteFilter{
			Type: gatewayv1.HTTPRouteFilterExtensionRef,
		},
	},
}

func createInferencePoolBackend(name, namespace string) gatewayv1.BackendRef {
	return gatewayv1.BackendRef{
		BackendObjectReference: gatewayv1.BackendObjectReference{
			Group:     helpers.GetPointer[gatewayv1.Group](inferenceAPIGroup),
			Kind:      helpers.GetPointer[gatewayv1.Kind](kinds.InferencePool),
			Name:      gatewayv1.ObjectName(name),
			Namespace: helpers.GetPointer(gatewayv1.Namespace(namespace)),
		},
	}
}

func getExpRouteBackendRefForPath(spIdx string, sessionName string) RouteBackendRef {
	var spName string
	if sessionName == "" {
		spName = fmt.Sprintf("sp_%s", spIdx)
	} else {
		spName = sessionName
	}

	return RouteBackendRef{
		BackendRef: gatewayv1.BackendRef{
			BackendObjectReference: gatewayv1.BackendObjectReference{
				Kind: helpers.GetPointer[gatewayv1.Kind](kinds.Service),
				Name: "backend",
				Port: helpers.GetPointer[gatewayv1.PortNumber](80),
			},
		},
		Filters: []any{
			gatewayv1.HTTPRouteFilter{
				Type: gatewayv1.HTTPRouteFilterExtensionRef,
			},
		},
		SessionPersistence: &SessionPersistenceConfig{
			Valid:       true,
			Name:        spName,
			SessionType: gatewayv1.CookieBasedSessionPersistence,
			Expiry:      "1h",
			Path:        "/",
			Idx:         spIdx,
		},
	}
}

func TestBuildHTTPRoutes(t *testing.T) {
	t.Parallel()

	gwNsName := types.NamespacedName{Namespace: "test", Name: "gateway"}
	lsNsName := types.NamespacedName{Namespace: "test", Name: "listener-set"}

	gateways := map[types.NamespacedName]*Gateway{
		gwNsName: {
			Source: &gatewayv1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "test",
					Name:      "gateway",
				},
			},
			Valid: true,
		},
	}

	listenerSets := map[types.NamespacedName]*ListenerSet{
		{Namespace: "test", Name: "listener-set"}: {
			Source: &gatewayv1.ListenerSet{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "test",
					Name:      "listener-set",
				},
			},
			Valid: true,
		},
	}

	hr := createHTTPRoute("hr-1", gwNsName.Name, "example.com", gatewayv1.Kind(kinds.Gateway), "/")
	hrLSParentRef := createHTTPRoute(
		"hr-ls-parent-ref",
		"listener-set",
		"example.com",
		gatewayv1.Kind(kinds.ListenerSet),
		"/ls",
	)

	snippetsFilterRef := gatewayv1.HTTPRouteFilter{
		Type: gatewayv1.HTTPRouteFilterExtensionRef,
		ExtensionRef: &gatewayv1.LocalObjectReference{
			Name:  "sf",
			Kind:  kinds.SnippetsFilter,
			Group: ngfAPI.GroupName,
		},
	}
	authenticationFilterRef := gatewayv1.HTTPRouteFilter{
		Type: gatewayv1.HTTPRouteFilterExtensionRef,
		ExtensionRef: &gatewayv1.LocalObjectReference{
			Name:  "af",
			Kind:  kinds.AuthenticationFilter,
			Group: ngfAPI.GroupName,
		},
	}
	requestRedirectFilter := gatewayv1.HTTPRouteFilter{
		Type:            gatewayv1.HTTPRouteFilterRequestRedirect,
		RequestRedirect: &gatewayv1.HTTPRequestRedirectFilter{},
	}

	unNamedSPConfig := &gatewayv1.SessionPersistence{
		AbsoluteTimeout: helpers.GetPointer(gatewayv1.Duration("1h")),
		Type:            helpers.GetPointer(gatewayv1.CookieBasedSessionPersistence),
		Cookie: &gatewayv1.CookieConfig{
			LifetimeType: helpers.GetPointer(gatewayv1.PermanentCookieLifetimeType),
		},
	}

	addElementsToPath(hr, "/", snippetsFilterRef, unNamedSPConfig)
	addElementsToPath(hr, "/", requestRedirectFilter, nil)
	addElementsToPath(hr, "/", authenticationFilterRef, nil)

	addElementsToPath(hrLSParentRef, "/ls", snippetsFilterRef, unNamedSPConfig)
	addElementsToPath(hrLSParentRef, "/ls", requestRedirectFilter, nil)
	addElementsToPath(hrLSParentRef, "/ls", authenticationFilterRef, nil)

	hrWrongGateway := createHTTPRoute("hr-2", "some-gateway", "example.com", gatewayv1.Kind(kinds.Gateway), "/")

	hrRoutes := map[types.NamespacedName]*gatewayv1.HTTPRoute{
		client.ObjectKeyFromObject(hr):             hr,
		client.ObjectKeyFromObject(hrWrongGateway): hrWrongGateway,
		client.ObjectKeyFromObject(hrLSParentRef):  hrLSParentRef,
	}

	sf := &ngfAPI.SnippetsFilter{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "test",
			Name:      "sf",
		},
		Spec: ngfAPI.SnippetsFilterSpec{
			Snippets: []ngfAPI.FilterSnippet{
				{
					Context: ngfAPI.SnippetsFilterContextHTTP,
					Value:   "http snippet",
				},
			},
		},
	}

	af := &ngfAPI.AuthenticationFilter{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "test",
			Name:      "af",
		},
		Spec: ngfAPI.AuthenticationFilterSpec{
			Basic: &ngfAPI.BasicAuth{
				SecretRef: ngfAPI.LocalObjectReference{
					Name: "test-secret",
				},
				Realm: "test-realm",
			},
		},
	}

	tests := []struct {
		expected map[RouteKey]*L7Route
		gateways map[types.NamespacedName]*Gateway
		name     string
	}{
		{
			gateways: gateways,
			expected: map[RouteKey]*L7Route{
				CreateRouteKey(hr): {
					Source:    hr,
					RouteType: RouteTypeHTTP,
					ParentRefs: []ParentRef{
						{
							Idx:                 0,
							EffectiveNginxProxy: gateways[gwNsName].EffectiveNginxProxy,
							SectionName:         hr.Spec.ParentRefs[0].SectionName,
							Kind:                gatewayv1.Kind(kinds.Gateway),
							NamespacedName:      gwNsName,
							GatewayNsName:       gwNsName,
						},
					},
					Valid:      true,
					Attachable: true,
					Spec: L7RouteSpec{
						Hostnames: hr.Spec.Hostnames,
						Rules: []RouteRule{
							{
								ValidMatches: true,
								Filters: RouteRuleFilters{
									Valid: true,
									Filters: []Filter{
										{
											ExtensionRef: snippetsFilterRef.ExtensionRef,
											ResolvedExtensionRef: &ExtensionRefFilter{
												SnippetsFilter: &SnippetsFilter{
													Source: sf,
													Snippets: map[ngfAPI.NginxContext]string{
														ngfAPI.NginxContextHTTP: "http snippet",
													},
													Valid:      true,
													Referenced: true,
												},
												Valid: true,
											},
											RouteType:  RouteTypeHTTP,
											FilterType: FilterExtensionRef,
										},
										{
											RequestRedirect: &gatewayv1.HTTPRequestRedirectFilter{},
											RouteType:       RouteTypeHTTP,
											FilterType:      FilterRequestRedirect,
										},
										{
											ExtensionRef: authenticationFilterRef.ExtensionRef,
											ResolvedExtensionRef: &ExtensionRefFilter{
												AuthenticationFilter: &AuthenticationFilter{
													Source:     af,
													Valid:      true,
													Referenced: true,
												},
												Valid: true,
											},
											RouteType:  RouteTypeHTTP,
											FilterType: FilterExtensionRef,
										},
									},
								},
								Matches:          hr.Spec.Rules[0].Matches,
								RouteBackendRefs: []RouteBackendRef{getExpRouteBackendRefForPath("hr-1_test_0", "")},
							},
						},
					},
				},
				CreateRouteKey(hrLSParentRef): {
					Source:    hrLSParentRef,
					RouteType: RouteTypeHTTP,
					ParentRefs: []ParentRef{
						{
							Idx:            0,
							SectionName:    hrLSParentRef.Spec.ParentRefs[0].SectionName,
							Kind:           gatewayv1.Kind(kinds.ListenerSet),
							NamespacedName: lsNsName,
						},
					},
					Valid:      true,
					Attachable: true,
					Spec: L7RouteSpec{
						Hostnames: hrLSParentRef.Spec.Hostnames,
						Rules: []RouteRule{
							{
								ValidMatches: true,
								Filters: RouteRuleFilters{
									Valid: true,
									Filters: []Filter{
										{
											ExtensionRef: snippetsFilterRef.ExtensionRef,
											ResolvedExtensionRef: &ExtensionRefFilter{
												SnippetsFilter: &SnippetsFilter{
													Source: sf,
													Snippets: map[ngfAPI.NginxContext]string{
														ngfAPI.NginxContextHTTP: "http snippet",
													},
													Valid:      true,
													Referenced: true,
												},
												Valid: true,
											},
											RouteType:  RouteTypeHTTP,
											FilterType: FilterExtensionRef,
										},
										{
											RequestRedirect: &gatewayv1.HTTPRequestRedirectFilter{},
											RouteType:       RouteTypeHTTP,
											FilterType:      FilterRequestRedirect,
										},
										{
											ExtensionRef: authenticationFilterRef.ExtensionRef,
											ResolvedExtensionRef: &ExtensionRefFilter{
												AuthenticationFilter: &AuthenticationFilter{
													Source:     af,
													Valid:      true,
													Referenced: true,
												},
												Valid: true,
											},
											RouteType:  RouteTypeHTTP,
											FilterType: FilterExtensionRef,
										},
									},
								},
								Matches:          hrLSParentRef.Spec.Rules[0].Matches,
								RouteBackendRefs: []RouteBackendRef{getExpRouteBackendRefForPath("hr-ls-parent-ref_test_0", "")},
							},
						},
					},
				},
			},
			name: "normal case",
		},
		{
			gateways: map[types.NamespacedName]*Gateway{},
			expected: nil,
			name:     "no gateways",
		},
	}

	createAllValidValidator := func() *validationfakes.HTTPFieldsValidatorMock {
		return &validationfakes.HTTPFieldsValidatorMock{
			SkipValidationFunc:                 func() bool { return false },
			ValidatePathInMatchFunc:            func(string) error { return nil },
			ValidatePathInRegexMatchFunc:       func(string) error { return nil },
			ValidateHeaderNameInMatchFunc:      func(string) error { return nil },
			ValidateHeaderValueInMatchFunc:     func(string) error { return nil },
			ValidateQueryParamNameInMatchFunc:  func(string) error { return nil },
			ValidateQueryParamValueInMatchFunc: func(string) error { return nil },
			ValidateHeaderRegexInMatchFunc:     func(string) error { return nil },
			ValidateQueryParamRegexInMatchFunc: func(string) error { return nil },
			ValidateMethodInMatchFunc:          func(string) (bool, []string) { return true, nil },
			ValidateRedirectSchemeFunc:         func(string) (bool, []string) { return true, nil },
			ValidateRedirectPortFunc:           func(int32) error { return nil },
			ValidateHostnameFunc:               func(string) error { return nil },
			ValidateFilterHeaderNameFunc:       func(string) error { return nil },
			ValidateFilterHeaderValueFunc:      func(string) error { return nil },
			ValidatePathFunc:                   func(string) error { return nil },
			ValidateDurationFunc:               func(string) (string, error) { return "1h", nil },
		}
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			snippetsFilters := map[types.NamespacedName]*SnippetsFilter{
				client.ObjectKeyFromObject(sf): {
					Source: sf,
					Valid:  true,
					Snippets: map[ngfAPI.NginxContext]string{
						ngfAPI.NginxContextHTTP: "http snippet",
					},
				},
			}

			authtenticationFilters := map[types.NamespacedName]*AuthenticationFilter{
				client.ObjectKeyFromObject(af): {
					Source:     af,
					Valid:      true,
					Referenced: true,
				},
			}

			routes := buildRoutesForGateways(
				createAllValidValidator(),
				hrRoutes,
				map[types.NamespacedName]*gatewayv1.GRPCRoute{},
				test.gateways,
				snippetsFilters,
				authtenticationFilters,
				nil,
				FeatureFlags{
					Plus:         true,
					Experimental: true,
				},
				listenerSets,
			)
			g.Expect(helpers.Diff(test.expected, routes)).To(BeEmpty())
		})
	}
}

func TestBuildHTTPRoute(t *testing.T) {
	t.Parallel()
	const (
		invalidPath             = "/invalid"
		invalidRedirectHostname = "invalid.example.com"
	)

	gw := &Gateway{
		Source: &gatewayv1.Gateway{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "test",
				Name:      "gateway",
			},
		},
		Valid: true,
	}
	gatewayNsName := client.ObjectKeyFromObject(gw.Source)

	listenerSetParentRef := gatewayv1.ParentReference{
		Namespace:   helpers.GetPointer[gatewayv1.Namespace]("test"),
		Name:        "listener-set",
		SectionName: helpers.GetPointer[gatewayv1.SectionName]("ls-l1"),
		Kind:        helpers.GetPointer[gatewayv1.Kind](kinds.ListenerSet),
	}

	listenerSets := map[types.NamespacedName]*ListenerSet{
		{Namespace: "test", Name: "listener-set"}: {
			Source: &gatewayv1.ListenerSet{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "test",
					Name:      "listener-set",
				},
			},
			Valid: true,
		},
	}

	// Valid HTTPRoute with unsupported rule fields
	hrValidWithUnsupportedField := createHTTPRoute(
		"hr-valid-unsupported",
		gatewayNsName.Name,
		"example.com",
		gatewayv1.Kind(kinds.Gateway),
		"/",
	)
	hrValidWithUnsupportedField.Spec.Rules[0].Name = helpers.GetPointer[gatewayv1.SectionName]("unsupported-name")

	sp := &gatewayv1.SessionPersistence{
		AbsoluteTimeout: helpers.GetPointer(gatewayv1.Duration("1h")),
		Type:            helpers.GetPointer(gatewayv1.CookieBasedSessionPersistence),
		Cookie: &gatewayv1.CookieConfig{
			Name:         helpers.GetPointer[gatewayv1.CookieName]("http-route-session"),
			LifetimeType: helpers.GetPointer(gatewayv1.PermanentCookieLifetimeType),
		},
	}
	// route with valid filter
	validFilter := gatewayv1.HTTPRouteFilter{
		Type:            gatewayv1.HTTPRouteFilterRequestRedirect,
		RequestRedirect: &gatewayv1.HTTPRequestRedirectFilter{},
	}
	hr := createHTTPRoute("hr", gatewayNsName.Name, "example.com", gatewayv1.Kind(kinds.Gateway), "/", "/filter")
	addElementsToPath(hr, "/filter", validFilter, sp)

	// invalid routes without filters
	hrInvalidHostname := createHTTPRoute("hr", gatewayNsName.Name, "", gatewayv1.Kind(kinds.Gateway), "/")
	hrNotNGF := createHTTPRoute("hr", "some-gateway", "example.com", gatewayv1.Kind(kinds.Gateway), "/")
	hrInvalidMatches := createHTTPRoute(
		"hr",
		gatewayNsName.Name,
		"example.com",
		gatewayv1.Kind(kinds.Gateway),
		invalidPath,
	)
	hrInvalidMatchesEmptyPathType := createHTTPRoute(
		"hr",
		gatewayNsName.Name,
		"example.com",
		gatewayv1.Kind(kinds.Gateway),
		emptyPathType,
	)
	hrInvalidMatchesEmptyPathValue := createHTTPRoute(
		"hr",
		gatewayNsName.Name,
		"example.com",
		gatewayv1.Kind(kinds.Gateway),
		emptyPathValue,
	)
	hrDroppedInvalidMatches := createHTTPRoute(
		"hr",
		gatewayNsName.Name,
		"example.com",
		gatewayv1.Kind(kinds.Gateway),
		invalidPath,
		"/",
	)

	// route with invalid filter
	invalidFilter := gatewayv1.HTTPRouteFilter{
		Type: gatewayv1.HTTPRouteFilterRequestRedirect,
		RequestRedirect: &gatewayv1.HTTPRequestRedirectFilter{
			Hostname: helpers.GetPointer[gatewayv1.PreciseHostname](invalidRedirectHostname),
		},
	}
	hrInvalidFilters := createHTTPRoute("hr", gatewayNsName.Name, "example.com", gatewayv1.Kind(kinds.Gateway), "/filter")
	addElementsToPath(hrInvalidFilters, "/filter", invalidFilter, nil)

	// route with invalid matches and filters
	hrDroppedInvalidMatchesAndInvalidFilters := createHTTPRoute(
		"hr",
		gatewayNsName.Name,
		"example.com",
		gatewayv1.Kind(kinds.Gateway),
		invalidPath,
		"/filter",
		"/",
	)
	addElementsToPath(hrDroppedInvalidMatchesAndInvalidFilters, "/filter", invalidFilter, sp)

	// route with both invalid and valid filters in the same rule
	hrDroppedInvalidFilters := createHTTPRoute(
		"hr", gatewayNsName.Name, "example.com", gatewayv1.Kind(kinds.Gateway), "/filter", "/")
	addElementsToPath(hrDroppedInvalidFilters, "/filter", validFilter, sp)
	addElementsToPath(hrDroppedInvalidFilters, "/", invalidFilter, sp)

	// route with duplicate section names
	hrDuplicateSectionName := createHTTPRoute("hr", gatewayNsName.Name, "example.com", gatewayv1.Kind(kinds.Gateway), "/")
	hrDuplicateSectionName.Spec.ParentRefs = append(
		hrDuplicateSectionName.Spec.ParentRefs,
		hrDuplicateSectionName.Spec.ParentRefs[0],
	)

	// route with valid snippets filter extension ref
	hrValidSnippetsFilter := createHTTPRoute(
		"hr",
		gatewayNsName.Name,
		"example.com",
		gatewayv1.Kind(kinds.Gateway),
		"/filter",
	)
	validSnippetsFilterExtRef := gatewayv1.HTTPRouteFilter{
		Type: gatewayv1.HTTPRouteFilterExtensionRef,
		ExtensionRef: &gatewayv1.LocalObjectReference{
			Group: ngfAPI.GroupName,
			Kind:  kinds.SnippetsFilter,
			Name:  "sf",
		},
	}
	addElementsToPath(hrValidSnippetsFilter, "/filter", validSnippetsFilterExtRef, sp)

	// route with invalid snippets filter extension ref
	hrInvalidSnippetsFilter := createHTTPRoute(
		"hr",
		gatewayNsName.Name,
		"example.com",
		gatewayv1.Kind(kinds.Gateway),
		"/filter",
	)
	invalidSnippetsFilterExtRef := gatewayv1.HTTPRouteFilter{
		Type: gatewayv1.HTTPRouteFilterExtensionRef,
		ExtensionRef: &gatewayv1.LocalObjectReference{
			Group: "wrong",
			Kind:  kinds.SnippetsFilter,
			Name:  "sf",
		},
	}
	addElementsToPath(hrInvalidSnippetsFilter, "/filter", invalidSnippetsFilterExtRef, nil)

	// route with unresolvable snippets filter extension ref
	hrUnresolvableSnippetsFilter := createHTTPRoute(
		"hr",
		gatewayNsName.Name,
		"example.com",
		gatewayv1.Kind(kinds.Gateway),
		"/filter",
	)
	unresolvableSnippetsFilterExtRef := gatewayv1.HTTPRouteFilter{
		Type: gatewayv1.HTTPRouteFilterExtensionRef,
		ExtensionRef: &gatewayv1.LocalObjectReference{
			Group: ngfAPI.GroupName,
			Kind:  kinds.SnippetsFilter,
			Name:  "does-not-exist",
		},
	}
	addElementsToPath(hrUnresolvableSnippetsFilter, "/filter", unresolvableSnippetsFilterExtRef, nil)

	// route with two invalid snippets filter extensions refs: (1) invalid group (2) unresolvable
	hrInvalidAndUnresolvableSnippetsFilter := createHTTPRoute(
		"hr",
		gatewayNsName.Name,
		"example.com",
		gatewayv1.Kind(kinds.Gateway),
		"/filter",
	)
	addElementsToPath(hrInvalidAndUnresolvableSnippetsFilter, "/filter", invalidSnippetsFilterExtRef, nil)
	addElementsToPath(hrInvalidAndUnresolvableSnippetsFilter, "/filter", unresolvableSnippetsFilterExtRef, nil)

	// route with valid authentication filter extension ref
	hrValidAuthenticationFilter := createHTTPRoute(
		"hr",
		gatewayNsName.Name,
		"example.com",
		gatewayv1.Kind(kinds.Gateway),
		"/filter",
	)
	validAuthenticationFilterExtRef := gatewayv1.HTTPRouteFilter{
		Type: gatewayv1.HTTPRouteFilterExtensionRef,
		ExtensionRef: &gatewayv1.LocalObjectReference{
			Group: ngfAPI.GroupName,
			Kind:  kinds.AuthenticationFilter,
			Name:  "af",
		},
	}
	addElementsToPath(hrValidAuthenticationFilter, "/filter", validAuthenticationFilterExtRef, nil)

	// route with invalid authentication filter extension ref
	hrInvalidAuthenticationFilter := createHTTPRoute(
		"hr",
		gatewayNsName.Name,
		"example.com",
		gatewayv1.Kind(kinds.Gateway),
		"/filter",
	)
	invalidAuthenticationFilterExtRef := gatewayv1.HTTPRouteFilter{
		Type: gatewayv1.HTTPRouteFilterExtensionRef,
		ExtensionRef: &gatewayv1.LocalObjectReference{
			Group: "wrong",
			Kind:  kinds.AuthenticationFilter,
			Name:  "af",
		},
	}
	addElementsToPath(hrInvalidAuthenticationFilter, "/filter", invalidAuthenticationFilterExtRef, nil)

	// route with unresolvable authentication filter extension ref
	hrUnresolvableAuthenticationFilter := createHTTPRoute(
		"hr",
		gatewayNsName.Name,
		"example.com",
		gatewayv1.Kind(kinds.Gateway),
		"/filter",
	)
	unresolvableAuthenticationFilterExtRef := gatewayv1.HTTPRouteFilter{
		Type: gatewayv1.HTTPRouteFilterExtensionRef,
		ExtensionRef: &gatewayv1.LocalObjectReference{
			Group: ngfAPI.GroupName,
			Kind:  kinds.AuthenticationFilter,
			Name:  "does-not-exist",
		},
	}
	addElementsToPath(hrUnresolvableAuthenticationFilter, "/filter", unresolvableAuthenticationFilterExtRef, nil)

	// route with two invalid authentication filter extensions refs: (1) invalid group (2) unresolvable
	hrInvalidAndUnresolvableAuthenticationFilter := createHTTPRoute(
		"hr",
		gatewayNsName.Name,
		"example.com",
		gatewayv1.Kind(kinds.Gateway),
		"/filter",
	)
	addElementsToPath(hrInvalidAndUnresolvableAuthenticationFilter, "/filter", invalidAuthenticationFilterExtRef, nil)
	addElementsToPath(hrInvalidAndUnresolvableAuthenticationFilter, "/filter", unresolvableAuthenticationFilterExtRef, nil)

	// route with one valid and one unresolvable authentication filter extensions refs: (1) valid group (2) unresolvable
	hrValidAndUnresolvableAuthenticationFilter := createHTTPRoute(
		"hr",
		gatewayNsName.Name,
		"example.com",
		gatewayv1.Kind(kinds.Gateway),
		"/filter",
	)
	addElementsToPath(hrValidAndUnresolvableAuthenticationFilter, "/filter", validAuthenticationFilterExtRef, nil)
	addElementsToPath(hrValidAndUnresolvableAuthenticationFilter, "/filter", unresolvableAuthenticationFilterExtRef, nil)

	// route with one valid and one invalid authentication filter extensions refs: (1) valid group (2) invalid group
	hrValidAndInvalidAuthenticationFilter := createHTTPRoute(
		"hr",
		gatewayNsName.Name,
		"example.com",
		gatewayv1.Kind(kinds.Gateway),
		"/filter",
	)
	addElementsToPath(hrValidAndInvalidAuthenticationFilter, "/filter", validAuthenticationFilterExtRef, nil)
	addElementsToPath(hrValidAndInvalidAuthenticationFilter, "/filter", invalidAuthenticationFilterExtRef, nil)

	validAuthenticationFilterExtRef2 := gatewayv1.HTTPRouteFilter{
		Type: gatewayv1.HTTPRouteFilterExtensionRef,
		ExtensionRef: &gatewayv1.LocalObjectReference{
			Group: ngfAPI.GroupName,
			Kind:  kinds.AuthenticationFilter,
			Name:  "af2",
		},
	}
	// route with two valid authentication filter extensions refs
	hrTwoValidAuthenticationFilters := createHTTPRoute(
		"hr",
		gatewayNsName.Name,
		"example.com",
		gatewayv1.Kind(kinds.Gateway),
		"/filter",
	)
	addElementsToPath(hrTwoValidAuthenticationFilters, "/filter", validAuthenticationFilterExtRef, nil)
	addElementsToPath(hrTwoValidAuthenticationFilters, "/filter", validAuthenticationFilterExtRef2, nil)

	// routes with an inference pool backend
	hrInferencePool := createHTTPRoute(
		"hr",
		gatewayNsName.Name,
		"example.com",
		gatewayv1.Kind(kinds.Gateway),
		"/",
	)
	hrInferencePool.Spec.Rules[0].BackendRefs = []gatewayv1.HTTPBackendRef{
		{
			BackendRef: createInferencePoolBackend("ipool", gatewayNsName.Namespace),
		},
	}

	// session persistence should not be added for inference pool backends
	//nolint:staticcheck // deprecated field, GEP-4894
	hrInferencePool.Spec.Rules[0].SessionPersistence = sp
	// route with an inference pool backend that does not exist
	hrInferencePoolDoesNotExist := createHTTPRoute(
		"hr",
		gatewayNsName.Name,
		"example.com",
		gatewayv1.Kind(kinds.Gateway),
		"/",
	)
	hrInferencePoolDoesNotExist.Spec.Rules[0].BackendRefs = []gatewayv1.HTTPBackendRef{
		{
			BackendRef: createInferencePoolBackend("ipool-does-not-exist", gatewayNsName.Namespace),
		},
	}

	// Valid HTTPRoute with ListenerSet parent ref
	hrValidWithListenerSetParentRef := createHTTPRoute(
		"hr",
		"listener-set",
		"example.com",
		gatewayv1.Kind(kinds.ListenerSet),
		"/",
	)
	hrValidWithListenerSetParentRef.Spec.ParentRefs[0] = listenerSetParentRef

	validatorInvalidFieldsInRule := &validationfakes.HTTPFieldsValidatorMock{
		SkipValidationFunc:                 func() bool { return false },
		ValidatePathInRegexMatchFunc:       func(string) error { return nil },
		ValidateHeaderNameInMatchFunc:      func(string) error { return nil },
		ValidateHeaderValueInMatchFunc:     func(string) error { return nil },
		ValidateQueryParamNameInMatchFunc:  func(string) error { return nil },
		ValidateQueryParamValueInMatchFunc: func(string) error { return nil },
		ValidateHeaderRegexInMatchFunc:     func(string) error { return nil },
		ValidateQueryParamRegexInMatchFunc: func(string) error { return nil },
		ValidateMethodInMatchFunc:          func(string) (bool, []string) { return true, nil },
		ValidateRedirectSchemeFunc:         func(string) (bool, []string) { return true, nil },
		ValidateRedirectPortFunc:           func(int32) error { return nil },
		ValidateFilterHeaderNameFunc:       func(string) error { return nil },
		ValidateFilterHeaderValueFunc:      func(string) error { return nil },
		ValidatePathFunc:                   func(string) error { return nil },
		ValidatePathInMatchFunc: func(path string) error {
			if path == invalidPath {
				return errors.New("invalid path")
			}
			return nil
		},
		ValidateHostnameFunc: func(h string) error {
			if h == invalidRedirectHostname {
				return errors.New("invalid hostname")
			}
			return nil
		},
		ValidateDurationFunc: func(_ string) (string, error) {
			return "1h", nil
		},
	}

	createHTTPValidValidator := func(duration *gatewayv1.Duration) *validationfakes.HTTPFieldsValidatorMock {
		v := &validationfakes.HTTPFieldsValidatorMock{
			SkipValidationFunc:                 func() bool { return false },
			ValidatePathInMatchFunc:            func(string) error { return nil },
			ValidatePathInRegexMatchFunc:       func(string) error { return nil },
			ValidateHeaderNameInMatchFunc:      func(string) error { return nil },
			ValidateHeaderValueInMatchFunc:     func(string) error { return nil },
			ValidateQueryParamNameInMatchFunc:  func(string) error { return nil },
			ValidateQueryParamValueInMatchFunc: func(string) error { return nil },
			ValidateHeaderRegexInMatchFunc:     func(string) error { return nil },
			ValidateQueryParamRegexInMatchFunc: func(string) error { return nil },
			ValidateMethodInMatchFunc:          func(string) (bool, []string) { return true, nil },
			ValidateRedirectSchemeFunc:         func(string) (bool, []string) { return true, nil },
			ValidateRedirectPortFunc:           func(int32) error { return nil },
			ValidateHostnameFunc:               func(string) error { return nil },
			ValidateFilterHeaderNameFunc:       func(string) error { return nil },
			ValidateFilterHeaderValueFunc:      func(string) error { return nil },
			ValidatePathFunc:                   func(string) error { return nil },
		}
		if duration == nil {
			v.ValidateDurationFunc = func(_ string) (string, error) {
				return "", nil
			}
		} else {
			v.ValidateDurationFunc = func(_ string) (string, error) {
				return string(*duration), nil
			}
		}
		return v
	}

	tests := []struct {
		validator          *validationfakes.HTTPFieldsValidatorMock
		hr                 *gatewayv1.HTTPRoute
		expected           *L7Route
		name               string
		plus, experimental bool
	}{
		{
			validator: createHTTPValidValidator(sp.AbsoluteTimeout),
			hr:        hr,
			expected: &L7Route{
				RouteType: RouteTypeHTTP,
				Source:    hr,
				ParentRefs: []ParentRef{
					{
						Idx:                 0,
						EffectiveNginxProxy: gw.EffectiveNginxProxy,
						SectionName:         hr.Spec.ParentRefs[0].SectionName,
						Kind:                gatewayv1.Kind(kinds.Gateway),
						NamespacedName:      gatewayNsName,
						GatewayNsName:       gatewayNsName,
					},
				},
				Valid:      true,
				Attachable: true,
				Spec: L7RouteSpec{
					Hostnames: hr.Spec.Hostnames,
					Rules: []RouteRule{
						{
							ValidMatches: true,
							Filters: RouteRuleFilters{
								Valid:   true,
								Filters: []Filter{},
							},
							Matches:          hr.Spec.Rules[0].Matches,
							RouteBackendRefs: []RouteBackendRef{expRouteBackendRef},
						},
						{
							ValidMatches: true,
							Filters: RouteRuleFilters{
								Valid:   true,
								Filters: convertHTTPRouteFilters(hr.Spec.Rules[1].Filters),
							},
							Matches:          hr.Spec.Rules[1].Matches,
							RouteBackendRefs: []RouteBackendRef{getExpRouteBackendRefForPath("hr_test_1", "http-route-session")},
						},
					},
				},
			},
			plus:         true,
			experimental: true,
			name:         "normal case",
		},
		{
			validator: createHTTPValidValidator(nil),
			hr:        hrInvalidMatchesEmptyPathType,
			expected: &L7Route{
				RouteType:  RouteTypeHTTP,
				Source:     hrInvalidMatchesEmptyPathType,
				Valid:      false,
				Attachable: true,
				ParentRefs: []ParentRef{
					{
						Idx:                 0,
						EffectiveNginxProxy: gw.EffectiveNginxProxy,
						SectionName:         hrInvalidMatchesEmptyPathType.Spec.ParentRefs[0].SectionName,
						Kind:                gatewayv1.Kind(kinds.Gateway),
						NamespacedName:      gatewayNsName,
						GatewayNsName:       gatewayNsName,
					},
				},
				Conditions: []conditions.Condition{
					conditions.NewRouteUnsupportedValue(
						`All rules are invalid: spec.rules[0].matches[0].path.type: Required value: path type cannot be nil`,
					),
				},
				Spec: L7RouteSpec{
					Hostnames: hrInvalidMatchesEmptyPathType.Spec.Hostnames,
					Rules: []RouteRule{
						{
							ValidMatches: false,
							Filters: RouteRuleFilters{
								Valid:   true,
								Filters: []Filter{},
							},
							RouteBackendRefs: []RouteBackendRef{expRouteBackendRef},
							Matches:          hrInvalidMatchesEmptyPathType.Spec.Rules[0].Matches,
						},
					},
				},
			},
			name: "invalid matches with empty path type",
		},
		{
			validator: createHTTPValidValidator(nil),
			hr:        hrDuplicateSectionName,
			expected: &L7Route{
				RouteType: RouteTypeHTTP,
				Source:    hrDuplicateSectionName,
			},
			name: "invalid route with duplicate sectionName",
		},
		{
			validator: createHTTPValidValidator(nil),
			hr:        hrInvalidMatchesEmptyPathValue,
			expected: &L7Route{
				RouteType:  RouteTypeHTTP,
				Source:     hrInvalidMatchesEmptyPathValue,
				Valid:      false,
				Attachable: true,
				ParentRefs: []ParentRef{
					{
						Idx:                 0,
						EffectiveNginxProxy: gw.EffectiveNginxProxy,
						SectionName:         hrInvalidMatchesEmptyPathValue.Spec.ParentRefs[0].SectionName,
						Kind:                gatewayv1.Kind(kinds.Gateway),
						NamespacedName:      gatewayNsName,
						GatewayNsName:       gatewayNsName,
					},
				},
				Conditions: []conditions.Condition{
					conditions.NewRouteUnsupportedValue(
						`All rules are invalid: spec.rules[0].matches[0].path.value: Required value: path value cannot be nil`,
					),
				},
				Spec: L7RouteSpec{
					Hostnames: hr.Spec.Hostnames,
					Rules: []RouteRule{
						{
							ValidMatches: false,
							Filters: RouteRuleFilters{
								Valid:   true,
								Filters: []Filter{},
							},
							RouteBackendRefs: []RouteBackendRef{expRouteBackendRef},
							Matches:          hrInvalidMatchesEmptyPathValue.Spec.Rules[0].Matches,
						},
					},
				},
			},
			name: "invalid matches with empty path value",
		},
		{
			validator: createHTTPValidValidator(nil),
			hr:        hrNotNGF,
			expected:  nil,
			name:      "not NGF route",
		},
		{
			validator: createHTTPValidValidator(nil),
			hr:        hrInvalidHostname,
			expected: &L7Route{
				RouteType:  RouteTypeHTTP,
				Source:     hrInvalidHostname,
				Valid:      false,
				Attachable: false,
				ParentRefs: []ParentRef{
					{
						Idx:                 0,
						EffectiveNginxProxy: gw.EffectiveNginxProxy,
						SectionName:         hrInvalidHostname.Spec.ParentRefs[0].SectionName,
						Kind:                gatewayv1.Kind(kinds.Gateway),
						NamespacedName:      gatewayNsName,
						GatewayNsName:       gatewayNsName,
					},
				},
				Conditions: []conditions.Condition{
					conditions.NewRouteUnsupportedValue(
						`Spec.hostnames[0]: Invalid value: "": cannot be empty string`,
					),
				},
			},
			name: "invalid hostname",
		},
		{
			validator: validatorInvalidFieldsInRule,
			hr:        hrInvalidMatches,
			expected: &L7Route{
				RouteType:  RouteTypeHTTP,
				Source:     hrInvalidMatches,
				Valid:      false,
				Attachable: true,
				ParentRefs: []ParentRef{
					{
						Idx:                 0,
						EffectiveNginxProxy: gw.EffectiveNginxProxy,
						SectionName:         hrInvalidMatches.Spec.ParentRefs[0].SectionName,
						Kind:                gatewayv1.Kind(kinds.Gateway),
						NamespacedName:      gatewayNsName,
						GatewayNsName:       gatewayNsName,
					},
				},
				Conditions: []conditions.Condition{
					conditions.NewRouteUnsupportedValue(
						`All rules are invalid: spec.rules[0].matches[0].path.value: Invalid value: "/invalid": invalid path`,
					),
				},
				Spec: L7RouteSpec{
					Hostnames: hr.Spec.Hostnames,
					Rules: []RouteRule{
						{
							ValidMatches: false,
							Filters: RouteRuleFilters{
								Valid:   true,
								Filters: []Filter{},
							},
							Matches:          hrInvalidMatches.Spec.Rules[0].Matches,
							RouteBackendRefs: []RouteBackendRef{expRouteBackendRef},
						},
					},
				},
			},
			name: "all rules invalid, with invalid matches",
		},
		{
			validator: validatorInvalidFieldsInRule,
			hr:        hrInvalidFilters,
			expected: &L7Route{
				RouteType:  RouteTypeHTTP,
				Source:     hrInvalidFilters,
				Valid:      false,
				Attachable: true,
				ParentRefs: []ParentRef{
					{
						Idx:                 0,
						EffectiveNginxProxy: gw.EffectiveNginxProxy,
						SectionName:         hrInvalidFilters.Spec.ParentRefs[0].SectionName,
						Kind:                gatewayv1.Kind(kinds.Gateway),
						NamespacedName:      gatewayNsName,
						GatewayNsName:       gatewayNsName,
					},
				},
				Conditions: []conditions.Condition{
					conditions.NewRouteUnsupportedValue(
						`All rules are invalid: spec.rules[0].filters[0].requestRedirect.hostname: ` +
							`Invalid value: "invalid.example.com": invalid hostname`,
					),
				},
				Spec: L7RouteSpec{
					Hostnames: hr.Spec.Hostnames,
					Rules: []RouteRule{
						{
							ValidMatches: true,
							Filters: RouteRuleFilters{
								Valid:   false,
								Filters: convertHTTPRouteFilters(hrInvalidFilters.Spec.Rules[0].Filters),
							},
							Matches:          hrInvalidFilters.Spec.Rules[0].Matches,
							RouteBackendRefs: []RouteBackendRef{expRouteBackendRef},
						},
					},
				},
			},
			name: "all rules invalid, with invalid filters",
		},
		{
			validator: validatorInvalidFieldsInRule,
			hr:        hrDroppedInvalidMatches,
			expected: &L7Route{
				RouteType:  RouteTypeHTTP,
				Source:     hrDroppedInvalidMatches,
				Valid:      true,
				Attachable: true,
				ParentRefs: []ParentRef{
					{
						Idx:                 0,
						EffectiveNginxProxy: gw.EffectiveNginxProxy,
						SectionName:         hrDroppedInvalidMatches.Spec.ParentRefs[0].SectionName,
						Kind:                gatewayv1.Kind(kinds.Gateway),
						NamespacedName:      gatewayNsName,
						GatewayNsName:       gatewayNsName,
					},
				},
				Conditions: []conditions.Condition{
					conditions.NewRoutePartiallyInvalid(
						`spec.rules[0].matches[0].path.value: Invalid value: "/invalid": invalid path`,
					),
				},
				Spec: L7RouteSpec{
					Hostnames: hr.Spec.Hostnames,
					Rules: []RouteRule{
						{
							ValidMatches: false,
							Filters: RouteRuleFilters{
								Valid:   true,
								Filters: []Filter{},
							},
							Matches:          hrDroppedInvalidMatches.Spec.Rules[0].Matches,
							RouteBackendRefs: []RouteBackendRef{expRouteBackendRef},
						},
						{
							ValidMatches: true,
							Filters: RouteRuleFilters{
								Valid:   true,
								Filters: []Filter{},
							},
							Matches:          hrDroppedInvalidMatches.Spec.Rules[1].Matches,
							RouteBackendRefs: []RouteBackendRef{expRouteBackendRef},
						},
					},
				},
			},
			name: "dropped invalid rule with invalid matches",
		},
		{
			validator: validatorInvalidFieldsInRule,
			hr:        hrDroppedInvalidMatchesAndInvalidFilters,
			expected: &L7Route{
				RouteType:  RouteTypeHTTP,
				Source:     hrDroppedInvalidMatchesAndInvalidFilters,
				Valid:      true,
				Attachable: true,
				ParentRefs: []ParentRef{
					{
						Idx:                 0,
						EffectiveNginxProxy: gw.EffectiveNginxProxy,
						SectionName:         hrDroppedInvalidMatchesAndInvalidFilters.Spec.ParentRefs[0].SectionName,
						Kind:                gatewayv1.Kind(kinds.Gateway),
						NamespacedName:      gatewayNsName,
						GatewayNsName:       gatewayNsName,
					},
				},
				Conditions: []conditions.Condition{
					conditions.NewRoutePartiallyInvalid(
						`[spec.rules[0].matches[0].path.value: Invalid value: "/invalid": invalid path, ` +
							`spec.rules[1].filters[0].requestRedirect.hostname: Invalid value: ` +
							`"invalid.example.com": invalid hostname]`,
					),
				},
				Spec: L7RouteSpec{
					Hostnames: hr.Spec.Hostnames,
					Rules: []RouteRule{
						{
							ValidMatches: false,
							Filters: RouteRuleFilters{
								Valid:   true,
								Filters: []Filter{},
							},
							Matches:          hrDroppedInvalidMatchesAndInvalidFilters.Spec.Rules[0].Matches,
							RouteBackendRefs: []RouteBackendRef{expRouteBackendRef},
						},
						{
							ValidMatches: true,
							Matches:      hrDroppedInvalidMatchesAndInvalidFilters.Spec.Rules[1].Matches,
							Filters: RouteRuleFilters{
								Valid: false,
								Filters: convertHTTPRouteFilters(
									hrDroppedInvalidMatchesAndInvalidFilters.Spec.Rules[1].Filters,
								),
							},
							RouteBackendRefs: []RouteBackendRef{getExpRouteBackendRefForPath("hr_test_1", "http-route-session")},
						},
						{
							ValidMatches: true,
							Filters: RouteRuleFilters{
								Valid:   true,
								Filters: []Filter{},
							},
							Matches:          hrDroppedInvalidMatchesAndInvalidFilters.Spec.Rules[2].Matches,
							RouteBackendRefs: []RouteBackendRef{expRouteBackendRef},
						},
					},
				},
			},
			plus:         true,
			experimental: true,
			name:         "dropped invalid rule with invalid filters and invalid rule with invalid matches",
		},
		{
			validator: validatorInvalidFieldsInRule,
			hr:        hrDroppedInvalidFilters,
			expected: &L7Route{
				RouteType:  RouteTypeHTTP,
				Source:     hrDroppedInvalidFilters,
				Valid:      true,
				Attachable: true,
				ParentRefs: []ParentRef{
					{
						Idx:                 0,
						EffectiveNginxProxy: gw.EffectiveNginxProxy,
						SectionName:         hrDroppedInvalidFilters.Spec.ParentRefs[0].SectionName,
						Kind:                gatewayv1.Kind(kinds.Gateway),
						NamespacedName:      gatewayNsName,
						GatewayNsName:       gatewayNsName,
					},
				},
				Conditions: []conditions.Condition{
					conditions.NewRoutePartiallyInvalid(
						`spec.rules[1].filters[0].requestRedirect.hostname: Invalid value: ` +
							`"invalid.example.com": invalid hostname`,
					),
				},
				Spec: L7RouteSpec{
					Hostnames: hr.Spec.Hostnames,
					Rules: []RouteRule{
						{
							ValidMatches: true,
							Matches:      hrDroppedInvalidFilters.Spec.Rules[0].Matches,
							Filters: RouteRuleFilters{
								Filters: convertHTTPRouteFilters(hrDroppedInvalidFilters.Spec.Rules[0].Filters),
								Valid:   true,
							},
							RouteBackendRefs: []RouteBackendRef{getExpRouteBackendRefForPath("hr_test_0", "http-route-session")},
						},
						{
							ValidMatches: true,
							Matches:      hrDroppedInvalidFilters.Spec.Rules[1].Matches,
							Filters: RouteRuleFilters{
								Filters: convertHTTPRouteFilters(hrDroppedInvalidFilters.Spec.Rules[1].Filters),
								Valid:   false,
							},
							RouteBackendRefs: []RouteBackendRef{getExpRouteBackendRefForPath("hr_test_1", "http-route-session")},
						},
					},
				},
			},
			plus:         true,
			experimental: true,
			name:         "dropped invalid rule with invalid filters",
		},
		{
			validator: validatorInvalidFieldsInRule,
			hr:        hrValidSnippetsFilter,
			expected: &L7Route{
				RouteType:  RouteTypeHTTP,
				Source:     hrValidSnippetsFilter,
				Valid:      true,
				Attachable: true,
				ParentRefs: []ParentRef{
					{
						Idx:                 0,
						EffectiveNginxProxy: gw.EffectiveNginxProxy,
						SectionName:         hrValidSnippetsFilter.Spec.ParentRefs[0].SectionName,
						Kind:                gatewayv1.Kind(kinds.Gateway),
						NamespacedName:      gatewayNsName,
						GatewayNsName:       gatewayNsName,
					},
				},
				Spec: L7RouteSpec{
					Hostnames: hrValidSnippetsFilter.Spec.Hostnames,
					Rules: []RouteRule{
						{
							ValidMatches: true,
							Matches:      hrValidSnippetsFilter.Spec.Rules[0].Matches,
							Filters: RouteRuleFilters{
								Filters: []Filter{
									{
										RouteType:    RouteTypeHTTP,
										FilterType:   FilterExtensionRef,
										ExtensionRef: validSnippetsFilterExtRef.ExtensionRef,
										ResolvedExtensionRef: &ExtensionRefFilter{
											Valid:          true,
											SnippetsFilter: &SnippetsFilter{Valid: true, Referenced: true},
										},
									},
								},
								Valid: true,
							},
							RouteBackendRefs: []RouteBackendRef{getExpRouteBackendRefForPath("hr_test_0", "http-route-session")},
						},
					},
				},
			},
			plus:         true,
			experimental: true,
			name:         "rule with valid snippets filter extension ref filter",
		},
		{
			validator: createHTTPValidValidator(nil),
			hr:        hrValidAuthenticationFilter,
			expected: &L7Route{
				RouteType:  RouteTypeHTTP,
				Source:     hrValidAuthenticationFilter,
				Valid:      true,
				Attachable: true,
				ParentRefs: []ParentRef{
					{
						Idx:                 0,
						EffectiveNginxProxy: gw.EffectiveNginxProxy,
						SectionName:         hrValidAuthenticationFilter.Spec.ParentRefs[0].SectionName,
						Kind:                gatewayv1.Kind(kinds.Gateway),
						NamespacedName:      gatewayNsName,
						GatewayNsName:       gatewayNsName,
					},
				},
				Spec: L7RouteSpec{
					Hostnames: hrValidAuthenticationFilter.Spec.Hostnames,
					Rules: []RouteRule{
						{
							ValidMatches: true,
							Matches:      hrValidAuthenticationFilter.Spec.Rules[0].Matches,
							Filters: RouteRuleFilters{
								Filters: []Filter{
									{
										RouteType:    RouteTypeHTTP,
										FilterType:   FilterExtensionRef,
										ExtensionRef: validAuthenticationFilterExtRef.ExtensionRef,
										ResolvedExtensionRef: &ExtensionRefFilter{
											Valid:                true,
											AuthenticationFilter: &AuthenticationFilter{Valid: true, Referenced: true},
										},
									},
								},
								Valid: true,
							},
							RouteBackendRefs: []RouteBackendRef{expRouteBackendRef},
						},
					},
				},
			},
			name: "rule with valid authentication filter extension ref filter",
		},
		{
			validator: validatorInvalidFieldsInRule,
			hr:        hrInvalidSnippetsFilter,
			expected: &L7Route{
				RouteType:  RouteTypeHTTP,
				Source:     hrInvalidSnippetsFilter,
				Valid:      false,
				Attachable: true,
				ParentRefs: []ParentRef{
					{
						Idx:                 0,
						EffectiveNginxProxy: gw.EffectiveNginxProxy,
						SectionName:         hrInvalidSnippetsFilter.Spec.ParentRefs[0].SectionName,
						Kind:                gatewayv1.Kind(kinds.Gateway),
						NamespacedName:      gatewayNsName,
						GatewayNsName:       gatewayNsName,
					},
				},
				Conditions: []conditions.Condition{
					conditions.NewRouteUnsupportedValue(
						"All rules are invalid: spec.rules[0].filters[0].extensionRef: " +
							"Unsupported value: \"wrong\": supported values: \"gateway.nginx.org\"",
					),
				},
				Spec: L7RouteSpec{
					Hostnames: hrInvalidSnippetsFilter.Spec.Hostnames,
					Rules: []RouteRule{
						{
							ValidMatches: true,
							Matches:      hrInvalidSnippetsFilter.Spec.Rules[0].Matches,
							Filters: RouteRuleFilters{
								Filters: convertHTTPRouteFilters(hrInvalidSnippetsFilter.Spec.Rules[0].Filters),
								Valid:   false,
							},
							RouteBackendRefs: []RouteBackendRef{expRouteBackendRef},
						},
					},
				},
			},
			name: "rule with invalid snippets filter extension ref filter",
		},
		{
			validator: validatorInvalidFieldsInRule,
			hr:        hrInvalidAuthenticationFilter,
			expected: &L7Route{
				RouteType:  RouteTypeHTTP,
				Source:     hrInvalidAuthenticationFilter,
				Valid:      false,
				Attachable: true,
				ParentRefs: []ParentRef{
					{
						Idx:                 0,
						EffectiveNginxProxy: gw.EffectiveNginxProxy,
						SectionName:         hrInvalidAuthenticationFilter.Spec.ParentRefs[0].SectionName,
						Kind:                gatewayv1.Kind(kinds.Gateway),
						NamespacedName:      gatewayNsName,
						GatewayNsName:       gatewayNsName,
					},
				},
				Conditions: []conditions.Condition{
					conditions.NewRouteUnsupportedValue(
						"All rules are invalid: spec.rules[0].filters[0].extensionRef: " +
							"Unsupported value: \"wrong\": supported values: \"gateway.nginx.org\"",
					),
				},
				Spec: L7RouteSpec{
					Hostnames: hrInvalidAuthenticationFilter.Spec.Hostnames,
					Rules: []RouteRule{
						{
							ValidMatches: true,
							Matches:      hrInvalidAuthenticationFilter.Spec.Rules[0].Matches,
							Filters: RouteRuleFilters{
								Filters: convertHTTPRouteFilters(hrInvalidAuthenticationFilter.Spec.Rules[0].Filters),
								Valid:   false,
							},
							RouteBackendRefs: []RouteBackendRef{expRouteBackendRef},
						},
					},
				},
			},
			name: "rule with invalid authentication filter extension ref filter",
		},
		{
			validator: validatorInvalidFieldsInRule,
			hr:        hrUnresolvableSnippetsFilter,
			expected: &L7Route{
				RouteType:  RouteTypeHTTP,
				Source:     hrUnresolvableSnippetsFilter,
				Valid:      true,
				Attachable: true,
				ParentRefs: []ParentRef{
					{
						Idx:                 0,
						EffectiveNginxProxy: gw.EffectiveNginxProxy,
						SectionName:         hrUnresolvableSnippetsFilter.Spec.ParentRefs[0].SectionName,
						Kind:                gatewayv1.Kind(kinds.Gateway),
						NamespacedName:      gatewayNsName,
						GatewayNsName:       gatewayNsName,
					},
				},
				Conditions: []conditions.Condition{
					conditions.NewRouteResolvedRefsInvalidFilter(
						"Spec.rules[0].filters[0].extensionRef: Not found: " +
							`{"group":"gateway.nginx.org","kind":"SnippetsFilter",` +
							`"name":"does-not-exist"}`,
					),
				},
				Spec: L7RouteSpec{
					Hostnames: hrUnresolvableSnippetsFilter.Spec.Hostnames,
					Rules: []RouteRule{
						{
							ValidMatches: true,
							Matches:      hrUnresolvableSnippetsFilter.Spec.Rules[0].Matches,
							Filters: RouteRuleFilters{
								Filters: convertHTTPRouteFilters(hrUnresolvableSnippetsFilter.Spec.Rules[0].Filters),
								Valid:   false,
							},
							RouteBackendRefs: []RouteBackendRef{expRouteBackendRef},
						},
					},
				},
			},
			name: "rule with unresolvable snippets filter extension ref filter",
		},
		{
			validator: validatorInvalidFieldsInRule,
			hr:        hrUnresolvableAuthenticationFilter,
			expected: &L7Route{
				RouteType:  RouteTypeHTTP,
				Source:     hrUnresolvableAuthenticationFilter,
				Valid:      true,
				Attachable: true,
				ParentRefs: []ParentRef{
					{
						Idx:                 0,
						EffectiveNginxProxy: gw.EffectiveNginxProxy,
						SectionName:         hrUnresolvableAuthenticationFilter.Spec.ParentRefs[0].SectionName,
						Kind:                gatewayv1.Kind(kinds.Gateway),
						NamespacedName:      gatewayNsName,
						GatewayNsName:       gatewayNsName,
					},
				},
				Conditions: []conditions.Condition{
					conditions.NewRouteResolvedRefsInvalidFilter(
						"Spec.rules[0].filters[0].extensionRef: Not found: " +
							`{"group":"gateway.nginx.org","kind":"AuthenticationFilter",` +
							`"name":"does-not-exist"}`,
					),
				},
				Spec: L7RouteSpec{
					Hostnames: hrUnresolvableAuthenticationFilter.Spec.Hostnames,
					Rules: []RouteRule{
						{
							ValidMatches: true,
							Matches:      hrUnresolvableAuthenticationFilter.Spec.Rules[0].Matches,
							Filters: RouteRuleFilters{
								Filters: convertHTTPRouteFilters(hrUnresolvableAuthenticationFilter.Spec.Rules[0].Filters),
								Valid:   false,
							},
							RouteBackendRefs: []RouteBackendRef{expRouteBackendRef},
						},
					},
				},
			},
			name: "rule with unresolvable authentication filter extension ref filter",
		},
		{
			validator: validatorInvalidFieldsInRule,
			hr:        hrInvalidAndUnresolvableSnippetsFilter,
			expected: &L7Route{
				RouteType:  RouteTypeHTTP,
				Source:     hrInvalidAndUnresolvableSnippetsFilter,
				Valid:      false,
				Attachable: true,
				ParentRefs: []ParentRef{
					{
						Idx:                 0,
						EffectiveNginxProxy: gw.EffectiveNginxProxy,
						SectionName:         hrInvalidAndUnresolvableSnippetsFilter.Spec.ParentRefs[0].SectionName,
						Kind:                gatewayv1.Kind(kinds.Gateway),
						NamespacedName:      gatewayNsName,
						GatewayNsName:       gatewayNsName,
					},
				},
				Conditions: []conditions.Condition{
					conditions.NewRouteUnsupportedValue(
						"All rules are invalid: spec.rules[0].filters[0].extensionRef: " +
							"Unsupported value: \"wrong\": supported values: \"gateway.nginx.org\"",
					),
					conditions.NewRouteResolvedRefsInvalidFilter(
						"Spec.rules[0].filters[1].extensionRef: Not found: " +
							`{"group":"gateway.nginx.org","kind":"SnippetsFilter",` +
							`"name":"does-not-exist"}`,
					),
				},
				Spec: L7RouteSpec{
					Hostnames: hrInvalidAndUnresolvableSnippetsFilter.Spec.Hostnames,
					Rules: []RouteRule{
						{
							ValidMatches: true,
							Matches:      hrInvalidAndUnresolvableSnippetsFilter.Spec.Rules[0].Matches,
							Filters: RouteRuleFilters{
								Filters: convertHTTPRouteFilters(
									hrInvalidAndUnresolvableSnippetsFilter.Spec.Rules[0].Filters,
								),
								Valid: false,
							},
							RouteBackendRefs: []RouteBackendRef{expRouteBackendRef},
						},
					},
				},
			},
			name: "rule with one invalid and one unresolvable snippets filter extension ref filter",
		},
		{
			validator: validatorInvalidFieldsInRule,
			hr:        hrInvalidAndUnresolvableAuthenticationFilter,
			expected: &L7Route{
				RouteType:  RouteTypeHTTP,
				Source:     hrInvalidAndUnresolvableAuthenticationFilter,
				Valid:      false,
				Attachable: true,
				ParentRefs: []ParentRef{
					{
						Idx:                 0,
						EffectiveNginxProxy: gw.EffectiveNginxProxy,
						SectionName:         hrInvalidAndUnresolvableAuthenticationFilter.Spec.ParentRefs[0].SectionName,
						Kind:                gatewayv1.Kind(kinds.Gateway),
						NamespacedName:      gatewayNsName,
						GatewayNsName:       gatewayNsName,
					},
				},
				Conditions: []conditions.Condition{
					conditions.NewRouteUnsupportedValue(
						`All rules are invalid: [` +
							`spec.rules[0].filters[0].extensionRef: Unsupported value: "wrong": supported values: "gateway.nginx.org", ` +
							`spec.rules[0].filters[1].extensionRef: Invalid value: ` +
							`{"group":"gateway.nginx.org","kind":"AuthenticationFilter","name":"does-not-exist"}: ` +
							`only one AuthenticationFilter is allowed per Route rule` +
							`]`,
					),
				},
				Spec: L7RouteSpec{
					Hostnames: hrInvalidAndUnresolvableAuthenticationFilter.Spec.Hostnames,
					Rules: []RouteRule{
						{
							ValidMatches: true,
							Matches:      hrInvalidAndUnresolvableAuthenticationFilter.Spec.Rules[0].Matches,
							Filters: RouteRuleFilters{
								Filters: convertHTTPRouteFilters(
									hrInvalidAndUnresolvableAuthenticationFilter.Spec.Rules[0].Filters,
								),
								Valid: false,
							},
							RouteBackendRefs: []RouteBackendRef{expRouteBackendRef},
						},
					},
				},
			},
			name: "rule with one invalid and one unresolvable authentication filter extension ref filter",
		},
		{
			validator: validatorInvalidFieldsInRule,
			hr:        hrValidAndUnresolvableAuthenticationFilter,
			expected: &L7Route{
				RouteType:  RouteTypeHTTP,
				Source:     hrValidAndUnresolvableAuthenticationFilter,
				Valid:      false,
				Attachable: true,
				ParentRefs: []ParentRef{
					{
						Idx:                 0,
						EffectiveNginxProxy: gw.EffectiveNginxProxy,
						SectionName:         hrValidAndUnresolvableAuthenticationFilter.Spec.ParentRefs[0].SectionName,
						Kind:                gatewayv1.Kind(kinds.Gateway),
						NamespacedName:      gatewayNsName,
						GatewayNsName:       gatewayNsName,
					},
				},
				Conditions: []conditions.Condition{
					conditions.NewRouteUnsupportedValue(
						`All rules are invalid: ` +
							`spec.rules[0].filters[1].extensionRef: Invalid value: ` +
							`{"group":"gateway.nginx.org","kind":"AuthenticationFilter","name":"does-not-exist"}: ` +
							`only one AuthenticationFilter is allowed per Route rule`,
					),
				},
				Spec: L7RouteSpec{
					Hostnames: hrValidAndUnresolvableAuthenticationFilter.Spec.Hostnames,
					Rules: []RouteRule{
						{
							ValidMatches: true,
							Matches:      hrValidAndUnresolvableAuthenticationFilter.Spec.Rules[0].Matches,
							Filters: RouteRuleFilters{
								Filters: []Filter{
									{
										RouteType:    RouteTypeHTTP,
										FilterType:   FilterExtensionRef,
										ExtensionRef: validAuthenticationFilterExtRef.ExtensionRef,
										ResolvedExtensionRef: &ExtensionRefFilter{
											Valid:                true,
											AuthenticationFilter: &AuthenticationFilter{Valid: true, Referenced: true},
										},
									},
									{
										RouteType:    RouteTypeHTTP,
										FilterType:   FilterExtensionRef,
										ExtensionRef: unresolvableAuthenticationFilterExtRef.ExtensionRef,
									},
								},
								Valid: false,
							},
							RouteBackendRefs: []RouteBackendRef{expRouteBackendRef},
						},
					},
				},
			},
			name: "rule with one valid and one unresolvable authentication filter extension ref filter",
		},
		{
			validator: validatorInvalidFieldsInRule,
			hr:        hrValidAndInvalidAuthenticationFilter,
			expected: &L7Route{
				RouteType:  RouteTypeHTTP,
				Source:     hrValidAndInvalidAuthenticationFilter,
				Valid:      false,
				Attachable: true,
				ParentRefs: []ParentRef{
					{
						Idx:                 0,
						EffectiveNginxProxy: gw.EffectiveNginxProxy,
						SectionName:         hrValidAndInvalidAuthenticationFilter.Spec.ParentRefs[0].SectionName,
						Kind:                gatewayv1.Kind(kinds.Gateway),
						NamespacedName:      gatewayNsName,
						GatewayNsName:       gatewayNsName,
					},
				},
				Conditions: []conditions.Condition{
					conditions.NewRouteUnsupportedValue(
						`All rules are invalid: ` +
							`spec.rules[0].filters[1].extensionRef: Invalid value: ` +
							`{"group":"wrong","kind":"AuthenticationFilter","name":"af"}: ` +
							`only one AuthenticationFilter is allowed per Route rule`,
					),
				},
				Spec: L7RouteSpec{
					Hostnames: hrValidAndInvalidAuthenticationFilter.Spec.Hostnames,
					Rules: []RouteRule{
						{
							ValidMatches: true,
							Matches:      hrValidAndInvalidAuthenticationFilter.Spec.Rules[0].Matches,
							Filters: RouteRuleFilters{
								Filters: []Filter{
									{
										RouteType:    RouteTypeHTTP,
										FilterType:   FilterExtensionRef,
										ExtensionRef: validAuthenticationFilterExtRef.ExtensionRef,
										ResolvedExtensionRef: &ExtensionRefFilter{
											Valid:                true,
											AuthenticationFilter: &AuthenticationFilter{Valid: true, Referenced: true},
										},
									},
									{
										RouteType:    RouteTypeHTTP,
										FilterType:   FilterExtensionRef,
										ExtensionRef: invalidAuthenticationFilterExtRef.ExtensionRef,
									},
								},
								Valid: false,
							},
							RouteBackendRefs: []RouteBackendRef{expRouteBackendRef},
						},
					},
				},
			},
			name: "rule with one valid and one invalid authentication filter extension ref filter",
		},
		{
			validator: validatorInvalidFieldsInRule,
			hr:        hrTwoValidAuthenticationFilters,
			expected: &L7Route{
				RouteType:  RouteTypeHTTP,
				Source:     hrTwoValidAuthenticationFilters,
				Valid:      false,
				Attachable: true,
				ParentRefs: []ParentRef{
					{
						Idx:                 0,
						EffectiveNginxProxy: gw.EffectiveNginxProxy,
						SectionName:         hrTwoValidAuthenticationFilters.Spec.ParentRefs[0].SectionName,
						Kind:                gatewayv1.Kind(kinds.Gateway),
						NamespacedName:      gatewayNsName,
						GatewayNsName:       gatewayNsName,
					},
				},
				Conditions: []conditions.Condition{
					conditions.NewRouteUnsupportedValue(
						`All rules are invalid: ` +
							`spec.rules[0].filters[1].extensionRef: Invalid value: ` +
							`{"group":"gateway.nginx.org","kind":"AuthenticationFilter","name":"af2"}: ` +
							`only one AuthenticationFilter is allowed per Route rule`,
					),
				},
				Spec: L7RouteSpec{
					Hostnames: hrTwoValidAuthenticationFilters.Spec.Hostnames,
					Rules: []RouteRule{
						{
							ValidMatches: true,
							Matches:      hrTwoValidAuthenticationFilters.Spec.Rules[0].Matches,
							Filters: RouteRuleFilters{
								Filters: []Filter{
									{
										RouteType:    RouteTypeHTTP,
										FilterType:   FilterExtensionRef,
										ExtensionRef: validAuthenticationFilterExtRef.ExtensionRef,
										ResolvedExtensionRef: &ExtensionRefFilter{
											Valid:                true,
											AuthenticationFilter: &AuthenticationFilter{Valid: true, Referenced: true},
										},
									},
									{
										ResolvedExtensionRef: nil,
										RouteType:            "http",
										FilterType:           "ExtensionRef",
										ExtensionRef:         validAuthenticationFilterExtRef2.ExtensionRef,
									},
								},
								Valid: false,
							},
							RouteBackendRefs: []RouteBackendRef{expRouteBackendRef},
						},
					},
				},
			},
			name: "rule with two valid authentications filter extension ref filters",
		},
		{
			validator: createHTTPValidValidator(nil),
			hr:        hrValidWithUnsupportedField,
			expected: &L7Route{
				RouteType: RouteTypeHTTP,
				Source:    hrValidWithUnsupportedField,
				ParentRefs: []ParentRef{
					{
						Idx:                 0,
						EffectiveNginxProxy: gw.EffectiveNginxProxy,
						SectionName:         hrValidWithUnsupportedField.Spec.ParentRefs[0].SectionName,
						Kind:                gatewayv1.Kind(kinds.Gateway),
						NamespacedName:      gatewayNsName,
						GatewayNsName:       gatewayNsName,
					},
				},
				Valid:      true,
				Attachable: true,
				Spec: L7RouteSpec{
					Hostnames: hrValidWithUnsupportedField.Spec.Hostnames,
					Rules: []RouteRule{
						{
							ValidMatches: true,
							Filters: RouteRuleFilters{
								Valid:   true,
								Filters: []Filter{},
							},
							Matches:          hrValidWithUnsupportedField.Spec.Rules[0].Matches,
							RouteBackendRefs: []RouteBackendRef{expRouteBackendRef},
						},
					},
				},
				Conditions: []conditions.Condition{
					conditions.NewRouteAcceptedUnsupportedField("spec.rules[0].name: Forbidden: Name"),
				},
			},
			name: "valid route with unsupported field",
		},
		{
			validator: createHTTPValidValidator(nil),
			hr:        hrInferencePool,
			expected: &L7Route{
				RouteType: RouteTypeHTTP,
				Source:    hrInferencePool,
				ParentRefs: []ParentRef{
					{
						Idx:                 0,
						EffectiveNginxProxy: gw.EffectiveNginxProxy,
						SectionName:         hrInferencePool.Spec.ParentRefs[0].SectionName,
						Kind:                gatewayv1.Kind(kinds.Gateway),
						NamespacedName:      gatewayNsName,
						GatewayNsName:       gatewayNsName,
					},
				},
				Valid:      true,
				Attachable: true,
				Spec: L7RouteSpec{
					Hostnames: hrInferencePool.Spec.Hostnames,
					Rules: []RouteRule{
						{
							ValidMatches: true,
							Filters: RouteRuleFilters{
								Valid:   true,
								Filters: []Filter{},
							},
							Matches: hrInferencePool.Spec.Rules[0].Matches,
							RouteBackendRefs: []RouteBackendRef{
								{
									IsInferencePool:   true,
									InferencePoolName: "ipool",
									BackendRef: gatewayv1.BackendRef{
										BackendObjectReference: gatewayv1.BackendObjectReference{
											Group:     helpers.GetPointer[gatewayv1.Group](""),
											Kind:      helpers.GetPointer[gatewayv1.Kind](kinds.Service),
											Name:      "ipool-pool-svc",
											Namespace: helpers.GetPointer[gatewayv1.Namespace]("test"),
										},
									},
								},
							},
						},
					},
				},
			},
			plus:         true,
			experimental: true,
			name:         "route with an inference pool backend gets converted to service",
		},
		{
			validator: createHTTPValidValidator(nil),
			hr:        hrInferencePoolDoesNotExist,
			expected: &L7Route{
				RouteType: RouteTypeHTTP,
				Source:    hrInferencePoolDoesNotExist,
				ParentRefs: []ParentRef{
					{
						Idx:                 0,
						EffectiveNginxProxy: gw.EffectiveNginxProxy,
						SectionName:         hrInferencePoolDoesNotExist.Spec.ParentRefs[0].SectionName,
						Kind:                gatewayv1.Kind(kinds.Gateway),
						NamespacedName:      gatewayNsName,
						GatewayNsName:       gatewayNsName,
					},
				},
				Valid:      true,
				Attachable: true,
				Spec: L7RouteSpec{
					Hostnames: hrInferencePoolDoesNotExist.Spec.Hostnames,
					Rules: []RouteRule{
						{
							ValidMatches: true,
							Filters: RouteRuleFilters{
								Valid:   true,
								Filters: []Filter{},
							},
							Matches: hrInferencePoolDoesNotExist.Spec.Rules[0].Matches,
							RouteBackendRefs: []RouteBackendRef{
								{
									BackendRef: createInferencePoolBackend("ipool-does-not-exist", gatewayNsName.Namespace),
								},
							},
						},
					},
				},
			},
			name: "route with an inference pool backend that doesn't exist",
		},
		{
			validator: createHTTPValidValidator(nil),
			hr:        hrValidWithListenerSetParentRef,
			expected: &L7Route{
				RouteType: RouteTypeHTTP,
				Source:    hrValidWithListenerSetParentRef,
				ParentRefs: []ParentRef{
					{
						Idx:         0,
						SectionName: hrValidWithListenerSetParentRef.Spec.ParentRefs[0].SectionName,
						Kind:        gatewayv1.Kind(kinds.ListenerSet),
						NamespacedName: types.NamespacedName{
							Namespace: "test",
							Name:      "listener-set",
						},
					},
				},
				Valid:      true,
				Attachable: true,
				Spec: L7RouteSpec{
					Hostnames: hrValidWithListenerSetParentRef.Spec.Hostnames,
					Rules: []RouteRule{
						{
							ValidMatches: true,
							Filters: RouteRuleFilters{
								Valid:   true,
								Filters: []Filter{},
							},
							Matches:          hrValidWithListenerSetParentRef.Spec.Rules[0].Matches,
							RouteBackendRefs: []RouteBackendRef{expRouteBackendRef},
						},
					},
				},
			},
			name: "valid HTTP route with ListenerSet parent ref",
		},
	}

	gws := map[types.NamespacedName]*Gateway{
		gatewayNsName: gw,
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			snippetsFilters := map[types.NamespacedName]*SnippetsFilter{
				{Namespace: "test", Name: "sf"}: {Valid: true},
			}
			authenticationFilters := map[types.NamespacedName]*AuthenticationFilter{
				{Namespace: "test", Name: "af"}: {Valid: true},
			}
			inferencePools := map[types.NamespacedName]*inference.InferencePool{
				{Namespace: "test", Name: "ipool"}: {},
			}

			route := buildHTTPRoute(
				test.validator,
				test.hr,
				gws,
				snippetsFilters,
				authenticationFilters,
				inferencePools,
				FeatureFlags{
					Plus:         test.plus,
					Experimental: test.experimental,
				},
				listenerSets,
			)
			g.Expect(helpers.Diff(test.expected, route)).To(BeEmpty())
		})
	}
}

func TestBuildHTTPRouteWithMirrorRoutes(t *testing.T) {
	t.Parallel()

	gatewayNsName := types.NamespacedName{Namespace: "test", Name: "gateway"}

	gateways := map[types.NamespacedName]*Gateway{
		gatewayNsName: {
			Source: &gatewayv1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "test",
					Name:      "gateway",
				},
			},
			Valid: true,
			EffectiveNginxProxy: &EffectiveNginxProxy{
				DisableHTTP2: helpers.GetPointer(false),
			},
		},
	}

	listenerSets := map[types.NamespacedName]*ListenerSet{
		{Namespace: "test", Name: "listener-set"}: {
			Source: &gatewayv1.ListenerSet{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "test",
					Name:      "listener-set",
				},
			},
			Valid: true,
		},
	}

	// Create a route with a request mirror filter and another random filter
	mirrorFilter := gatewayv1.HTTPRouteFilter{
		Type: gatewayv1.HTTPRouteFilterRequestMirror,
		RequestMirror: &gatewayv1.HTTPRequestMirrorFilter{
			BackendRef: gatewayv1.BackendObjectReference{
				Name: "mirror-backend",
			},
		},
	}
	urlRewriteFilter := gatewayv1.HTTPRouteFilter{
		Type: gatewayv1.HTTPRouteFilterURLRewrite,
		URLRewrite: &gatewayv1.HTTPURLRewriteFilter{
			Hostname: helpers.GetPointer[gatewayv1.PreciseHostname]("hostname"),
		},
	}
	hr := createHTTPRoute("hr", gatewayNsName.Name, "example.com", gatewayv1.Kind(kinds.Gateway), "/mirror")
	addElementsToPath(hr, "/mirror", mirrorFilter, nil)
	addElementsToPath(hr, "/mirror", urlRewriteFilter, nil)

	// Create a route with ListenerSet parent ref
	hrListenerSet := createHTTPRoute("hr-ls", "listener-set", "example.com", gatewayv1.Kind(kinds.ListenerSet), "/mirror")
	addElementsToPath(hrListenerSet, "/mirror", mirrorFilter, nil)
	addElementsToPath(hrListenerSet, "/mirror", urlRewriteFilter, nil)

	tests := []struct {
		name           string
		hr             *gatewayv1.HTTPRoute
		gateways       map[types.NamespacedName]*Gateway
		expectedParent ParentRef
	}{
		{
			name:     "Gateway mirror route",
			hr:       hr,
			gateways: gateways,
			expectedParent: ParentRef{
				Idx:                 0,
				EffectiveNginxProxy: gateways[gatewayNsName].EffectiveNginxProxy,
				SectionName:         hr.Spec.ParentRefs[0].SectionName,
				Kind:                gatewayv1.Kind(kinds.Gateway),
				NamespacedName:      gatewayNsName,
				GatewayNsName:       gatewayNsName,
			},
		},
		{
			name:     "ListenerSet mirror route",
			hr:       hrListenerSet,
			gateways: gateways,
			expectedParent: ParentRef{
				Idx:         0,
				SectionName: hrListenerSet.Spec.ParentRefs[0].SectionName,
				Kind:        gatewayv1.Kind(kinds.ListenerSet),
				NamespacedName: types.NamespacedName{
					Namespace: "test",
					Name:      "listener-set",
				},
			},
		},
	}

	validator := &validationfakes.HTTPFieldsValidatorMock{
		SkipValidationFunc:      func() bool { return false },
		ValidatePathInMatchFunc: func(string) error { return nil },
		ValidatePathFunc:        func(string) error { return nil },
		ValidateHostnameFunc:    func(string) error { return nil },
	}
	snippetsFilters := map[types.NamespacedName]*SnippetsFilter{}

	g := NewWithT(t)

	featureFlags := FeatureFlags{
		Plus:         false,
		Experimental: false,
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			expectedMirrorRoute := &L7Route{
				RouteType: RouteTypeHTTP,
				Source: &gatewayv1.HTTPRoute{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "test",
						Name:      mirror.RouteName(test.hr.Name, "mirror-backend", "test", 0),
					},
					Spec: gatewayv1.HTTPRouteSpec{
						CommonRouteSpec: test.hr.Spec.CommonRouteSpec,
						Hostnames:       test.hr.Spec.Hostnames,
						Rules: []gatewayv1.HTTPRouteRule{
							{
								Matches: []gatewayv1.HTTPRouteMatch{
									{
										Path: &gatewayv1.HTTPPathMatch{
											Type:  helpers.GetPointer(gatewayv1.PathMatchExact),
											Value: helpers.GetPointer("/_ngf-internal-mirror-mirror-backend-test/" + test.hr.Name + "-0"),
										},
									},
								},
								Filters: []gatewayv1.HTTPRouteFilter{urlRewriteFilter},
								BackendRefs: []gatewayv1.HTTPBackendRef{
									{
										BackendRef: gatewayv1.BackendRef{
											BackendObjectReference: gatewayv1.BackendObjectReference{
												Name: "mirror-backend",
											},
										},
									},
								},
							},
						},
					},
				},
				ParentRefs: []ParentRef{test.expectedParent},
				Valid:      true,
				Attachable: true,
				Spec: L7RouteSpec{
					Hostnames: test.hr.Spec.Hostnames,
					Rules: []RouteRule{
						{
							ValidMatches: true,
							Filters: RouteRuleFilters{
								Valid: true,
								Filters: []Filter{
									{
										RouteType:  RouteTypeHTTP,
										FilterType: FilterURLRewrite,
										URLRewrite: urlRewriteFilter.URLRewrite,
									},
								},
							},
							Matches: []gatewayv1.HTTPRouteMatch{
								{
									Path: &gatewayv1.HTTPPathMatch{
										Type:  helpers.GetPointer(gatewayv1.PathMatchExact),
										Value: helpers.GetPointer("/_ngf-internal-mirror-mirror-backend-test/" + test.hr.Name + "-0"),
									},
								},
							},
							RouteBackendRefs: []RouteBackendRef{
								{
									BackendRef: gatewayv1.BackendRef{
										BackendObjectReference: gatewayv1.BackendObjectReference{
											Name: "mirror-backend",
										},
									},
								},
							},
						},
					},
				},
			}

			routes := map[RouteKey]*L7Route{}
			l7route := buildHTTPRoute(
				validator,
				test.hr,
				test.gateways,
				snippetsFilters,
				nil,
				nil,
				featureFlags,
				listenerSets,
			)
			g.Expect(l7route).NotTo(BeNil())

			buildHTTPMirrorRoutes(routes, l7route, test.hr, test.gateways, snippetsFilters, featureFlags, listenerSets)

			obj, ok := expectedMirrorRoute.Source.(*gatewayv1.HTTPRoute)
			g.Expect(ok).To(BeTrue())
			mirrorRouteKey := CreateRouteKey(obj)
			g.Expect(routes).To(HaveKey(mirrorRouteKey))
			g.Expect(helpers.Diff(expectedMirrorRoute, routes[mirrorRouteKey])).To(BeEmpty())
		})
	}
}

func TestBuildHTTPRouteWithInvalidMirrorBackendName(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	gatewayNsName := types.NamespacedName{Namespace: "test", Name: "gateway"}
	gateways := map[types.NamespacedName]*Gateway{
		gatewayNsName: {
			Source: &gatewayv1.Gateway{
				ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "gateway"},
			},
			Valid: true,
		},
	}

	hr := createHTTPRoute("hr", gatewayNsName.Name, "example.com", gatewayv1.Kind(kinds.Gateway), "/mirror")
	addElementsToPath(
		hr,
		"/mirror",
		gatewayv1.HTTPRouteFilter{
			Type: gatewayv1.HTTPRouteFilterRequestMirror,
			RequestMirror: &gatewayv1.HTTPRequestMirrorFilter{
				BackendRef: gatewayv1.BackendObjectReference{
					Name: "svc;} b",
				},
			},
		},
		nil,
	)

	snippetsFilters := map[types.NamespacedName]*SnippetsFilter{}
	featureFlags := FeatureFlags{}

	l7route := buildHTTPRoute(
		ngfvalidation.HTTPValidator{},
		hr,
		gateways,
		snippetsFilters,
		nil,
		nil,
		featureFlags,
		nil,
	)
	g.Expect(l7route).NotTo(BeNil())
	g.Expect(l7route.Valid).To(BeFalse())
	g.Expect(l7route.Spec.Rules).To(HaveLen(1))
	g.Expect(l7route.Spec.Rules[0].Filters.Valid).To(BeFalse())
	g.Expect(l7route.Conditions).To(HaveLen(1))
	g.Expect(l7route.Conditions[0].Reason).To(Equal(string(gatewayv1.RouteReasonUnsupportedValue)))
	g.Expect(l7route.Conditions[0].Message).To(ContainSubstring("requestMirror.backendRef.name"))

	routes := map[RouteKey]*L7Route{}
	buildHTTPMirrorRoutes(routes, l7route, hr, gateways, snippetsFilters, featureFlags, nil)
	g.Expect(routes).To(BeEmpty())
}

func TestProcessHTTPRouteRule_InferencePoolWithMultipleBackendRefs(t *testing.T) {
	t.Parallel()

	validator := &validationfakes.HTTPFieldsValidatorMock{
		SkipValidationFunc:           func() bool { return false },
		ValidatePathInMatchFunc:      func(string) error { return nil },
		ValidatePathInRegexMatchFunc: func(string) error { return nil },
	}
	inferencePoolName1 := "primary-pool"
	inferencePoolName2 := "secondary-pool"
	routeNsName := types.NamespacedName{Namespace: "test", Name: "hr"}
	inferencePools := map[types.NamespacedName]*inference.InferencePool{
		{Namespace: routeNsName.Namespace, Name: inferencePoolName1}: {},
		{Namespace: routeNsName.Namespace, Name: inferencePoolName2}: {},
	}

	tests := []struct {
		specRule        gatewayv1.HTTPRouteRule
		name            string
		expectErrorMsg  string
		expectedBackend int
		expectValid     bool
	}{
		{
			name: "multiple weighted InferencePool backends (valid)",
			specRule: gatewayv1.HTTPRouteRule{
				Matches: []gatewayv1.HTTPRouteMatch{
					{
						Path: &gatewayv1.HTTPPathMatch{
							Type:  helpers.GetPointer(gatewayv1.PathMatchPathPrefix),
							Value: helpers.GetPointer("/inference"),
						},
					},
				},
				BackendRefs: []gatewayv1.HTTPBackendRef{
					{
						BackendRef: gatewayv1.BackendRef{
							BackendObjectReference: gatewayv1.BackendObjectReference{
								Group:     helpers.GetPointer[gatewayv1.Group](inferenceAPIGroup),
								Kind:      helpers.GetPointer[gatewayv1.Kind](kinds.InferencePool),
								Name:      gatewayv1.ObjectName(inferencePoolName1),
								Namespace: helpers.GetPointer(gatewayv1.Namespace(routeNsName.Namespace)),
							},
							Weight: helpers.GetPointer(int32(70)),
						},
					},
					{
						BackendRef: gatewayv1.BackendRef{
							BackendObjectReference: gatewayv1.BackendObjectReference{
								Group:     helpers.GetPointer[gatewayv1.Group](inferenceAPIGroup),
								Kind:      helpers.GetPointer[gatewayv1.Kind](kinds.InferencePool),
								Name:      gatewayv1.ObjectName(inferencePoolName2),
								Namespace: helpers.GetPointer(gatewayv1.Namespace(routeNsName.Namespace)),
							},
							Weight: helpers.GetPointer(int32(30)),
						},
					},
				},
			},
			expectValid:     true,
			expectedBackend: 2,
		},
		{
			name: "InferencePool mixed with Service backend (invalid)",
			specRule: gatewayv1.HTTPRouteRule{
				Matches: []gatewayv1.HTTPRouteMatch{
					{
						Path: &gatewayv1.HTTPPathMatch{
							Type:  helpers.GetPointer(gatewayv1.PathMatchPathPrefix),
							Value: helpers.GetPointer("/mixed"),
						},
					},
				},
				BackendRefs: []gatewayv1.HTTPBackendRef{
					{
						BackendRef: gatewayv1.BackendRef{
							BackendObjectReference: gatewayv1.BackendObjectReference{
								Group:     helpers.GetPointer[gatewayv1.Group](inferenceAPIGroup),
								Kind:      helpers.GetPointer[gatewayv1.Kind](kinds.InferencePool),
								Name:      gatewayv1.ObjectName(inferencePoolName1),
								Namespace: helpers.GetPointer(gatewayv1.Namespace(routeNsName.Namespace)),
							},
						},
					},
					{
						BackendRef: gatewayv1.BackendRef{
							BackendObjectReference: gatewayv1.BackendObjectReference{
								Kind: helpers.GetPointer[gatewayv1.Kind](kinds.Service),
								Name: "service-backend",
							},
						},
					},
				},
			},
			expectValid:     false,
			expectErrorMsg:  "mixing InferencePool and non-InferencePool backends in a rule is not supported",
			expectedBackend: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			ruleIdx := 0
			routeRule, errs := processHTTPRouteRule(
				tc.specRule,
				ruleIdx,
				validator,
				nil,
				inferencePools,
				routeNsName,
				FeatureFlags{
					Plus:         false,
					Experimental: false,
				},
			)

			if tc.expectValid {
				g.Expect(errs.invalid).To(BeEmpty())
				g.Expect(routeRule.RouteBackendRefs).To(HaveLen(tc.expectedBackend))

				if tc.expectedBackend == 2 {
					// Verify both backends are converted to services with weights
					g.Expect(routeRule.RouteBackendRefs[0].IsInferencePool).To(BeTrue())
					g.Expect(routeRule.RouteBackendRefs[1].IsInferencePool).To(BeTrue())

					// Verify service name conversion (primary-pool -> primary-pool-pool-svc)
					g.Expect(string(routeRule.RouteBackendRefs[0].BackendRef.Name)).To(Equal("primary-pool-pool-svc"))
					g.Expect(string(routeRule.RouteBackendRefs[1].BackendRef.Name)).To(Equal("secondary-pool-pool-svc"))

					// Verify weights are preserved
					g.Expect(routeRule.RouteBackendRefs[0].BackendRef.Weight).To(Equal(helpers.GetPointer(int32(70))))
					g.Expect(routeRule.RouteBackendRefs[1].BackendRef.Weight).To(Equal(helpers.GetPointer(int32(30))))

					// Verify kind is converted to Service
					g.Expect(*routeRule.RouteBackendRefs[0].BackendRef.Kind).To(Equal(gatewayv1.Kind(kinds.Service)))
					g.Expect(*routeRule.RouteBackendRefs[1].BackendRef.Kind).To(Equal(gatewayv1.Kind(kinds.Service)))
				}
			} else {
				g.Expect(errs.invalid).To(HaveLen(1))
				g.Expect(errs.invalid[0].Error()).To(ContainSubstring(tc.expectErrorMsg))
				g.Expect(routeRule.RouteBackendRefs).To(HaveLen(tc.expectedBackend))
			}
		})
	}
}

func TestValidateMatch(t *testing.T) {
	t.Parallel()
	createAllValidValidator := func() *validationfakes.HTTPFieldsValidatorMock {
		v := &validationfakes.HTTPFieldsValidatorMock{
			SkipValidationFunc:                 func() bool { return false },
			ValidatePathInMatchFunc:            func(string) error { return nil },
			ValidatePathInRegexMatchFunc:       func(string) error { return nil },
			ValidateHeaderNameInMatchFunc:      func(string) error { return nil },
			ValidateHeaderValueInMatchFunc:     func(string) error { return nil },
			ValidateQueryParamNameInMatchFunc:  func(string) error { return nil },
			ValidateQueryParamValueInMatchFunc: func(string) error { return nil },
			ValidateHeaderRegexInMatchFunc:     func(string) error { return nil },
			ValidateQueryParamRegexInMatchFunc: func(string) error { return nil },
			ValidateMethodInMatchFunc:          func(string) (bool, []string) { return true, nil },
		}
		return v
	}

	skipValidator := validationfakes.HTTPFieldsValidatorMock{}
	skipValidator.SkipValidationFunc = func() bool {
		return true
	}

	tests := []struct {
		match          gatewayv1.HTTPRouteMatch
		validator      *validationfakes.HTTPFieldsValidatorMock
		name           string
		expectErrField string
		expectErrCount int
	}{
		{
			validator: createAllValidValidator(),
			match: gatewayv1.HTTPRouteMatch{
				Path: &gatewayv1.HTTPPathMatch{
					Type:  helpers.GetPointer(gatewayv1.PathMatchPathPrefix),
					Value: helpers.GetPointer("/"),
				},
				Headers: []gatewayv1.HTTPHeaderMatch{
					{
						Type:  helpers.GetPointer(gatewayv1.HeaderMatchExact),
						Name:  "header",
						Value: "x",
					},
				},
				QueryParams: []gatewayv1.HTTPQueryParamMatch{
					{
						Type:  helpers.GetPointer(gatewayv1.QueryParamMatchExact),
						Name:  "param",
						Value: "y",
					},
				},
				Method: helpers.GetPointer(gatewayv1.HTTPMethodGet),
			},
			expectErrCount: 0,
			name:           "valid",
		},
		{
			validator: createAllValidValidator(),
			match: gatewayv1.HTTPRouteMatch{
				Path: &gatewayv1.HTTPPathMatch{
					Type:  helpers.GetPointer(gatewayv1.PathMatchExact),
					Value: helpers.GetPointer("/"),
				},
			},
			expectErrCount: 0,
			name:           "valid exact match",
		},
		{
			validator: createAllValidValidator(),
			match: gatewayv1.HTTPRouteMatch{
				Path: &gatewayv1.HTTPPathMatch{
					Type:  helpers.GetPointer(gatewayv1.PathMatchRegularExpression),
					Value: helpers.GetPointer("/foo/(.*)$"),
				},
			},
			expectErrCount: 0,
			name:           "valid regex match",
		},
		{
			validator: func() *validationfakes.HTTPFieldsValidatorMock {
				validator := createAllValidValidator()
				validator.ValidatePathInRegexMatchFunc = func(string) error {
					return errors.New("invalid path value")
				}
				return validator
			}(),
			match: gatewayv1.HTTPRouteMatch{
				Path: &gatewayv1.HTTPPathMatch{
					Type:  helpers.GetPointer(gatewayv1.PathMatchRegularExpression),
					Value: helpers.GetPointer("(foo"),
				},
			},
			expectErrCount: 1,
			name:           "bad path regex",
		},
		{
			validator: createAllValidValidator(),
			match: gatewayv1.HTTPRouteMatch{
				Path: &gatewayv1.HTTPPathMatch{
					Type:  helpers.GetPointer(gatewayv1.PathMatchPathPrefix),
					Value: helpers.GetPointer("/_ngf-internal-path"),
				},
			},
			expectErrCount: 1,
			name:           "bad path prefix",
		},
		{
			validator: func() *validationfakes.HTTPFieldsValidatorMock {
				validator := createAllValidValidator()
				validator.ValidatePathInMatchFunc = func(string) error {
					return errors.New("invalid path value")
				}
				return validator
			}(),
			match: gatewayv1.HTTPRouteMatch{
				Path: &gatewayv1.HTTPPathMatch{
					Type:  helpers.GetPointer(gatewayv1.PathMatchPathPrefix),
					Value: helpers.GetPointer("/"),
				},
			},
			expectErrCount: 1,
			name:           "wrong path value",
		},
		{
			validator: createAllValidValidator(),
			match: gatewayv1.HTTPRouteMatch{
				Headers: []gatewayv1.HTTPHeaderMatch{
					{
						Type:  nil,
						Name:  "header",
						Value: "x",
					},
				},
			},
			expectErrCount: 1,
			name:           "header match type is nil",
		},
		{
			validator: func() *validationfakes.HTTPFieldsValidatorMock {
				validator := createAllValidValidator()
				validator.ValidateHeaderNameInMatchFunc = func(string) error {
					return errors.New("invalid header name")
				}
				return validator
			}(),
			match: gatewayv1.HTTPRouteMatch{
				Headers: []gatewayv1.HTTPHeaderMatch{
					{
						Type:  helpers.GetPointer(gatewayv1.HeaderMatchExact),
						Name:  "header", // any value is invalid by the validator
						Value: "x",
					},
				},
			},
			expectErrCount: 1,
			name:           "header name is invalid",
		},
		{
			validator: createAllValidValidator(),
			match: gatewayv1.HTTPRouteMatch{
				Headers: []gatewayv1.HTTPHeaderMatch{
					{
						Type:  helpers.GetPointer(gatewayv1.HeaderMatchType("invalid")),
						Name:  "header",
						Value: "x",
					},
				},
			},
			expectErrCount: 1,
			name:           "header match type is invalid",
		},
		{
			validator: func() *validationfakes.HTTPFieldsValidatorMock {
				validator := createAllValidValidator()
				validator.ValidateHeaderValueInMatchFunc = func(string) error {
					return errors.New("invalid header value")
				}
				return validator
			}(),
			match: gatewayv1.HTTPRouteMatch{
				Headers: []gatewayv1.HTTPHeaderMatch{
					{
						Type:  helpers.GetPointer(gatewayv1.HeaderMatchExact),
						Name:  "header",
						Value: "x", // any value is invalid by the validator
					},
				},
			},
			expectErrCount: 1,
			name:           "header value is invalid",
		},
		{
			validator: createAllValidValidator(),
			match: gatewayv1.HTTPRouteMatch{
				QueryParams: []gatewayv1.HTTPQueryParamMatch{
					{
						Type:  nil,
						Name:  "param",
						Value: "y",
					},
				},
			},
			expectErrCount: 1,
			name:           "query param match type is nil",
		},
		{
			validator: createAllValidValidator(),
			match: gatewayv1.HTTPRouteMatch{
				QueryParams: []gatewayv1.HTTPQueryParamMatch{
					{
						Type:  helpers.GetPointer(gatewayv1.QueryParamMatchType("invalid")),
						Name:  "param",
						Value: "y",
					},
				},
			},
			expectErrCount: 1,
			name:           "query param match type is invalid",
		},
		{
			validator: func() *validationfakes.HTTPFieldsValidatorMock {
				validator := createAllValidValidator()
				validator.ValidateQueryParamNameInMatchFunc = func(string) error {
					return errors.New("invalid query param name")
				}
				return validator
			}(),
			match: gatewayv1.HTTPRouteMatch{
				QueryParams: []gatewayv1.HTTPQueryParamMatch{
					{
						Type:  helpers.GetPointer(gatewayv1.QueryParamMatchExact),
						Name:  "param", // any value is invalid by the validator
						Value: "y",
					},
				},
			},
			expectErrCount: 1,
			name:           "query param name is invalid",
		},
		{
			validator: func() *validationfakes.HTTPFieldsValidatorMock {
				validator := createAllValidValidator()
				validator.ValidateQueryParamValueInMatchFunc = func(string) error {
					return errors.New("invalid query param value")
				}
				return validator
			}(),
			match: gatewayv1.HTTPRouteMatch{
				QueryParams: []gatewayv1.HTTPQueryParamMatch{
					{
						Type:  helpers.GetPointer(gatewayv1.QueryParamMatchExact),
						Name:  "param",
						Value: "y", // any value is invalid by the validator
					},
				},
			},
			expectErrCount: 1,
			name:           "query param value is invalid",
		},
		{
			validator: func() *validationfakes.HTTPFieldsValidatorMock {
				validator := createAllValidValidator()
				validator.ValidateMethodInMatchFunc = func(string) (bool, []string) {
					return false, []string{"VALID_METHOD"}
				}
				return validator
			}(),
			match: gatewayv1.HTTPRouteMatch{
				Method: helpers.GetPointer(gatewayv1.HTTPMethodGet), // any value is invalid by the validator
			},
			expectErrCount: 1,
			name:           "method is invalid",
		},
		{
			validator: func() *validationfakes.HTTPFieldsValidatorMock {
				validator := createAllValidValidator()
				validator.ValidateHeaderRegexInMatchFunc = func(string) error {
					return errors.New("invalid header regex")
				}
				return validator
			}(),
			match: gatewayv1.HTTPRouteMatch{
				Headers: []gatewayv1.HTTPHeaderMatch{
					{
						Type:  helpers.GetPointer(gatewayv1.HeaderMatchRegularExpression),
						Name:  "header",
						Value: "a((",
					},
				},
			},
			expectErrCount: 1,
			expectErrField: "test.headers[0].value",
			name:           "header regex is invalid",
		},
		{
			validator: func() *validationfakes.HTTPFieldsValidatorMock {
				validator := createAllValidValidator()
				validator.ValidateQueryParamRegexInMatchFunc = func(string) error {
					return errors.New("invalid query param regex")
				}
				return validator
			}(),
			match: gatewayv1.HTTPRouteMatch{
				QueryParams: []gatewayv1.HTTPQueryParamMatch{
					{
						Type:  helpers.GetPointer(gatewayv1.QueryParamMatchRegularExpression),
						Name:  "param",
						Value: "a((",
					},
				},
			},
			expectErrCount: 1,
			expectErrField: "test.queryParams[0].value",
			name:           "query param regex is invalid",
		},
		{
			validator: func() *validationfakes.HTTPFieldsValidatorMock {
				validator := createAllValidValidator()
				validator.ValidateHeaderValueInMatchFunc = func(string) error {
					return errors.New("exact header value validation must not run for a regex")
				}
				validator.ValidateQueryParamValueInMatchFunc = func(string) error {
					return errors.New("exact query param value validation must not run for a regex")
				}
				return validator
			}(),
			match: gatewayv1.HTTPRouteMatch{
				Headers: []gatewayv1.HTTPHeaderMatch{
					{
						Type:  helpers.GetPointer(gatewayv1.HeaderMatchRegularExpression),
						Name:  "header",
						Value: "a+",
					},
				},
				QueryParams: []gatewayv1.HTTPQueryParamMatch{
					{
						Type:  helpers.GetPointer(gatewayv1.QueryParamMatchRegularExpression),
						Name:  "param",
						Value: "b+",
					},
				},
			},
			expectErrCount: 0,
			name:           "regex values are validated only as regexes",
		},
		{
			validator: createAllValidValidator(),
			match: gatewayv1.HTTPRouteMatch{
				Path: &gatewayv1.HTTPPathMatch{
					Type:  helpers.GetPointer(gatewayv1.PathMatchRegularExpression),
					Value: helpers.GetPointer("/foo/(.*)$"),
				},
				Headers: []gatewayv1.HTTPHeaderMatch{
					{
						Type:  helpers.GetPointer(gatewayv1.HeaderMatchType("invalid")), // invalid
						Name:  "header",
						Value: "x",
					},
				},
				QueryParams: []gatewayv1.HTTPQueryParamMatch{
					{
						Type:  helpers.GetPointer(gatewayv1.QueryParamMatchType("invalid")), // invalid
						Name:  "param",
						Value: "y",
					},
				},
			},
			expectErrCount: 2,
			name:           "multiple errors",
		},
		{
			validator:      &skipValidator,
			expectErrCount: 0,
			name:           "skip validation",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			allErrs := validateMatch(test.validator, test.match, field.NewPath("test"))
			g.Expect(allErrs).To(HaveLen(test.expectErrCount))
			if test.expectErrField != "" {
				g.Expect(allErrs[0].Type).To(Equal(field.ErrorTypeInvalid))
				g.Expect(allErrs[0].Field).To(Equal(test.expectErrField))
			}
		})
	}
}

// TestValidateMatchRegexConstructs pins which regex constructs a match may use: a path regex has its capturing
// group names removed when the NGINX configuration is generated, so names are allowed there, while a header regex
// is written into a map key as written, so they are not. Both reject an unbounded lookbehind.
func TestValidateMatchRegexConstructs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		match          gatewayv1.HTTPRouteMatch
		name           string
		expectDetail   string
		expectErrCount int
	}{
		{
			match: gatewayv1.HTTPRouteMatch{
				Path: &gatewayv1.HTTPPathMatch{
					Type:  helpers.GetPointer(gatewayv1.PathMatchRegularExpression),
					Value: helpers.GetPointer("/a(?<authres>.*)"),
				},
			},
			name:           "path regex with a named group",
			expectErrCount: 0,
		},
		{
			match: gatewayv1.HTTPRouteMatch{
				Path: &gatewayv1.HTTPPathMatch{
					Type:  helpers.GetPointer(gatewayv1.PathMatchRegularExpression),
					Value: helpers.GetPointer("/a(?<=b+)c"),
				},
			},
			name:           "path regex with an unbounded lookbehind",
			expectErrCount: 1,
			expectDetail:   "lookbehind assertions must have a bounded length",
		},
		{
			match: gatewayv1.HTTPRouteMatch{
				Headers: []gatewayv1.HTTPHeaderMatch{
					{
						Type:  helpers.GetPointer(gatewayv1.HeaderMatchRegularExpression),
						Name:  "header",
						Value: "a(?<authres>.*)",
					},
				},
			},
			name:           "header regex with a named group",
			expectErrCount: 1,
			expectDetail:   "named capture groups are not supported",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			allErrs := validateMatch(ngfvalidation.HTTPValidator{}, test.match, field.NewPath("test"))
			g.Expect(allErrs).To(HaveLen(test.expectErrCount))
			if test.expectDetail != "" {
				g.Expect(allErrs[0].Type).To(Equal(field.ErrorTypeInvalid))
				g.Expect(allErrs[0].Detail).To(ContainSubstring(test.expectDetail))
			}
		})
	}
}

func TestValidateFilterRedirect(t *testing.T) {
	t.Parallel()
	createAllValidValidator := func() *validationfakes.HTTPFieldsValidatorMock {
		return &validationfakes.HTTPFieldsValidatorMock{
			ValidateRedirectSchemeFunc: func(string) (bool, []string) { return true, nil },
			ValidateHostnameFunc:       func(string) error { return nil },
			ValidateRedirectPortFunc:   func(int32) error { return nil },
			ValidatePathFunc:           func(string) error { return nil },
		}
	}

	tests := []struct {
		requestRedirect *gatewayv1.HTTPRequestRedirectFilter
		validator       *validationfakes.HTTPFieldsValidatorMock
		name            string
		expectErrCount  int
	}{
		{
			validator:       &validationfakes.HTTPFieldsValidatorMock{},
			requestRedirect: nil,
			name:            "nil filter",
			expectErrCount:  1,
		},
		{
			validator: createAllValidValidator(),
			requestRedirect: &gatewayv1.HTTPRequestRedirectFilter{
				Scheme:     helpers.GetPointer("http"),
				Hostname:   helpers.GetPointer[gatewayv1.PreciseHostname]("example.com"),
				Port:       helpers.GetPointer[gatewayv1.PortNumber](80),
				StatusCode: helpers.GetPointer(301),
				Path: &gatewayv1.HTTPPathModifier{
					Type:            gatewayv1.FullPathHTTPPathModifier,
					ReplaceFullPath: helpers.GetPointer("/path"),
				},
			},
			expectErrCount: 0,
			name:           "valid redirect filter",
		},
		{
			validator:       createAllValidValidator(),
			requestRedirect: &gatewayv1.HTTPRequestRedirectFilter{},
			expectErrCount:  0,
			name:            "valid redirect filter with no fields set",
		},
		{
			validator: func() *validationfakes.HTTPFieldsValidatorMock {
				validator := createAllValidValidator()
				validator.ValidateRedirectSchemeFunc = func(string) (bool, []string) {
					return false, []string{"valid-scheme"}
				}
				return validator
			}(),
			requestRedirect: &gatewayv1.HTTPRequestRedirectFilter{
				Scheme: helpers.GetPointer("http"), // any value is invalid by the validator
			},
			expectErrCount: 1,
			name:           "redirect filter with invalid scheme",
		},
		{
			validator: func() *validationfakes.HTTPFieldsValidatorMock {
				validator := createAllValidValidator()
				validator.ValidateHostnameFunc = func(string) error {
					return errors.New("invalid hostname")
				}
				return validator
			}(),
			requestRedirect: &gatewayv1.HTTPRequestRedirectFilter{
				Hostname: helpers.GetPointer[gatewayv1.PreciseHostname](
					"example.com",
				), // any value is invalid by the validator
			},
			expectErrCount: 1,
			name:           "redirect filter with invalid hostname",
		},
		{
			validator: func() *validationfakes.HTTPFieldsValidatorMock {
				validator := createAllValidValidator()
				validator.ValidateRedirectPortFunc = func(gatewayv1.PortNumber) error {
					return errors.New("invalid port")
				}
				return validator
			}(),
			requestRedirect: &gatewayv1.HTTPRequestRedirectFilter{
				Port: helpers.GetPointer[gatewayv1.PortNumber](80), // any value is invalid by the validator
			},
			expectErrCount: 1,
			name:           "redirect filter with invalid port",
		},
		{
			validator: func() *validationfakes.HTTPFieldsValidatorMock {
				validator := &validationfakes.HTTPFieldsValidatorMock{}
				validator.ValidatePathFunc = func(string) error {
					return errors.New("invalid path value")
				}
				return validator
			}(),
			requestRedirect: &gatewayv1.HTTPRequestRedirectFilter{
				Path: &gatewayv1.HTTPPathModifier{
					Type:            gatewayv1.FullPathHTTPPathModifier,
					ReplaceFullPath: helpers.GetPointer("/path"),
				}, // any value is invalid by the validator
			},
			expectErrCount: 1,
			name:           "redirect filter with invalid full path",
		},
		{
			validator: func() *validationfakes.HTTPFieldsValidatorMock {
				validator := &validationfakes.HTTPFieldsValidatorMock{}
				validator.ValidatePathFunc = func(string) error {
					return errors.New("invalid path")
				}
				return validator
			}(),
			requestRedirect: &gatewayv1.HTTPRequestRedirectFilter{
				Path: &gatewayv1.HTTPPathModifier{
					Type:               gatewayv1.PrefixMatchHTTPPathModifier,
					ReplacePrefixMatch: helpers.GetPointer("/path"),
				}, // any value is invalid by the validator
			},
			expectErrCount: 1,
			name:           "redirect filter with invalid prefix path",
		},
		{
			validator: &validationfakes.HTTPFieldsValidatorMock{},
			requestRedirect: &gatewayv1.HTTPRequestRedirectFilter{
				Path: &gatewayv1.HTTPPathModifier{
					Type: "invalid-type",
				},
			},
			expectErrCount: 1,
			name:           "redirect filter with invalid path type",
		},
		{
			validator: func() *validationfakes.HTTPFieldsValidatorMock {
				validator := createAllValidValidator()
				validator.ValidateHostnameFunc = func(string) error {
					return errors.New("invalid hostname")
				}
				validator.ValidateRedirectPortFunc = func(gatewayv1.PortNumber) error {
					return errors.New("invalid port")
				}
				return validator
			}(),
			requestRedirect: &gatewayv1.HTTPRequestRedirectFilter{
				Hostname: helpers.GetPointer[gatewayv1.PreciseHostname](
					"example.com",
				), // any value is invalid by the validator
				Port: helpers.GetPointer[gatewayv1.PortNumber](
					80,
				), // any value is invalid by the validator
			},
			expectErrCount: 2,
			name:           "redirect filter with multiple errors",
		},
	}

	filterPath := field.NewPath("test")

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			allErrs := validateFilterRedirect(test.validator, test.requestRedirect, filterPath)
			g.Expect(allErrs).To(HaveLen(test.expectErrCount))
		})
	}
}

func TestValidateFilterRewrite(t *testing.T) {
	t.Parallel()
	tests := []struct {
		urlRewrite     *gatewayv1.HTTPURLRewriteFilter
		validator      *validationfakes.HTTPFieldsValidatorMock
		name           string
		expectErrCount int
	}{
		{
			validator:      &validationfakes.HTTPFieldsValidatorMock{},
			urlRewrite:     nil,
			name:           "nil filter",
			expectErrCount: 1,
		},
		{
			validator: &validationfakes.HTTPFieldsValidatorMock{
				ValidateHostnameFunc: func(string) error { return nil },
				ValidatePathFunc:     func(string) error { return nil },
			},
			urlRewrite: &gatewayv1.HTTPURLRewriteFilter{
				Hostname: helpers.GetPointer[gatewayv1.PreciseHostname]("example.com"),
				Path: &gatewayv1.HTTPPathModifier{
					Type:            gatewayv1.FullPathHTTPPathModifier,
					ReplaceFullPath: helpers.GetPointer("/path"),
				},
			},
			expectErrCount: 0,
			name:           "valid rewrite filter",
		},
		{
			validator:      &validationfakes.HTTPFieldsValidatorMock{},
			urlRewrite:     &gatewayv1.HTTPURLRewriteFilter{},
			expectErrCount: 0,
			name:           "valid rewrite filter with no fields set",
		},
		{
			validator: func() *validationfakes.HTTPFieldsValidatorMock {
				validator := &validationfakes.HTTPFieldsValidatorMock{}
				validator.ValidateHostnameFunc = func(string) error {
					return errors.New("invalid hostname")
				}
				return validator
			}(),
			urlRewrite: &gatewayv1.HTTPURLRewriteFilter{
				Hostname: helpers.GetPointer[gatewayv1.PreciseHostname](
					"example.com",
				), // any value is invalid by the validator
			},
			expectErrCount: 1,
			name:           "rewrite filter with invalid hostname",
		},
		{
			validator: &validationfakes.HTTPFieldsValidatorMock{
				ValidatePathFunc: func(string) error { return nil },
			},
			urlRewrite: &gatewayv1.HTTPURLRewriteFilter{
				Path: &gatewayv1.HTTPPathModifier{
					Type: "bad-type",
				},
			},
			expectErrCount: 1,
			name:           "rewrite filter with invalid path type",
		},
		{
			validator: func() *validationfakes.HTTPFieldsValidatorMock {
				validator := &validationfakes.HTTPFieldsValidatorMock{}
				validator.ValidatePathFunc = func(string) error {
					return errors.New("invalid path value")
				}
				return validator
			}(),
			urlRewrite: &gatewayv1.HTTPURLRewriteFilter{
				Path: &gatewayv1.HTTPPathModifier{
					Type:            gatewayv1.FullPathHTTPPathModifier,
					ReplaceFullPath: helpers.GetPointer("/path"),
				}, // any value is invalid by the validator
			},
			expectErrCount: 1,
			name:           "rewrite filter with invalid full path",
		},
		{
			validator: func() *validationfakes.HTTPFieldsValidatorMock {
				validator := &validationfakes.HTTPFieldsValidatorMock{}
				validator.ValidatePathFunc = func(string) error {
					return errors.New("invalid path")
				}
				return validator
			}(),
			urlRewrite: &gatewayv1.HTTPURLRewriteFilter{
				Path: &gatewayv1.HTTPPathModifier{
					Type:               gatewayv1.PrefixMatchHTTPPathModifier,
					ReplacePrefixMatch: helpers.GetPointer("/path"),
				}, // any value is invalid by the validator
			},
			expectErrCount: 1,
			name:           "rewrite filter with invalid prefix path",
		},
		{
			validator: func() *validationfakes.HTTPFieldsValidatorMock {
				validator := &validationfakes.HTTPFieldsValidatorMock{}
				validator.ValidateHostnameFunc = func(string) error {
					return errors.New("invalid hostname")
				}
				validator.ValidatePathFunc = func(string) error {
					return errors.New("invalid path")
				}
				return validator
			}(),
			urlRewrite: &gatewayv1.HTTPURLRewriteFilter{
				Hostname: helpers.GetPointer[gatewayv1.PreciseHostname](
					"example.com",
				), // any value is invalid by the validator
				Path: &gatewayv1.HTTPPathModifier{
					Type:               gatewayv1.PrefixMatchHTTPPathModifier,
					ReplacePrefixMatch: helpers.GetPointer("/path"),
				}, // any value is invalid by the validator
			},
			expectErrCount: 2,
			name:           "rewrite filter with multiple errors",
		},
	}

	filterPath := field.NewPath("test")

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			allErrs := validateFilterRewrite(test.validator, test.urlRewrite, filterPath)
			g.Expect(allErrs).To(HaveLen(test.expectErrCount))
		})
	}
}

func TestUnsupportedFieldsErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		specRule       gatewayv1.HTTPRouteRule
		name           string
		expectedErrors int
	}{
		{
			name:           "No unsupported fields",
			specRule:       gatewayv1.HTTPRouteRule{}, // Empty rule, no unsupported fields
			expectedErrors: 0,
		},
		{
			name: "One unsupported field",
			specRule: gatewayv1.HTTPRouteRule{
				Name: helpers.GetPointer[gatewayv1.SectionName]("unsupported-name"),
			},
			expectedErrors: 1,
		},
		{
			name: "Multiple unsupported fields",
			specRule: gatewayv1.HTTPRouteRule{
				Name: helpers.GetPointer[gatewayv1.SectionName]("unsupported-name"),
				Timeouts: helpers.GetPointer(gatewayv1.HTTPRouteTimeouts{
					Request: (*gatewayv1.Duration)(helpers.GetPointer("unsupported-timeouts")),
				}),
				Retry: helpers.GetPointer(gatewayv1.HTTPRouteRetry{Attempts: helpers.GetPointer(3)}),
				//nolint:staticcheck // deprecated field, GEP-4894
				SessionPersistence: helpers.GetPointer(gatewayv1.SessionPersistence{
					Type: helpers.GetPointer(gatewayv1.SessionPersistenceType("unsupported-session-persistence")),
				}),
			},
			expectedErrors: 4,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			rulePath := field.NewPath("spec").Child("rules")
			var errors routeRuleErrors

			unsupportedFieldsErrors := checkForUnsupportedHTTPFields(
				test.specRule,
				rulePath,
				FeatureFlags{
					Plus:         false,
					Experimental: false,
				},
			)
			if len(unsupportedFieldsErrors) > 0 {
				errors.warn = append(errors.warn, unsupportedFieldsErrors...)
			}

			g.Expect(errors.warn).To(HaveLen(test.expectedErrors))
		})
	}
}

func TestProcessHTTPRouteRules_UnsupportedFields(t *testing.T) {
	t.Parallel()
	routeNsName := types.NamespacedName{
		Namespace: "test",
		Name:      "route",
	}

	tests := []struct {
		name          string
		specRules     []gatewayv1.HTTPRouteRule
		expectedConds []conditions.Condition
		expectedWarns int
		expectedValid bool
		plusEnabled   bool
		experimental  bool
	}{
		{
			name:          "No unsupported fields",
			specRules:     []gatewayv1.HTTPRouteRule{{}},
			expectedValid: true,
			expectedConds: nil,
			expectedWarns: 0,
		},
		{
			name: "One unsupported field",
			specRules: []gatewayv1.HTTPRouteRule{
				{
					Name: helpers.GetPointer[gatewayv1.SectionName]("unsupported-name"),
				},
			},
			expectedValid: true,
			expectedConds: []conditions.Condition{
				conditions.NewRouteAcceptedUnsupportedField("spec.rules[0].name: Forbidden: Name"),
			},
			expectedWarns: 1,
		},
		{
			name: "Multiple unsupported fields",
			specRules: []gatewayv1.HTTPRouteRule{
				{
					Name: helpers.GetPointer[gatewayv1.SectionName]("unsupported-name"),
					Timeouts: helpers.GetPointer(gatewayv1.HTTPRouteTimeouts{
						Request: (*gatewayv1.Duration)(helpers.GetPointer("unsupported-timeouts")),
					}),
					Retry: helpers.GetPointer(gatewayv1.HTTPRouteRetry{Attempts: helpers.GetPointer(3)}),
					SessionPersistence: helpers.GetPointer(gatewayv1.SessionPersistence{
						Type: helpers.GetPointer(gatewayv1.CookieBasedSessionPersistence),
						Cookie: &gatewayv1.CookieConfig{
							Name: helpers.GetPointer[gatewayv1.CookieName]("session_id"),
						},
					}),
				},
			},
			expectedValid: true,
			expectedConds: []conditions.Condition{
				conditions.NewRouteAcceptedUnsupportedField(
					"[spec.rules[0].name: Forbidden: Name, spec.rules[0].timeouts: Forbidden: Timeouts, " +
						"spec.rules[0].retry: Forbidden: Retry]",
				),
			},
			experimental:  true,
			plusEnabled:   false,
			expectedWarns: 3,
		},
		{
			name: "Session persistence unsupported with experimental disabled",
			specRules: []gatewayv1.HTTPRouteRule{
				{
					SessionPersistence: helpers.GetPointer(gatewayv1.SessionPersistence{
						Type: helpers.GetPointer(gatewayv1.CookieBasedSessionPersistence),
						Cookie: &gatewayv1.CookieConfig{
							Name: helpers.GetPointer[gatewayv1.CookieName]("session_id"),
						},
					}),
				},
			},
			expectedValid: true,
			expectedConds: []conditions.Condition{
				conditions.NewRouteAcceptedUnsupportedField(fmt.Sprintf("spec.rules[0].sessionPersistence: Forbidden: "+
					"%s", spErrMsg)),
			},
			expectedWarns: 1,
			plusEnabled:   true,
			experimental:  false,
		},
		{
			name: "SessionPersistence field with experimental enabled",
			specRules: []gatewayv1.HTTPRouteRule{
				{
					SessionPersistence: helpers.GetPointer(gatewayv1.SessionPersistence{
						Type: helpers.GetPointer(gatewayv1.CookieBasedSessionPersistence),
						Cookie: &gatewayv1.CookieConfig{
							Name: helpers.GetPointer[gatewayv1.CookieName]("session_id"),
						},
					}),
				},
			},
			expectedValid: true,
			expectedConds: nil,
			expectedWarns: 0,
			experimental:  true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			_, valid, conds := processHTTPRouteRules(
				test.specRules,
				validation.SkipValidator{},
				nil,
				nil,
				routeNsName,
				FeatureFlags{
					Plus:         test.plusEnabled,
					Experimental: test.experimental,
				},
			)

			g.Expect(valid).To(Equal(test.expectedValid))
			if test.expectedConds == nil {
				g.Expect(conds).To(BeEmpty())
			} else {
				g.Expect(conds).To(HaveLen(len(test.expectedConds)))
				for i, expectedCond := range test.expectedConds {
					g.Expect(conds[i].Message).To(Equal(expectedCond.Message))
				}
			}
		})
	}
}
