package graph

import (
	"errors"
	"testing"

	"github.com/go-logr/logr"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	ngfAPI "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/conditions"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph/shared/secrets"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/resolver"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/validation"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/validation/validationfakes"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/kinds"
)

func createMCPTokenSecret(name string, data map[string][]byte) (resolver.ResourceKey, client.Object) {
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: name},
		Type:       corev1.SecretTypeOpaque,
		Data:       data,
	}

	return resolver.ResourceKey{
		ResourceType:   resolver.ResourceTypeSecret,
		NamespacedName: client.ObjectKeyFromObject(secret),
	}, secret
}

func createMCPValidator() *validationfakes.HTTPFieldsValidatorMock {
	return &validationfakes.HTTPFieldsValidatorMock{
		SkipValidationFunc:             func() bool { return false },
		ValidatePathInMatchFunc:        func(string) error { return nil },
		ValidateHeaderNameInMatchFunc:  func(string) error { return nil },
		ValidateHeaderValueInMatchFunc: func(string) error { return nil },
		ValidatePathFunc:               func(string) error { return nil },
	}
}

func createMCPRoute(rules ...ngfAPI.MCPRouteRule) *ngfAPI.MCPRoute {
	return &ngfAPI.MCPRoute{
		ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "mcp"},
		Spec: ngfAPI.MCPRouteSpec{
			ParentRefs: []gatewayv1.ParentReference{
				{Name: "gateway", SectionName: helpers.GetPointer[gatewayv1.SectionName]("listener")},
			},
			Hostnames: []gatewayv1.Hostname{"example.com"},
			Rules:     rules,
		},
	}
}

func createMCPBackendRef(name string) ngfAPI.MCPRouteBackendRef {
	return ngfAPI.MCPRouteBackendRef{
		BackendObjectReference: gatewayv1.BackendObjectReference{
			Name: gatewayv1.ObjectName(name),
			Port: helpers.GetPointer[gatewayv1.PortNumber](80),
		},
	}
}

func createMCPExactMatch(path string) ngfAPI.MCPRouteMatch {
	return ngfAPI.MCPRouteMatch{
		Path: &gatewayv1.HTTPPathMatch{
			Type:  helpers.GetPointer(gatewayv1.PathMatchExact),
			Value: helpers.GetPointer(path),
		},
	}
}

func TestBuildMCPRoute(t *testing.T) {
	t.Parallel()

	gwNsName := types.NamespacedName{Namespace: "test", Name: "gateway"}
	gateways := map[types.NamespacedName]*Gateway{
		gwNsName: {
			Source: &gatewayv1.Gateway{ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "gateway"}},
			Valid:  true,
		},
	}

	rule := ngfAPI.MCPRouteRule{
		Name:        "rule",
		BackendRefs: []ngfAPI.MCPRouteBackendRef{createMCPBackendRef("svc")},
	}

	t.Run("route attached to a Gateway", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		mcp := createMCPRoute(rule)
		r := buildMCPRoute(createMCPValidator(), mcp, gateways, nil, nil, resolver.NewResourceResolver(nil), nil)

		g.Expect(r).ToNot(BeNil())
		g.Expect(r.RouteType).To(Equal(RouteTypeMCP))
		g.Expect(r.Source).To(BeIdenticalTo(mcp))
		g.Expect(r.Valid).To(BeTrue())
		g.Expect(r.Attachable).To(BeTrue())
		g.Expect(r.Conditions).To(BeEmpty())
		g.Expect(r.ParentRefs).To(HaveLen(1))
		g.Expect(r.ParentRefs[0].GatewayNsName).To(Equal(gwNsName))
		g.Expect(r.Spec.Hostnames).To(Equal(mcp.Spec.Hostnames))
		g.Expect(r.Spec.Rules).To(HaveLen(1))
	})

	t.Run("route not attached to any Gateway", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		r := buildMCPRoute(
			createMCPValidator(),
			createMCPRoute(rule),
			map[types.NamespacedName]*Gateway{},
			nil,
			nil,
			resolver.NewResourceResolver(nil),
			nil,
		)

		g.Expect(r).To(BeNil())
	})

	t.Run("invalid hostname", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		mcp := createMCPRoute(rule)
		mcp.Spec.Hostnames = []gatewayv1.Hostname{"*.*.example.com"}

		r := buildMCPRoute(createMCPValidator(), mcp, gateways, nil, nil, resolver.NewResourceResolver(nil), nil)

		g.Expect(r).ToNot(BeNil())
		g.Expect(r.Valid).To(BeFalse())
		g.Expect(r.Attachable).To(BeFalse())
		g.Expect(r.Conditions).To(HaveLen(1))
		g.Expect(r.Conditions[0].Reason).To(Equal(string(gatewayv1.RouteReasonUnsupportedValue)))
	})
}

func TestProcessMCPRouteRules(t *testing.T) {
	t.Parallel()

	validTokenKey, validTokenSecret := createMCPTokenSecret("valid-token", map[string][]byte{
		secrets.MCPTokenKey: []byte("test-token\n"),
	})
	badTokenKey, badTokenSecret := createMCPTokenSecret("bad-token", map[string][]byte{
		secrets.MCPTokenKey: []byte("two words"),
	})
	missingKeyKey, missingKeySecret := createMCPTokenSecret("missing-key", map[string][]byte{
		"other": []byte("abc"),
	})

	resourceResolver := resolver.NewResourceResolver(map[resolver.ResourceKey]client.Object{
		validTokenKey: validTokenSecret,
		badTokenKey:   badTokenSecret,
		missingKeyKey: missingKeySecret,
	})

	withCredential := func(secretName string) ngfAPI.MCPRouteBackendRef {
		ref := createMCPBackendRef("svc")
		ref.Credentials = &ngfAPI.MemberCredentials{SecretRef: ngfAPI.LocalObjectReference{Name: secretName}}
		return ref
	}
	withPath := func(path string) ngfAPI.MCPRouteBackendRef {
		ref := createMCPBackendRef("svc")
		ref.Path = helpers.GetPointer(path)
		return ref
	}
	exactMatches := func(path string) []gatewayv1.HTTPRouteMatch {
		return []gatewayv1.HTTPRouteMatch{{Path: createMCPExactMatch(path).Path}}
	}
	defaultMatches := exactMatches("/")

	tests := []struct {
		validator       *validationfakes.HTTPFieldsValidatorMock
		name            string
		expectedMembers []MCPMember
		expectedReasons []string
		expectedMatches []gatewayv1.HTTPRouteMatch
		rules           []ngfAPI.MCPRouteRule
		expectedBackend []string
		// expectedValid applies to both the route and the matches of the rule.
		expectedValid bool
	}{
		{
			name: "defaults to the exact path / for the rule and the member",
			rules: []ngfAPI.MCPRouteRule{
				{Name: "rule", BackendRefs: []ngfAPI.MCPRouteBackendRef{createMCPBackendRef("svc")}},
			},
			expectedValid:   true,
			expectedMatches: defaultMatches,
			expectedBackend: []string{"svc"},
			expectedMembers: []MCPMember{{Prefix: "svc", Path: "/"}},
		},
		{
			name: "match path and member path",
			rules: []ngfAPI.MCPRouteRule{
				{
					Name:        "rule",
					Matches:     []ngfAPI.MCPRouteMatch{createMCPExactMatch("/mcp")},
					BackendRefs: []ngfAPI.MCPRouteBackendRef{withPath("/member")},
				},
			},
			expectedValid:   true,
			expectedMatches: exactMatches("/mcp"),
			expectedBackend: []string{"svc"},
			expectedMembers: []MCPMember{{Prefix: "svc", Path: "/member"}},
		},
		{
			name: "valid credential",
			rules: []ngfAPI.MCPRouteRule{
				{
					Name:        "rule",
					BackendRefs: []ngfAPI.MCPRouteBackendRef{withCredential("valid-token")},
				},
			},
			expectedValid:   true,
			expectedMatches: defaultMatches,
			expectedBackend: []string{"svc"},
			expectedMembers: []MCPMember{{
				Prefix:           "svc",
				Path:             "/",
				CredentialSecret: &types.NamespacedName{Namespace: "test", Name: "valid-token"},
				Token:            "test-token",
			}},
		},
		{
			name: "credential Secret does not exist",
			rules: []ngfAPI.MCPRouteRule{
				{
					Name:        "rule",
					BackendRefs: []ngfAPI.MCPRouteBackendRef{withCredential("missing")},
				},
			},
			expectedValid:   true,
			expectedMatches: defaultMatches,
			expectedBackend: []string{"svc"},
			expectedMembers: []MCPMember{{
				Prefix:           "svc",
				Path:             "/",
				CredentialSecret: &types.NamespacedName{Namespace: "test", Name: "missing"},
			}},
			expectedReasons: []string{string(conditions.RouteReasonSecretNotFound)},
		},
		{
			name: "credential Secret without the token key",
			rules: []ngfAPI.MCPRouteRule{
				{
					Name:        "rule",
					BackendRefs: []ngfAPI.MCPRouteBackendRef{withCredential("missing-key")},
				},
			},
			expectedValid:   true,
			expectedMatches: defaultMatches,
			expectedBackend: []string{"svc"},
			expectedMembers: []MCPMember{{
				Prefix:           "svc",
				Path:             "/",
				CredentialSecret: &types.NamespacedName{Namespace: "test", Name: "missing-key"},
			}},
			expectedReasons: []string{string(conditions.RouteReasonInvalidSecret)},
		},
		{
			name: "credential Secret with an unusable token",
			rules: []ngfAPI.MCPRouteRule{
				{
					Name:        "rule",
					BackendRefs: []ngfAPI.MCPRouteBackendRef{withCredential("bad-token")},
				},
			},
			expectedValid:   true,
			expectedMatches: defaultMatches,
			expectedBackend: []string{"svc"},
			expectedMembers: []MCPMember{{
				Prefix:           "svc",
				Path:             "/",
				CredentialSecret: &types.NamespacedName{Namespace: "test", Name: "bad-token"},
			}},
			expectedReasons: []string{string(conditions.RouteReasonInvalidSecret)},
		},
		{
			name: "every backendRef is a member with its own prefix, path and credential",
			rules: []ngfAPI.MCPRouteRule{
				{
					Name: "rule",
					BackendRefs: []ngfAPI.MCPRouteBackendRef{
						createMCPBackendRef("first"),
						func() ngfAPI.MCPRouteBackendRef {
							ref := withCredential("valid-token")
							ref.Name = "second"
							ref.Prefix = helpers.GetPointer("two")
							ref.Path = helpers.GetPointer("/mcp")
							return ref
						}(),
						withCredential("missing"),
					},
				},
			},
			expectedValid:   true,
			expectedMatches: defaultMatches,
			expectedBackend: []string{"first", "second", "svc"},
			expectedMembers: []MCPMember{
				{Prefix: "first", Path: "/"},
				{
					Prefix:           "two",
					Path:             "/mcp",
					CredentialSecret: &types.NamespacedName{Namespace: "test", Name: "valid-token"},
					Token:            "test-token",
				},
				{
					Prefix:           "svc",
					Path:             "/",
					CredentialSecret: &types.NamespacedName{Namespace: "test", Name: "missing"},
				},
			},
			expectedReasons: []string{string(conditions.RouteReasonSecretNotFound)},
		},
		{
			name:            "rule without backendRefs",
			rules:           []ngfAPI.MCPRouteRule{{Name: "rule"}},
			expectedValid:   true,
			expectedMatches: defaultMatches,
			expectedMembers: []MCPMember{},
		},
		{
			name: "path match type other than Exact is invalid",
			rules: []ngfAPI.MCPRouteRule{
				{
					Name: "rule",
					Matches: []ngfAPI.MCPRouteMatch{
						{
							Path: &gatewayv1.HTTPPathMatch{
								Type:  helpers.GetPointer(gatewayv1.PathMatchPathPrefix),
								Value: helpers.GetPointer("/mcp"),
							},
						},
					},
					BackendRefs: []ngfAPI.MCPRouteBackendRef{createMCPBackendRef("svc")},
				},
			},
			expectedValid:   false,
			expectedMatches: exactMatches("/mcp"),
			expectedBackend: []string{"svc"},
			expectedMembers: []MCPMember{{Prefix: "svc", Path: "/"}},
			expectedReasons: []string{string(gatewayv1.RouteReasonUnsupportedValue)},
		},
		{
			name: "path match with the internal prefix is invalid",
			rules: []ngfAPI.MCPRouteRule{
				{
					Name:        "rule",
					Matches:     []ngfAPI.MCPRouteMatch{createMCPExactMatch("/_ngf-internal-mcp")},
					BackendRefs: []ngfAPI.MCPRouteBackendRef{createMCPBackendRef("svc")},
				},
			},
			expectedValid:   false,
			expectedMatches: exactMatches("/_ngf-internal-mcp"),
			expectedBackend: []string{"svc"},
			expectedMembers: []MCPMember{{Prefix: "svc", Path: "/"}},
			expectedReasons: []string{string(gatewayv1.RouteReasonUnsupportedValue)},
		},
		{
			name: "invalid member path is invalid",
			validator: func() *validationfakes.HTTPFieldsValidatorMock {
				v := createMCPValidator()
				v.ValidatePathFunc = func(string) error { return errors.New("bad path") }

				return v
			}(),
			rules: []ngfAPI.MCPRouteRule{
				{Name: "rule", BackendRefs: []ngfAPI.MCPRouteBackendRef{withPath("/bad")}},
			},
			expectedValid:   false,
			expectedMatches: defaultMatches,
			expectedBackend: []string{"svc"},
			expectedMembers: []MCPMember{{Prefix: "svc", Path: "/bad"}},
			expectedReasons: []string{string(gatewayv1.RouteReasonUnsupportedValue)},
		},
		{
			name: "member path outside the CRD pattern is invalid",
			rules: []ngfAPI.MCPRouteRule{
				{Name: "rule", BackendRefs: []ngfAPI.MCPRouteBackendRef{withPath(`/bad"path`)}},
			},
			expectedValid:   false,
			expectedMatches: defaultMatches,
			expectedBackend: []string{"svc"},
			expectedMembers: []MCPMember{{Prefix: "svc", Path: `/bad"path`}},
			expectedReasons: []string{string(gatewayv1.RouteReasonUnsupportedValue)},
		},
		{
			name: "member path with a percent-encoded character is invalid",
			rules: []ngfAPI.MCPRouteRule{
				{Name: "rule", BackendRefs: []ngfAPI.MCPRouteBackendRef{withPath("/my%20tool")}},
			},
			expectedValid:   false,
			expectedMatches: defaultMatches,
			expectedBackend: []string{"svc"},
			expectedMembers: []MCPMember{{Prefix: "svc", Path: "/my%20tool"}},
			expectedReasons: []string{string(gatewayv1.RouteReasonUnsupportedValue)},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			validator := test.validator
			if validator == nil {
				validator = createMCPValidator()
			}

			rules, valid, conds := processMCPRouteRules(
				test.rules,
				types.NamespacedName{Namespace: "test", Name: "mcp"},
				validator,
				nil,
				resourceResolver,
			)

			g.Expect(valid).To(Equal(test.expectedValid))
			g.Expect(rules).To(HaveLen(1))

			rule := rules[0]
			g.Expect(rule.ValidMatches).To(Equal(test.expectedValid))
			g.Expect(rule.Filters.Valid).To(BeTrue())
			g.Expect(rule.Matches).To(Equal(test.expectedMatches))
			g.Expect(rule.MCP.Members).To(Equal(test.expectedMembers))
			g.Expect(rule.MCP.Generation).To(HaveLen(16))

			backends := make([]string, 0, len(rule.RouteBackendRefs))
			for _, ref := range rule.RouteBackendRefs {
				backends = append(backends, string(ref.Name))
			}
			g.Expect(backends).To(ConsistOf(test.expectedBackend))

			reasons := make([]string, 0, len(conds))
			for _, c := range conds {
				reasons = append(reasons, c.Reason)
			}
			g.Expect(reasons).To(ConsistOf(test.expectedReasons))

			// The credential must never leak into the conditions.
			for _, c := range conds {
				g.Expect(c.Message).ToNot(ContainSubstring("test-token"))
				g.Expect(c.Message).ToNot(ContainSubstring("two words"))
			}
		})
	}
}

func TestProcessMCPRouteRules_Filters(t *testing.T) {
	t.Parallel()

	routeNsName := types.NamespacedName{Namespace: "test", Name: "mcp"}
	afKey := types.NamespacedName{Namespace: "test", Name: "af"}
	snippetKey := types.NamespacedName{Namespace: "test", Name: "snippet"}

	authFilter := func(valid bool) *AuthenticationFilter {
		return &AuthenticationFilter{
			Source: &ngfAPI.AuthenticationFilter{ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "af"}},
			Valid:  valid,
		}
	}
	extRef := func(kind, name string) ngfAPI.MCPRouteFilter {
		return ngfAPI.MCPRouteFilter{
			Type: ngfAPI.MCPRouteFilterExtensionRef,
			ExtensionRef: &gatewayv1.LocalObjectReference{
				Group: ngfAPI.GroupName,
				Kind:  gatewayv1.Kind(kind),
				Name:  gatewayv1.ObjectName(name),
			},
		}
	}
	ruleWith := func(filters ...ngfAPI.MCPRouteFilter) ngfAPI.MCPRouteRule {
		return ngfAPI.MCPRouteRule{
			Name:        "rule",
			Filters:     filters,
			BackendRefs: []ngfAPI.MCPRouteBackendRef{createMCPBackendRef("svc")},
		}
	}

	tests := []struct {
		name                  string
		rules                 []ngfAPI.MCPRouteRule
		authenticationFilters map[types.NamespacedName]*AuthenticationFilter
		snippetsFilters       map[types.NamespacedName]*SnippetsFilter
		expectedReasons       []string
		expectedValid         bool
		expectedFiltersValid  bool
		expectedReferenced    bool
		expectedResolved      bool
	}{
		{
			name:                  "valid AuthenticationFilter",
			rules:                 []ngfAPI.MCPRouteRule{ruleWith(extRef(kinds.AuthenticationFilter, "af"))},
			authenticationFilters: map[types.NamespacedName]*AuthenticationFilter{afKey: authFilter(true)},
			expectedValid:         true,
			expectedFiltersValid:  true,
			expectedReferenced:    true,
			expectedResolved:      true,
		},
		{
			name: "valid SnippetsFilter",
			rules: []ngfAPI.MCPRouteRule{
				ruleWith(extRef(kinds.SnippetsFilter, "snippet")),
			},
			snippetsFilters: map[types.NamespacedName]*SnippetsFilter{
				snippetKey: {Valid: true},
			},
			expectedValid:        true,
			expectedFiltersValid: true,
			expectedResolved:     true,
		},
		{
			name:                  "missing filter keeps the route valid and reports InvalidFilter",
			rules:                 []ngfAPI.MCPRouteRule{ruleWith(extRef(kinds.AuthenticationFilter, "missing"))},
			authenticationFilters: map[types.NamespacedName]*AuthenticationFilter{afKey: authFilter(true)},
			expectedValid:         true,
			expectedFiltersValid:  false,
			expectedReasons:       []string{string(conditions.RouteReasonInvalidFilter)},
		},
		{
			name:                  "invalid filter keeps the route valid and reports InvalidFilter",
			rules:                 []ngfAPI.MCPRouteRule{ruleWith(extRef(kinds.AuthenticationFilter, "af"))},
			authenticationFilters: map[types.NamespacedName]*AuthenticationFilter{afKey: authFilter(false)},
			expectedValid:         true,
			expectedFiltersValid:  false,
			expectedReferenced:    true,
			expectedReasons:       []string{string(conditions.RouteReasonInvalidFilter)},
		},
		{
			name: "malformed ExtensionRef invalidates the rule",
			rules: []ngfAPI.MCPRouteRule{
				ruleWith(ngfAPI.MCPRouteFilter{Type: ngfAPI.MCPRouteFilterExtensionRef}),
			},
			expectedValid:        false,
			expectedFiltersValid: false,
			expectedReasons:      []string{string(gatewayv1.RouteReasonUnsupportedValue)},
		},
		{
			name: "unsupported kind invalidates the rule",
			rules: []ngfAPI.MCPRouteRule{
				ruleWith(extRef("Other", "af")),
			},
			expectedValid:        false,
			expectedFiltersValid: false,
			expectedReasons:      []string{string(gatewayv1.RouteReasonUnsupportedValue)},
		},
		{
			name: "two AuthenticationFilters invalidate the rule",
			rules: []ngfAPI.MCPRouteRule{
				ruleWith(extRef(kinds.AuthenticationFilter, "af"), extRef(kinds.AuthenticationFilter, "af")),
			},
			authenticationFilters: map[types.NamespacedName]*AuthenticationFilter{afKey: authFilter(true)},
			expectedValid:         false,
			expectedFiltersValid:  false,
			expectedReferenced:    true,
			expectedResolved:      true,
			expectedReasons:       []string{string(gatewayv1.RouteReasonUnsupportedValue)},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			resolvers := buildExtRefFilterResolvers("test", test.snippetsFilters, test.authenticationFilters)

			rules, valid, conds := processMCPRouteRules(
				test.rules,
				routeNsName,
				createMCPValidator(),
				resolvers,
				resolver.NewResourceResolver(nil),
			)

			g.Expect(valid).To(Equal(test.expectedValid))
			g.Expect(rules).To(HaveLen(1))
			g.Expect(rules[0].Filters.Valid).To(Equal(test.expectedFiltersValid))

			if test.expectedResolved {
				g.Expect(rules[0].Filters.Filters).ToNot(BeEmpty())
				g.Expect(rules[0].Filters.Filters[0].ResolvedExtensionRef).ToNot(BeNil())
				g.Expect(rules[0].Filters.Filters[0].RouteType).To(Equal(RouteTypeMCP))
				g.Expect(rules[0].Filters.Filters[0].FilterType).To(Equal(FilterExtensionRef))
			}

			if af, ok := test.authenticationFilters[afKey]; ok {
				g.Expect(af.Referenced).To(Equal(test.expectedReferenced))
			}

			reasons := make([]string, 0, len(conds))
			for _, c := range conds {
				reasons = append(reasons, c.Reason)
			}
			g.Expect(reasons).To(ConsistOf(test.expectedReasons))
		})
	}
}

func TestProcessMCPRouteRules_AuthorizationHeaderWarning(t *testing.T) {
	t.Parallel()

	tokenKey, tokenSecret := createMCPTokenSecret("valid-token", map[string][]byte{
		secrets.MCPTokenKey: []byte("test-token"),
	})
	resourceResolver := resolver.NewResourceResolver(map[resolver.ResourceKey]client.Object{tokenKey: tokenSecret})
	afKey := types.NamespacedName{Namespace: "test", Name: "af"}

	authz := func(header string) *ngfAPI.Authorization {
		return &ngfAPI.Authorization{Rules: []ngfAPI.Rule{{
			Claims: []ngfAPI.Claim{
				{Name: "sub", ProxySetHeader: helpers.GetPointer("X-User")},
				{Name: "tok", ProxySetHeader: helpers.GetPointer(header)},
			},
		}}}
	}
	jwt := func(header string) ngfAPI.AuthenticationFilterSpec {
		return ngfAPI.AuthenticationFilterSpec{Type: ngfAPI.AuthTypeJWT, JWT: &ngfAPI.JWTAuth{Authorization: authz(header)}}
	}
	oidc := func(header string) ngfAPI.AuthenticationFilterSpec {
		return ngfAPI.AuthenticationFilterSpec{
			Type: ngfAPI.AuthTypeOIDC, OIDC: &ngfAPI.OIDCAuth{Authorization: authz(header)},
		}
	}

	tests := []struct {
		name          string
		spec          ngfAPI.AuthenticationFilterSpec
		credential    string
		expectWarning bool
		// extraInvalidFilter adds a second AuthenticationFilter ref, which is invalid.
		extraInvalidFilter bool
	}{
		{
			name:          "JWT Authorization claim header with credential",
			spec:          jwt("authorization"),
			credential:    "valid-token",
			expectWarning: true,
		},
		{
			name:          "OIDC Authorization claim header with credential",
			spec:          oidc("Authorization"),
			credential:    "valid-token",
			expectWarning: true,
		},
		{
			name:               "Authorization claim header with credential and an invalid filter",
			spec:               jwt("Authorization"),
			credential:         "valid-token",
			extraInvalidFilter: true,
		},
		{name: "other claim header with credential", spec: jwt("X-Other"), credential: "valid-token"},
		{name: "Authorization claim header without credential", spec: jwt("Authorization")},
		{
			name:       "Authorization claim header with unusable credential",
			spec:       jwt("Authorization"),
			credential: "missing",
		},
		{
			name:       "Basic filter with credential",
			spec:       ngfAPI.AuthenticationFilterSpec{Type: ngfAPI.AuthTypeBasic},
			credential: "valid-token",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			backend := createMCPBackendRef("svc")
			if test.credential != "" {
				backend.Credentials = &ngfAPI.MemberCredentials{SecretRef: ngfAPI.LocalObjectReference{Name: test.credential}}
			}

			filters := []ngfAPI.MCPRouteFilter{{
				Type: ngfAPI.MCPRouteFilterExtensionRef,
				ExtensionRef: &gatewayv1.LocalObjectReference{
					Group: ngfAPI.GroupName, Kind: kinds.AuthenticationFilter, Name: "af",
				},
			}}
			if test.extraInvalidFilter {
				filters = append(filters, ngfAPI.MCPRouteFilter{
					Type: ngfAPI.MCPRouteFilterExtensionRef,
					ExtensionRef: &gatewayv1.LocalObjectReference{
						Group: ngfAPI.GroupName, Kind: kinds.AuthenticationFilter, Name: "missing",
					},
				})
			}

			rules, valid, conds := processMCPRouteRules(
				[]ngfAPI.MCPRouteRule{{
					Name:        "rule",
					Filters:     filters,
					BackendRefs: []ngfAPI.MCPRouteBackendRef{backend},
				}},
				types.NamespacedName{Namespace: "test", Name: "mcp"},
				createMCPValidator(),
				buildExtRefFilterResolvers("test", nil, map[types.NamespacedName]*AuthenticationFilter{
					afKey: {
						Source: &ngfAPI.AuthenticationFilter{
							ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "af"},
							Spec:       test.spec,
						},
						Valid: true,
					},
				}),
				resourceResolver,
			)

			// The warning never invalidates the rule; an invalid filter does.
			g.Expect(valid).To(Equal(!test.extraInvalidFilter))
			g.Expect(rules[0].ValidMatches).To(BeTrue())
			g.Expect(rules[0].Filters.Valid).To(Equal(!test.extraInvalidFilter))

			var warnings []conditions.Condition
			for _, c := range conds {
				if c.Reason == string(conditions.RouteReasonUnsupportedField) {
					warnings = append(warnings, c)
				}
			}

			if !test.expectWarning {
				g.Expect(warnings).To(BeEmpty())
				if test.extraInvalidFilter {
					g.Expect(conds).To(ContainElement(HaveField("Reason", string(gatewayv1.RouteReasonUnsupportedValue))))
				}
				return
			}

			g.Expect(warnings).To(HaveLen(1))
			g.Expect(warnings[0].Message).To(ContainSubstring("spec.rules[0].filters[0]"))
			g.Expect(warnings[0].Message).To(ContainSubstring(`AuthenticationFilter "af"`))
			g.Expect(warnings[0].Message).ToNot(ContainSubstring("test-token"))
		})
	}
}

func TestBuildGraph_MCPRoute(t *testing.T) {
	t.Parallel()

	const (
		controllerName = "my.controller"
		gcName         = "my-class"
	)

	gc := &gatewayv1.GatewayClass{
		ObjectMeta: metav1.ObjectMeta{Name: gcName},
		Spec:       gatewayv1.GatewayClassSpec{ControllerName: controllerName},
	}
	gw := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "gateway"},
		Spec: gatewayv1.GatewaySpec{
			GatewayClassName: gcName,
			Listeners: []gatewayv1.Listener{
				{Name: "http", Port: 80, Protocol: gatewayv1.HTTPProtocolType},
			},
		},
	}
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "svc"},
		Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 80}}},
	}
	tokenSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "token"},
		Type:       corev1.SecretTypeOpaque,
		Data:       map[string][]byte{secrets.MCPTokenKey: []byte("abc")},
	}

	backendRef := createMCPBackendRef("svc")
	backendRef.Credentials = &ngfAPI.MemberCredentials{SecretRef: ngfAPI.LocalObjectReference{Name: "token"}}

	mcp := &ngfAPI.MCPRoute{
		ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "mcp"},
		Spec: ngfAPI.MCPRouteSpec{
			ParentRefs: []gatewayv1.ParentReference{{Name: "gateway"}},
			Hostnames:  []gatewayv1.Hostname{"example.com"},
			Rules: []ngfAPI.MCPRouteRule{
				{Name: "rule", BackendRefs: []ngfAPI.MCPRouteBackendRef{backendRef}},
			},
		},
	}

	g := NewWithT(t)

	gr := BuildGraph(
		t.Context(),
		ClusterState{
			GatewayClasses: map[types.NamespacedName]*gatewayv1.GatewayClass{client.ObjectKeyFromObject(gc): gc},
			Gateways:       map[types.NamespacedName]*gatewayv1.Gateway{client.ObjectKeyFromObject(gw): gw},
			MCPRoutes:      map[types.NamespacedName]*ngfAPI.MCPRoute{client.ObjectKeyFromObject(mcp): mcp},
			Services:       map[types.NamespacedName]*corev1.Service{client.ObjectKeyFromObject(svc): svc},
			Secrets:        map[types.NamespacedName]*corev1.Secret{client.ObjectKeyFromObject(tokenSecret): tokenSecret},
		},
		controllerName,
		gcName,
		"cluster.local",
		nil,
		nil,
		nil,
		nil,
		nil,
		validation.Validators{HTTPFieldsValidator: createMCPValidator()},
		logr.Discard(),
		FeatureFlags{},
		nil,
		nil,
	)

	route, exists := gr.Routes[CreateRouteKey(mcp)]
	g.Expect(exists).To(BeTrue())
	g.Expect(route.Valid).To(BeTrue())
	g.Expect(route.Conditions).To(BeEmpty())
	g.Expect(route.RouteType).To(Equal(RouteTypeMCP))

	// The route is attached to the listener of the Gateway.
	g.Expect(route.ParentRefs).To(HaveLen(1))
	g.Expect(route.ParentRefs[0].Attachment).ToNot(BeNil())
	g.Expect(route.ParentRefs[0].Attachment.Attached).To(BeTrue())

	listener := gr.Gateways[client.ObjectKeyFromObject(gw)].Listeners[0]
	g.Expect(listener.Routes).To(HaveKey(CreateRouteKey(mcp)))

	// The member is resolved to the Service and the credential Secret is referenced.
	g.Expect(route.Spec.Rules).To(HaveLen(1))
	g.Expect(route.Spec.Rules[0].BackendRefs).To(HaveLen(1))
	g.Expect(route.Spec.Rules[0].BackendRefs[0].Valid).To(BeTrue())
	g.Expect(route.Spec.Rules[0].BackendRefs[0].SvcNsName).To(Equal(client.ObjectKeyFromObject(svc)))
	g.Expect(route.Spec.Rules[0].MCP.Members[0].Token).To(Equal("abc"))
	g.Expect(gr.ReferencedSecrets).To(HaveKey(client.ObjectKeyFromObject(tokenSecret)))
	g.Expect(gr.ReferencedServices).To(HaveKey(client.ObjectKeyFromObject(svc)))
}

func TestMCPGeneration(t *testing.T) {
	t.Parallel()

	routeNsName := types.NamespacedName{Namespace: "test", Name: "mcp"}
	rule := func(mutate func(*ngfAPI.MCPRouteRule)) ngfAPI.MCPRouteRule {
		r := ngfAPI.MCPRouteRule{
			Name:        "rule",
			BackendRefs: []ngfAPI.MCPRouteBackendRef{createMCPBackendRef("a"), createMCPBackendRef("b")},
		}
		if mutate != nil {
			mutate(&r)
		}
		return r
	}

	g := NewWithT(t)

	base := mcpGeneration(routeNsName, rule(nil))
	g.Expect(mcpGeneration(routeNsName, rule(nil))).To(Equal(base))

	changes := map[string]string{
		"route": mcpGeneration(types.NamespacedName{Namespace: "test", Name: "other"}, rule(nil)),
		"rule":  mcpGeneration(routeNsName, rule(func(r *ngfAPI.MCPRouteRule) { r.Name = "other" })),
		"prefix": mcpGeneration(routeNsName, rule(func(r *ngfAPI.MCPRouteRule) {
			r.BackendRefs[0].Prefix = helpers.GetPointer("x")
		})),
		"path": mcpGeneration(routeNsName, rule(func(r *ngfAPI.MCPRouteRule) {
			r.BackendRefs[0].Path = helpers.GetPointer("/x")
		})),
		"port": mcpGeneration(routeNsName, rule(func(r *ngfAPI.MCPRouteRule) {
			r.BackendRefs[1].Port = helpers.GetPointer[gatewayv1.PortNumber](81)
		})),
		"order": mcpGeneration(routeNsName, rule(func(r *ngfAPI.MCPRouteRule) {
			r.BackendRefs[0], r.BackendRefs[1] = r.BackendRefs[1], r.BackendRefs[0]
		})),
		"member removed": mcpGeneration(routeNsName, rule(func(r *ngfAPI.MCPRouteRule) {
			r.BackendRefs = r.BackendRefs[:1]
		})),
	}

	for name, gen := range changes {
		g.Expect(gen).ToNot(Equal(base), name)
	}
}

func TestParseBearerToken(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		data          string
		expectedToken string
		expectErr     bool
	}{
		{name: "simple token", data: "abc123", expectedToken: "abc123"},
		{ //nolint:gosec // test data, not a credential
			name:          "all allowed characters",
			data:          "abc-DEF_123.~+/xyz==",
			expectedToken: "abc-DEF_123.~+/xyz==",
		},
		{name: "surrounding whitespace is removed", data: "  abc123\r\n", expectedToken: "abc123"},
		{name: "empty", data: "", expectErr: true},
		{name: "whitespace only", data: " \n\t", expectErr: true},
		{name: "inner whitespace", data: "two words", expectErr: true},
		{name: "double quote", data: `abc"def`, expectErr: true},
		{name: "semicolon", data: "abc;def", expectErr: true},
		{name: "variable reference", data: "abc$host", expectErr: true},
		{name: "backslash", data: `abc\def`, expectErr: true},
		{name: "braces", data: "abc{def}", expectErr: true},
		{name: "padding in the middle", data: "abc=def", expectErr: true},
		{name: "newline in the middle", data: "abc\ndef", expectErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			token, err := secrets.ParseBearerToken([]byte(test.data))
			if test.expectErr {
				g.Expect(err).To(HaveOccurred())
				g.Expect(token).To(BeEmpty())

				return
			}

			g.Expect(err).ToNot(HaveOccurred())
			g.Expect(token).To(Equal(test.expectedToken))
		})
	}
}
