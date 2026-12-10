package graph

import (
	"fmt"
	"strings"
	"testing"

	"github.com/go-logr/logr"
	. "github.com/onsi/gomega"
	apiv1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	ngfAPI "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/conditions"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/validation"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/validation/validationfakes"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/kinds"
)

func createMCPValidator() *validationfakes.HTTPFieldsValidatorMock {
	return &validationfakes.HTTPFieldsValidatorMock{
		SkipValidationFunc:             func() bool { return false },
		ValidatePathInMatchFunc:        func(string) error { return nil },
		ValidateHeaderNameInMatchFunc:  func(string) error { return nil },
		ValidateHeaderValueInMatchFunc: func(string) error { return nil },
		ValidateHostnameFunc:           func(string) error { return nil },
	}
}

func mcpTestRoute(mod func(r *ngfAPI.MCPRoute)) *ngfAPI.MCPRoute {
	r := &ngfAPI.MCPRoute{
		ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "mr"},
		Spec: ngfAPI.MCPRouteSpec{
			ParentRefs: []gatewayv1.ParentReference{{Name: "gateway"}},
			Rules:      []ngfAPI.MCPRouteRule{mcpTestRule("default", "/mcp")},
		},
	}
	if mod != nil {
		mod(r)
	}

	return r
}

func mcpTestRule(name, path string) ngfAPI.MCPRouteRule {
	return ngfAPI.MCPRouteRule{
		Name: gatewayv1.SectionName(name),
		Matches: []ngfAPI.MCPRouteMatch{{
			Path: &gatewayv1.HTTPPathMatch{
				Type:  helpers.GetPointer(gatewayv1.PathMatchExact),
				Value: helpers.GetPointer(path),
			},
		}},
		BackendRefs: []ngfAPI.MCPRouteBackendRef{mcpTestMember("mcp-a")},
	}
}

func mcpTestMember(name string) ngfAPI.MCPRouteBackendRef {
	return ngfAPI.MCPRouteBackendRef{
		BackendObjectReference: gatewayv1.BackendObjectReference{
			Name: gatewayv1.ObjectName(name),
			Port: helpers.GetPointer[gatewayv1.PortNumber](80),
		},
	}
}

func mcpTestGateways() map[types.NamespacedName]*Gateway {
	return map[types.NamespacedName]*Gateway{
		{Namespace: "test", Name: "gateway"}: {
			Source: &gatewayv1.Gateway{ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "gateway"}},
			Listeners: []*Listener{{
				Name:   "http",
				Source: gatewayv1.Listener{Name: "http", Port: 80, Protocol: gatewayv1.HTTPProtocolType},
			}},
			Valid: true,
		},
	}
}

func TestBuildMCPRoute_Valid(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	route := mcpTestRoute(func(r *ngfAPI.MCPRoute) {
		r.Spec.Hostnames = []gatewayv1.Hostname{"a.example.com"}
		r.Spec.Rules[0].Matches[0].Headers = []gatewayv1.HTTPHeaderMatch{
			{Type: helpers.GetPointer(gatewayv1.HeaderMatchExact), Name: "X-Tenant", Value: "blue"},
		}
		r.Spec.Rules[0].BackendRefs[0].Path = helpers.GetPointer("/internal/mcp")
	})

	result := buildMCPRoute(createMCPValidator(), route, mcpTestGateways(), nil)

	g.Expect(result).ToNot(BeNil())
	g.Expect(result.RouteType).To(Equal(RouteTypeMCP))
	g.Expect(result.Valid).To(BeTrue())
	g.Expect(result.Attachable).To(BeTrue())
	g.Expect(result.Conditions).To(BeEmpty())
	g.Expect(result.Spec.Hostnames).To(Equal([]gatewayv1.Hostname{"a.example.com"}))
	g.Expect(result.Spec.Rules).To(HaveLen(1))

	rule := result.Spec.Rules[0]
	g.Expect(rule.ValidMatches).To(BeTrue())
	g.Expect(rule.Filters.Valid).To(BeTrue())
	g.Expect(rule.Matches).To(HaveLen(1))
	g.Expect(*rule.Matches[0].Path.Type).To(Equal(gatewayv1.PathMatchExact))
	g.Expect(*rule.Matches[0].Path.Value).To(Equal("/mcp"))
	g.Expect(rule.Matches[0].Headers).To(HaveLen(1))
	g.Expect(rule.RouteBackendRefs).To(HaveLen(1))
	g.Expect(rule.RouteBackendRefs[0].Name).To(BeEquivalentTo("mcp-a"))
}

func TestBuildMCPRoute_NoMatchingGateway(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	route := mcpTestRoute(func(r *ngfAPI.MCPRoute) {
		r.Spec.ParentRefs[0].Name = "other-gateway"
	})

	g.Expect(buildMCPRoute(createMCPValidator(), route, mcpTestGateways(), nil)).To(BeNil())
}

// Only the first backendRef is used, the others are reported as ignored.
func TestBuildMCPRoute_ExtraBackendRefsIgnored(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	route := mcpTestRoute(func(r *ngfAPI.MCPRoute) {
		r.Spec.Rules[0].BackendRefs = append(r.Spec.Rules[0].BackendRefs, mcpTestMember("mcp-b"))
	})

	result := buildMCPRoute(createMCPValidator(), route, mcpTestGateways(), nil)

	g.Expect(result.Valid).To(BeTrue())
	g.Expect(result.Spec.Rules[0].RouteBackendRefs).To(HaveLen(1))
	g.Expect(result.Spec.Rules[0].RouteBackendRefs[0].Name).To(BeEquivalentTo("mcp-a"))
	g.Expect(result.Conditions).To(HaveLen(1))
	g.Expect(result.Conditions[0].Type).To(Equal(string(gatewayv1.RouteConditionAccepted)))
	g.Expect(result.Conditions[0].Status).To(Equal(metav1.ConditionTrue))
	g.Expect(result.Conditions[0].Reason).To(Equal(string(conditions.RouteReasonUnsupportedField)))
	g.Expect(result.Conditions[0].Message).To(ContainSubstring("spec.rules[0].backendRefs[1]"))
	g.Expect(result.Conditions[0].Message).To(ContainSubstring("mcp-b"))
}

// Every invalid case the CRD rejects at admission is re-validated by the controller. The cases bypass admission,
// so they are built directly. A rule-level problem invalidates the rule; a route with no valid rule is invalid.
func TestBuildMCPRoute_Revalidation(t *testing.T) {
	t.Parallel()

	hostnames := func(n int) []gatewayv1.Hostname {
		hs := make([]gatewayv1.Hostname, 0, n)
		for i := range n {
			hs = append(hs, gatewayv1.Hostname(fmt.Sprintf("h%d.example.com", i)))
		}

		return hs
	}
	rules := func(n int) []ngfAPI.MCPRouteRule {
		rs := make([]ngfAPI.MCPRouteRule, 0, n)
		for i := range n {
			rs = append(rs, mcpTestRule(fmt.Sprintf("rule-%d", i), fmt.Sprintf("/p%d", i)))
		}

		return rs
	}
	headerMatch := func(name string) gatewayv1.HTTPHeaderMatch {
		return gatewayv1.HTTPHeaderMatch{
			Type:  helpers.GetPointer(gatewayv1.HeaderMatchExact),
			Name:  gatewayv1.HTTPHeaderName(name),
			Value: "v",
		}
	}
	setMatchPath := func(pathType *gatewayv1.PathMatchType, value *string) func(r *ngfAPI.MCPRoute) {
		return func(r *ngfAPI.MCPRoute) {
			r.Spec.Rules[0].Matches[0].Path = &gatewayv1.HTTPPathMatch{Type: pathType, Value: value}
		}
	}
	setMemberPath := func(p string) func(r *ngfAPI.MCPRoute) {
		return func(r *ngfAPI.MCPRoute) { r.Spec.Rules[0].BackendRefs[0].Path = helpers.GetPointer(p) }
	}

	badPaths := map[string]string{
		"no leading slash": "mcp",
		"whitespace":       "/m cp",
		"open brace":       "/m{cp",
		"close brace":      "/m}cp",
		"semicolon":        "/m;cp",
		"dollar":           "/m$cp",
		"backslash":        `/mcp\`,
		"newline":          "/mcp\nx",
		"too long":         "/" + strings.Repeat("a", maxMCPPathLength),
	}

	type testCase struct {
		mod           func(r *ngfAPI.MCPRoute)
		name          string
		expectedField string
		// partial is true when the route stays valid because another rule is valid.
		partial bool
	}

	tests := []testCase{
		{
			name:          "path type PathPrefix",
			mod:           setMatchPath(helpers.GetPointer(gatewayv1.PathMatchPathPrefix), helpers.GetPointer("/mcp")),
			expectedField: "spec.rules[0].matches[0].path.type",
		},
		{
			name:          "path type RegularExpression",
			mod:           setMatchPath(helpers.GetPointer(gatewayv1.PathMatchRegularExpression), helpers.GetPointer("/mcp")),
			expectedField: "spec.rules[0].matches[0].path.type",
		},
		{
			name:          "path type omitted",
			mod:           setMatchPath(nil, helpers.GetPointer("/mcp")),
			expectedField: "spec.rules[0].matches[0].path.type",
		},
		{
			name:          "path value omitted",
			mod:           setMatchPath(helpers.GetPointer(gatewayv1.PathMatchExact), nil),
			expectedField: "spec.rules[0].matches[0].path.value",
		},
		{
			name: "reserved header Mcp-Method",
			mod: func(r *ngfAPI.MCPRoute) {
				r.Spec.Rules[0].Matches[0].Headers = []gatewayv1.HTTPHeaderMatch{headerMatch("Mcp-Method")}
			},
			expectedField: "spec.rules[0].matches[0].headers[0].name",
		},
		{
			name: "reserved header mcp-name lower case",
			mod: func(r *ngfAPI.MCPRoute) {
				r.Spec.Rules[0].Matches[0].Headers = []gatewayv1.HTTPHeaderMatch{headerMatch("mcp-name")}
			},
			expectedField: "spec.rules[0].matches[0].headers[0].name",
		},
		{
			name: "reserved header MCP-PROTOCOL-VERSION upper case, second header",
			mod: func(r *ngfAPI.MCPRoute) {
				r.Spec.Rules[0].Matches[0].Headers = []gatewayv1.HTTPHeaderMatch{
					headerMatch("X-Tenant"), headerMatch("MCP-PROTOCOL-VERSION"),
				}
			},
			expectedField: "spec.rules[0].matches[0].headers[1].name",
		},
		{
			name: "header match without type",
			mod: func(r *ngfAPI.MCPRoute) {
				r.Spec.Rules[0].Matches[0].Headers = []gatewayv1.HTTPHeaderMatch{{Name: "X-Tenant", Value: "v"}}
			},
			expectedField: "spec.rules[0].matches[0].headers[0].type",
		},
		{
			name: "too many header matches",
			mod: func(r *ngfAPI.MCPRoute) {
				for i := range maxMCPHeaders + 1 {
					r.Spec.Rules[0].Matches[0].Headers = append(
						r.Spec.Rules[0].Matches[0].Headers, headerMatch(fmt.Sprintf("X-H%d", i)),
					)
				}
			},
			expectedField: "spec.rules[0].matches[0].headers",
		},
		{
			name: "ExtensionRef filter without extensionRef",
			mod: func(r *ngfAPI.MCPRoute) {
				r.Spec.Rules[0].Filters = []ngfAPI.MCPRouteFilter{{Type: ngfAPI.MCPRouteFilterExtensionRef}}
			},
			expectedField: "spec.rules[0].filters[0].extensionRef",
		},
		{
			name: "too many filters",
			mod: func(r *ngfAPI.MCPRoute) {
				for range maxMCPFilters + 1 {
					r.Spec.Rules[0].Filters = append(r.Spec.Rules[0].Filters, ngfAPI.MCPRouteFilter{
						Type: ngfAPI.MCPRouteFilterExtensionRef,
						ExtensionRef: &gatewayv1.LocalObjectReference{
							Group: ngfAPI.GroupName, Kind: kinds.AuthenticationFilter, Name: "auth",
						},
					})
				}
			},
			expectedField: "spec.rules[0].filters",
		},
		{
			name:          "rule without name",
			mod:           func(r *ngfAPI.MCPRoute) { r.Spec.Rules[0].Name = "" },
			expectedField: "spec.rules[0].name",
		},
		{
			name:          "rule name too long",
			mod:           func(r *ngfAPI.MCPRoute) { r.Spec.Rules[0].Name = gatewayv1.SectionName(strings.Repeat("a", 254)) },
			expectedField: "spec.rules[0].name",
		},
		{
			name: "duplicate rule names drop the second rule",
			mod: func(r *ngfAPI.MCPRoute) {
				r.Spec.Rules = []ngfAPI.MCPRouteRule{mcpTestRule("dup", "/a"), mcpTestRule("dup", "/b")}
			},
			expectedField: "spec.rules[1].name",
			partial:       true,
		},
		{
			name:          "zero rules",
			mod:           func(r *ngfAPI.MCPRoute) { r.Spec.Rules = nil },
			expectedField: "spec.rules",
		},
		{
			name:          "too many rules",
			mod:           func(r *ngfAPI.MCPRoute) { r.Spec.Rules = rules(maxMCPRules + 1) },
			expectedField: "spec.rules",
		},
		{
			name: "too many matches",
			mod: func(r *ngfAPI.MCPRoute) {
				for i := range maxMCPMatches {
					r.Spec.Rules[0].Matches = append(r.Spec.Rules[0].Matches, mcpTestRule("x", fmt.Sprintf("/m%d", i)).Matches[0])
				}
			},
			expectedField: "spec.rules[0].matches",
		},
		{
			name: "too many backendRefs",
			mod: func(r *ngfAPI.MCPRoute) {
				for i := range maxMCPBackendRefs {
					r.Spec.Rules[0].BackendRefs = append(
						r.Spec.Rules[0].BackendRefs, mcpTestMember(fmt.Sprintf("mcp-x%d", i)),
					)
				}
			},
			expectedField: "spec.rules[0].backendRefs",
		},
		{
			name:          "too many hostnames",
			mod:           func(r *ngfAPI.MCPRoute) { r.Spec.Hostnames = hostnames(maxMCPHostnames + 1) },
			expectedField: "spec.hostnames",
		},
		{
			name: "Service member without port",
			mod: func(r *ngfAPI.MCPRoute) {
				r.Spec.Rules[0].BackendRefs[0].Port = nil
			},
			expectedField: "spec.rules[0].backendRefs[0].port",
		},
		{
			name: "Service member with explicit kind and no port",
			mod: func(r *ngfAPI.MCPRoute) {
				r.Spec.Rules[0].BackendRefs[0].Port = nil
				r.Spec.Rules[0].BackendRefs[0].Kind = helpers.GetPointer[gatewayv1.Kind](kinds.Service)
			},
			expectedField: "spec.rules[0].backendRefs[0].port",
		},
		{
			// the first entry is the member, but every entry is validated
			name: "second backendRef without port",
			mod: func(r *ngfAPI.MCPRoute) {
				second := mcpTestMember("mcp-b")
				second.Port = nil
				r.Spec.Rules[0].BackendRefs = append(r.Spec.Rules[0].BackendRefs, second)
			},
			expectedField: "spec.rules[0].backendRefs[1].port",
		},
		{
			name: "second backendRef with an invalid member path",
			mod: func(r *ngfAPI.MCPRoute) {
				second := mcpTestMember("mcp-b")
				second.Path = helpers.GetPointer("/a;b")
				r.Spec.Rules[0].BackendRefs = append(r.Spec.Rules[0].BackendRefs, second)
			},
			expectedField: "spec.rules[0].backendRefs[1].path",
		},
		{
			// shortcut until S4: filters are not served, so the rule is dropped instead of served without them
			name: "valid ExtensionRef filter fails closed until filters are supported",
			mod: func(r *ngfAPI.MCPRoute) {
				r.Spec.Rules[0].Filters = []ngfAPI.MCPRouteFilter{{
					Type: ngfAPI.MCPRouteFilterExtensionRef,
					ExtensionRef: &gatewayv1.LocalObjectReference{
						Group: ngfAPI.GroupName, Kind: kinds.AuthenticationFilter, Name: "auth",
					},
				}}
			},
			expectedField: "spec.rules[0].filters[0]: Forbidden: filters are not yet supported",
		},
		{
			name:          "prefix with underscore",
			mod:           func(r *ngfAPI.MCPRoute) { r.Spec.Rules[0].BackendRefs[0].Prefix = helpers.GetPointer("a_b") },
			expectedField: "spec.rules[0].backendRefs[0].prefix",
		},
		{
			name: "prefix too long",
			mod: func(r *ngfAPI.MCPRoute) {
				r.Spec.Rules[0].BackendRefs[0].Prefix = helpers.GetPointer(strings.Repeat("a", maxMCPPrefixLen+1))
			},
			expectedField: "spec.rules[0].backendRefs[0].prefix",
		},
		{
			name: "name used as prefix does not match the pattern",
			mod: func(r *ngfAPI.MCPRoute) {
				r.Spec.Rules[0].BackendRefs[0].Name = "mcp.a"
			},
			expectedField: "spec.rules[0].backendRefs[0].name",
		},
		{
			name: "duplicate prefix",
			mod: func(r *ngfAPI.MCPRoute) {
				second := mcpTestMember("mcp-b")
				second.Prefix = helpers.GetPointer("mcp-a")
				r.Spec.Rules[0].BackendRefs = append(r.Spec.Rules[0].BackendRefs, second)
			},
			expectedField: "spec.rules[0].backendRefs[1].prefix",
		},
		{
			// shortcut until S5: the client's Authorization header must never reach a member that asked for a credential
			name: "member credentials fail closed until credentials are supported",
			mod: func(r *ngfAPI.MCPRoute) {
				r.Spec.Rules[0].BackendRefs[0].Credentials = &ngfAPI.MemberCredentials{
					SecretRef: ngfAPI.LocalObjectReference{Name: "mcp-cred"},
				}
			},
			expectedField: "spec.rules[0].backendRefs[0].credentials: Forbidden: credentials are not yet supported",
		},
	}

	for name, p := range badPaths {
		tests = append(tests,
			testCase{
				name:          "match path value: " + name,
				mod:           setMatchPath(helpers.GetPointer(gatewayv1.PathMatchExact), helpers.GetPointer(p)),
				expectedField: "spec.rules[0].matches[0].path.value",
			},
			testCase{
				name:          "member path: " + name,
				mod:           setMemberPath(p),
				expectedField: "spec.rules[0].backendRefs[0].path",
			},
		)
	}

	// valid for a match path, but outside the stricter backendRef path pattern
	for name, p := range map[string]string{"query": "/a?b", "bad escape": "/a%zz", "quote": "/a\"b"} {
		tests = append(tests, testCase{
			name:          "member path: " + name,
			mod:           setMemberPath(p),
			expectedField: "spec.rules[0].backendRefs[0].path",
		})
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			route := mcpTestRoute(test.mod)
			result := buildMCPRoute(createMCPValidator(), route, mcpTestGateways(), nil)

			g.Expect(result).ToNot(BeNil())
			g.Expect(result.Conditions).ToNot(BeEmpty())

			// the last condition of a type wins in the status
			conds := conditions.DeduplicateConditions(result.Conditions)
			find := func(condType string) conditions.Condition {
				for _, c := range conds {
					if c.Type == condType {
						return c
					}
				}

				return conditions.Condition{}
			}

			if test.partial {
				g.Expect(result.Valid).To(BeTrue())
				g.Expect(result.Spec.Rules).To(HaveLen(2))
				g.Expect(result.Spec.Rules[0].ValidMatches).To(BeTrue())
				g.Expect(result.Spec.Rules[1].ValidMatches).To(BeFalse())
				g.Expect(result.Spec.Rules[1].RouteBackendRefs).To(BeEmpty())
				cond := find(string(gatewayv1.RouteConditionPartiallyInvalid))
				g.Expect(cond.Reason).To(Equal(string(gatewayv1.RouteReasonUnsupportedValue)))
				g.Expect(cond.Message).To(HavePrefix("Dropped Rule(s)"))
				g.Expect(strings.ToLower(cond.Message)).To(ContainSubstring(strings.ToLower(test.expectedField)))
			} else {
				g.Expect(result.Valid).To(BeFalse())
				for _, rule := range result.Spec.Rules {
					g.Expect(rule.ValidMatches).To(BeFalse())
					g.Expect(rule.RouteBackendRefs).To(BeEmpty())
				}
				cond := find(string(gatewayv1.RouteConditionAccepted))
				g.Expect(cond.Status).To(Equal(metav1.ConditionFalse))
				g.Expect(cond.Reason).To(Equal(string(gatewayv1.RouteReasonUnsupportedValue)))
				g.Expect(strings.ToLower(cond.Message)).To(ContainSubstring(strings.ToLower(test.expectedField)))
			}
		})
	}
}

// matches and backendRefs are optional: matches default to an exact match on "/", and a rule without
// backendRefs stays valid.
func TestBuildMCPRoute_OptionalMatchesAndBackendRefs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		mod  func(r *ngfAPI.MCPRoute)
		name string
	}{
		{name: "nil matches", mod: func(r *ngfAPI.MCPRoute) { r.Spec.Rules[0].Matches = nil }},
		{name: "nil path", mod: func(r *ngfAPI.MCPRoute) { r.Spec.Rules[0].Matches[0].Path = nil }},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			result := buildMCPRoute(createMCPValidator(), mcpTestRoute(test.mod), mcpTestGateways(), nil)

			g.Expect(result.Valid).To(BeTrue())
			g.Expect(result.Conditions).To(BeEmpty())
			g.Expect(result.Spec.Rules[0].ValidMatches).To(BeTrue())
			g.Expect(result.Spec.Rules[0].Matches).To(HaveLen(1))
			g.Expect(*result.Spec.Rules[0].Matches[0].Path.Type).To(Equal(gatewayv1.PathMatchExact))
			g.Expect(*result.Spec.Rules[0].Matches[0].Path.Value).To(Equal("/"))
		})
	}

	t.Run("no backendRefs", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		route := mcpTestRoute(func(r *ngfAPI.MCPRoute) { r.Spec.Rules[0].BackendRefs = nil })
		result := buildMCPRoute(createMCPValidator(), route, mcpTestGateways(), nil)

		g.Expect(result.Valid).To(BeTrue())
		g.Expect(result.Conditions).To(BeEmpty())
		g.Expect(result.Spec.Rules[0].ValidMatches).To(BeTrue())
		g.Expect(result.Spec.Rules[0].RouteBackendRefs).To(BeEmpty())
	})

	t.Run("explicit prefix replaces an unusable name", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		route := mcpTestRoute(func(r *ngfAPI.MCPRoute) {
			r.Spec.Rules[0].BackendRefs[0].Name = "mcp.a"
			r.Spec.Rules[0].BackendRefs[0].Prefix = helpers.GetPointer("github")
		})
		result := buildMCPRoute(createMCPValidator(), route, mcpTestGateways(), nil)

		g.Expect(result.Valid).To(BeTrue())
		g.Expect(result.Spec.Rules[0].ValidMatches).To(BeTrue())
	})
}

// The valid rule of a route that has an invalid one is still configured (PartiallyInvalid).
func TestBuildMCPRoute_PartiallyInvalidKeepsValidRule(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	route := mcpTestRoute(func(r *ngfAPI.MCPRoute) {
		r.Spec.Rules = []ngfAPI.MCPRouteRule{mcpTestRule("good", "/good"), mcpTestRule("bad", "/bad;x")}
	})

	result := buildMCPRoute(createMCPValidator(), route, mcpTestGateways(), nil)

	g.Expect(result.Valid).To(BeTrue())
	g.Expect(result.Spec.Rules[0].ValidMatches).To(BeTrue())
	g.Expect(result.Spec.Rules[0].RouteBackendRefs).To(HaveLen(1))
	g.Expect(result.Spec.Rules[1].ValidMatches).To(BeFalse())
	g.Expect(result.Conditions[0].Type).To(Equal(string(gatewayv1.RouteConditionPartiallyInvalid)))
	g.Expect(result.Conditions[0].Message).To(ContainSubstring("spec.rules[1].matches[0].path.value"))
}

func TestCreateRouteKey_MCP(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	key := CreateRouteKey(mcpTestRoute(nil))
	g.Expect(key).To(Equal(RouteKey{
		NamespacedName: types.NamespacedName{Namespace: "test", Name: "mr"},
		RouteType:      RouteTypeMCP,
	}))
	g.Expect(convertRouteType(RouteTypeMCP)).To(BeEquivalentTo(kinds.MCPRoute))
	g.Expect(routeGroupKindForType(RouteTypeMCP)).To(Equal(gatewayv1.RouteGroupKind{
		Group: helpers.GetPointer[gatewayv1.Group](ngfAPI.GroupName),
		Kind:  kinds.MCPRoute,
	}))
	g.Expect(getRefGrantFromResourceForRoute(RouteTypeMCP, "test")).To(Equal(fromResource{
		group: ngfAPI.GroupName, kind: kinds.MCPRoute, namespace: "test",
	}))
}

// Through a full BuildGraph: an MCPRoute attaches by listener kind, its member is resolved with
// the MCPRoute ReferenceGrant group/kind, and backend errors land on ResolvedRefs.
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

	nginxGroup := helpers.GetPointer[gatewayv1.Group](ngfAPI.GroupName)
	gw := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "gateway"},
		Spec: gatewayv1.GatewaySpec{
			GatewayClassName: gcName,
			Listeners: []gatewayv1.Listener{
				{
					Name: "restricted", Port: 80, Protocol: gatewayv1.HTTPProtocolType,
					Hostname: helpers.GetPointer[gatewayv1.Hostname]("restricted.example.com"),
					AllowedRoutes: &gatewayv1.AllowedRoutes{Kinds: []gatewayv1.RouteGroupKind{
						{Group: helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName), Kind: kinds.HTTPRoute},
					}},
				},
				{
					Name: "mcp", Port: 80, Protocol: gatewayv1.HTTPProtocolType,
					Hostname: helpers.GetPointer[gatewayv1.Hostname]("mcp.example.com"),
					AllowedRoutes: &gatewayv1.AllowedRoutes{Kinds: []gatewayv1.RouteGroupKind{
						{Group: nginxGroup, Kind: kinds.MCPRoute},
					}},
				},
				{
					Name: "default", Port: 80, Protocol: gatewayv1.HTTPProtocolType,
					Hostname: helpers.GetPointer[gatewayv1.Hostname]("default.example.com"),
				},
			},
		},
	}

	svcPorts := apiv1.ServiceSpec{Ports: []apiv1.ServicePort{{Port: 80}}}
	svc := &apiv1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "mcp-a"}, Spec: svcPorts}
	otherNsSvc := &apiv1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: "other", Name: "mcp-x"}, Spec: svcPorts}

	route := func(name, listener string, ref ngfAPI.MCPRouteBackendRef) *ngfAPI.MCPRoute {
		return mcpTestRoute(func(r *ngfAPI.MCPRoute) {
			r.Name = name
			r.Spec.ParentRefs = []gatewayv1.ParentReference{{
				Name: "gateway", SectionName: helpers.GetPointer(gatewayv1.SectionName(listener)),
			}}
			r.Spec.Rules[0].BackendRefs = []ngfAPI.MCPRouteBackendRef{ref}
		})
	}

	okRef := mcpTestMember("mcp-a")
	missingRef := mcpTestMember("missing")
	wrongKindRef := mcpTestMember("mcp-a")
	wrongKindRef.Group = helpers.GetPointer[gatewayv1.Group]("")
	wrongKindRef.Kind = helpers.GetPointer[gatewayv1.Kind]("ConfigMap")
	crossNsRef := mcpTestMember("mcp-x")
	crossNsRef.Namespace = helpers.GetPointer[gatewayv1.Namespace]("other")

	mcpRoutes := map[types.NamespacedName]*ngfAPI.MCPRoute{}
	for _, r := range []*ngfAPI.MCPRoute{
		route("on-restricted", "restricted", okRef),
		route("on-mcp", "mcp", okRef),
		route("on-default", "default", okRef),
		route("missing-svc", "default", missingRef),
		route("wrong-kind", "default", wrongKindRef),
		route("cross-ns", "default", crossNsRef),
	} {
		mcpRoutes[client.ObjectKeyFromObject(r)] = r
	}

	grant := func(from gatewayv1.ReferenceGrantFrom) *gatewayv1.ReferenceGrant {
		return &gatewayv1.ReferenceGrant{
			ObjectMeta: metav1.ObjectMeta{Namespace: "other", Name: "grant"},
			Spec: gatewayv1.ReferenceGrantSpec{
				From: []gatewayv1.ReferenceGrantFrom{from},
				To:   []gatewayv1.ReferenceGrantTo{{Group: "", Kind: kinds.Service}},
			},
		}
	}

	buildWithPolicies := func(
		btps map[types.NamespacedName]*gatewayv1.BackendTLSPolicy,
		grants ...*gatewayv1.ReferenceGrant,
	) *Graph {
		state := ClusterState{
			BackendTLSPolicies: btps,
			GatewayClasses:     map[types.NamespacedName]*gatewayv1.GatewayClass{client.ObjectKeyFromObject(gc): gc},
			Gateways:           map[types.NamespacedName]*gatewayv1.Gateway{client.ObjectKeyFromObject(gw): gw},
			MCPRoutes:          mcpRoutes,
			Services: map[types.NamespacedName]*apiv1.Service{
				client.ObjectKeyFromObject(svc):        svc,
				client.ObjectKeyFromObject(otherNsSvc): otherNsSvc,
			},
			ReferenceGrants: map[types.NamespacedName]*gatewayv1.ReferenceGrant{},
		}
		for _, gr := range grants {
			state.ReferenceGrants[client.ObjectKeyFromObject(gr)] = gr
		}

		return BuildGraph(
			t.Context(),
			state,
			controllerName,
			gcName,
			"cluster.local",
			nil, nil, nil, nil, nil,
			validation.Validators{
				HTTPFieldsValidator: createMCPValidator(),
				GenericValidator:    &validationfakes.GenericValidatorMock{},
				AuthFieldsValidator: &validationfakes.AuthFieldsValidatorMock{},
				PolicyValidator:     &validationfakes.PolicyValidatorMock{},
			},
			logr.Discard(),
			FeatureFlags{},
			nil,
			nil,
		)
	}

	build := func(grants ...*gatewayv1.ReferenceGrant) *Graph {
		return buildWithPolicies(nil, grants...)
	}

	getRoute := func(g *WithT, gr *Graph, name string) *L7Route {
		r, ok := gr.Routes[RouteKey{
			NamespacedName: types.NamespacedName{Namespace: "test", Name: name}, RouteType: RouteTypeMCP,
		}]
		g.Expect(ok).To(BeTrue(), name)

		return r
	}
	parentAttachment := func(g *WithT, r *L7Route) *ParentRefAttachmentStatus {
		g.Expect(r.ParentRefs).To(HaveLen(1))
		g.Expect(r.ParentRefs[0].Attachment).ToNot(BeNil())

		return r.ParentRefs[0].Attachment
	}
	hasCond := func(conds []conditions.Condition, condType, reason string, status metav1.ConditionStatus) bool {
		for _, c := range conds {
			if c.Type == condType && c.Reason == reason && c.Status == status {
				return true
			}
		}

		return false
	}

	t.Run("listener kinds and attachment", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		gr := build()

		gwListeners := gr.Gateways[client.ObjectKeyFromObject(gw)].Listeners
		g.Expect(gwListeners).To(HaveLen(3))
		for _, l := range gwListeners {
			switch l.Name {
			case "restricted":
				g.Expect(l.SupportedKinds).To(Equal([]gatewayv1.RouteGroupKind{
					{Group: helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName), Kind: kinds.HTTPRoute},
				}))
			case "mcp":
				g.Expect(l.Conditions).To(BeEmpty())
				g.Expect(l.SupportedKinds).To(Equal([]gatewayv1.RouteGroupKind{{Group: nginxGroup, Kind: kinds.MCPRoute}}))
			case "default":
				g.Expect(l.SupportedKinds).To(ContainElement(gatewayv1.RouteGroupKind{Group: nginxGroup, Kind: kinds.MCPRoute}))
			}
		}

		restricted := getRoute(g, gr, "on-restricted")
		g.Expect(restricted.Valid).To(BeTrue())
		att := parentAttachment(g, restricted)
		g.Expect(att.Attached).To(BeFalse())
		g.Expect(att.FailedConditions).To(ContainElement(conditions.NewRouteNotAllowedByListeners()))

		for _, name := range []string{"on-mcp", "on-default"} {
			r := getRoute(g, gr, name)
			g.Expect(r.Valid).To(BeTrue(), name)
			att := parentAttachment(g, r)
			g.Expect(att.Attached).To(BeTrue(), name)
			g.Expect(att.FailedConditions).To(BeEmpty(), name)
			g.Expect(r.Conditions).To(BeEmpty(), name)
			g.Expect(r.Spec.Rules[0].BackendRefs).To(HaveLen(1))
			g.Expect(r.Spec.Rules[0].BackendRefs[0].Valid).To(BeTrue())
		}
	})

	t.Run("backend reference errors are ResolvedRefs=False, the route stays accepted", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		gr := build()

		expected := map[string]string{
			"missing-svc": string(gatewayv1.RouteReasonBackendNotFound),
			"wrong-kind":  string(gatewayv1.RouteReasonInvalidKind),
			"cross-ns":    string(gatewayv1.RouteReasonRefNotPermitted),
		}
		for name, reason := range expected {
			r := getRoute(g, gr, name)
			g.Expect(r.Valid).To(BeTrue(), name)
			g.Expect(parentAttachment(g, r).Attached).To(BeTrue(), name)
			g.Expect(r.Spec.Rules[0].BackendRefs).To(HaveLen(1), name)
			g.Expect(r.Spec.Rules[0].BackendRefs[0].Valid).To(BeFalse(), name)

			all := append(append([]conditions.Condition{}, r.Conditions...), parentAttachment(g, r).FailedConditions...)
			g.Expect(hasCond(all, string(gatewayv1.RouteConditionResolvedRefs), reason, metav1.ConditionFalse)).To(
				BeTrue(), "%s: expected ResolvedRefs=False/%s in %v", name, reason, all,
			)
		}
	})

	t.Run("a BackendTLSPolicy targeting the member Service is applied to the MCPRoute backend", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		btp := &gatewayv1.BackendTLSPolicy{
			ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "mcp-a-tls"},
			Spec: gatewayv1.BackendTLSPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReferenceWithSectionName{{
					LocalPolicyTargetReference: gatewayv1.LocalPolicyTargetReference{
						Kind: kinds.Service, Name: "mcp-a",
					},
				}},
				Validation: gatewayv1.BackendTLSPolicyValidation{
					Hostname:                "mcp-a.example.com",
					WellKnownCACertificates: helpers.GetPointer(gatewayv1.WellKnownCACertificatesSystem),
				},
			},
		}

		gr := buildWithPolicies(map[types.NamespacedName]*gatewayv1.BackendTLSPolicy{
			client.ObjectKeyFromObject(btp): btp,
		})

		r := getRoute(g, gr, "on-default")
		g.Expect(r.Spec.Rules[0].BackendRefs).To(HaveLen(1))

		ref := r.Spec.Rules[0].BackendRefs[0]
		g.Expect(ref.Valid).To(BeTrue())
		g.Expect(ref.BackendTLSPolicy).ToNot(BeNil())
		g.Expect(ref.BackendTLSPolicy.Source).To(Equal(btp))
		g.Expect(ref.BackendTLSPolicy.Valid).To(BeTrue())
		g.Expect(ref.BackendTLSPolicy.IsReferenced).To(BeTrue())
		g.Expect(ref.BackendTLSPolicy.Gateways).To(ConsistOf(types.NamespacedName{Namespace: "test", Name: "gateway"}))
		g.Expect(ref.BackendTLSPolicy.Conditions).To(ContainElement(conditions.NewPolicyAccepted()))
	})

	t.Run("a ReferenceGrant from MCPRoute in gateway.nginx.org allows the cross-namespace member", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		gr := build(grant(gatewayv1.ReferenceGrantFrom{
			Group: ngfAPI.GroupName, Kind: kinds.MCPRoute, Namespace: "test",
		}))

		r := getRoute(g, gr, "cross-ns")
		g.Expect(r.Spec.Rules[0].BackendRefs).To(HaveLen(1))
		g.Expect(r.Spec.Rules[0].BackendRefs[0].Valid).To(BeTrue())
		g.Expect(r.Conditions).To(BeEmpty())
	})

	t.Run("a ReferenceGrant from HTTPRoute does not allow an MCPRoute member", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)

		gr := build(grant(gatewayv1.ReferenceGrantFrom{
			Group: gatewayv1.GroupName, Kind: kinds.HTTPRoute, Namespace: "test",
		}))

		r := getRoute(g, gr, "cross-ns")
		g.Expect(r.Spec.Rules[0].BackendRefs[0].Valid).To(BeFalse())
	})
}
