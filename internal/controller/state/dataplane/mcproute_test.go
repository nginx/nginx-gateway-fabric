package dataplane

import (
	"testing"

	. "github.com/onsi/gomega"
	apiv1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	v1 "sigs.k8s.io/gateway-api/apis/v1"

	ngfAPIv1alpha1 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/kinds"
)

func mcpTestListener(name string, routes ...*graph.L7Route) *graph.Listener {
	l := &graph.Listener{
		Name:        name,
		GatewayName: gatewayNsName,
		Source:      v1.Listener{Name: v1.SectionName(name), Port: 80, Protocol: v1.HTTPProtocolType},
		Valid:       true,
		Routes:      map[graph.RouteKey]*graph.L7Route{},
	}
	for _, r := range routes {
		l.Routes[graph.CreateRouteKey(r.Source)] = r
	}

	return l
}

func mcpTestRouteRule(headers []v1.HTTPHeaderMatch, svc string) graph.RouteRule {
	return graph.RouteRule{
		ValidMatches: true,
		Filters:      graph.RouteRuleFilters{Valid: true},
		Matches: []v1.HTTPRouteMatch{{
			Path:    &v1.HTTPPathMatch{Type: helpers.GetPointer(v1.PathMatchExact), Value: helpers.GetPointer("/mcp")},
			Headers: headers,
		}},
		BackendRefs: []graph.BackendRef{{
			SvcNsName:   types.NamespacedName{Namespace: "test", Name: svc},
			ServicePort: apiv1.ServicePort{Port: 80},
			Valid:       true,
			Weight:      1,
		}},
	}
}

func mcpTestRoute(name string, listener string, rules ...graph.RouteRule) *graph.L7Route {
	return &graph.L7Route{
		RouteType: graph.RouteTypeMCP,
		Source:    &ngfAPIv1alpha1.MCPRoute{ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: name}},
		Spec:      graph.L7RouteSpec{Rules: rules},
		Valid:     true,
		ParentRefs: []graph.ParentRef{{
			Kind:           kinds.Gateway,
			NamespacedName: gatewayNsName,
			GatewayNsName:  gatewayNsName,
			Attachment: &graph.ParentRefAttachmentStatus{
				Listeners: []graph.ListenerAttachmentStatus{{
					Key:               graph.CreateParentRefListenerKey(gatewayNsName, listener),
					AcceptedHostnames: []string{"*"},
				}},
			},
		}},
	}
}

func mcpTestGateway(listeners ...*graph.Listener) *graph.Gateway {
	return &graph.Gateway{
		Source:    &v1.Gateway{ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "gateway"}},
		Listeners: listeners,
		Valid:     true,
	}
}

// Rules of one MCPRoute on the same path are ordered by header-match count, then by rule index.
func TestBuildServers_MCPRouteSameRulePrecedence(t *testing.T) {
	t.Parallel()

	tenant := func(v string) []v1.HTTPHeaderMatch {
		return []v1.HTTPHeaderMatch{{Type: helpers.GetPointer(v1.HeaderMatchExact), Name: "X-Tenant", Value: v}}
	}

	tests := []struct {
		name         string
		rules        []graph.RouteRule
		expectedRule []int
	}{
		{
			name: "equal header counts: lower rule index wins (both without headers)",
			rules: []graph.RouteRule{
				mcpTestRouteRule(nil, "first"),
				mcpTestRouteRule(nil, "second"),
			},
			expectedRule: []int{0, 1},
		},
		{
			name: "equal header counts: lower rule index wins (both with one header)",
			rules: []graph.RouteRule{
				mcpTestRouteRule(tenant("blue"), "first"),
				mcpTestRouteRule(tenant("blue"), "second"),
				mcpTestRouteRule(tenant("blue"), "third"),
			},
			expectedRule: []int{0, 1, 2},
		},
		{
			name: "more header matches wins over a lower rule index",
			rules: []graph.RouteRule{
				mcpTestRouteRule(nil, "plain"),
				mcpTestRouteRule(tenant("blue"), "blue"),
			},
			expectedRule: []int{1, 0},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			route := mcpTestRoute("mcp", "l1", test.rules...)
			gw := mcpTestGateway(mcpTestListener("l1", route))

			httpServers, _, _, _ := buildServers(gw, nil, nil)

			var server *VirtualServer
			for i := range httpServers {
				if !httpServers[i].IsDefault {
					server = &httpServers[i]
				}
			}
			g.Expect(server).ToNot(BeNil())
			g.Expect(server.PathRules).To(HaveLen(1))
			g.Expect(server.PathRules[0].GRPC).To(BeFalse())

			actual := make([]int, 0, len(test.expectedRule))
			for _, mr := range server.PathRules[0].MatchRules {
				actual = append(actual, mr.BackendGroup.RuleIdx)
				g.Expect(mr.Source.Name).To(Equal("mcp"))
				g.Expect(mr.BackendGroup.MCP).To(BeTrue())
			}
			g.Expect(actual).To(Equal(test.expectedRule))
		})
	}
}

// An MCPRoute must not replace the backend group of a same-named HTTPRoute (the group's split_clients variable
// would be left undefined), nor share its name.
func TestBuildBackendGroups_SameNamedHTTPRouteAndMCPRoute(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	weighted := func(svc string, w int32) graph.BackendRef {
		return graph.BackendRef{
			SvcNsName:   types.NamespacedName{Namespace: "test", Name: svc},
			ServicePort: apiv1.ServicePort{Port: 80},
			Valid:       true,
			Weight:      w,
		}
	}

	httpRule := mcpTestRouteRule(nil, "unused")
	httpRule.BackendRefs = []graph.BackendRef{weighted("a", 50), weighted("b", 50)}
	httpRoute := &graph.L7Route{
		RouteType: graph.RouteTypeHTTP,
		Source:    &v1.HTTPRoute{ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "same"}},
		Spec:      graph.L7RouteSpec{Rules: []graph.RouteRule{httpRule}},
		Valid:     true,
		ParentRefs: []graph.ParentRef{{
			Kind:           kinds.Gateway,
			NamespacedName: gatewayNsName,
			GatewayNsName:  gatewayNsName,
			Attachment: &graph.ParentRefAttachmentStatus{
				Listeners: []graph.ListenerAttachmentStatus{{
					Key:               graph.CreateParentRefListenerKey(gatewayNsName, "l1"),
					AcceptedHostnames: []string{"http.example.com"},
				}},
			},
		}},
	}
	mcpRoute := mcpTestRoute("same", "l1", mcpTestRouteRule(nil, "mcp-a"))
	mcpRoute.ParentRefs[0].Attachment.Listeners[0].AcceptedHostnames = []string{"mcp.example.com"}

	gw := mcpTestGateway(mcpTestListener("l1", httpRoute, mcpRoute))
	httpServers, _, _, _ := buildServers(gw, nil, nil)

	groups := buildBackendGroups(httpServers)
	g.Expect(groups).To(HaveLen(2))

	names := make(map[string]BackendGroup)
	for _, group := range groups {
		names[group.Name()] = group
	}
	g.Expect(names).To(HaveLen(2), "same-named HTTPRoute and MCPRoute must not share a backend group name")
	g.Expect(names).To(HaveKey("group_test__same_rule0_pathRule0"))
	g.Expect(names).To(HaveKey("group_mcp_test__same_rule0_pathRule0"))
	g.Expect(names["group_test__same_rule0_pathRule0"].Backends).To(HaveLen(2))
	g.Expect(names["group_mcp_test__same_rule0_pathRule0"].Backends).To(HaveLen(1))
}

// A BackendTLSPolicy resolved on an MCPRoute member reaches the MCP backend group as VerifyTLS, so the upstream is
// proxied over TLS as for an HTTPRoute.
func TestBuildServers_MCPRouteBackendTLSPolicy(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	rule := mcpTestRouteRule(nil, "mcp-a")
	rule.BackendRefs[0].BackendTLSPolicy = &graph.BackendTLSPolicy{
		Source: &v1.BackendTLSPolicy{
			Spec: v1.BackendTLSPolicySpec{
				Validation: v1.BackendTLSPolicyValidation{Hostname: "mcp-a.example.com"},
			},
		},
		Gateways: []types.NamespacedName{gatewayNsName},
		Valid:    true,
	}

	gw := mcpTestGateway(mcpTestListener("l1", mcpTestRoute("mcp", "l1", rule)))
	httpServers, _, _, _ := buildServers(gw, nil, nil)

	groups := buildBackendGroups(httpServers)
	g.Expect(groups).To(HaveLen(1))
	g.Expect(groups[0].Backends).To(HaveLen(1))
	g.Expect(groups[0].Backends[0].VerifyTLS).To(Equal(&VerifyTLS{
		RootCAPath: AlpineSSLRootCAPath,
		Hostname:   "mcp-a.example.com",
	}))
}
