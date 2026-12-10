package config

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/go-logr/logr"
	. "github.com/onsi/gomega"
	apiv1 "k8s.io/api/core/v1"
	discoveryV1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	v1 "sigs.k8s.io/gateway-api/apis/v1"

	ngfAPIv1alpha1 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	ngfAPIv1alpha2 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha2"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/dataplane"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/resolver"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/resolver/resolverfakes"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/kinds"
)

// TestCrossKindExactPathPrecedence records today's behavior (spec open question 1, plan S2) when an MCPRoute and
// an HTTPRoute or GRPCRoute share a host and an exact path. It asserts what happens now, in both insertion orders,
// through the dataplane configuration and the rendered NGINX config. It does not say what should happen.
func TestCrossKindExactPathPrecedence(t *testing.T) {
	t.Parallel()

	const (
		host = "cross.example.com"
		path = "/mcp"
	)

	gwNsName := types.NamespacedName{Namespace: "test", Name: "gateway"}
	created := metav1.NewTime(time.Unix(1000, 0))

	attach := func() []graph.ParentRef {
		return []graph.ParentRef{{
			Kind:           kinds.Gateway,
			NamespacedName: gwNsName,
			GatewayNsName:  gwNsName,
			Attachment: &graph.ParentRefAttachmentStatus{
				Listeners: []graph.ListenerAttachmentStatus{{
					Key:               graph.CreateParentRefListenerKey(gwNsName, "l1"),
					AcceptedHostnames: []string{host},
				}},
			},
		}}
	}

	rule := func(svc string) graph.RouteRule {
		return graph.RouteRule{
			ValidMatches: true,
			Filters:      graph.RouteRuleFilters{Valid: true},
			Matches: []v1.HTTPRouteMatch{{
				Path: &v1.HTTPPathMatch{Type: helpers.GetPointer(v1.PathMatchExact), Value: helpers.GetPointer(path)},
			}},
			BackendRefs: []graph.BackendRef{{
				SvcNsName:   types.NamespacedName{Namespace: "test", Name: svc},
				ServicePort: apiv1.ServicePort{Port: 80},
				Valid:       true,
				Weight:      1,
			}},
		}
	}

	meta := func(name string) metav1.ObjectMeta {
		return metav1.ObjectMeta{Namespace: "test", Name: name, CreationTimestamp: created}
	}

	newRoute := func(rt graph.RouteType, src client.Object, svc string) *graph.L7Route {
		return &graph.L7Route{
			RouteType:  rt,
			Source:     src,
			Spec:       graph.L7RouteSpec{Rules: []graph.RouteRule{rule(svc)}},
			Valid:      true,
			ParentRefs: attach(),
		}
	}

	mcp := func(name string) *graph.L7Route {
		return newRoute(graph.RouteTypeMCP, &ngfAPIv1alpha1.MCPRoute{ObjectMeta: meta(name)}, "mcp-svc")
	}
	httpR := func(name string) *graph.L7Route {
		return newRoute(graph.RouteTypeHTTP, &v1.HTTPRoute{ObjectMeta: meta(name)}, "http-svc")
	}
	grpcR := func(name string) *graph.L7Route {
		return newRoute(graph.RouteTypeGRPC, &v1.GRPCRoute{ObjectMeta: meta(name)}, "grpc-svc")
	}

	tests := []struct {
		// first and second are listed in the order the listener's routes are upserted.
		first, second *graph.L7Route
		name          string
		// winnerSvc is the upstream that the exact-path location proxies to.
		winnerSvc string
		// loserSvc is the upstream of the other route, still reached through the shared PathRule.
		loserSvc string
		// grpc is whether the shared PathRule is rendered as grpc (grpc_pass) rather than proxy_pass.
		grpc bool
	}{
		// Same creation time, so the route that sorts first by name wins: "a-..." < "z-...".
		{
			name:      "HTTPRoute (a) vs MCPRoute (z), HTTPRoute inserted first",
			first:     httpR("a-http"),
			second:    mcp("z-mcp"),
			winnerSvc: "http-svc",
			loserSvc:  "mcp-svc",
		},
		{
			name:      "HTTPRoute (a) vs MCPRoute (z), MCPRoute inserted first",
			first:     mcp("z-mcp"),
			second:    httpR("a-http"),
			winnerSvc: "http-svc",
			loserSvc:  "mcp-svc",
		},
		{
			name:      "MCPRoute (a) vs HTTPRoute (z), MCPRoute inserted first",
			first:     mcp("a-mcp"),
			second:    httpR("z-http"),
			winnerSvc: "mcp-svc",
			loserSvc:  "http-svc",
		},
		{
			name:      "MCPRoute (a) vs HTTPRoute (z), HTTPRoute inserted first",
			first:     httpR("z-http"),
			second:    mcp("a-mcp"),
			winnerSvc: "mcp-svc",
			loserSvc:  "http-svc",
		},
		{
			name:      "GRPCRoute (a) vs MCPRoute (z), GRPCRoute inserted first",
			first:     grpcR("a-grpc"),
			second:    mcp("z-mcp"),
			winnerSvc: "grpc-svc",
			loserSvc:  "mcp-svc",
			grpc:      false,
		},
		{
			name:      "GRPCRoute (a) vs MCPRoute (z), MCPRoute inserted first",
			first:     mcp("z-mcp"),
			second:    grpcR("a-grpc"),
			winnerSvc: "grpc-svc",
			loserSvc:  "mcp-svc",
			grpc:      true,
		},
		{
			name:      "MCPRoute (a) vs GRPCRoute (z), MCPRoute inserted first",
			first:     mcp("a-mcp"),
			second:    grpcR("z-grpc"),
			winnerSvc: "mcp-svc",
			loserSvc:  "grpc-svc",
			grpc:      true,
		},
		{
			name:      "MCPRoute (a) vs GRPCRoute (z), GRPCRoute inserted first",
			first:     grpcR("z-grpc"),
			second:    mcp("a-mcp"),
			winnerSvc: "mcp-svc",
			loserSvc:  "grpc-svc",
			grpc:      false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			listener := &graph.Listener{
				Name:        "l1",
				GatewayName: gwNsName,
				Source:      v1.Listener{Name: "l1", Port: 80, Protocol: v1.HTTPProtocolType},
				Valid:       true,
				Routes:      map[graph.RouteKey]*graph.L7Route{},
			}
			// A listener's routes are a map, so its iteration order is random. To fix the insertion order, give each
			// route its own listener: BuildConfiguration upserts listeners in slice order.
			l1 := *listener
			l1.Routes = map[graph.RouteKey]*graph.L7Route{graph.CreateRouteKey(test.first.Source): test.first}
			l2 := *listener
			l2.Name = "l1"
			l2.Routes = map[graph.RouteKey]*graph.L7Route{graph.CreateRouteKey(test.second.Source): test.second}

			gw := &graph.Gateway{
				Source:    &v1.Gateway{ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "gateway"}},
				Listeners: []*graph.Listener{&l1, &l2},
				Valid:     true,
			}
			gr := &graph.Graph{
				GatewayClass: &graph.GatewayClass{Source: &v1.GatewayClass{}, Valid: true},
				Gateways:     map[types.NamespacedName]*graph.Gateway{gwNsName: gw},
				Routes: map[graph.RouteKey]*graph.L7Route{
					graph.CreateRouteKey(test.first.Source):  test.first,
					graph.CreateRouteKey(test.second.Source): test.second,
				},
				ReferencedServices: map[types.NamespacedName]*graph.ReferencedService{},
			}

			fakeResolver := &resolverfakes.ServiceResolverMock{}
			fakeResolver.ResolveFunc = func(
				_ context.Context, _ logr.Logger, _ types.NamespacedName, _ apiv1.ServicePort,
				_ []discoveryV1.AddressType,
			) ([]resolver.Endpoint, error) {
				return []resolver.Endpoint{{Address: "10.0.0.1", Port: 8080}}, nil
			}

			conf := dataplane.BuildConfiguration(
				t.Context(), logr.Discard(), gr, gw, fakeResolver, false, ngfAPIv1alpha2.Dual,
			)

			var server *dataplane.VirtualServer
			for i := range conf.HTTPServers {
				if conf.HTTPServers[i].Hostname == host {
					server = &conf.HTTPServers[i]
				}
			}
			g.Expect(server).ToNot(BeNil())
			g.Expect(server.PathRules).To(HaveLen(1))

			pr := server.PathRules[0]
			g.Expect(pr.MatchRules).To(HaveLen(2), "both routes land in one PathRule")
			// The first match rule is the one that wins, because the rules have no match narrowing.
			winner := pr.MatchRules[0].BackendGroup.Backends[0].UpstreamName
			g.Expect(winner).To(Equal("test_" + test.winnerSvc + "_80"))
			// PathRule.GRPC is shared: it is set by whichever route is upserted last.
			g.Expect(pr.GRPC).To(Equal(test.grpc))

			// Render the config and check which location and which pass directive are produced.
			gen := GeneratorImpl{}
			results := gen.executeServers(conf, newEmptyPolicyGenerator(), alwaysFalseKeepAliveChecker, nil)
			var rendered string
			for _, res := range results {
				if res.dest == httpConfigFile {
					rendered = string(res.data)
				}
			}
			g.Expect(rendered).ToNot(BeEmpty())
			// Both routes share the exact-path location, which dispatches to one internal location per match rule
			// (rule0 is the first match rule, i.e. the winner). Every internal location uses the shared PathRule's
			// protocol, including the one of the route of the other kind.
			pass := "proxy_pass http://" //nolint:gosec // nginx directive, not a credential
			if test.grpc {
				pass = "grpc_pass grpc://" //nolint:gosec // nginx directive, not a credential
			}
			internal := func(idx string) string {
				start := strings.Index(rendered, "location /_ngf-internal-rule0-route"+idx+" {")
				g.Expect(start).To(BeNumerically(">=", 0))
				rest := rendered[start+1:]
				if end := strings.Index(rest, "location "); end >= 0 {
					rest = rest[:end]
				}

				return rest
			}
			winnerLoc, loserLoc := internal("0"), internal("1")
			g.Expect(winnerLoc).To(ContainSubstring(pass + "test_" + test.winnerSvc + "_80"))
			g.Expect(loserLoc).To(ContainSubstring(pass + "test_" + test.loserSvc + "_80"))
			if test.grpc {
				g.Expect(rendered).ToNot(ContainSubstring("proxy_pass http://test_"))
			} else {
				g.Expect(rendered).ToNot(ContainSubstring("grpc_pass"))
			}
		})
	}
}
