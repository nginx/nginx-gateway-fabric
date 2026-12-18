package cel

import (
	"strings"
	"testing"

	controllerruntime "sigs.k8s.io/controller-runtime"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	ngfAPIv1alpha1 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
)

const (
	mcpPathExactError      = "MCP route path matches must be type Exact"
	mcpPathValueError      = "path value must start with / and must not contain whitespace, {, }, ;, $ or \\"
	mcpHeaderNameError     = "MCP route matches cannot match MCP transport headers"
	mcpFilterSetError      = "filter.extensionRef must be specified for ExtensionRef filter.type"
	mcpRuleNameUniqueError = "Rule name must be unique within the route"
	mcpPortError           = "Must have port for Service reference"
	mcpPrefixFormatError   = "backendRef prefix, or its name when prefix is omitted, must start with a lowercase letter"
	mcpPrefixUniqueError   = "backendRef prefixes, or their names when prefix is omitted, must be unique within the rule"

	// Inherited HTTPPathMatch CEL error messages.
	inheritedPathAbsoluteError    = "value must be an absolute path and start with '/'"
	inheritedPathDoubleSlashError = "must not contain '//'"
	inheritedPathDotSegmentError  = "must not contain '/./'"
	inheritedPathDotDotError      = "must not contain '/../'"
	inheritedPathEnc2fError       = "must not contain '%2f'"
	inheritedPathEnc2FError       = "must not contain '%2F'"
	inheritedPathHashError        = "must not contain '#'"
	inheritedPathEndDotDotError   = "must not end with '/..'"
	inheritedPathEndDotError      = "must not end with '/.'"
	inheritedPathCharsError       = "must only contain valid characters"
	mcpParentSectionError         = "sectionName must be specified when parentRefs includes 2 or more " +
		"references to the same parent"
	mcpParentUniqueError = "sectionName must be unique when parentRefs includes 2 or more " +
		"references to the same parent"

	mcpRulesField      = "spec.rules"
	mcpMatch0Field     = "spec.rules[0].matches[0]"
	mcpMatch0PathField = "spec.rules[0].matches[0].path"
	mcpParentRefsField = "spec.parentRefs"
)

func mcpPathMatch(pathType *gatewayv1.PathMatchType, value string) *gatewayv1.HTTPPathMatch {
	return &gatewayv1.HTTPPathMatch{Type: pathType, Value: helpers.GetPointer(value)}
}

func mcpExactPath(value string) *gatewayv1.HTTPPathMatch {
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

func mcpParentRef(sectionName *string) gatewayv1.ParentReference {
	ref := gatewayv1.ParentReference{Name: "gw"}
	if sectionName != nil {
		ref.SectionName = helpers.GetPointer(gatewayv1.SectionName(*sectionName))
	}
	return ref
}

// validMCPRouteSpec returns a minimal valid spec that each case mutates along one dimension.
func validMCPRouteSpec() ngfAPIv1alpha1.MCPRouteSpec {
	return ngfAPIv1alpha1.MCPRouteSpec{
		Rules: []ngfAPIv1alpha1.MCPRouteRule{mcpRule("default")},
	}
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

func setMatchPath(path *gatewayv1.HTTPPathMatch) func(*ngfAPIv1alpha1.MCPRouteSpec) {
	return func(s *ngfAPIv1alpha1.MCPRouteSpec) { s.Rules[0].Matches[0].Path = path }
}

func TestMCPRoutePathMatchType(t *testing.T) {
	t.Parallel()
	runMCPRouteTests(t, []mcpRouteTestCase{
		{
			name:   "path match of type Exact is accepted",
			mutate: setMatchPath(mcpExactPath("/mcp")),
		},
		{
			name:       "path match of type PathPrefix is rejected",
			mutate:     setMatchPath(mcpPathMatch(helpers.GetPointer(gatewayv1.PathMatchPathPrefix), "/mcp")),
			wantErrors: []string{mcpMatch0PathField, mcpPathExactError},
		},
		{
			name:       "path match of type RegularExpression is rejected",
			mutate:     setMatchPath(mcpPathMatch(helpers.GetPointer(gatewayv1.PathMatchRegularExpression), "/mcp")),
			wantErrors: []string{mcpMatch0PathField, mcpPathExactError},
		},
		{
			name:       "path match with omitted type, which defaults to PathPrefix, is rejected",
			mutate:     setMatchPath(mcpPathMatch(nil, "/mcp")),
			wantErrors: []string{mcpMatch0PathField, mcpPathExactError},
		},
	})
}

func TestMCPRoutePathMatchValue(t *testing.T) {
	t.Parallel()
	invalid := map[string]string{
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
	tests := make([]mcpRouteTestCase, 0, len(invalid)+1)
	for desc, value := range invalid {
		errs := []string{mcpMatch0PathField, mcpPathValueError}
		if desc == "not starting with /" {
			errs = append(errs, inheritedPathAbsoluteError)
		}
		tests = append(tests, mcpRouteTestCase{
			name:       "path match value " + desc + " is rejected",
			mutate:     setMatchPath(mcpExactPath(value)),
			wantErrors: errs,
		})
	}
	tests = append(tests, mcpRouteTestCase{
		name:   "valid path match value is accepted",
		mutate: setMatchPath(mcpExactPath("/mcp/tools-v1.0_a")),
	})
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
			name: "header match named " + name + " is rejected",
			mutate: func(s *ngfAPIv1alpha1.MCPRouteSpec) {
				s.Rules[0].Matches[0].Headers = []gatewayv1.HTTPHeaderMatch{mcpHeader(name)}
			},
			wantErrors: []string{mcpMatch0Field, mcpHeaderNameError},
		})
	}
	tests = append(tests, mcpRouteTestCase{
		name: "ordinary header match is accepted",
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
			name: "ExtensionRef filter with extensionRef is accepted",
			mutate: func(s *ngfAPIv1alpha1.MCPRouteSpec) {
				s.Rules[0].Filters = []ngfAPIv1alpha1.MCPRouteFilter{mcpExtensionRefFilter()}
			},
		},
		{
			name: "ExtensionRef filter without extensionRef is rejected",
			mutate: func(s *ngfAPIv1alpha1.MCPRouteSpec) {
				s.Rules[0].Filters = []ngfAPIv1alpha1.MCPRouteFilter{
					{Type: ngfAPIv1alpha1.MCPRouteFilterExtensionRef},
				}
			},
			wantErrors: []string{"spec.rules[0].filters[0]", mcpFilterSetError},
		},
	})
}

func TestMCPRouteRuleNames(t *testing.T) {
	t.Parallel()
	runMCPRouteTests(t, []mcpRouteTestCase{
		{
			name: "two rules with the same name are rejected",
			mutate: func(s *ngfAPIv1alpha1.MCPRouteSpec) {
				second := mcpRule("default")
				second.Matches[0].Path = mcpExactPath("/other")
				s.Rules = append(s.Rules, second)
			},
			wantErrors: []string{mcpRulesField, mcpRuleNameUniqueError},
		},
		{
			name: "two rules with different names are accepted",
			mutate: func(s *ngfAPIv1alpha1.MCPRouteSpec) {
				second := mcpRule("other")
				second.Matches[0].Path = mcpExactPath("/other")
				s.Rules = append(s.Rules, second)
			},
		},
		{
			name: "single rule without a name is rejected",
			mutate: func(s *ngfAPIv1alpha1.MCPRouteSpec) {
				s.Rules[0].Name = ""
			},
			wantErrors: []string{"spec.rules[0].name"},
		},
	})
}

func TestMCPRouteParentRefs(t *testing.T) {
	t.Parallel()
	runMCPRouteTests(t, []mcpRouteTestCase{
		{
			name: "single parentRef is accepted",
			mutate: func(s *ngfAPIv1alpha1.MCPRouteSpec) {
				s.ParentRefs = []gatewayv1.ParentReference{mcpParentRef(nil)}
			},
		},
		{
			name: "same parent with distinct sectionNames is accepted",
			mutate: func(s *ngfAPIv1alpha1.MCPRouteSpec) {
				s.ParentRefs = []gatewayv1.ParentReference{
					mcpParentRef(helpers.GetPointer("http")),
					mcpParentRef(helpers.GetPointer("https")),
				}
			},
		},
		{
			name: "duplicate parentRefs are rejected",
			mutate: func(s *ngfAPIv1alpha1.MCPRouteSpec) {
				s.ParentRefs = []gatewayv1.ParentReference{
					mcpParentRef(nil),
					mcpParentRef(nil),
				}
			},
			wantErrors: []string{mcpParentRefsField, mcpParentUniqueError},
		},
		{
			name: "same parent with the same sectionName is rejected",
			mutate: func(s *ngfAPIv1alpha1.MCPRouteSpec) {
				s.ParentRefs = []gatewayv1.ParentReference{
					mcpParentRef(helpers.GetPointer("http")),
					mcpParentRef(helpers.GetPointer("http")),
				}
			},
			wantErrors: []string{mcpParentRefsField, mcpParentUniqueError},
		},
		{
			name: "same parent with sectionName set on only one reference is rejected",
			mutate: func(s *ngfAPIv1alpha1.MCPRouteSpec) {
				s.ParentRefs = []gatewayv1.ParentReference{
					mcpParentRef(helpers.GetPointer("http")),
					mcpParentRef(nil),
				}
			},
			wantErrors: []string{mcpParentRefsField, mcpParentSectionError},
		},
	})
}

func TestMCPRouteBackendRefs(t *testing.T) {
	t.Parallel()
	runMCPRouteTests(t, []mcpRouteTestCase{
		{
			name: "Service backendRef without port is rejected",
			mutate: func(s *ngfAPIv1alpha1.MCPRouteSpec) {
				s.Rules[0].BackendRefs[0].Port = nil
			},
			wantErrors: []string{"spec.rules[0].backendRefs[0]", mcpPortError},
		},
		{
			name: "explicit kind Service backendRef without port is rejected",
			mutate: func(s *ngfAPIv1alpha1.MCPRouteSpec) {
				s.Rules[0].BackendRefs[0].Kind = helpers.GetPointer[gatewayv1.Kind](serviceKind)
				s.Rules[0].BackendRefs[0].Group = helpers.GetPointer[gatewayv1.Group](emptyGroup)
				s.Rules[0].BackendRefs[0].Port = nil
			},
			wantErrors: []string{"spec.rules[0].backendRefs[0]", mcpPortError},
		},
		{
			name: "member path with reserved characters is accepted",
			mutate: func(s *ngfAPIv1alpha1.MCPRouteSpec) {
				s.Rules[0].BackendRefs[0].Path = helpers.GetPointer("/servers/a:b@c,d=e/mcp")
			},
		},
		{
			name: "member path with a percent-encoded character is rejected",
			mutate: func(s *ngfAPIv1alpha1.MCPRouteSpec) {
				s.Rules[0].BackendRefs[0].Path = helpers.GetPointer("/servers/my%20tool/mcp")
			},
			wantErrors: []string{"spec.rules[0].backendRefs[0].path", "should match"},
		},
	})
}

func TestMCPRouteBackendRefPrefixes(t *testing.T) {
	t.Parallel()

	withBackends := func(refs ...ngfAPIv1alpha1.MCPRouteBackendRef) func(*ngfAPIv1alpha1.MCPRouteSpec) {
		return func(s *ngfAPIv1alpha1.MCPRouteSpec) { s.Rules[0].BackendRefs = refs }
	}
	withPrefix := func(ref ngfAPIv1alpha1.MCPRouteBackendRef, prefix string) ngfAPIv1alpha1.MCPRouteBackendRef {
		ref.Prefix = helpers.GetPointer(prefix)
		return ref
	}
	ruleErr := []string{"spec.rules[0]"}

	runMCPRouteTests(t, []mcpRouteTestCase{
		{
			name:   "backend names that are valid prefixes are accepted",
			mutate: withBackends(mcpMember("github"), mcpMember("jira")),
		},
		{
			name:       "backend name containing a dot is rejected when prefix is omitted",
			mutate:     withBackends(mcpMember("my.svc")),
			wantErrors: append(ruleErr, mcpPrefixFormatError),
		},
		{
			name:       "backend name starting with a digit is rejected when prefix is omitted",
			mutate:     withBackends(mcpMember("1mcp")),
			wantErrors: append(ruleErr, mcpPrefixFormatError),
		},
		{
			name:       "backend name longer than 63 characters is rejected when prefix is omitted",
			mutate:     withBackends(mcpMember(strings.Repeat("a", 64))),
			wantErrors: append(ruleErr, mcpPrefixFormatError),
		},
		{
			name:   "backend name that is not a valid prefix is accepted when prefix is set",
			mutate: withBackends(withPrefix(mcpMember("my.svc"), "mysvc")),
		},
		{
			name:       "duplicate explicit prefixes are rejected",
			mutate:     withBackends(withPrefix(mcpMember("a"), "tools"), withPrefix(mcpMember("b"), "tools")),
			wantErrors: append(ruleErr, mcpPrefixUniqueError),
		},
		{
			name:       "explicit prefix equal to another backend's defaulted name is rejected",
			mutate:     withBackends(mcpMember("github"), withPrefix(mcpMember("other"), "github")),
			wantErrors: append(ruleErr, mcpPrefixUniqueError),
		},
		{
			name:       "the same backend twice without prefixes is rejected",
			mutate:     withBackends(mcpMember("github"), mcpMember("github")),
			wantErrors: append(ruleErr, mcpPrefixUniqueError),
		},
		{
			name:   "the same backend twice with distinct prefixes is accepted",
			mutate: withBackends(withPrefix(mcpMember("github"), "a"), withPrefix(mcpMember("github"), "b")),
		},
	})
}

func TestMCPRouteInheritedPathRules(t *testing.T) {
	t.Parallel()

	pathErrs := []string{mcpMatch0PathField}

	runMCPRouteTests(t, []mcpRouteTestCase{
		{
			name:       "path containing double slash is rejected",
			mutate:     setMatchPath(mcpExactPath("/mcp//tools")),
			wantErrors: append(pathErrs, inheritedPathDoubleSlashError),
		},
		{
			name:       "path containing dot segment is rejected",
			mutate:     setMatchPath(mcpExactPath("/mcp/./tools")),
			wantErrors: append(pathErrs, inheritedPathDotSegmentError),
		},
		{
			name:       "path containing dot-dot segment is rejected",
			mutate:     setMatchPath(mcpExactPath("/mcp/../tools")),
			wantErrors: append(pathErrs, inheritedPathDotDotError),
		},
		{
			name:       "path containing encoded slash %2f is rejected",
			mutate:     setMatchPath(mcpExactPath("/mcp%2ftools")),
			wantErrors: append(pathErrs, inheritedPathEnc2fError),
		},
		{
			name:       "path containing encoded slash %2F is rejected",
			mutate:     setMatchPath(mcpExactPath("/mcp%2Ftools")),
			wantErrors: append(pathErrs, inheritedPathEnc2FError),
		},
		{
			name:       "path containing fragment marker is rejected",
			mutate:     setMatchPath(mcpExactPath("/mcp#fragment")),
			wantErrors: append(pathErrs, inheritedPathHashError),
		},
		{
			name:       "path ending with /.. is rejected",
			mutate:     setMatchPath(mcpExactPath("/mcp/..")),
			wantErrors: append(pathErrs, inheritedPathEndDotDotError),
		},
		{
			name:       "path ending with /. is rejected",
			mutate:     setMatchPath(mcpExactPath("/mcp/.")),
			wantErrors: append(pathErrs, inheritedPathEndDotError),
		},
		{
			name:       "path with invalid characters is rejected",
			mutate:     setMatchPath(mcpExactPath("/mcp<tools>")),
			wantErrors: append(pathErrs, inheritedPathCharsError),
		},
	})
}
