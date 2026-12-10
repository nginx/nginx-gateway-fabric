package cel

import (
	"fmt"
	"testing"

	controllerruntime "sigs.k8s.io/controller-runtime"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	ngfAPIv1alpha1 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
)

// AC-2: Invalid MCPRoutes are rejected at admission; valid ones (at every cap, with member path and
// credentials) are accepted. Each rejection is asserted by the field path the API server names.

const (
	mcpRulesField       = "spec.rules"
	mcpMatch0Field      = "spec.rules[0].matches[0]"
	mcpMatch0PathField  = "spec.rules[0].matches[0].path"
	mcpMember0PathField = "spec.rules[0].backendRefs[0].path"
)

func mcpPathMatch(pathType *gatewayv1.PathMatchType, value string) gatewayv1.HTTPPathMatch {
	return gatewayv1.HTTPPathMatch{Type: pathType, Value: helpers.GetPointer(value)}
}

func mcpExactPath(value string) gatewayv1.HTTPPathMatch {
	return mcpPathMatch(helpers.GetPointer(gatewayv1.PathMatchExact), value)
}

func mcpMember(name string) ngfAPIv1alpha1.MCPRouteBackendRef {
	return ngfAPIv1alpha1.MCPRouteBackendRef{
		BackendObjectReference: gatewayv1.BackendObjectReference{
			Name: gatewayv1.ObjectName(name),
			Port: helpers.GetPointer[gatewayv1.PortNumber](80),
		},
	}
}

func mcpRule(name string) ngfAPIv1alpha1.MCPRouteRule {
	return ngfAPIv1alpha1.MCPRouteRule{
		Name:        gatewayv1.SectionName(name),
		Matches:     []ngfAPIv1alpha1.MCPRouteMatch{{Path: mcpExactPath("/mcp")}},
		BackendRefs: []ngfAPIv1alpha1.MCPRouteBackendRef{mcpMember("mcp-a")},
	}
}

func mcpHeader(name string) gatewayv1.HTTPHeaderMatch {
	return gatewayv1.HTTPHeaderMatch{Name: gatewayv1.HTTPHeaderName(name), Value: "v"}
}

func mcpExtensionRefFilter() ngfAPIv1alpha1.MCPRouteFilter {
	return ngfAPIv1alpha1.MCPRouteFilter{
		Type: ngfAPIv1alpha1.MCPRouteFilterExtensionRef,
		ExtensionRef: &gatewayv1.LocalObjectReference{
			Group: ngfAPIv1alpha1.GroupName,
			Kind:  "AuthenticationFilter",
			Name:  "auth",
		},
	}
}

// validMCPRouteSpec returns a minimal valid spec that each case mutates along one dimension.
func validMCPRouteSpec() ngfAPIv1alpha1.MCPRouteSpec {
	return ngfAPIv1alpha1.MCPRouteSpec{
		Rules: []ngfAPIv1alpha1.MCPRouteRule{mcpRule("default")},
	}
}

// atCapMCPRouteSpec returns a valid spec with every list at its maximum size.
func atCapMCPRouteSpec() ngfAPIv1alpha1.MCPRouteSpec {
	spec := ngfAPIv1alpha1.MCPRouteSpec{}
	for i := range 16 {
		spec.Hostnames = append(spec.Hostnames, gatewayv1.Hostname(fmt.Sprintf("h%d.example.com", i)))
	}
	for r := range 8 {
		rule := ngfAPIv1alpha1.MCPRouteRule{Name: gatewayv1.SectionName(fmt.Sprintf("rule-%d", r))}
		for m := range 8 {
			match := ngfAPIv1alpha1.MCPRouteMatch{Path: mcpExactPath(fmt.Sprintf("/mcp-%d-%d", r, m))}
			for h := range 16 {
				match.Headers = append(match.Headers, mcpHeader(fmt.Sprintf("X-Header-%d", h)))
			}
			rule.Matches = append(rule.Matches, match)
		}
		for range 16 {
			rule.Filters = append(rule.Filters, mcpExtensionRefFilter())
		}
		for b := range 16 {
			rule.BackendRefs = append(rule.BackendRefs, mcpMember(fmt.Sprintf("mcp-%d", b)))
		}
		spec.Rules = append(spec.Rules, rule)
	}
	return spec
}

func createMCPRoute(spec ngfAPIv1alpha1.MCPRouteSpec) *ngfAPIv1alpha1.MCPRoute {
	return &ngfAPIv1alpha1.MCPRoute{
		ObjectMeta: controllerruntime.ObjectMeta{
			Name:      uniqueResourceName(testResourceName),
			Namespace: defaultNamespace,
		},
		Spec: spec,
	}
}

type mcpRouteTestCase struct {
	mutate     func(spec *ngfAPIv1alpha1.MCPRouteSpec)
	name       string
	wantErrors []string
}

func runMCPRouteTests(t *testing.T, tests []mcpRouteTestCase) {
	t.Helper()
	k8sClient := getKubernetesClient(t)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			spec := validMCPRouteSpec()
			if tt.mutate != nil {
				tt.mutate(&spec)
			}
			validateCrd(t, tt.wantErrors, createMCPRoute(spec), k8sClient)
		})
	}
}

func setMatchPath(path gatewayv1.HTTPPathMatch) func(*ngfAPIv1alpha1.MCPRouteSpec) {
	return func(s *ngfAPIv1alpha1.MCPRouteSpec) { s.Rules[0].Matches[0].Path = path }
}

func TestMCPRouteValid(t *testing.T) {
	t.Parallel()
	k8sClient := getKubernetesClient(t)

	t.Run("AC-2: minimal MCPRoute is accepted", func(t *testing.T) {
		t.Parallel()
		validateCrd(t, nil, createMCPRoute(validMCPRouteSpec()), k8sClient)
	})

	t.Run("AC-2: MCPRoute at every cap is accepted", func(t *testing.T) {
		t.Parallel()
		validateCrd(t, nil, createMCPRoute(atCapMCPRouteSpec()), k8sClient)
	})

	t.Run("AC-2: member with credentials.secretRef and path is accepted", func(t *testing.T) {
		t.Parallel()
		spec := validMCPRouteSpec()
		spec.Rules[0].BackendRefs[0].Path = helpers.GetPointer("/internal/mcp")
		spec.Rules[0].BackendRefs[0].Credentials = &ngfAPIv1alpha1.MemberCredentials{
			SecretRef: ngfAPIv1alpha1.LocalObjectReference{Name: "mcp-cred"},
		}
		validateCrd(t, nil, createMCPRoute(spec), k8sClient)
	})
}

func TestMCPRoutePathMatchType(t *testing.T) {
	t.Parallel()
	runMCPRouteTests(t, []mcpRouteTestCase{
		{
			name:       "AC-2: path match of type PathPrefix is rejected",
			mutate:     setMatchPath(mcpPathMatch(helpers.GetPointer(gatewayv1.PathMatchPathPrefix), "/mcp")),
			wantErrors: []string{mcpMatch0PathField},
		},
		{
			name:       "AC-2: path match of type RegularExpression is rejected",
			mutate:     setMatchPath(mcpPathMatch(helpers.GetPointer(gatewayv1.PathMatchRegularExpression), "/mcp")),
			wantErrors: []string{mcpMatch0PathField},
		},
		{
			name:       "AC-2: path match with omitted type is rejected",
			mutate:     setMatchPath(mcpPathMatch(nil, "/mcp")),
			wantErrors: []string{mcpMatch0PathField},
		},
	})
}

// invalidMCPPaths are path values that must be rejected both as a match path and as a member path.
var invalidMCPPaths = map[string]string{
	"not starting with /":  "mcp",
	"containing a space":   "/m cp",
	"containing a tab":     "/m\tcp",
	"containing a newline": "/m\ncp",
	"containing {":         "/m{cp",
	"containing }":         "/m}cp",
	"containing ;":         "/m;cp",
	"containing $":         "/m$cp",
	`containing \`:         `/m\cp`,
}

func TestMCPRoutePathMatchValue(t *testing.T) {
	t.Parallel()
	tests := make([]mcpRouteTestCase, 0, len(invalidMCPPaths))
	for desc, value := range invalidMCPPaths {
		tests = append(tests, mcpRouteTestCase{
			name:       "AC-2: path match value " + desc + " is rejected",
			mutate:     setMatchPath(mcpExactPath(value)),
			wantErrors: []string{mcpMatch0PathField},
		})
	}
	runMCPRouteTests(t, tests)
}

func TestMCPRouteMemberPath(t *testing.T) {
	t.Parallel()
	tests := make([]mcpRouteTestCase, 0, len(invalidMCPPaths))
	for desc, value := range invalidMCPPaths {
		tests = append(tests, mcpRouteTestCase{
			name: "AC-2: member path " + desc + " is rejected",
			mutate: func(s *ngfAPIv1alpha1.MCPRouteSpec) {
				s.Rules[0].BackendRefs[0].Path = helpers.GetPointer(value)
			},
			wantErrors: []string{mcpMember0PathField},
		})
	}
	runMCPRouteTests(t, tests)
}

func TestMCPRouteHeaderMatchNames(t *testing.T) {
	t.Parallel()
	names := []string{
		"Mcp-Method", "mcp-method", "MCP-METHOD",
		"Mcp-Name", "mcp-name", "MCP-NAME",
		"MCP-Protocol-Version", "mcp-protocol-version", "Mcp-Protocol-Version",
	}
	tests := make([]mcpRouteTestCase, 0, len(names)+1)
	for _, name := range names {
		tests = append(tests, mcpRouteTestCase{
			name: "AC-2: header match named " + name + " is rejected",
			mutate: func(s *ngfAPIv1alpha1.MCPRouteSpec) {
				s.Rules[0].Matches[0].Headers = []gatewayv1.HTTPHeaderMatch{mcpHeader(name)}
			},
			wantErrors: []string{mcpMatch0Field},
		})
	}
	tests = append(tests, mcpRouteTestCase{
		name: "AC-2: ordinary header match is accepted",
		mutate: func(s *ngfAPIv1alpha1.MCPRouteSpec) {
			s.Rules[0].Matches[0].Headers = []gatewayv1.HTTPHeaderMatch{mcpHeader("X-Tenant")}
		},
	})
	runMCPRouteTests(t, tests)
}

func TestMCPRouteFilters(t *testing.T) {
	t.Parallel()
	runMCPRouteTests(t, []mcpRouteTestCase{
		{
			name: "AC-2: ExtensionRef filter with extensionRef is accepted",
			mutate: func(s *ngfAPIv1alpha1.MCPRouteSpec) {
				s.Rules[0].Filters = []ngfAPIv1alpha1.MCPRouteFilter{mcpExtensionRefFilter()}
			},
		},
		{
			name: "AC-2: ExtensionRef filter without extensionRef is rejected",
			mutate: func(s *ngfAPIv1alpha1.MCPRouteSpec) {
				s.Rules[0].Filters = []ngfAPIv1alpha1.MCPRouteFilter{
					{Type: ngfAPIv1alpha1.MCPRouteFilterExtensionRef},
				}
			},
			wantErrors: []string{"spec.rules[0].filters[0]"},
		},
	})
}

func TestMCPRouteRuleNames(t *testing.T) {
	t.Parallel()
	runMCPRouteTests(t, []mcpRouteTestCase{
		{
			name:       "AC-2: rule without name is rejected",
			mutate:     func(s *ngfAPIv1alpha1.MCPRouteSpec) { s.Rules[0].Name = "" },
			wantErrors: []string{"spec.rules[0].name"},
		},
		{
			name: "AC-2: two rules with the same name are rejected",
			mutate: func(s *ngfAPIv1alpha1.MCPRouteSpec) {
				second := mcpRule("default")
				second.Matches[0].Path = mcpExactPath("/other")
				s.Rules = append(s.Rules, second)
			},
			wantErrors: []string{mcpRulesField},
		},
		{
			name: "AC-2: two rules with different names are accepted",
			mutate: func(s *ngfAPIv1alpha1.MCPRouteSpec) {
				second := mcpRule("other")
				second.Matches[0].Path = mcpExactPath("/other")
				s.Rules = append(s.Rules, second)
			},
		},
	})
}

func TestMCPRouteListLimits(t *testing.T) {
	t.Parallel()
	runMCPRouteTests(t, []mcpRouteTestCase{
		{
			name:       "AC-2: zero rules are rejected",
			mutate:     func(s *ngfAPIv1alpha1.MCPRouteSpec) { s.Rules = []ngfAPIv1alpha1.MCPRouteRule{} },
			wantErrors: []string{mcpRulesField},
		},
		{
			name: "AC-2: more than 8 rules are rejected",
			mutate: func(s *ngfAPIv1alpha1.MCPRouteSpec) {
				s.Rules = nil
				for i := range 9 {
					rule := mcpRule(fmt.Sprintf("rule-%d", i))
					rule.Matches[0].Path = mcpExactPath(fmt.Sprintf("/mcp-%d", i))
					s.Rules = append(s.Rules, rule)
				}
			},
			wantErrors: []string{mcpRulesField},
		},
		{
			name: "AC-2: zero matches in a rule are rejected",
			mutate: func(s *ngfAPIv1alpha1.MCPRouteSpec) {
				s.Rules[0].Matches = []ngfAPIv1alpha1.MCPRouteMatch{}
			},
			wantErrors: []string{"spec.rules[0].matches"},
		},
		{
			name: "AC-2: more than 8 matches in a rule are rejected",
			mutate: func(s *ngfAPIv1alpha1.MCPRouteSpec) {
				s.Rules[0].Matches = nil
				for i := range 9 {
					s.Rules[0].Matches = append(s.Rules[0].Matches,
						ngfAPIv1alpha1.MCPRouteMatch{Path: mcpExactPath(fmt.Sprintf("/mcp-%d", i))})
				}
			},
			wantErrors: []string{"spec.rules[0].matches"},
		},
		{
			name: "AC-2: more than 16 filters in a rule are rejected",
			mutate: func(s *ngfAPIv1alpha1.MCPRouteSpec) {
				for range 17 {
					s.Rules[0].Filters = append(s.Rules[0].Filters, mcpExtensionRefFilter())
				}
			},
			wantErrors: []string{"spec.rules[0].filters"},
		},
		{
			name: "AC-2: more than 16 header matches in a match are rejected",
			mutate: func(s *ngfAPIv1alpha1.MCPRouteSpec) {
				for i := range 17 {
					s.Rules[0].Matches[0].Headers = append(s.Rules[0].Matches[0].Headers,
						mcpHeader(fmt.Sprintf("X-Header-%d", i)))
				}
			},
			wantErrors: []string{"spec.rules[0].matches[0].headers"},
		},
		{
			name: "AC-2: zero backendRefs in a rule are rejected",
			mutate: func(s *ngfAPIv1alpha1.MCPRouteSpec) {
				s.Rules[0].BackendRefs = []ngfAPIv1alpha1.MCPRouteBackendRef{}
			},
			wantErrors: []string{"spec.rules[0].backendRefs"},
		},
		{
			name: "AC-2: more than 16 backendRefs in a rule are rejected",
			mutate: func(s *ngfAPIv1alpha1.MCPRouteSpec) {
				s.Rules[0].BackendRefs = nil
				for i := range 17 {
					s.Rules[0].BackendRefs = append(s.Rules[0].BackendRefs, mcpMember(fmt.Sprintf("mcp-%d", i)))
				}
			},
			wantErrors: []string{"spec.rules[0].backendRefs"},
		},
		{
			name: "AC-2: more than 16 hostnames are rejected",
			mutate: func(s *ngfAPIv1alpha1.MCPRouteSpec) {
				for i := range 17 {
					s.Hostnames = append(s.Hostnames, gatewayv1.Hostname(fmt.Sprintf("h%d.example.com", i)))
				}
			},
			wantErrors: []string{"spec.hostnames"},
		},
	})
}

func TestMCPRouteBackendRefPort(t *testing.T) {
	t.Parallel()
	runMCPRouteTests(t, []mcpRouteTestCase{
		{
			name: "AC-2: Service backendRef without port is rejected",
			mutate: func(s *ngfAPIv1alpha1.MCPRouteSpec) {
				s.Rules[0].BackendRefs[0].Port = nil
			},
			wantErrors: []string{"spec.rules[0].backendRefs[0]"},
		},
		{
			name: "AC-2: explicit kind Service backendRef without port is rejected",
			mutate: func(s *ngfAPIv1alpha1.MCPRouteSpec) {
				s.Rules[0].BackendRefs[0].Kind = helpers.GetPointer[gatewayv1.Kind](serviceKind)
				s.Rules[0].BackendRefs[0].Group = helpers.GetPointer[gatewayv1.Group](emptyGroup)
				s.Rules[0].BackendRefs[0].Port = nil
			},
			wantErrors: []string{"spec.rules[0].backendRefs[0]"},
		},
	})
}
