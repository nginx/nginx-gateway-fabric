package graph

import (
	"errors"
	"testing"

	. "github.com/onsi/gomega"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/conditions"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/validation/validationfakes"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/kinds"
)

func TestBuildSectionNameRefs(t *testing.T) {
	t.Parallel()
	const routeNamespace = "test"

	gwNsName1 := types.NamespacedName{Namespace: routeNamespace, Name: "gateway-1"}
	gwNsName2 := types.NamespacedName{Namespace: routeNamespace, Name: "gateway-2"}
	gwNsName3 := types.NamespacedName{Namespace: routeNamespace, Name: "gateway-3"}
	gwNsName4 := types.NamespacedName{Namespace: routeNamespace, Name: "gateway-4"}

	parentRefs := []gatewayv1.ParentReference{
		{
			Name:        gatewayv1.ObjectName(gwNsName1.Name),
			SectionName: helpers.GetPointer[gatewayv1.SectionName]("one"),
		},
		{
			Name:        gatewayv1.ObjectName("some-other-gateway"),
			SectionName: helpers.GetPointer[gatewayv1.SectionName]("two"),
		},
		{
			Name:        gatewayv1.ObjectName(gwNsName2.Name),
			SectionName: helpers.GetPointer[gatewayv1.SectionName]("three"),
		},
		{
			Name:        gatewayv1.ObjectName(gwNsName1.Name),
			SectionName: helpers.GetPointer[gatewayv1.SectionName]("same-name"),
		},
		{
			Name:        gatewayv1.ObjectName(gwNsName2.Name),
			SectionName: helpers.GetPointer[gatewayv1.SectionName]("same-name"),
		},
		{
			Name:        gatewayv1.ObjectName("some-other-gateway"),
			SectionName: helpers.GetPointer[gatewayv1.SectionName]("same-name"),
		},
		{
			Name:        gatewayv1.ObjectName(gwNsName3.Name),
			SectionName: nil,
		},
	}

	gws := map[types.NamespacedName]*Gateway{
		gwNsName1: {
			Source: &gatewayv1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Name:      gwNsName1.Name,
					Namespace: gwNsName1.Namespace,
				},
			},
		},
		gwNsName2: {
			Source: &gatewayv1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Name:      gwNsName2.Name,
					Namespace: gwNsName2.Namespace,
				},
			},
		},
		gwNsName3: {
			Listeners: []*Listener{
				{
					Source: gatewayv1.Listener{
						Name: "http",
					},
				},
				{
					Source: gatewayv1.Listener{
						Name: "https",
					},
				},
			},
			Source: &gatewayv1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Name:      gwNsName3.Name,
					Namespace: gwNsName3.Namespace,
				},
			},
		},
		gwNsName4: {
			Listeners: []*Listener{
				{
					GatewayName: gwNsName4,
					Source: gatewayv1.Listener{
						Name: "http",
					},
				},
				{
					// ListenerSet listeners merged into the Gateway may reuse a Gateway listener name.
					GatewayName:     gwNsName4,
					ListenerSetName: types.NamespacedName{Namespace: routeNamespace, Name: "listenerset-4"},
					Source: gatewayv1.Listener{
						Name: "http",
					},
				},
				{
					GatewayName:     gwNsName4,
					ListenerSetName: types.NamespacedName{Namespace: routeNamespace, Name: "listenerset-4"},
					Source: gatewayv1.Listener{
						Name: "ls-only",
					},
				},
			},
			Source: &gatewayv1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Name:      gwNsName4.Name,
					Namespace: gwNsName4.Namespace,
				},
			},
		},
	}

	expected := []ParentRef{
		{
			Idx:                 0,
			Kind:                kinds.Gateway,
			EffectiveNginxProxy: gws[gwNsName1].EffectiveNginxProxy,
			NamespacedName:      types.NamespacedName{Namespace: "test", Name: "gateway-1"},
			GatewayNsName:       types.NamespacedName{Namespace: "test", Name: "gateway-1"},
			SectionName:         parentRefs[0].SectionName,
		},
		{
			Idx:                 2,
			Kind:                kinds.Gateway,
			EffectiveNginxProxy: gws[gwNsName2].EffectiveNginxProxy,
			NamespacedName:      types.NamespacedName{Namespace: "test", Name: "gateway-2"},
			GatewayNsName:       types.NamespacedName{Namespace: "test", Name: "gateway-2"},
			SectionName:         parentRefs[2].SectionName,
		},
		{
			Idx:                 3,
			Kind:                kinds.Gateway,
			EffectiveNginxProxy: gws[gwNsName1].EffectiveNginxProxy,
			NamespacedName:      types.NamespacedName{Namespace: "test", Name: "gateway-1"},
			GatewayNsName:       types.NamespacedName{Namespace: "test", Name: "gateway-1"},
			SectionName:         parentRefs[3].SectionName,
		},
		{
			Idx:                 4,
			Kind:                kinds.Gateway,
			EffectiveNginxProxy: gws[gwNsName2].EffectiveNginxProxy,
			NamespacedName:      types.NamespacedName{Namespace: "test", Name: "gateway-2"},
			GatewayNsName:       types.NamespacedName{Namespace: "test", Name: "gateway-2"},
			SectionName:         parentRefs[4].SectionName,
		},
		{
			Idx:                 6,
			Kind:                kinds.Gateway,
			EffectiveNginxProxy: gws[gwNsName3].EffectiveNginxProxy,
			NamespacedName:      types.NamespacedName{Namespace: "test", Name: "gateway-3"},
			GatewayNsName:       types.NamespacedName{Namespace: "test", Name: "gateway-3"},
			SectionName:         helpers.GetPointer[gatewayv1.SectionName]("http"),
		},
		{
			Idx:                 6,
			Kind:                kinds.Gateway,
			EffectiveNginxProxy: gws[gwNsName3].EffectiveNginxProxy,
			NamespacedName:      types.NamespacedName{Namespace: "test", Name: "gateway-3"},
			GatewayNsName:       types.NamespacedName{Namespace: "test", Name: "gateway-3"},
			SectionName:         helpers.GetPointer[gatewayv1.SectionName]("https"),
		},
	}

	// ListenerSet setup for test cases
	lsNsName1 := types.NamespacedName{Namespace: routeNamespace, Name: "listenerset-1"}
	lsNsName2 := types.NamespacedName{Namespace: routeNamespace, Name: "listenerset-2"}

	listenerSets := map[types.NamespacedName]*ListenerSet{
		lsNsName1: {
			Source: &gatewayv1.ListenerSet{
				ObjectMeta: metav1.ObjectMeta{
					Name:      lsNsName1.Name,
					Namespace: lsNsName1.Namespace,
				},
				Spec: gatewayv1.ListenerSetSpec{
					ParentRef: gatewayv1.ParentGatewayReference{
						Name: gatewayv1.ObjectName(gwNsName1.Name),
					},
					Listeners: []gatewayv1.ListenerEntry{
						{Name: "ls-http", Port: 8081, Protocol: gatewayv1.HTTPProtocolType},
						{Name: "ls-https", Port: 8444, Protocol: gatewayv1.HTTPSProtocolType},
					},
				},
			},
		},
		lsNsName2: {
			Source: &gatewayv1.ListenerSet{
				ObjectMeta: metav1.ObjectMeta{
					Name:      lsNsName2.Name,
					Namespace: lsNsName2.Namespace,
				},
				Spec: gatewayv1.ListenerSetSpec{
					ParentRef: gatewayv1.ParentGatewayReference{
						Name: gatewayv1.ObjectName(gwNsName2.Name),
					},
					Listeners: []gatewayv1.ListenerEntry{
						{Name: "ls-tcp", Port: 9090, Protocol: gatewayv1.TCPProtocolType},
					},
				},
			},
		},
	}

	tests := []struct {
		expectedError error
		name          string
		parentRefs    []gatewayv1.ParentReference
		expectedRefs  []ParentRef
	}{
		{
			name:          "normal case",
			parentRefs:    parentRefs,
			expectedRefs:  expected,
			expectedError: nil,
		},
		{
			parentRefs: []gatewayv1.ParentReference{
				{
					Name:        gatewayv1.ObjectName(gwNsName1.Name),
					SectionName: helpers.GetPointer[gatewayv1.SectionName]("http"),
				},
				{
					Name:        gatewayv1.ObjectName(gwNsName1.Name),
					SectionName: helpers.GetPointer[gatewayv1.SectionName]("http"),
				},
			},
			name:          "duplicate sectionNames",
			expectedError: errors.New("duplicate section name \"http\" for ParentRef test/gateway-1"),
		},
		{
			parentRefs: []gatewayv1.ParentReference{
				{
					Name:        gatewayv1.ObjectName(gwNsName3.Name),
					SectionName: helpers.GetPointer[gatewayv1.SectionName]("http"),
				},
				{
					Name:        gatewayv1.ObjectName(gwNsName3.Name),
					SectionName: nil,
				},
			},
			name:          "duplicate sectionNames when one parentRef has no sectionName",
			expectedError: errors.New("duplicate section name \"http\" for ParentRef test/gateway-3"),
		},
		{
			name: "Gateway parentRef without sectionName ignores ListenerSet listeners",
			parentRefs: []gatewayv1.ParentReference{
				{
					Name: gatewayv1.ObjectName(gwNsName4.Name),
				},
			},
			expectedRefs: []ParentRef{
				{
					Idx:            0,
					Kind:           kinds.Gateway,
					NamespacedName: gwNsName4,
					GatewayNsName:  gwNsName4,
					SectionName:    helpers.GetPointer[gatewayv1.SectionName]("http"),
				},
			},
			expectedError: nil,
		},
		{
			name: "ListenerSet references",
			parentRefs: []gatewayv1.ParentReference{
				{
					Group:       helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName),
					Kind:        helpers.GetPointer[gatewayv1.Kind](kinds.ListenerSet),
					Name:        gatewayv1.ObjectName(lsNsName1.Name),
					SectionName: helpers.GetPointer[gatewayv1.SectionName]("ls-http"),
				},
				{
					Group:       helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName),
					Kind:        helpers.GetPointer[gatewayv1.Kind](kinds.ListenerSet),
					Name:        gatewayv1.ObjectName(lsNsName2.Name),
					SectionName: helpers.GetPointer[gatewayv1.SectionName]("ls-tcp"),
				},
			},
			expectedRefs: []ParentRef{
				{
					Idx:            0,
					Kind:           kinds.ListenerSet,
					NamespacedName: lsNsName1,
					SectionName:    helpers.GetPointer[gatewayv1.SectionName]("ls-http"),
				},
				{
					Idx:            1,
					Kind:           kinds.ListenerSet,
					NamespacedName: lsNsName2,
					SectionName:    helpers.GetPointer[gatewayv1.SectionName]("ls-tcp"),
				},
			},
			expectedError: nil,
		},
		{
			name: "Mixed Gateway and ListenerSet references",
			parentRefs: []gatewayv1.ParentReference{
				{
					Name:        gatewayv1.ObjectName(gwNsName1.Name),
					SectionName: helpers.GetPointer[gatewayv1.SectionName]("http"),
				},
				{
					Group:       helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName),
					Kind:        helpers.GetPointer[gatewayv1.Kind](kinds.ListenerSet),
					Name:        gatewayv1.ObjectName(lsNsName1.Name),
					SectionName: helpers.GetPointer[gatewayv1.SectionName]("ls-https"),
				},
			},
			expectedRefs: []ParentRef{
				{
					Idx:                 0,
					Kind:                kinds.Gateway,
					EffectiveNginxProxy: gws[gwNsName1].EffectiveNginxProxy,
					NamespacedName:      types.NamespacedName{Namespace: "test", Name: "gateway-1"},
					GatewayNsName:       types.NamespacedName{Namespace: "test", Name: "gateway-1"},
					SectionName:         helpers.GetPointer[gatewayv1.SectionName]("http"),
				},
				{
					Idx:            1,
					Kind:           kinds.ListenerSet,
					NamespacedName: lsNsName1,
					SectionName:    helpers.GetPointer[gatewayv1.SectionName]("ls-https"),
				},
			},
			expectedError: nil,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			result, err := buildSectionNameRefs(test.parentRefs, routeNamespace, gws, listenerSets)
			g.Expect(result).To(Equal(test.expectedRefs))
			if test.expectedError != nil {
				g.Expect(err).To(Equal(test.expectedError))
			} else {
				g.Expect(err).ToNot(HaveOccurred())
			}
		})
	}
}

func TestFindGatewayForParentRef(t *testing.T) {
	t.Parallel()
	gwNsName1 := types.NamespacedName{Namespace: "test-1", Name: "gateway-1"}
	gwNsName2 := types.NamespacedName{Namespace: "test-2", Name: "gateway-2"}

	tests := []struct {
		ref              gatewayv1.ParentReference
		expectedGwNsName types.NamespacedName
		name             string
		expectedFound    bool
	}{
		{
			ref: gatewayv1.ParentReference{
				Namespace: helpers.GetPointer(gatewayv1.Namespace(gwNsName1.Namespace)),
				Name:      gatewayv1.ObjectName(gwNsName1.Name),
			},
			expectedFound:    true,
			expectedGwNsName: gwNsName1,
			name:             "found",
		},
		{
			ref: gatewayv1.ParentReference{
				Group:     helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName),
				Kind:      helpers.GetPointer[gatewayv1.Kind](kinds.Gateway),
				Namespace: helpers.GetPointer(gatewayv1.Namespace(gwNsName1.Namespace)),
				Name:      gatewayv1.ObjectName(gwNsName1.Name),
			},
			expectedFound:    true,
			expectedGwNsName: gwNsName1,
			name:             "found with explicit group and kind",
		},
		{
			ref: gatewayv1.ParentReference{
				Name: gatewayv1.ObjectName(gwNsName2.Name),
			},
			expectedFound:    true,
			expectedGwNsName: gwNsName2,
			name:             "found with implicit namespace",
		},
		{
			ref: gatewayv1.ParentReference{
				Kind: helpers.GetPointer[gatewayv1.Kind]("NotGateway"),
				Name: gatewayv1.ObjectName(gwNsName2.Name),
			},
			expectedFound: false,
			name:          "wrong kind",
		},
		{
			ref: gatewayv1.ParentReference{
				Group: helpers.GetPointer[gatewayv1.Group]("wrong-group"),
				Name:  gatewayv1.ObjectName(gwNsName2.Name),
			},
			expectedFound: false,
			name:          "wrong group",
		},
		{
			ref: gatewayv1.ParentReference{
				Namespace: helpers.GetPointer(gatewayv1.Namespace(gwNsName1.Namespace)),
				Name:      "some-gateway",
			},
			expectedFound: false,
			name:          "not found",
		},
	}

	routeNamespace := "test-2"

	gws := map[types.NamespacedName]*Gateway{
		gwNsName1: {
			Source: &gatewayv1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Name:      gwNsName1.Name,
					Namespace: gwNsName1.Namespace,
				},
			},
		},
		gwNsName2: {
			Source: &gatewayv1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Name:      gwNsName2.Name,
					Namespace: gwNsName2.Namespace,
				},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			gw := findGatewayForParentRef(test.ref, routeNamespace, gws)
			if test.expectedFound {
				g.Expect(gw).ToNot(BeNil())
				g.Expect(client.ObjectKeyFromObject(gw.Source)).To(Equal(test.expectedGwNsName))
			} else {
				g.Expect(gw).To(BeNil())
			}
		})
	}
}

func TestFindListenerSetForParentRef(t *testing.T) {
	t.Parallel()
	lsNsName1 := types.NamespacedName{Namespace: "test-1", Name: "listenerset-1"}
	lsNsName2 := types.NamespacedName{Namespace: "test-2", Name: "listenerset-2"}

	tests := []struct {
		ref              gatewayv1.ParentReference
		expectedLsNsName types.NamespacedName
		name             string
		expectedFound    bool
	}{
		{
			ref: gatewayv1.ParentReference{
				Namespace: helpers.GetPointer(gatewayv1.Namespace(lsNsName1.Namespace)),
				Name:      gatewayv1.ObjectName(lsNsName1.Name),
			},
			expectedFound:    true,
			expectedLsNsName: lsNsName1,
			name:             "found",
		},
		{
			ref: gatewayv1.ParentReference{
				Group:     helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName),
				Kind:      helpers.GetPointer[gatewayv1.Kind](kinds.ListenerSet),
				Namespace: helpers.GetPointer(gatewayv1.Namespace(lsNsName1.Namespace)),
				Name:      gatewayv1.ObjectName(lsNsName1.Name),
			},
			expectedFound:    true,
			expectedLsNsName: lsNsName1,
			name:             "found with explicit group and kind",
		},
		{
			ref: gatewayv1.ParentReference{
				Name: gatewayv1.ObjectName(lsNsName2.Name),
			},
			expectedFound:    true,
			expectedLsNsName: lsNsName2,
			name:             "found with implicit namespace",
		},
		{
			ref: gatewayv1.ParentReference{
				Kind: helpers.GetPointer[gatewayv1.Kind]("NotListenerSet"),
				Name: gatewayv1.ObjectName(lsNsName2.Name),
			},
			expectedFound: false,
			name:          "wrong kind",
		},
		{
			ref: gatewayv1.ParentReference{
				Group: helpers.GetPointer[gatewayv1.Group]("wrong-group"),
				Name:  gatewayv1.ObjectName(lsNsName2.Name),
			},
			expectedFound: false,
			name:          "wrong group",
		},
		{
			ref: gatewayv1.ParentReference{
				Namespace: helpers.GetPointer(gatewayv1.Namespace(lsNsName1.Namespace)),
				Name:      "some-listenerset",
			},
			expectedFound: false,
			name:          "not found",
		},
	}

	routeNamespace := "test-2"

	listenerSets := map[types.NamespacedName]*ListenerSet{
		lsNsName1: {
			Source: &gatewayv1.ListenerSet{
				ObjectMeta: metav1.ObjectMeta{
					Name:      lsNsName1.Name,
					Namespace: lsNsName1.Namespace,
				},
			},
		},
		lsNsName2: {
			Source: &gatewayv1.ListenerSet{
				ObjectMeta: metav1.ObjectMeta{
					Name:      lsNsName2.Name,
					Namespace: lsNsName2.Namespace,
				},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			ls := findListenerSetForParentRef(test.ref, routeNamespace, listenerSets)
			if test.expectedFound {
				g.Expect(ls).ToNot(BeNil())
				g.Expect(client.ObjectKeyFromObject(ls.Source)).To(Equal(test.expectedLsNsName))
			} else {
				g.Expect(ls).To(BeNil())
			}
		})
	}
}

func TestBindRouteToListeners(t *testing.T) {
	// we create a new listener each time because the function under test can modify it
	createListener := func(name string) *Listener {
		return &Listener{
			Name: name,
			GatewayName: types.NamespacedName{
				Namespace: "test",
				Name:      "gateway",
			},
			Source: gatewayv1.Listener{
				Name:     gatewayv1.SectionName(name),
				Hostname: (*gatewayv1.Hostname)(helpers.GetPointer("foo.example.com")),
				Protocol: gatewayv1.HTTPProtocolType,
			},
			Valid:      true,
			Attachable: true,
			Routes:     map[RouteKey]*L7Route{},
			SupportedKinds: []gatewayv1.RouteGroupKind{
				{Kind: gatewayv1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName)},
				{Kind: gatewayv1.Kind(kinds.GRPCRoute), Group: helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName)},
			},
		}
	}
	createModifiedListener := func(name string, m func(*Listener)) *Listener {
		l := createListener(name)
		m(l)
		return l
	}

	gw := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "test",
			Name:      "gateway",
		},
	}
	gwDiffNamespace := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "diff-namespace",
			Name:      "gateway",
		},
	}

	createHTTPRouteWithSectionNameAndPort := func(
		sectionName *gatewayv1.SectionName,
		port *gatewayv1.PortNumber,
	) *gatewayv1.HTTPRoute {
		return &gatewayv1.HTTPRoute{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "test",
				Name:      "hr",
			},
			TypeMeta: metav1.TypeMeta{
				Kind: "HTTPRoute",
			},
			Spec: gatewayv1.HTTPRouteSpec{
				CommonRouteSpec: gatewayv1.CommonRouteSpec{
					ParentRefs: []gatewayv1.ParentReference{
						{
							Name:        gatewayv1.ObjectName(gw.Name),
							SectionName: sectionName,
							Port:        port,
						},
					},
				},
				Hostnames: []gatewayv1.Hostname{
					"foo.example.com",
				},
			},
		}
	}

	hr := createHTTPRouteWithSectionNameAndPort(helpers.GetPointer[gatewayv1.SectionName]("listener-80-1"), nil)
	hrWithNilSectionName := createHTTPRouteWithSectionNameAndPort(nil, nil)
	hrWithEmptySectionName := createHTTPRouteWithSectionNameAndPort(helpers.GetPointer[gatewayv1.SectionName](""), nil)
	hrWithPort := createHTTPRouteWithSectionNameAndPort(
		helpers.GetPointer[gatewayv1.SectionName]("listener-80-1"),
		helpers.GetPointer[gatewayv1.PortNumber](80),
	)
	hrWithNonExistingListener := createHTTPRouteWithSectionNameAndPort(
		helpers.GetPointer[gatewayv1.SectionName]("listener-80-2"),
		nil,
	)

	var normalHTTPRoute *L7Route
	createNormalHTTPRoute := func(gateway *gatewayv1.Gateway) *L7Route {
		normalHTTPRoute = &L7Route{
			RouteType: RouteTypeHTTP,
			Source:    hr,
			Spec: L7RouteSpec{
				Hostnames: hr.Spec.Hostnames,
			},
			Valid:      true,
			Attachable: true,
			ParentRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gateway),
					Idx:            0,
					SectionName:    hr.Spec.ParentRefs[0].SectionName,
				},
			},
		}
		return normalHTTPRoute
	}

	getLastNormalHTTPRoute := func() *L7Route {
		return normalHTTPRoute
	}

	invalidAttachableRoute1 := &L7Route{
		RouteType:  RouteTypeHTTP,
		Source:     hr,
		Valid:      false,
		Attachable: true,
		ParentRefs: []ParentRef{
			{
				NamespacedName: client.ObjectKeyFromObject(gw),
				Idx:            0,
				SectionName:    hr.Spec.ParentRefs[0].SectionName,
			},
		},
	}
	routeWithMissingSectionName := &L7Route{
		RouteType:  RouteTypeHTTP,
		Source:     hrWithNilSectionName,
		Valid:      true,
		Attachable: true,
		ParentRefs: []ParentRef{
			{
				NamespacedName: client.ObjectKeyFromObject(gw),
				Idx:            0,
				SectionName:    hrWithNilSectionName.Spec.ParentRefs[0].SectionName,
			},
		},
	}
	routeWithEmptySectionName := &L7Route{
		RouteType:  RouteTypeHTTP,
		Source:     hrWithEmptySectionName,
		Valid:      true,
		Attachable: true,
		ParentRefs: []ParentRef{
			{
				NamespacedName: client.ObjectKeyFromObject(gw),
				Idx:            0,
				SectionName:    hrWithEmptySectionName.Spec.ParentRefs[0].SectionName,
			},
		},
	}
	routeWithNonExistingListener := &L7Route{
		RouteType:  RouteTypeHTTP,
		Source:     hrWithNonExistingListener,
		Valid:      true,
		Attachable: true,
		ParentRefs: []ParentRef{
			{
				NamespacedName: client.ObjectKeyFromObject(gw),
				Idx:            0,
				SectionName:    hrWithNonExistingListener.Spec.ParentRefs[0].SectionName,
			},
		},
	}
	routeWithPort := &L7Route{
		RouteType:  RouteTypeHTTP,
		Source:     hrWithPort,
		Valid:      true,
		Attachable: true,
		ParentRefs: []ParentRef{
			{
				NamespacedName: client.ObjectKeyFromObject(gw),
				Idx:            0,
				SectionName:    hrWithPort.Spec.ParentRefs[0].SectionName,
				Port:           hrWithPort.Spec.ParentRefs[0].Port,
			},
		},
	}
	invalidRoute := &L7Route{
		RouteType: RouteTypeHTTP,
		Valid:     false,
		Source:    hr,
		ParentRefs: []ParentRef{
			{
				NamespacedName: client.ObjectKeyFromObject(gw),
				Idx:            0,
				SectionName:    hr.Spec.ParentRefs[0].SectionName,
			},
		},
	}

	invalidNotAttachableListener := createModifiedListener("listener-80-1", func(l *Listener) {
		l.Valid = false
		l.Attachable = false
	})
	nonMatchingHostnameListener := createModifiedListener("listener-80-1", func(l *Listener) {
		l.Source.Hostname = helpers.GetPointer[gatewayv1.Hostname]("bar.example.com")
	})

	routeWithInvalidBackendRefs := createNormalHTTPRoute(gw)
	routeWithInvalidBackendRefs.Spec.Rules = []RouteRule{
		{
			BackendRefs: []BackendRef{
				{
					InvalidForGateways: map[types.NamespacedName]conditions.Condition{
						client.ObjectKeyFromObject(gw): {Message: "invalid backend"},
					},
				},
			},
		},
	}

	createGRPCRouteWithSectionNameAndPort := func(
		sectionName *gatewayv1.SectionName,
		port *gatewayv1.PortNumber,
	) *gatewayv1.GRPCRoute {
		return &gatewayv1.GRPCRoute{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "test",
				Name:      "hr",
			},
			TypeMeta: metav1.TypeMeta{
				Kind: "GRPCRoute",
			},
			Spec: gatewayv1.GRPCRouteSpec{
				CommonRouteSpec: gatewayv1.CommonRouteSpec{
					ParentRefs: []gatewayv1.ParentReference{
						{
							Name:        gatewayv1.ObjectName(gw.Name),
							SectionName: sectionName,
							Port:        port,
						},
					},
				},
				Hostnames: []gatewayv1.Hostname{
					"foo.example.com",
				},
			},
		}
	}

	gr := createGRPCRouteWithSectionNameAndPort(helpers.GetPointer[gatewayv1.SectionName]("listener-80-1"), nil)

	var normalGRPCRoute *L7Route
	createNormalGRPCRoute := func(gateway *gatewayv1.Gateway) *L7Route {
		normalGRPCRoute = &L7Route{
			RouteType: RouteTypeGRPC,
			Source:    gr,
			Spec: L7RouteSpec{
				Hostnames: gr.Spec.Hostnames,
			},
			Valid:      true,
			Attachable: true,
			ParentRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gateway),
					Idx:            0,
					SectionName:    gr.Spec.ParentRefs[0].SectionName,
				},
			},
		}
		return normalGRPCRoute
	}

	getLastNormalGRPCRoute := func() *L7Route {
		return normalGRPCRoute
	}

	tests := []struct {
		route                    *L7Route
		gateway                  *Gateway
		listenerSets             map[types.NamespacedName]*ListenerSet
		name                     string
		expectedGatewayListeners []*Listener
		expectedSectionNameRefs  []ParentRef
		expectedConditions       []conditions.Condition
	}{
		{
			route: createNormalHTTPRoute(gw),
			gateway: &Gateway{
				Source: gw,
				Valid:  true,
				Listeners: []*Listener{
					createListener("listener-80-1"),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Idx:            0,
					SectionName:    hr.Spec.ParentRefs[0].SectionName,
					Attachment: &ParentRefAttachmentStatus{
						Attached: true,
						Listeners: []ListenerAttachmentStatus{{
							Key: CreateParentRefListenerKey(
								client.ObjectKeyFromObject(gw),
								"listener-80-1",
							),
							AcceptedHostnames: []string{"foo.example.com"},
							Port:              0,
						}},
					},
				},
			},
			expectedGatewayListeners: []*Listener{
				createModifiedListener("listener-80-1", func(l *Listener) {
					l.Routes = map[RouteKey]*L7Route{
						CreateRouteKey(hr): getLastNormalHTTPRoute(),
					}
				}),
			},
			name: "normal case",
		},
		{
			route: routeWithMissingSectionName,
			gateway: &Gateway{
				Source: gw,
				Valid:  true,
				Listeners: []*Listener{
					createListener("listener-80-1"),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Idx:            0,
					SectionName:    hrWithNilSectionName.Spec.ParentRefs[0].SectionName,
					Attachment: &ParentRefAttachmentStatus{
						Attached:         false,
						FailedConditions: []conditions.Condition{conditions.NewRouteNoMatchingParent()},
						Listeners:        []ListenerAttachmentStatus{},
					},
				},
			},
			expectedGatewayListeners: []*Listener{
				createListener("listener-80-1"),
			},
			name: "section name is nil, expansion does not happen at this layer",
		},
		{
			route: routeWithEmptySectionName,
			gateway: &Gateway{
				Source: gw,
				Valid:  true,
				Listeners: []*Listener{
					createListener("listener-80"),
					createListener("listener-8080"),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Idx:            0,
					SectionName:    hrWithEmptySectionName.Spec.ParentRefs[0].SectionName,
					Attachment: &ParentRefAttachmentStatus{
						Attached:         false,
						FailedConditions: []conditions.Condition{conditions.NewRouteNoMatchingParent()},
						Listeners:        []ListenerAttachmentStatus{},
					},
				},
			},
			expectedGatewayListeners: []*Listener{
				createListener("listener-80"),
				createListener("listener-8080"),
			},
			name: "section name is empty; expansion does not happen at this layer",
		},
		{
			route: routeWithEmptySectionName,
			gateway: &Gateway{
				Source: gw,
				Valid:  true,
				Listeners: []*Listener{
					invalidNotAttachableListener,
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Idx:            0,
					SectionName:    hrWithEmptySectionName.Spec.ParentRefs[0].SectionName,
					Attachment: &ParentRefAttachmentStatus{
						Attached:         false,
						FailedConditions: []conditions.Condition{conditions.NewRouteNoMatchingParent()},
						Listeners:        []ListenerAttachmentStatus{},
					},
				},
			},
			expectedGatewayListeners: []*Listener{
				invalidNotAttachableListener,
			},
			name: "empty section name with no valid attachable listeners; expansion does not happen at this layer",
		},
		{
			route: routeWithPort,
			gateway: &Gateway{
				Source: gw,
				Valid:  true,
				Listeners: []*Listener{
					createModifiedListener("listener-80-1", func(l *Listener) {
						l.Source.Port = 80
					}),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Idx:            0,
					SectionName:    hrWithPort.Spec.ParentRefs[0].SectionName,
					Attachment: &ParentRefAttachmentStatus{
						Attached:         true,
						FailedConditions: nil,
						Listeners: []ListenerAttachmentStatus{{
							Key:               "test/gateway/listener-80-1",
							AcceptedHostnames: []string{"foo.example.com"},
							Port:              80,
						}},
					},
					Port: hrWithPort.Spec.ParentRefs[0].Port,
				},
			},
			expectedGatewayListeners: []*Listener{
				func() *Listener {
					l := createModifiedListener("listener-80-1", func(l *Listener) {
						l.Source.Port = 80
					})
					l.Routes[CreateRouteKey(hrWithPort)] = routeWithPort
					return l
				}(),
			},
			name: "port is configured",
		},
		{
			route: routeWithNonExistingListener,
			gateway: &Gateway{
				Source: gw,
				Valid:  true,
				Listeners: []*Listener{
					createListener("listener-80-1"),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Idx:            0,
					SectionName:    hrWithNonExistingListener.Spec.ParentRefs[0].SectionName,
					Attachment: &ParentRefAttachmentStatus{
						Attached:         false,
						FailedConditions: []conditions.Condition{conditions.NewRouteNoMatchingParent()},
						Listeners:        []ListenerAttachmentStatus{},
					},
				},
			},
			expectedGatewayListeners: []*Listener{
				createListener("listener-80-1"),
			},
			name: "listener doesn't exist",
		},
		{
			route: createNormalHTTPRoute(gw),
			gateway: &Gateway{
				Source: gw,
				Valid:  true,
				Listeners: []*Listener{
					invalidNotAttachableListener,
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Idx:            0,
					SectionName:    hr.Spec.ParentRefs[0].SectionName,
					Attachment: &ParentRefAttachmentStatus{
						Attached:         false,
						FailedConditions: []conditions.Condition{conditions.NewRouteInvalidListener()},
						Listeners:        []ListenerAttachmentStatus{},
					},
				},
			},
			expectedGatewayListeners: []*Listener{
				invalidNotAttachableListener,
			},
			name: "listener isn't valid and attachable",
		},
		{
			route: createNormalHTTPRoute(gw),
			gateway: &Gateway{
				Source: gw,
				Valid:  true,
				Listeners: []*Listener{
					nonMatchingHostnameListener,
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Idx:            0,
					SectionName:    hr.Spec.ParentRefs[0].SectionName,
					Attachment: &ParentRefAttachmentStatus{
						Attached:         false,
						FailedConditions: []conditions.Condition{conditions.NewRouteNoMatchingListenerHostname()},
						Listeners:        []ListenerAttachmentStatus{},
					},
				},
			},
			expectedGatewayListeners: []*Listener{
				nonMatchingHostnameListener,
			},
			name: "no matching listener hostname",
		},
		{
			route: invalidRoute,
			gateway: &Gateway{
				Source: gw,
				Valid:  true,
				Listeners: []*Listener{
					createListener("listener-80-1"),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Idx:            0,
					Attachment:     nil,
					SectionName:    hr.Spec.ParentRefs[0].SectionName,
				},
			},
			expectedGatewayListeners: []*Listener{
				createListener("listener-80-1"),
			},
			name: "route isn't valid",
		},
		{
			route: createNormalHTTPRoute(gw),
			gateway: &Gateway{
				Source: gw,
				Valid:  false,
				Listeners: []*Listener{
					createListener("listener-80-1"),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Idx:            0,
					SectionName:    hr.Spec.ParentRefs[0].SectionName,
					Attachment: &ParentRefAttachmentStatus{
						Attached:         false,
						FailedConditions: []conditions.Condition{conditions.NewRouteInvalidGateway()},
						Listeners:        []ListenerAttachmentStatus{},
					},
				},
			},
			expectedGatewayListeners: []*Listener{
				createListener("listener-80-1"),
			},
			name: "invalid gateway",
		},
		{
			route: createNormalHTTPRoute(gw),
			gateway: &Gateway{
				Source: gw,
				Valid:  true,
				Listeners: []*Listener{
					createModifiedListener("listener-80-1", func(l *Listener) {
						l.Valid = false
					}),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Idx:            0,
					SectionName:    hr.Spec.ParentRefs[0].SectionName,
					Attachment: &ParentRefAttachmentStatus{
						Attached: true,
						Listeners: []ListenerAttachmentStatus{{
							Key: CreateParentRefListenerKey(
								client.ObjectKeyFromObject(gw),
								"listener-80-1",
							),
							AcceptedHostnames: []string{"foo.example.com"},
							Port:              0,
						}},
					},
				},
			},
			expectedGatewayListeners: []*Listener{
				createModifiedListener("listener-80-1", func(l *Listener) {
					l.Valid = false
					l.Routes = map[RouteKey]*L7Route{
						CreateRouteKey(hr): getLastNormalHTTPRoute(),
					}
				}),
			},
			expectedConditions: []conditions.Condition{conditions.NewRouteInvalidListener()},
			name:               "invalid attachable listener",
		},
		{
			route: invalidAttachableRoute1,
			gateway: &Gateway{
				Source: gw,
				Valid:  true,
				Listeners: []*Listener{
					createListener("listener-80-1"),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Idx:            0,
					SectionName:    hr.Spec.ParentRefs[0].SectionName,
					Attachment: &ParentRefAttachmentStatus{
						Attached: true,
						Listeners: []ListenerAttachmentStatus{{
							Key: CreateParentRefListenerKey(
								client.ObjectKeyFromObject(gw),
								"listener-80-1",
							),
							AcceptedHostnames: []string{"foo.example.com"},
							Port:              0,
						}},
					},
				},
			},
			expectedGatewayListeners: []*Listener{
				createModifiedListener("listener-80-1", func(l *Listener) {
					l.Routes = map[RouteKey]*L7Route{
						CreateRouteKey(hr): invalidAttachableRoute1,
					}
				}),
			},
			name: "invalid attachable route",
		},
		{
			route: invalidAttachableRoute1,
			gateway: &Gateway{
				Source: gw,
				Valid:  true,
				Listeners: []*Listener{
					createModifiedListener("listener-80-1", func(l *Listener) {
						l.Valid = false
					}),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Idx:            0,
					SectionName:    hr.Spec.ParentRefs[0].SectionName,
					Attachment: &ParentRefAttachmentStatus{
						Attached: true,
						Listeners: []ListenerAttachmentStatus{{
							Key: CreateParentRefListenerKey(
								client.ObjectKeyFromObject(gw),
								"listener-80-1",
							),
							AcceptedHostnames: []string{"foo.example.com"},
							Port:              0,
						}},
					},
				},
			},
			expectedGatewayListeners: []*Listener{
				createModifiedListener("listener-80-1", func(l *Listener) {
					l.Valid = false
					l.Routes = map[RouteKey]*L7Route{
						CreateRouteKey(hr): invalidAttachableRoute1,
					}
				}),
			},
			expectedConditions: []conditions.Condition{conditions.NewRouteInvalidListener()},
			name:               "invalid attachable listener with invalid attachable route",
		},
		{
			route: createNormalHTTPRoute(gw),
			gateway: &Gateway{
				Source: gw,
				Valid:  true,
				Listeners: []*Listener{
					createModifiedListener("listener-80-1", func(l *Listener) {
						l.Source.AllowedRoutes = &gatewayv1.AllowedRoutes{
							Namespaces: &gatewayv1.RouteNamespaces{
								From: helpers.GetPointer(gatewayv1.NamespacesFromSelector),
							},
						}
						allowedLabels := map[string]string{"app": "not-allowed"}
						l.AllowedRouteLabelSelector = labels.SelectorFromSet(allowedLabels)
					}),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Idx:            0,
					SectionName:    hr.Spec.ParentRefs[0].SectionName,
					Attachment: &ParentRefAttachmentStatus{
						Attached:         false,
						FailedConditions: []conditions.Condition{conditions.NewRouteNotAllowedByListeners()},
						Listeners:        []ListenerAttachmentStatus{},
					},
				},
			},
			expectedGatewayListeners: []*Listener{
				createModifiedListener("listener-80-1", func(l *Listener) {
					l.Source.AllowedRoutes = &gatewayv1.AllowedRoutes{
						Namespaces: &gatewayv1.RouteNamespaces{
							From: helpers.GetPointer(gatewayv1.NamespacesFromSelector),
						},
					}
					allowedLabels := map[string]string{"app": "not-allowed"}
					l.AllowedRouteLabelSelector = labels.SelectorFromSet(allowedLabels)
				}),
			},
			name: "route not allowed via labels",
		},
		{
			route: createNormalHTTPRoute(gw),
			gateway: &Gateway{
				Source: gw,
				Valid:  true,
				Listeners: []*Listener{
					createModifiedListener("listener-80-1", func(l *Listener) {
						l.Source.AllowedRoutes = &gatewayv1.AllowedRoutes{
							Namespaces: &gatewayv1.RouteNamespaces{
								From: helpers.GetPointer(gatewayv1.NamespacesFromSelector),
							},
						}
						allowedLabels := map[string]string{"app": "allowed"}
						l.AllowedRouteLabelSelector = labels.SelectorFromSet(allowedLabels)
					}),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Idx:            0,
					SectionName:    hr.Spec.ParentRefs[0].SectionName,
					Attachment: &ParentRefAttachmentStatus{
						Attached: true,
						Listeners: []ListenerAttachmentStatus{{
							Key: CreateParentRefListenerKey(
								client.ObjectKeyFromObject(gw),
								"listener-80-1",
							),
							AcceptedHostnames: []string{"foo.example.com"},
							Port:              0,
						}},
					},
				},
			},
			expectedGatewayListeners: []*Listener{
				createModifiedListener("listener-80-1", func(l *Listener) {
					allowedLabels := map[string]string{"app": "allowed"}
					l.AllowedRouteLabelSelector = labels.SelectorFromSet(allowedLabels)
					l.Source.AllowedRoutes = &gatewayv1.AllowedRoutes{
						Namespaces: &gatewayv1.RouteNamespaces{
							From: helpers.GetPointer(gatewayv1.NamespacesFromSelector),
						},
					}
					l.Routes = map[RouteKey]*L7Route{
						CreateRouteKey(hr): getLastNormalHTTPRoute(),
					}
				}),
			},
			name: "route allowed via labels",
		},
		{
			route: createNormalHTTPRoute(gwDiffNamespace),
			gateway: &Gateway{
				Source: gwDiffNamespace,
				Valid:  true,
				Listeners: []*Listener{
					createModifiedListener("listener-80-1", func(l *Listener) {
						l.Source.AllowedRoutes = &gatewayv1.AllowedRoutes{
							Namespaces: &gatewayv1.RouteNamespaces{
								From: helpers.GetPointer(gatewayv1.NamespacesFromSame),
							},
						}
					}),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gwDiffNamespace),
					Idx:            0,
					SectionName:    hr.Spec.ParentRefs[0].SectionName,
					Attachment: &ParentRefAttachmentStatus{
						Attached:         false,
						FailedConditions: []conditions.Condition{conditions.NewRouteNotAllowedByListeners()},
						Listeners:        []ListenerAttachmentStatus{},
					},
				},
			},
			expectedGatewayListeners: []*Listener{
				createModifiedListener("listener-80-1", func(l *Listener) {
					l.Source.AllowedRoutes = &gatewayv1.AllowedRoutes{
						Namespaces: &gatewayv1.RouteNamespaces{
							From: helpers.GetPointer(gatewayv1.NamespacesFromSame),
						},
					}
				}),
			},
			name: "route not allowed via same namespace",
		},
		{
			route: createNormalHTTPRoute(gw),
			gateway: &Gateway{
				Source: gw,
				Valid:  true,
				Listeners: []*Listener{
					createModifiedListener("listener-80-1", func(l *Listener) {
						l.Source.AllowedRoutes = &gatewayv1.AllowedRoutes{
							Namespaces: &gatewayv1.RouteNamespaces{
								From: helpers.GetPointer(gatewayv1.NamespacesFromSame),
							},
						}
					}),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Idx:            0,
					SectionName:    hr.Spec.ParentRefs[0].SectionName,
					Attachment: &ParentRefAttachmentStatus{
						Attached: true,
						Listeners: []ListenerAttachmentStatus{{
							Key: CreateParentRefListenerKey(
								client.ObjectKeyFromObject(gw),
								"listener-80-1",
							),
							AcceptedHostnames: []string{"foo.example.com"},
							Port:              0,
						}},
					},
				},
			},
			expectedGatewayListeners: []*Listener{
				createModifiedListener("listener-80-1", func(l *Listener) {
					l.Source.AllowedRoutes = &gatewayv1.AllowedRoutes{
						Namespaces: &gatewayv1.RouteNamespaces{
							From: helpers.GetPointer(gatewayv1.NamespacesFromSame),
						},
					}
					l.Routes = map[RouteKey]*L7Route{
						CreateRouteKey(hr): getLastNormalHTTPRoute(),
					}
				}),
			},
			name: "route allowed via same namespace",
		},
		{
			route: createNormalHTTPRoute(gwDiffNamespace),
			gateway: &Gateway{
				Source: gwDiffNamespace,
				Valid:  true,
				Listeners: []*Listener{
					createModifiedListener("listener-80-1", func(l *Listener) {
						l.Source.AllowedRoutes = &gatewayv1.AllowedRoutes{
							Namespaces: &gatewayv1.RouteNamespaces{
								From: helpers.GetPointer(gatewayv1.NamespacesFromAll),
							},
						}
					}),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gwDiffNamespace),
					Idx:            0,
					SectionName:    hr.Spec.ParentRefs[0].SectionName,
					Attachment: &ParentRefAttachmentStatus{
						Attached: true,
						Listeners: []ListenerAttachmentStatus{{
							Key: CreateParentRefListenerKey(
								client.ObjectKeyFromObject(gw),
								"listener-80-1",
							),
							AcceptedHostnames: []string{"foo.example.com"},
							Port:              0,
						}},
					},
				},
			},
			expectedGatewayListeners: []*Listener{
				createModifiedListener("listener-80-1", func(l *Listener) {
					l.Source.AllowedRoutes = &gatewayv1.AllowedRoutes{
						Namespaces: &gatewayv1.RouteNamespaces{
							From: helpers.GetPointer(gatewayv1.NamespacesFromAll),
						},
					}
					l.Routes = map[RouteKey]*L7Route{
						CreateRouteKey(hr): getLastNormalHTTPRoute(),
					}
				}),
			},
			name: "route allowed via all namespaces",
		},
		{
			route: createNormalGRPCRoute(gw),
			gateway: &Gateway{
				Source: gw,
				Valid:  true,
				Listeners: []*Listener{
					createModifiedListener("listener-80-1", func(l *Listener) {
						l.SupportedKinds = []gatewayv1.RouteGroupKind{
							{Kind: gatewayv1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName)},
						}
						l.Routes = map[RouteKey]*L7Route{
							CreateRouteKey(gr): getLastNormalGRPCRoute(),
						}
					}),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Idx:            0,
					SectionName:    gr.Spec.ParentRefs[0].SectionName,
					Attachment: &ParentRefAttachmentStatus{
						Attached:         false,
						FailedConditions: []conditions.Condition{conditions.NewRouteNotAllowedByListeners()},
						Listeners:        []ListenerAttachmentStatus{},
					},
				},
			},
			expectedGatewayListeners: []*Listener{
				createModifiedListener("listener-80-1", func(l *Listener) {
					l.SupportedKinds = []gatewayv1.RouteGroupKind{
						{Kind: gatewayv1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName)},
					}
					l.Routes = map[RouteKey]*L7Route{
						CreateRouteKey(gr): getLastNormalGRPCRoute(),
					}
				}),
			},
			name: "grpc route not allowed when listener kind is HTTPRoute",
		},
		{
			route: createNormalGRPCRoute(gw),
			gateway: &Gateway{
				Source: gw,
				Valid:  true,
				Listeners: []*Listener{
					createModifiedListener("listener-80-1", func(l *Listener) {
						l.SupportedKinds = []gatewayv1.RouteGroupKind{
							{Kind: gatewayv1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName)},
						}
						l.Routes = map[RouteKey]*L7Route{
							CreateRouteKey(gr): getLastNormalGRPCRoute(),
						}
					}),
				},
				EffectiveNginxProxy: &EffectiveNginxProxy{
					DisableHTTP2: helpers.GetPointer(true),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Idx:            0,
					SectionName:    gr.Spec.ParentRefs[0].SectionName,
					Attachment: &ParentRefAttachmentStatus{
						Attached: false,
						FailedConditions: []conditions.Condition{
							conditions.NewRouteUnsupportedConfiguration(
								`HTTP2 is disabled - cannot configure GRPCRoutes`,
							),
						},
						Listeners: []ListenerAttachmentStatus{},
					},
				},
			},
			expectedGatewayListeners: []*Listener{
				createModifiedListener("listener-80-1", func(l *Listener) {
					l.SupportedKinds = []gatewayv1.RouteGroupKind{
						{Kind: gatewayv1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName)},
					}
					l.Routes = map[RouteKey]*L7Route{
						CreateRouteKey(gr): getLastNormalGRPCRoute(),
					}
				}),
			},
			name: "grpc route not allowed when HTTP2 is disabled",
		},
		{
			route: createNormalHTTPRoute(gw),
			gateway: &Gateway{
				Source: gw,
				Valid:  true,
				Listeners: []*Listener{
					createModifiedListener("listener-80-1", func(l *Listener) {
						l.Source.AllowedRoutes = &gatewayv1.AllowedRoutes{
							Kinds: []gatewayv1.RouteGroupKind{
								{Kind: "HTTPRoute"},
							},
						}
						l.Routes = map[RouteKey]*L7Route{
							CreateRouteKey(hr): getLastNormalHTTPRoute(),
						}
					}),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Idx:            0,
					SectionName:    hr.Spec.ParentRefs[0].SectionName,
					Attachment: &ParentRefAttachmentStatus{
						Attached: true,
						Listeners: []ListenerAttachmentStatus{{
							Key: CreateParentRefListenerKey(
								client.ObjectKeyFromObject(gw),
								"listener-80-1",
							),
							AcceptedHostnames: []string{"foo.example.com"},
							Port:              0,
						}},
					},
				},
			},
			expectedGatewayListeners: []*Listener{
				createModifiedListener("listener-80-1", func(l *Listener) {
					l.Source.AllowedRoutes = &gatewayv1.AllowedRoutes{
						Kinds: []gatewayv1.RouteGroupKind{
							{Kind: "HTTPRoute"},
						},
					}
					l.Routes = map[RouteKey]*L7Route{
						CreateRouteKey(hr): getLastNormalHTTPRoute(),
					}
				}),
			},
			name: "http route allowed when listener kind is HTTPRoute",
		},
		{
			route: routeWithInvalidBackendRefs,
			gateway: &Gateway{
				Source: gw,
				Valid:  true,
				Listeners: []*Listener{
					createListener("listener-80-1"),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Idx:            0,
					SectionName:    hr.Spec.ParentRefs[0].SectionName,
					Attachment: &ParentRefAttachmentStatus{
						Attached: true,
						FailedConditions: []conditions.Condition{
							{Message: "invalid backend"},
						},
						Listeners: []ListenerAttachmentStatus{{
							Key: CreateParentRefListenerKey(
								client.ObjectKeyFromObject(gw),
								"listener-80-1",
							),
							AcceptedHostnames: []string{"foo.example.com"},
							Port:              0,
						}},
					},
				},
			},
			expectedGatewayListeners: []*Listener{
				createModifiedListener("listener-80-1", func(l *Listener) {
					l.Routes = map[RouteKey]*L7Route{
						CreateRouteKey(hr): routeWithInvalidBackendRefs,
					}
				}),
			},
			name: "route still allowed if backendRef failure conditions exist",
		},
		{
			route: &L7Route{
				RouteType: RouteTypeHTTP,
				Source: &gatewayv1.HTTPRoute{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "test",
						Name:      "hr-listenerset",
					},
					TypeMeta: metav1.TypeMeta{
						Kind: "HTTPRoute",
					},
					Spec: gatewayv1.HTTPRouteSpec{
						CommonRouteSpec: gatewayv1.CommonRouteSpec{
							ParentRefs: []gatewayv1.ParentReference{
								{
									Group:       helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName),
									Kind:        helpers.GetPointer[gatewayv1.Kind](kinds.ListenerSet),
									Name:        gatewayv1.ObjectName("test-listenerset"),
									SectionName: helpers.GetPointer[gatewayv1.SectionName]("ls-http"),
								},
							},
						},
						Hostnames: []gatewayv1.Hostname{
							"foo.example.com",
						},
					},
				},
				Spec: L7RouteSpec{
					Hostnames: []gatewayv1.Hostname{"foo.example.com"},
				},
				Valid:      true,
				Attachable: true,
				ParentRefs: []ParentRef{
					{
						Idx:            0,
						Kind:           kinds.ListenerSet,
						NamespacedName: types.NamespacedName{Namespace: "test", Name: "test-listenerset"},
						SectionName:    helpers.GetPointer[gatewayv1.SectionName]("ls-http"),
					},
				},
			},
			gateway: &Gateway{
				Source: gw,
				Valid:  true,
				Listeners: []*Listener{
					createListener("listener-80-1"),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					Idx:            0,
					Kind:           kinds.ListenerSet,
					NamespacedName: types.NamespacedName{Namespace: "test", Name: "test-listenerset"},
					SectionName:    helpers.GetPointer[gatewayv1.SectionName]("ls-http"),
					Attachment: &ParentRefAttachmentStatus{
						Attached: true,
						Listeners: []ListenerAttachmentStatus{{
							Key: CreateParentRefListenerKey(
								types.NamespacedName{Namespace: "test", Name: "test-listenerset"},
								"ls-http",
							),
							AcceptedHostnames: []string{"foo.example.com"},
							Port:              8080,
						}},
					},
				},
			},
			expectedGatewayListeners: []*Listener{
				createListener("listener-80-1"),
			},
			name: "route binds to ListenerSet listener",
			listenerSets: map[types.NamespacedName]*ListenerSet{
				{Namespace: "test", Name: "test-listenerset"}: {
					Source: &gatewayv1.ListenerSet{
						ObjectMeta: metav1.ObjectMeta{
							Namespace: "test",
							Name:      "test-listenerset",
						},
						Spec: gatewayv1.ListenerSetSpec{
							ParentRef: gatewayv1.ParentGatewayReference{
								Name: gatewayv1.ObjectName(gw.Name),
							},
							Listeners: []gatewayv1.ListenerEntry{
								{
									Name:     "ls-http",
									Port:     8080,
									Protocol: gatewayv1.HTTPProtocolType,
									Hostname: helpers.GetPointer[gatewayv1.Hostname]("foo.example.com"),
								},
							},
						},
					},
					Valid: true,
					Listeners: []*Listener{
						createModifiedListener("ls-http", func(l *Listener) {
							l.Name = "ls-http"
							l.Source.Name = "ls-http"
							l.Source.Port = 8080
							l.ListenerSetName = types.NamespacedName{Namespace: "test", Name: "test-listenerset"}
						}),
					},
					Gateway: gw,
				},
			},
		},
		{
			route: &L7Route{
				RouteType: RouteTypeHTTP,
				Source: &gatewayv1.HTTPRoute{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "test",
						Name:      "hr-invalid-listenerset",
					},
					TypeMeta: metav1.TypeMeta{
						Kind: "HTTPRoute",
					},
					Spec: gatewayv1.HTTPRouteSpec{
						CommonRouteSpec: gatewayv1.CommonRouteSpec{
							ParentRefs: []gatewayv1.ParentReference{
								{
									Group:       helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName),
									Kind:        helpers.GetPointer[gatewayv1.Kind](kinds.ListenerSet),
									Name:        gatewayv1.ObjectName("invalid-listenerset"),
									SectionName: helpers.GetPointer[gatewayv1.SectionName]("ls-http"),
								},
							},
						},
						Hostnames: []gatewayv1.Hostname{
							"foo.example.com",
						},
					},
				},
				Spec: L7RouteSpec{
					Hostnames: []gatewayv1.Hostname{"foo.example.com"},
				},
				Valid:      true,
				Attachable: true,
				ParentRefs: []ParentRef{
					{
						Idx:            0,
						Kind:           kinds.ListenerSet,
						NamespacedName: types.NamespacedName{Namespace: "test", Name: "invalid-listenerset"},
						SectionName:    helpers.GetPointer[gatewayv1.SectionName]("ls-http"),
					},
				},
			},
			gateway: &Gateway{
				Source: gw,
				Valid:  true,
				Listeners: []*Listener{
					createListener("listener-80-1"),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					Idx:            0,
					Kind:           kinds.ListenerSet,
					NamespacedName: types.NamespacedName{Namespace: "test", Name: "invalid-listenerset"},
					SectionName:    helpers.GetPointer[gatewayv1.SectionName]("ls-http"),
					Attachment: &ParentRefAttachmentStatus{
						Attached:         false,
						FailedConditions: []conditions.Condition{conditions.NewRouteInvalidListenerSet()},
						Listeners:        []ListenerAttachmentStatus{},
					},
				},
			},
			expectedGatewayListeners: []*Listener{
				createListener("listener-80-1"),
			},
			name: "route references invalid ListenerSet",
			listenerSets: map[types.NamespacedName]*ListenerSet{
				{Namespace: "test", Name: "invalid-listenerset"}: {
					Source: &gatewayv1.ListenerSet{
						ObjectMeta: metav1.ObjectMeta{
							Namespace: "test",
							Name:      "invalid-listenerset",
						},
						Spec: gatewayv1.ListenerSetSpec{
							ParentRef: gatewayv1.ParentGatewayReference{
								Name: gatewayv1.ObjectName(gw.Name),
							},
							Listeners: []gatewayv1.ListenerEntry{
								{
									Name:     "ls-http",
									Port:     8080,
									Protocol: gatewayv1.HTTPProtocolType,
									Hostname: helpers.GetPointer[gatewayv1.Hostname]("foo.example.com"),
								},
							},
						},
					},
					Valid: false,
					Listeners: []*Listener{
						createModifiedListener("ls-http", func(l *Listener) {
							l.Name = "ls-http"
							l.Source.Name = "ls-http"
							l.Source.Port = 8080
							l.ListenerSetName = types.NamespacedName{Namespace: "test", Name: "invalid-listenerset"}
						}),
					},
					Gateway: gw,
				},
			},
		},
	}

	namespaces := map[types.NamespacedName]*v1.Namespace{
		{Name: "test"}: {
			ObjectMeta: metav1.ObjectMeta{
				Name:   "test",
				Labels: map[string]string{"app": "allowed"},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			g := NewWithT(t)

			bindL7RouteToListeners(
				test.route,
				test.gateway,
				namespaces,
				test.listenerSets,
			)

			g.Expect(test.route.ParentRefs).To(Equal(test.expectedSectionNameRefs))
			g.Expect(helpers.Diff(test.gateway.Listeners, test.expectedGatewayListeners)).To(BeEmpty())
			g.Expect(helpers.Diff(test.route.Conditions, test.expectedConditions)).To(BeEmpty())
		})
	}
}

func TestFindAcceptedHostnames(t *testing.T) {
	t.Parallel()
	var listenerHostnameFoo gatewayv1.Hostname = "foo.example.com"
	var listenerHostnameCafe gatewayv1.Hostname = "cafe.example.com"
	var listenerHostnameWildcard gatewayv1.Hostname = "*.example.com"
	routeHostnames := []gatewayv1.Hostname{"foo.example.com", "bar.example.com"}

	tests := []struct {
		listenerHostname *gatewayv1.Hostname
		msg              string
		routeHostnames   []gatewayv1.Hostname
		expected         []string
	}{
		{
			listenerHostname: &listenerHostnameFoo,
			routeHostnames:   routeHostnames,
			expected:         []string{"foo.example.com"},
			msg:              "one match",
		},
		{
			listenerHostname: &listenerHostnameCafe,
			routeHostnames:   routeHostnames,
			expected:         nil,
			msg:              "no match",
		},
		{
			listenerHostname: nil,
			routeHostnames:   routeHostnames,
			expected:         []string{"foo.example.com", "bar.example.com"},
			msg:              "nil listener hostname",
		},
		{
			listenerHostname: &listenerHostnameFoo,
			routeHostnames:   nil,
			expected:         []string{"foo.example.com"},
			msg:              "route has empty hostnames",
		},
		{
			listenerHostname: nil,
			routeHostnames:   nil,
			expected:         []string{wildcardHostname},
			msg:              "both listener and route have empty hostnames",
		},
		{
			listenerHostname: &listenerHostnameWildcard,
			routeHostnames:   routeHostnames,
			expected:         []string{"foo.example.com", "bar.example.com"},
			msg:              "listener wildcard hostname",
		},
		{
			listenerHostname: &listenerHostnameFoo,
			routeHostnames:   []gatewayv1.Hostname{"*.example.com"},
			expected:         []string{"foo.example.com"},
			msg:              "route wildcard hostname; specific listener hostname",
		},
		{
			listenerHostname: &listenerHostnameWildcard,
			routeHostnames:   nil,
			expected:         []string{"*.example.com"},
			msg:              "listener wildcard hostname; nil route hostname",
		},
		{
			listenerHostname: nil,
			routeHostnames:   []gatewayv1.Hostname{"*.example.com"},
			expected:         []string{"*.example.com"},
			msg:              "route wildcard hostname; nil listener hostname",
		},
		{
			listenerHostname: &listenerHostnameWildcard,
			routeHostnames:   []gatewayv1.Hostname{"*.bar.example.com"},
			expected:         []string{"*.bar.example.com"},
			msg:              "route and listener wildcard hostnames",
		},
	}

	for _, test := range tests {
		t.Run(test.msg, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			result := findAcceptedHostnames(test.listenerHostname, test.routeHostnames)
			g.Expect(result).To(Equal(test.expected))
		})
	}
}

func TestGetHostname(t *testing.T) {
	t.Parallel()
	var emptyHostname gatewayv1.Hostname
	var hostname gatewayv1.Hostname = "example.com"

	tests := []struct {
		h        *gatewayv1.Hostname
		expected string
		msg      string
	}{
		{
			h:        nil,
			expected: "",
			msg:      "nil hostname",
		},
		{
			h:        &emptyHostname,
			expected: "",
			msg:      "empty hostname",
		},
		{
			h:        &hostname,
			expected: string(hostname),
			msg:      "normal hostname",
		},
	}

	for _, test := range tests {
		t.Run(test.msg, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			result := getHostname(test.h)
			g.Expect(result).To(Equal(test.expected))
		})
	}
}

func TestValidateHostnames(t *testing.T) {
	t.Parallel()
	const validHostname = "example.com"

	tests := []struct {
		name        string
		errContains string
		hostnames   []gatewayv1.Hostname
		expectErr   bool
	}{
		{
			hostnames: []gatewayv1.Hostname{
				validHostname,
				"example.org",
				"foo.example.net",
			},
			expectErr: false,
			name:      "multiple valid",
		},
		{
			hostnames: []gatewayv1.Hostname{
				validHostname,
				"",
			},
			expectErr:   true,
			errContains: "cannot be empty string",
			name:        "valid and invalid",
		},
	}

	path := field.NewPath("test")

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			err := validateHostnames(test.hostnames, path)

			if test.expectErr {
				g.Expect(err).To(HaveOccurred())
				g.Expect(err.Error()).To(ContainSubstring(test.errContains))
			} else {
				g.Expect(err).ToNot(HaveOccurred())
			}
		})
	}
}

func TestRouteKeyForKind(t *testing.T) {
	t.Parallel()
	nsname := types.NamespacedName{Namespace: testNs, Name: "route"}

	g := NewWithT(t)

	key := routeKeyForKind(kinds.HTTPRoute, nsname)
	g.Expect(key).To(Equal(RouteKey{RouteType: RouteTypeHTTP, NamespacedName: nsname}))

	key = routeKeyForKind(kinds.GRPCRoute, nsname)
	g.Expect(key).To(Equal(RouteKey{RouteType: RouteTypeGRPC, NamespacedName: nsname}))

	rk := func() {
		_ = routeKeyForKind(kinds.Gateway, nsname)
	}

	g.Expect(rk).To(Panic())
}

func TestAllowedRouteType(t *testing.T) {
	t.Parallel()
	test := []struct {
		listener  *Listener
		name      string
		routeType RouteType
		expResult bool
	}{
		{
			name:      "grpcRoute is allowed when listener supports grpcRoute kind",
			routeType: RouteTypeGRPC,
			listener: &Listener{
				SupportedKinds: []gatewayv1.RouteGroupKind{
					{Kind: kinds.GRPCRoute},
				},
			},
			expResult: true,
		},
		{
			name:      "grpcRoute is allowed when listener supports grpcRoute and httpRoute kind",
			routeType: RouteTypeGRPC,
			listener: &Listener{
				SupportedKinds: []gatewayv1.RouteGroupKind{
					{Kind: kinds.HTTPRoute},
					{Kind: kinds.GRPCRoute},
				},
			},
			expResult: true,
		},
		{
			name:      "grpcRoute is allowed when listener supports httpRoute kind",
			routeType: RouteTypeGRPC,
			listener: &Listener{
				SupportedKinds: []gatewayv1.RouteGroupKind{
					{Kind: kinds.HTTPRoute},
				},
			},
			expResult: false,
		},
		{
			name:      "httpRoute not allowed when listener supports grpcRoute kind",
			routeType: RouteTypeHTTP,
			listener: &Listener{
				SupportedKinds: []gatewayv1.RouteGroupKind{
					{Kind: kinds.GRPCRoute},
				},
			},
			expResult: false,
		},
	}

	for _, test := range test {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			g.Expect(isRouteTypeAllowedByListener(test.listener, convertRouteType(test.routeType))).To(Equal(test.expResult))
		})
	}
}

func TestIsRouteNamespaceAllowedByListener(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	selectorFrom := gatewayv1.NamespacesFromSelector
	selector, err := metav1.LabelSelectorAsSelector(&metav1.LabelSelector{
		MatchLabels: map[string]string{"env": "prod"},
	})
	g.Expect(err).ToNot(HaveOccurred())

	listener := &Listener{
		Source: gatewayv1.Listener{
			AllowedRoutes: &gatewayv1.AllowedRoutes{
				Namespaces: &gatewayv1.RouteNamespaces{
					From: &selectorFrom,
				},
			},
		},
		AllowedRouteLabelSelector: selector,
	}

	tests := []struct {
		namespaces map[types.NamespacedName]*v1.Namespace
		name       string
		expected   bool
	}{
		{
			name: "namespace exists and matches selector",
			namespaces: map[types.NamespacedName]*v1.Namespace{
				{Name: "route-ns"}: {
					ObjectMeta: metav1.ObjectMeta{
						Name:   "route-ns",
						Labels: map[string]string{"env": "prod"},
					},
				},
			},
			expected: true,
		},
		{
			name: "namespace exists but does not match selector",
			namespaces: map[types.NamespacedName]*v1.Namespace{
				{Name: "route-ns"}: {
					ObjectMeta: metav1.ObjectMeta{
						Name:   "route-ns",
						Labels: map[string]string{"env": "staging"},
					},
				},
			},
			expected: false,
		},
		{
			name:       "namespace missing from map returns false instead of panicking",
			namespaces: map[types.NamespacedName]*v1.Namespace{},
			expected:   false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			result := isRouteNamespaceAllowedByListener(listener, "route-ns", "gw-ns", test.namespaces)
			g.Expect(result).To(Equal(test.expected))
		})
	}
}

func TestBindL4RouteToListeners(t *testing.T) {
	t.Parallel()
	// we create a new listener each time because the function under test can modify it
	createListener := func(name string) *Listener {
		return &Listener{
			Name: name,
			GatewayName: types.NamespacedName{
				Namespace: "test",
				Name:      "gateway",
			},
			Source: gatewayv1.Listener{
				Name:     gatewayv1.SectionName(name),
				Hostname: (*gatewayv1.Hostname)(helpers.GetPointer("foo.example.com")),
				Protocol: gatewayv1.TLSProtocolType,
				TLS: helpers.GetPointer(gatewayv1.ListenerTLSConfig{
					Mode: helpers.GetPointer(gatewayv1.TLSModeTerminate),
				}),
			},
			SupportedKinds: []gatewayv1.RouteGroupKind{
				{Kind: kinds.TLSRoute, Group: helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName)},
			},
			Valid:      true,
			Attachable: true,
			Routes:     map[RouteKey]*L7Route{},
			L4Routes:   map[L4RouteKey]*L4Route{},
		}
	}
	createModifiedListener := func(name string, m func(*Listener)) *Listener {
		l := createListener(name)
		m(l)
		return l
	}

	gw := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "test",
			Name:      "gateway",
		},
	}

	gwWrongNamespace := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "wrong",
			Name:      "gateway",
		},
	}

	createTLSRouteWithSectionNameAndPort := func(
		sectionName *gatewayv1.SectionName,
		port *gatewayv1.PortNumber,
		ns string,
	) *gatewayv1.TLSRoute {
		return &gatewayv1.TLSRoute{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: ns,
				Name:      "hr",
			},
			Spec: gatewayv1.TLSRouteSpec{
				CommonRouteSpec: gatewayv1.CommonRouteSpec{
					ParentRefs: []gatewayv1.ParentReference{
						{
							Name:        gatewayv1.ObjectName(gw.Name),
							SectionName: sectionName,
							Port:        port,
						},
					},
				},
				Hostnames: []gatewayv1.Hostname{
					"foo.example.com",
				},
			},
		}
	}

	tr := createTLSRouteWithSectionNameAndPort(helpers.GetPointer[gatewayv1.SectionName]("listener-443"), nil, "test")

	var normalRoute *L4Route
	createNormalRoute := func(gateway *gatewayv1.Gateway) *L4Route {
		normalRoute = &L4Route{
			Source: tr,
			Spec: L4RouteSpec{
				Hostnames: tr.Spec.Hostnames,
			},
			Valid:      true,
			Attachable: true,
			ParentRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gateway),
					Idx:            0,
					SectionName:    tr.Spec.ParentRefs[0].SectionName,
				},
			},
		}
		return normalRoute
	}

	makeModifiedRoute := func(gateway *gatewayv1.Gateway, m func(r *L4Route)) *L4Route {
		normalRoute = createNormalRoute(gateway)
		m(normalRoute)
		return normalRoute
	}
	getLastNormalRoute := func() *L4Route {
		return normalRoute
	}

	noMatchingParentAttachment := ParentRefAttachmentStatus{
		Listeners:        []ListenerAttachmentStatus{},
		FailedConditions: []conditions.Condition{conditions.NewRouteNoMatchingParent()},
	}

	notAttachableRoute := &L4Route{
		Source: tr,
		Spec: L4RouteSpec{
			Hostnames: tr.Spec.Hostnames,
		},
		Valid: true,
		ParentRefs: []ParentRef{
			{
				NamespacedName: client.ObjectKeyFromObject(gw),
				Idx:            0,
				SectionName:    tr.Spec.ParentRefs[0].SectionName,
			},
		},
	}
	notAttachableRoutePort := &L4Route{
		Source: tr,
		Spec: L4RouteSpec{
			Hostnames: tr.Spec.Hostnames,
		},
		Valid: true,
		ParentRefs: []ParentRef{
			{
				NamespacedName: client.ObjectKeyFromObject(gw),
				Idx:            0,
				SectionName:    tr.Spec.ParentRefs[0].SectionName,
				Port:           helpers.GetPointer[gatewayv1.PortNumber](80),
			},
		},
		Attachable: true,
	}

	routeWithInvalidBackendRefs := createNormalRoute(gw)
	routeWithInvalidBackendRefs.Spec.BackendRefs = []BackendRef{
		{
			InvalidForGateways: map[types.NamespacedName]conditions.Condition{
				client.ObjectKeyFromObject(gw): {Message: "invalid backend"},
			},
		},
	}

	tests := []struct {
		route                    *L4Route
		gateway                  *Gateway
		listenerSets             map[types.NamespacedName]*ListenerSet
		name                     string
		expectedGatewayListeners []*Listener
		expectedSectionNameRefs  []ParentRef
		expectedConditions       []conditions.Condition
	}{
		{
			route: createNormalRoute(gw),
			gateway: &Gateway{
				Source: gw,
				Valid:  true,
				DeploymentName: types.NamespacedName{
					Namespace: "test",
					Name:      "gateway",
				},
				Listeners: []*Listener{
					createListener("listener-443"),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Idx:            0,
					SectionName:    tr.Spec.ParentRefs[0].SectionName,
					Attachment: &ParentRefAttachmentStatus{
						Attached: true,
						Listeners: []ListenerAttachmentStatus{{
							Key: CreateParentRefListenerKey(
								client.ObjectKeyFromObject(gw),
								"listener-443",
							),
							AcceptedHostnames: []string{"foo.example.com"},
							Port:              0,
						}},
					},
				},
			},
			expectedGatewayListeners: []*Listener{
				createModifiedListener("listener-443", func(l *Listener) {
					l.L4Routes = map[L4RouteKey]*L4Route{
						CreateRouteKeyL4(tr): getLastNormalRoute(),
					}
				}),
			},
			name: "normal case",
		},
		{
			route: notAttachableRoute,
			gateway: &Gateway{
				Source: gw,
				Valid:  true,
				DeploymentName: types.NamespacedName{
					Namespace: "test",
					Name:      "gateway",
				},
				Listeners: []*Listener{
					createListener("listener-443"),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Idx:            0,
					SectionName:    tr.Spec.ParentRefs[0].SectionName,
				},
			},
			expectedGatewayListeners: []*Listener{
				createListener("listener-443"),
			},
			name: "route is not attachable",
		},
		{
			route: createNormalRoute(gw),
			gateway: &Gateway{
				Source: gw,
				Valid:  true,
				DeploymentName: types.NamespacedName{
					Namespace: "test",
					Name:      "gateway",
				},
				Listeners: []*Listener{
					createListener("listener-444"),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Attachment:     &noMatchingParentAttachment,
					SectionName:    tr.Spec.ParentRefs[0].SectionName,
					Idx:            0,
				},
			},
			expectedGatewayListeners: []*Listener{
				createListener("listener-444"),
			},
			name: "section name is wrong",
		},
		{
			route: notAttachableRoutePort,
			gateway: &Gateway{
				Source: gw,
				Valid:  true,
				DeploymentName: types.NamespacedName{
					Namespace: "test",
					Name:      "gateway",
				},
				Listeners: []*Listener{
					createModifiedListener("listener-443", func(l *Listener) {
						l.Source.Port = 443
					}),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Attachment: &ParentRefAttachmentStatus{
						Listeners: []ListenerAttachmentStatus{},
						FailedConditions: []conditions.Condition{
							conditions.NewRouteNoMatchingParent(),
						},
						Attached: false,
					},
					SectionName: tr.Spec.ParentRefs[0].SectionName,
					Idx:         0,
					Port:        helpers.GetPointer[gatewayv1.PortNumber](80),
				},
			},
			expectedGatewayListeners: []*Listener{
				createModifiedListener("listener-443", func(l *Listener) {
					l.Source.Port = 443
				}),
			},
			name: "port is not nil",
		},
		{
			route: createNormalRoute(gw),
			gateway: &Gateway{
				Source: gw,
				Valid:  false,
				DeploymentName: types.NamespacedName{
					Namespace: "test",
					Name:      "gateway",
				},
				Listeners: []*Listener{
					createListener("listener-443"),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Attachment: &ParentRefAttachmentStatus{
						Listeners:        []ListenerAttachmentStatus{},
						FailedConditions: []conditions.Condition{conditions.NewRouteInvalidGateway()},
						Attached:         false,
					},
					SectionName: tr.Spec.ParentRefs[0].SectionName,
					Idx:         0,
				},
			},
			expectedGatewayListeners: []*Listener{
				createListener("listener-443"),
			},
			name: "invalid gateway",
		},
		{
			route: createNormalRoute(gwWrongNamespace),
			gateway: &Gateway{
				Source: gwWrongNamespace,
				Valid:  true,
				DeploymentName: types.NamespacedName{
					Namespace: "wrong",
					Name:      "gateway",
				},
				Listeners: []*Listener{
					createModifiedListener("listener-443", func(l *Listener) {
						l.GatewayName = client.ObjectKeyFromObject(gwWrongNamespace)
						l.Source.AllowedRoutes = &gatewayv1.AllowedRoutes{
							Namespaces: &gatewayv1.RouteNamespaces{From: helpers.GetPointer(
								gatewayv1.FromNamespaces("Same"),
							)},
						}
					}),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gwWrongNamespace),
					Idx:            0,
					SectionName:    tr.Spec.ParentRefs[0].SectionName,
					Attachment: &ParentRefAttachmentStatus{
						Listeners:        []ListenerAttachmentStatus{},
						FailedConditions: []conditions.Condition{conditions.NewRouteNotAllowedByListeners()},
					},
				},
			},
			expectedGatewayListeners: []*Listener{
				createModifiedListener("listener-443", func(l *Listener) {
					l.GatewayName = client.ObjectKeyFromObject(gwWrongNamespace)
					l.Source.AllowedRoutes = &gatewayv1.AllowedRoutes{
						Namespaces: &gatewayv1.RouteNamespaces{From: helpers.GetPointer(
							gatewayv1.FromNamespaces("Same"),
						)},
					}
				}),
			},
			name: "route not allowed by listener; in different namespace",
		},
		{
			route: createNormalRoute(gw),
			gateway: &Gateway{
				Source: gw,
				Valid:  true,
				DeploymentName: types.NamespacedName{
					Namespace: "test",
					Name:      "gateway",
				},
				Listeners: []*Listener{
					createModifiedListener("listener-443", func(l *Listener) {
						l.Valid = false
					}),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Idx:            0,
					SectionName:    tr.Spec.ParentRefs[0].SectionName,
					Attachment: &ParentRefAttachmentStatus{
						Listeners: []ListenerAttachmentStatus{{
							Key: CreateParentRefListenerKey(
								client.ObjectKeyFromObject(gw),
								"listener-443",
							),
							AcceptedHostnames: []string{"foo.example.com"},
							Port:              0,
						}},
						Attached: true,
					},
				},
			},
			expectedGatewayListeners: []*Listener{
				createModifiedListener("listener-443", func(l *Listener) {
					l.Valid = false
					r := createNormalRoute(gw)
					r.Conditions = append(r.Conditions, conditions.NewRouteInvalidListener())
					r.ParentRefs = []ParentRef{
						{
							NamespacedName: client.ObjectKeyFromObject(gw),
							Idx:            0,
							SectionName:    tr.Spec.ParentRefs[0].SectionName,
							Attachment: &ParentRefAttachmentStatus{
								Listeners: []ListenerAttachmentStatus{{
									Key: CreateParentRefListenerKey(
										client.ObjectKeyFromObject(gw),
										"listener-443",
									),
									AcceptedHostnames: []string{"foo.example.com"},
									Port:              0,
								}},
								Attached: true,
							},
						},
					}
					l.L4Routes = map[L4RouteKey]*L4Route{
						CreateRouteKeyL4(tr): r,
					}
				}),
			},
			expectedConditions: []conditions.Condition{conditions.NewRouteInvalidListener()},
			name:               "invalid attachable listener",
		},
		{
			route: createNormalRoute(gw),
			gateway: &Gateway{
				Source: gw,
				DeploymentName: types.NamespacedName{
					Namespace: "test",
					Name:      "gateway",
				},
				Valid: true,
				Listeners: []*Listener{
					createModifiedListener("listener-443", func(l *Listener) {
						l.Source.Hostname = (*gatewayv1.Hostname)(helpers.GetPointer("*.example.org"))
					}),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Idx:            0,
					SectionName:    tr.Spec.ParentRefs[0].SectionName,
					Attachment: &ParentRefAttachmentStatus{
						Listeners:        []ListenerAttachmentStatus{},
						FailedConditions: []conditions.Condition{conditions.NewRouteNoMatchingListenerHostname()},
					},
				},
			},
			expectedGatewayListeners: []*Listener{
				createModifiedListener("listener-443", func(l *Listener) {
					l.Source.Hostname = (*gatewayv1.Hostname)(helpers.GetPointer("*.example.org"))
				}),
			},
			name: "route hostname does not match any listener",
		},
		{
			route: makeModifiedRoute(gw, func(r *L4Route) {
				r.ParentRefs[0].SectionName = nil
			}),
			gateway: &Gateway{
				Source: gw,
				Valid:  true,
				DeploymentName: types.NamespacedName{
					Namespace: "test",
					Name:      "gateway",
				},
				Listeners: []*Listener{
					createListener("listener-443"),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Idx:            0,
					Attachment: &ParentRefAttachmentStatus{
						Attached:         false,
						FailedConditions: []conditions.Condition{conditions.NewRouteNoMatchingParent()},
						Listeners:        []ListenerAttachmentStatus{},
					},
				},
			},
			expectedGatewayListeners: []*Listener{
				createListener("listener-443"),
			},
			name: "nil section name, attachment fails because expansion does not happen at this layer",
		},
		{
			route: makeModifiedRoute(gw, func(r *L4Route) {
				r.ParentRefs[0].SectionName = helpers.GetPointer[gatewayv1.SectionName]("")
			}),
			gateway: &Gateway{
				Source: gw,
				Valid:  true,
				DeploymentName: types.NamespacedName{
					Namespace: "test",
					Name:      "gateway",
				},
				Listeners: []*Listener{
					createListener("listener-443"),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Idx:            0,
					Attachment: &ParentRefAttachmentStatus{
						Attached:  false,
						Listeners: []ListenerAttachmentStatus{},
						FailedConditions: []conditions.Condition{
							conditions.NewRouteNoMatchingParent(),
						},
					},
					SectionName: helpers.GetPointer[gatewayv1.SectionName](""),
				},
			},
			expectedGatewayListeners: []*Listener{
				createListener("listener-443"),
			},
			name: "empty section name, expansion does not happen at this layer",
		},
		{
			route: createNormalRoute(gw),
			gateway: &Gateway{
				Source: gw,
				DeploymentName: types.NamespacedName{
					Namespace: "test",
					Name:      "gateway",
				},
				Valid:     true,
				Listeners: []*Listener{},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Attachment:     &noMatchingParentAttachment,
					SectionName:    tr.Spec.ParentRefs[0].SectionName,
					Idx:            0,
				},
			},
			expectedGatewayListeners: []*Listener{},
			name:                     "listener does not exist",
		},
		{
			route: makeModifiedRoute(gw, func(r *L4Route) {
				r.Valid = false
			}),
			gateway: &Gateway{
				Source: gw,
				DeploymentName: types.NamespacedName{
					Namespace: "test",
					Name:      "gateway",
				},
				Valid: true,
				Listeners: []*Listener{
					createListener("listener-443"),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Idx:            0,
					Attachment: &ParentRefAttachmentStatus{
						Attached: true,
						Listeners: []ListenerAttachmentStatus{{
							Key: CreateParentRefListenerKey(
								client.ObjectKeyFromObject(gw),
								"listener-443",
							),
							AcceptedHostnames: []string{"foo.example.com"},
							Port:              0,
						}},
					},
					SectionName: helpers.GetPointer[gatewayv1.SectionName]("listener-443"),
				},
			},
			expectedGatewayListeners: []*Listener{
				createModifiedListener("listener-443", func(l *Listener) {
					l.L4Routes = map[L4RouteKey]*L4Route{
						CreateRouteKeyL4(tr): getLastNormalRoute(),
					}
				}),
			},
			name: "invalid attachable route",
		},
		{
			route: createNormalRoute(gw),
			gateway: &Gateway{
				Source: gw,
				Valid:  true,
				DeploymentName: types.NamespacedName{
					Namespace: "test",
					Name:      "gateway",
				},
				Listeners: []*Listener{
					createModifiedListener("listener-443", func(l *Listener) {
						l.SupportedKinds = nil
					}),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Idx:            0,
					Attachment: &ParentRefAttachmentStatus{
						Listeners:        []ListenerAttachmentStatus{},
						FailedConditions: []conditions.Condition{conditions.NewRouteNotAllowedByListeners()},
					},
					SectionName: helpers.GetPointer[gatewayv1.SectionName]("listener-443"),
				},
			},
			expectedGatewayListeners: []*Listener{
				createModifiedListener("listener-443", func(l *Listener) {
					l.SupportedKinds = nil
				}),
			},
			name: "route kind not allowed",
		},
		{
			route: routeWithInvalidBackendRefs,
			gateway: &Gateway{
				Source: gw,
				Valid:  true,
				DeploymentName: types.NamespacedName{
					Namespace: "test",
					Name:      "gateway",
				},
				Listeners: []*Listener{
					createListener("listener-443"),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Idx:            0,
					SectionName:    tr.Spec.ParentRefs[0].SectionName,
					Attachment: &ParentRefAttachmentStatus{
						Attached: true,
						FailedConditions: []conditions.Condition{
							{Message: "invalid backend"},
						},
						Listeners: []ListenerAttachmentStatus{{
							Key: CreateParentRefListenerKey(
								client.ObjectKeyFromObject(gw),
								"listener-443",
							),
							AcceptedHostnames: []string{"foo.example.com"},
							Port:              0,
						}},
					},
				},
			},
			expectedGatewayListeners: []*Listener{
				createModifiedListener("listener-443", func(l *Listener) {
					l.L4Routes = map[L4RouteKey]*L4Route{
						CreateRouteKeyL4(tr): routeWithInvalidBackendRefs,
					}
				}),
			},
			name: "route still allowed if backendRef failure conditions exist",
		},
		{
			route: func() *L4Route {
				tcpRoute := &gatewayv1.TCPRoute{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "test",
						Name:      "tcp-route-2",
					},
					Spec: gatewayv1.TCPRouteSpec{
						CommonRouteSpec: gatewayv1.CommonRouteSpec{
							ParentRefs: []gatewayv1.ParentReference{
								{
									Name:        gatewayv1.ObjectName(gw.Name),
									SectionName: helpers.GetPointer[gatewayv1.SectionName]("tcp-listener"),
								},
							},
						},
					},
				}
				return &L4Route{
					Source:     tcpRoute,
					Valid:      true,
					Attachable: true,
					Spec: L4RouteSpec{
						Hostnames: []gatewayv1.Hostname{}, // Empty hostnames for TCP route
					},
					ParentRefs: []ParentRef{
						{
							NamespacedName: client.ObjectKeyFromObject(gw),
							Idx:            0,
							SectionName:    helpers.GetPointer[gatewayv1.SectionName]("tcp-listener"),
						},
					},
				}
			}(),
			gateway: &Gateway{
				Source: gw,
				Valid:  true,
				DeploymentName: types.NamespacedName{
					Namespace: "test",
					Name:      "gateway",
				},
				Listeners: []*Listener{
					{
						Name: "tcp-listener",
						GatewayName: types.NamespacedName{
							Namespace: "test",
							Name:      "gateway",
						},
						Source: gatewayv1.Listener{
							Name:     gatewayv1.SectionName("tcp-listener"),
							Protocol: gatewayv1.TCPProtocolType,
							Port:     9000,
						},
						SupportedKinds: []gatewayv1.RouteGroupKind{
							{Kind: gatewayv1.Kind("TCPRoute")},
						},
						Valid:      true,
						Attachable: true,
						Routes:     map[RouteKey]*L7Route{},
						L4Routes: map[L4RouteKey]*L4Route{
							// Pre-populate with an existing TCP route
							{
								NamespacedName: types.NamespacedName{
									Namespace: "test", Name: "tcp-route-1",
								},
								RouteType: RouteTypeTCP,
							}: {
								Source: &gatewayv1.TCPRoute{
									ObjectMeta: metav1.ObjectMeta{
										Namespace: "test",
										Name:      "tcp-route-1",
									},
								},
								Valid: true,
							},
						},
					},
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Idx:            0,
					SectionName:    helpers.GetPointer[gatewayv1.SectionName]("tcp-listener"),
					Attachment: &ParentRefAttachmentStatus{
						Attached: true,
						Listeners: []ListenerAttachmentStatus{{
							Key: CreateParentRefListenerKey(
								client.ObjectKeyFromObject(gw),
								"tcp-listener",
							),
							AcceptedHostnames: []string{"~^"},
							Port:              9000,
						}},
					},
				},
			},
			expectedGatewayListeners: []*Listener{
				{
					Name: "tcp-listener",
					GatewayName: types.NamespacedName{
						Namespace: "test",
						Name:      "gateway",
					},
					Source: gatewayv1.Listener{
						Name:     gatewayv1.SectionName("tcp-listener"),
						Protocol: gatewayv1.TCPProtocolType,
						Port:     9000,
					},
					SupportedKinds: []gatewayv1.RouteGroupKind{
						{Kind: gatewayv1.Kind("TCPRoute")},
					},
					Valid:      true,
					Attachable: true,
					Routes:     map[RouteKey]*L7Route{},
					L4Routes: map[L4RouteKey]*L4Route{
						// Should include both routes when multiple L4 routes attach to one listener.
						{
							NamespacedName: types.NamespacedName{
								Namespace: "test",
								Name:      "tcp-route-1",
							},
							RouteType: RouteTypeTCP,
						}: {
							Source: &gatewayv1.TCPRoute{
								ObjectMeta: metav1.ObjectMeta{
									Namespace: "test",
									Name:      "tcp-route-1",
								},
							},
							Valid: true,
						},
						{
							NamespacedName: types.NamespacedName{
								Namespace: "test",
								Name:      "tcp-route-2",
							},
							RouteType: RouteTypeTCP,
						}: {
							Source: &gatewayv1.TCPRoute{
								ObjectMeta: metav1.ObjectMeta{
									Namespace: "test",
									Name:      "tcp-route-2",
								},
								Spec: gatewayv1.TCPRouteSpec{
									CommonRouteSpec: gatewayv1.CommonRouteSpec{
										ParentRefs: []gatewayv1.ParentReference{
											{
												Name:        gatewayv1.ObjectName(gw.Name),
												SectionName: helpers.GetPointer[gatewayv1.SectionName]("tcp-listener"),
											},
										},
									},
								},
							},
							Valid:      true,
							Attachable: true,
							Spec: L4RouteSpec{
								Hostnames: []gatewayv1.Hostname{},
							},
							ParentRefs: []ParentRef{
								{
									NamespacedName: client.ObjectKeyFromObject(gw),
									Idx:            0,
									SectionName:    helpers.GetPointer[gatewayv1.SectionName]("tcp-listener"),
									Attachment: &ParentRefAttachmentStatus{
										Attached: true,
										Listeners: []ListenerAttachmentStatus{{
											Key: CreateParentRefListenerKey(
												client.ObjectKeyFromObject(gw),
												"tcp-listener",
											),
											AcceptedHostnames: []string{"~^"},
											Port:              9000,
										}},
									},
								},
							},
						},
					},
				},
			},
			name: "listener already has a route (TCP)",
		},
		{
			route: &L4Route{
				Source: &gatewayv1.TCPRoute{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "test",
						Name:      "tcp-route-listenerset",
					},
					TypeMeta: metav1.TypeMeta{
						Kind: "TCPRoute",
					},
					Spec: gatewayv1.TCPRouteSpec{
						CommonRouteSpec: gatewayv1.CommonRouteSpec{
							ParentRefs: []gatewayv1.ParentReference{
								{
									Group:       helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName),
									Kind:        helpers.GetPointer[gatewayv1.Kind](kinds.ListenerSet),
									Name:        gatewayv1.ObjectName("test-listenerset"),
									SectionName: helpers.GetPointer[gatewayv1.SectionName]("ls-tcp"),
								},
							},
						},
					},
				},
				Spec: L4RouteSpec{
					Hostnames: []gatewayv1.Hostname{},
				},
				Valid:      true,
				Attachable: true,
				ParentRefs: []ParentRef{
					{
						NamespacedName: types.NamespacedName{Namespace: "test", Name: "test-listenerset"},
						Idx:            0,
						Kind:           kinds.ListenerSet,
						SectionName:    helpers.GetPointer[gatewayv1.SectionName]("ls-tcp"),
					},
				},
			},
			gateway: &Gateway{
				Source: gw,
				Valid:  true,
				DeploymentName: types.NamespacedName{
					Namespace: "test",
					Name:      "gateway",
				},
				Listeners: []*Listener{
					createListener("listener-443"),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: types.NamespacedName{Namespace: "test", Name: "test-listenerset"},
					Idx:            0,
					Kind:           kinds.ListenerSet,
					SectionName:    helpers.GetPointer[gatewayv1.SectionName]("ls-tcp"),
					Attachment: &ParentRefAttachmentStatus{
						Attached: true,
						Listeners: []ListenerAttachmentStatus{{
							Key: CreateParentRefListenerKey(
								types.NamespacedName{Namespace: "test", Name: "test-listenerset"},
								"ls-tcp",
							),
							AcceptedHostnames: []string{"~^"},
							Port:              9090,
						}},
					},
				},
			},
			expectedGatewayListeners: []*Listener{
				createListener("listener-443"),
			},
			name: "L4 route binds to ListenerSet listener",
			listenerSets: map[types.NamespacedName]*ListenerSet{
				{Namespace: "test", Name: "test-listenerset"}: {
					Source: &gatewayv1.ListenerSet{
						ObjectMeta: metav1.ObjectMeta{
							Namespace: "test",
							Name:      "test-listenerset",
						},
						Spec: gatewayv1.ListenerSetSpec{
							ParentRef: gatewayv1.ParentGatewayReference{
								Name: gatewayv1.ObjectName(gw.Name),
							},
							Listeners: []gatewayv1.ListenerEntry{
								{
									Name:     "ls-tcp",
									Port:     9090,
									Protocol: gatewayv1.TCPProtocolType,
								},
							},
						},
					},
					Valid: true,
					Listeners: []*Listener{
						createModifiedListener("ls-tcp", func(l *Listener) {
							l.ListenerSetName = types.NamespacedName{Namespace: "test", Name: "test-listenerset"}
							l.Source.Port = 9090
							l.Source.Protocol = gatewayv1.TCPProtocolType
							l.Source.Hostname = nil
							l.SupportedKinds = []gatewayv1.RouteGroupKind{
								{Kind: gatewayv1.Kind("TCPRoute")},
							}
						}),
					},
					Gateway: gw,
				},
			},
		},
		{
			route: &L4Route{
				Source: &gatewayv1.TCPRoute{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "test",
						Name:      "tcp-route-invalid-listenerset",
					},
					TypeMeta: metav1.TypeMeta{
						Kind: "TCPRoute",
					},
					Spec: gatewayv1.TCPRouteSpec{
						CommonRouteSpec: gatewayv1.CommonRouteSpec{
							ParentRefs: []gatewayv1.ParentReference{
								{
									Group:       helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName),
									Kind:        helpers.GetPointer[gatewayv1.Kind](kinds.ListenerSet),
									Name:        gatewayv1.ObjectName("invalid-listenerset"),
									SectionName: helpers.GetPointer[gatewayv1.SectionName]("ls-tcp"),
								},
							},
						},
					},
				},
				Spec: L4RouteSpec{
					Hostnames: []gatewayv1.Hostname{},
				},
				Valid:      true,
				Attachable: true,
				ParentRefs: []ParentRef{
					{
						NamespacedName: types.NamespacedName{Namespace: "test", Name: "invalid-listenerset"},
						Idx:            0,
						Kind:           kinds.ListenerSet,
						SectionName:    helpers.GetPointer[gatewayv1.SectionName]("ls-tcp"),
					},
				},
			},
			gateway: &Gateway{
				Source: gw,
				Valid:  true,
				DeploymentName: types.NamespacedName{
					Namespace: "test",
					Name:      "gateway",
				},
				Listeners: []*Listener{
					createListener("listener-443"),
				},
			},
			expectedSectionNameRefs: []ParentRef{
				{
					NamespacedName: types.NamespacedName{Namespace: "test", Name: "invalid-listenerset"},
					Idx:            0,
					Kind:           kinds.ListenerSet,
					SectionName:    helpers.GetPointer[gatewayv1.SectionName]("ls-tcp"),
					Attachment: &ParentRefAttachmentStatus{
						Attached:         false,
						Listeners:        []ListenerAttachmentStatus{},
						FailedConditions: []conditions.Condition{conditions.NewRouteInvalidListenerSet()},
					},
				},
			},
			expectedGatewayListeners: []*Listener{
				createListener("listener-443"),
			},
			name: "L4 route references invalid ListenerSet",
			listenerSets: map[types.NamespacedName]*ListenerSet{
				{Namespace: "test", Name: "invalid-listenerset"}: {
					Source: &gatewayv1.ListenerSet{
						ObjectMeta: metav1.ObjectMeta{
							Namespace: "test",
							Name:      "invalid-listenerset",
						},
						Spec: gatewayv1.ListenerSetSpec{
							ParentRef: gatewayv1.ParentGatewayReference{
								Name: gatewayv1.ObjectName(gw.Name),
							},
							Listeners: []gatewayv1.ListenerEntry{
								{
									Name:     "ls-tcp",
									Port:     9090,
									Protocol: gatewayv1.TCPProtocolType,
								},
							},
						},
					},
					Valid: false,
					Listeners: []*Listener{
						createModifiedListener("ls-tcp", func(l *Listener) {
							l.ListenerSetName = types.NamespacedName{Namespace: "test", Name: "invalid-listenerset"}
							l.Source.Port = 9090
							l.Source.Protocol = gatewayv1.TCPProtocolType
							l.Source.Hostname = nil
							l.SupportedKinds = []gatewayv1.RouteGroupKind{
								{Kind: gatewayv1.Kind("TCPRoute")},
							}
						}),
					},
					Gateway: gw,
				},
			},
		},
	}

	namespaces := map[types.NamespacedName]*v1.Namespace{
		{Name: "test"}: {
			ObjectMeta: metav1.ObjectMeta{
				Name:   "test",
				Labels: map[string]string{"app": "allowed"},
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			bindL4RouteToListeners(
				test.route,
				test.gateway,
				namespaces,
				map[string]struct{}{},
				test.listenerSets,
			)

			g.Expect(test.route.ParentRefs).To(Equal(test.expectedSectionNameRefs))
			g.Expect(helpers.Diff(test.gateway.Listeners, test.expectedGatewayListeners)).To(BeEmpty())
			g.Expect(helpers.Diff(test.route.Conditions, test.expectedConditions)).To(BeEmpty())
		})
	}
}

func TestBindL4RouteToListeners_TCPAndUDPSamePortNoConflict(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	gw := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "test",
			Name:      "gateway",
		},
	}
	gwNsName := client.ObjectKeyFromObject(gw)

	// Two listeners on the same port (53) but different protocols.
	tcpListener := &Listener{
		Name:        "tcp-listener",
		GatewayName: gwNsName,
		Source: gatewayv1.Listener{
			Name:     "tcp-listener",
			Port:     53,
			Protocol: gatewayv1.TCPProtocolType,
		},
		SupportedKinds: []gatewayv1.RouteGroupKind{
			{Kind: gatewayv1.Kind(kinds.TCPRoute)},
		},
		Valid:      true,
		Attachable: true,
		Routes:     map[RouteKey]*L7Route{},
		L4Routes:   map[L4RouteKey]*L4Route{},
	}
	udpListener := &Listener{
		Name:        "udp-listener",
		GatewayName: gwNsName,
		Source: gatewayv1.Listener{
			Name:     "udp-listener",
			Port:     53,
			Protocol: gatewayv1.UDPProtocolType,
		},
		SupportedKinds: []gatewayv1.RouteGroupKind{
			{Kind: gatewayv1.Kind(kinds.UDPRoute)},
		},
		Valid:      true,
		Attachable: true,
		Routes:     map[RouteKey]*L7Route{},
		L4Routes:   map[L4RouteKey]*L4Route{},
	}

	gateway := &Gateway{
		Source: gw,
		Valid:  true,
		DeploymentName: types.NamespacedName{
			Namespace: "test",
			Name:      "gateway",
		},
		Listeners: []*Listener{tcpListener, udpListener},
	}

	tcpRoute := &L4Route{
		Source: &gatewayv1.TCPRoute{
			ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "tcp-dns"},
			Spec: gatewayv1.TCPRouteSpec{
				CommonRouteSpec: gatewayv1.CommonRouteSpec{
					ParentRefs: []gatewayv1.ParentReference{
						{
							Name:        gatewayv1.ObjectName(gw.Name),
							SectionName: helpers.GetPointer[gatewayv1.SectionName]("tcp-listener"),
						},
					},
				},
			},
		},
		Valid:      true,
		Attachable: true,
		Spec:       L4RouteSpec{Hostnames: []gatewayv1.Hostname{}},
		ParentRefs: []ParentRef{
			{
				Idx:            0,
				SectionName:    helpers.GetPointer[gatewayv1.SectionName]("tcp-listener"),
				NamespacedName: gwNsName,
			},
		},
	}

	udpRoute := &L4Route{
		Source: &gatewayv1.UDPRoute{
			ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "udp-dns"},
			Spec: gatewayv1.UDPRouteSpec{
				CommonRouteSpec: gatewayv1.CommonRouteSpec{
					ParentRefs: []gatewayv1.ParentReference{
						{
							Name:        gatewayv1.ObjectName(gw.Name),
							SectionName: helpers.GetPointer[gatewayv1.SectionName]("udp-listener"),
						},
					},
				},
			},
		},
		Valid:      true,
		Attachable: true,
		Spec:       L4RouteSpec{Hostnames: []gatewayv1.Hostname{}},
		ParentRefs: []ParentRef{
			{
				Idx:            0,
				SectionName:    helpers.GetPointer[gatewayv1.SectionName]("udp-listener"),
				NamespacedName: gwNsName,
			},
		},
	}

	namespaces := map[types.NamespacedName]*v1.Namespace{
		{Name: "test"}: {
			ObjectMeta: metav1.ObjectMeta{
				Name:   "test",
				Labels: map[string]string{"app": "allowed"},
			},
		},
	}

	// Use a shared portHostnamesMap so hostname conflict detection spans both bind calls.
	portHostnamesMap := map[string]struct{}{}

	bindL4RouteToListeners(tcpRoute, gateway, namespaces, portHostnamesMap, nil)
	bindL4RouteToListeners(udpRoute, gateway, namespaces, portHostnamesMap, nil)

	// Both routes should attach successfully without HostnameConflict.
	g.Expect(tcpRoute.ParentRefs[0].Attachment).ToNot(BeNil())
	g.Expect(tcpRoute.ParentRefs[0].Attachment.Attached).To(BeTrue(),
		"TCPRoute should attach to TCP listener on port 53")
	g.Expect(tcpRoute.ParentRefs[0].Attachment.FailedConditions).To(BeEmpty())

	g.Expect(udpRoute.ParentRefs[0].Attachment).ToNot(BeNil())
	g.Expect(udpRoute.ParentRefs[0].Attachment.Attached).To(BeTrue(),
		"UDPRoute should attach to UDP listener on port 53 without hostname conflict")
	g.Expect(udpRoute.ParentRefs[0].Attachment.FailedConditions).To(BeEmpty())
}

// Helper functions for L4 route testing.
func createTestL4Gateway(name string, listeners ...*Listener) *Gateway {
	return &Gateway{
		Source: &gatewayv1.Gateway{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: testNs,
				Name:      name,
			},
		},
		Listeners: listeners,
		Valid:     true,
	}
}

func createTestL4Listener(
	name string,
	port gatewayv1.PortNumber,
	protocol gatewayv1.ProtocolType,
	kind string,
) *Listener {
	return &Listener{
		Name:   name,
		Source: gatewayv1.Listener{Port: port, Protocol: protocol},
		Valid:  true,
		SupportedKinds: []gatewayv1.RouteGroupKind{
			{Kind: gatewayv1.Kind(kind)},
		},
	}
}

func createTestTCPRoute(name string, serviceName string, port gatewayv1.PortNumber) *gatewayv1.TCPRoute {
	return &gatewayv1.TCPRoute{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: testNs,
			Name:      name,
		},
		Spec: gatewayv1.TCPRouteSpec{
			CommonRouteSpec: gatewayv1.CommonRouteSpec{
				ParentRefs: []gatewayv1.ParentReference{
					{
						Name: gatewayv1.ObjectName("gateway"),
					},
				},
			},
			Rules: []gatewayv1.TCPRouteRule{
				{
					BackendRefs: []gatewayv1.BackendRef{
						{
							BackendObjectReference: gatewayv1.BackendObjectReference{
								Name: gatewayv1.ObjectName(serviceName),
								Port: helpers.GetPointer(port),
							},
						},
					},
				},
			},
		},
	}
}

func createTestUDPRoute(name string, serviceName string, port gatewayv1.PortNumber) *gatewayv1.UDPRoute {
	return &gatewayv1.UDPRoute{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: testNs,
			Name:      name,
		},
		Spec: gatewayv1.UDPRouteSpec{
			CommonRouteSpec: gatewayv1.CommonRouteSpec{
				ParentRefs: []gatewayv1.ParentReference{
					{
						Name: gatewayv1.ObjectName("gateway"),
					},
				},
			},
			Rules: []gatewayv1.UDPRouteRule{
				{
					BackendRefs: []gatewayv1.BackendRef{
						{
							BackendObjectReference: gatewayv1.BackendObjectReference{
								Name: gatewayv1.ObjectName(serviceName),
								Port: helpers.GetPointer(port),
							},
						},
					},
				},
			},
		},
	}
}

func createTestTLSRoute(name string, hostname gatewayv1.Hostname) *gatewayv1.TLSRoute {
	return &gatewayv1.TLSRoute{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: testNs,
			Name:      name,
		},
		Spec: gatewayv1.TLSRouteSpec{
			CommonRouteSpec: gatewayv1.CommonRouteSpec{
				ParentRefs: []gatewayv1.ParentReference{
					{
						Name: gatewayv1.ObjectName("gateway"),
					},
				},
			},
			Hostnames: []gatewayv1.Hostname{hostname},
		},
	}
}

func createTestL4Service(name string, ports ...int32) *v1.Service {
	servicePorts := make([]v1.ServicePort, len(ports))
	for i, port := range ports {
		servicePorts[i] = v1.ServicePort{Port: port}
	}
	return &v1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: testNs,
			Name:      name,
		},
		Spec: v1.ServiceSpec{
			Ports: servicePorts,
		},
	}
}

func TestBuildL4RoutesForGatewaysNoGateways(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	nsName := types.NamespacedName{Namespace: testNs, Name: "hi"}

	tlsRoutes := map[types.NamespacedName]*gatewayv1.TLSRoute{
		nsName: {
			Spec: gatewayv1.TLSRouteSpec{
				Hostnames: []gatewayv1.Hostname{"app.example.com"},
			},
		},
	}

	services := map[types.NamespacedName]*v1.Service{
		nsName: {
			Spec: v1.ServiceSpec{
				Ports: []v1.ServicePort{},
			},
		},
	}

	refGrantResolver := newReferenceGrantResolver(nil)

	g.Expect(buildL4RoutesForGateways(
		tlsRoutes,
		nil, // tcpRoutes
		nil, // udpRoutes
		services,
		nil, // backendTLSPolicies
		nil, // gateways
		refGrantResolver,
		nil,
	)).To(BeNil())
}

func TestBuildL4RoutesForGatewaysTCPAndUDP(t *testing.T) {
	t.Parallel()

	gwNsName := types.NamespacedName{Namespace: testNs, Name: "gateway"}
	serviceNsName := types.NamespacedName{Namespace: testNs, Name: "service"}

	tests := []struct {
		tlsRoutes     map[types.NamespacedName]*gatewayv1.TLSRoute
		tcpRoutes     map[types.NamespacedName]*gatewayv1.TCPRoute
		udpRoutes     map[types.NamespacedName]*gatewayv1.UDPRoute
		name          string
		listeners     []*Listener
		expectedCount int
	}{
		{
			name: "TCP and UDP routes",
			listeners: []*Listener{
				createTestL4Listener("tcp-listener", 8080, gatewayv1.TCPProtocolType, kinds.TCPRoute),
				createTestL4Listener("udp-listener", 5353, gatewayv1.UDPProtocolType, kinds.UDPRoute),
			},
			tcpRoutes: map[types.NamespacedName]*gatewayv1.TCPRoute{
				{Namespace: testNs, Name: "tcp-route"}: createTestTCPRoute("tcp-route", "service", 8080),
			},
			udpRoutes: map[types.NamespacedName]*gatewayv1.UDPRoute{
				{Namespace: testNs, Name: "udp-route"}: createTestUDPRoute("udp-route", "service", 5353),
			},
			expectedCount: 2,
		},
		{
			name: "TLS, TCP and UDP routes",
			listeners: []*Listener{
				createTestL4Listener("tls-listener", 443, gatewayv1.TLSProtocolType, kinds.TLSRoute),
				createTestL4Listener("tcp-listener", 8080, gatewayv1.TCPProtocolType, kinds.TCPRoute),
				createTestL4Listener("udp-listener", 5353, gatewayv1.UDPProtocolType, kinds.UDPRoute),
			},
			tlsRoutes: map[types.NamespacedName]*gatewayv1.TLSRoute{
				{Namespace: testNs, Name: "tls-route"}: createTestTLSRoute("tls-route", "app.example.com"),
			},
			tcpRoutes: map[types.NamespacedName]*gatewayv1.TCPRoute{
				{Namespace: testNs, Name: "tcp-route"}: createTestTCPRoute("tcp-route", "service", 8080),
			},
			udpRoutes: map[types.NamespacedName]*gatewayv1.UDPRoute{
				{Namespace: testNs, Name: "udp-route"}: createTestUDPRoute("udp-route", "service", 5353),
			},
			expectedCount: 3,
		},
		{
			name: "TCP only",
			listeners: []*Listener{
				createTestL4Listener("tcp-listener", 8080, gatewayv1.TCPProtocolType, kinds.TCPRoute),
			},
			tcpRoutes: map[types.NamespacedName]*gatewayv1.TCPRoute{
				{Namespace: testNs, Name: "tcp-route"}: createTestTCPRoute("tcp-route", "service", 8080),
			},
			expectedCount: 1,
		},
		{
			name: "UDP only",
			listeners: []*Listener{
				createTestL4Listener("udp-listener", 5353, gatewayv1.UDPProtocolType, kinds.UDPRoute),
			},
			udpRoutes: map[types.NamespacedName]*gatewayv1.UDPRoute{
				{Namespace: testNs, Name: "udp-route"}: createTestUDPRoute("udp-route", "service", 5353),
			},
			expectedCount: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			gw := createTestL4Gateway("gateway", tt.listeners...)
			gateways := map[types.NamespacedName]*Gateway{gwNsName: gw}
			services := map[types.NamespacedName]*v1.Service{
				serviceNsName: createTestL4Service("service", 443, 8080, 5353),
			}
			refGrantResolver := newReferenceGrantResolver(nil)

			routes := buildL4RoutesForGateways(
				tt.tlsRoutes,
				tt.tcpRoutes,
				tt.udpRoutes,
				services,
				nil,
				gateways,
				refGrantResolver,
				nil,
			)

			g.Expect(routes).To(HaveLen(tt.expectedCount))

			// Verify TLS route if present
			if tt.tlsRoutes != nil {
				for nsName, expectedRoute := range tt.tlsRoutes {
					route := routes[CreateRouteKeyL4(expectedRoute)]
					g.Expect(route).ToNot(BeNil())
					g.Expect(route.Source).To(Equal(tt.tlsRoutes[nsName]))
					g.Expect(route.RouteType).To(Equal(RouteTypeTLS))
				}
			}

			// Verify TCP route if present
			if tt.tcpRoutes != nil {
				for nsName, expectedRoute := range tt.tcpRoutes {
					route := routes[CreateRouteKeyL4(expectedRoute)]
					g.Expect(route).ToNot(BeNil())
					g.Expect(route.Source).To(Equal(tt.tcpRoutes[nsName]))
					g.Expect(route.RouteType).To(Equal(RouteTypeTCP))
				}
			}

			// Verify UDP route if present
			if tt.udpRoutes != nil {
				for nsName, expectedRoute := range tt.udpRoutes {
					route := routes[CreateRouteKeyL4(expectedRoute)]
					g.Expect(route).ToNot(BeNil())
					g.Expect(route.Source).To(Equal(tt.udpRoutes[nsName]))
					g.Expect(route.RouteType).To(Equal(RouteTypeUDP))
				}
			}
		})
	}
}

func TestTryToAttachL4RouteToListeners_NoAttachableListeners(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	route := &L4Route{
		Spec: L4RouteSpec{
			Hostnames: []gatewayv1.Hostname{"app.example.com"},
		},
		Valid:      true,
		Attachable: true,
	}

	cond, attachable := tryToAttachL4RouteToListeners(
		nil,
		nil,
		route,
		nil,
		map[string]struct{}{},
		"test",
	)
	g.Expect(cond).To(Equal(conditions.NewRouteInvalidListener()))
	g.Expect(attachable).To(BeFalse())
}

func TestBindToListenerL4TCPUDPConflicts(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name                   string
		routeKind              string
		existingRoutes         map[L4RouteKey]*L4Route
		currentRouteName       string
		expectedAllowed        bool
		expectedAttached       bool
		expectedNotConflicting bool
	}{
		{
			name:                   "TCP route - first route attaches successfully",
			routeKind:              "TCPRoute",
			existingRoutes:         map[L4RouteKey]*L4Route{},
			currentRouteName:       "tcp-route-1",
			expectedAllowed:        true,
			expectedAttached:       true,
			expectedNotConflicting: true,
		},
		{
			name:      "TCP route - same route attaches again (idempotent)",
			routeKind: "TCPRoute",
			existingRoutes: map[L4RouteKey]*L4Route{
				{
					NamespacedName: types.NamespacedName{
						Namespace: "test",
						Name:      "tcp-route-1",
					},
					RouteType: RouteTypeTCP,
				}: {},
			},
			currentRouteName:       "tcp-route-1",
			expectedAllowed:        true,
			expectedAttached:       true,
			expectedNotConflicting: true,
		},
		{
			name:      "TCP route - different route conflicts",
			routeKind: "TCPRoute",
			existingRoutes: map[L4RouteKey]*L4Route{
				{
					NamespacedName: types.NamespacedName{
						Namespace: "test",
						Name:      "tcp-route-1",
					},
					RouteType: RouteTypeTCP,
				}: {},
			},
			currentRouteName:       "tcp-route-2",
			expectedAllowed:        true,
			expectedAttached:       true,
			expectedNotConflicting: true,
		},
		{
			name:                   "UDP route - first route attaches successfully",
			routeKind:              "UDPRoute",
			existingRoutes:         map[L4RouteKey]*L4Route{},
			currentRouteName:       "udp-route-1",
			expectedAllowed:        true,
			expectedAttached:       true,
			expectedNotConflicting: true,
		},
		{
			name:      "UDP route - same route attaches again (idempotent)",
			routeKind: "UDPRoute",
			existingRoutes: map[L4RouteKey]*L4Route{
				{
					NamespacedName: types.NamespacedName{
						Namespace: "test",
						Name:      "udp-route-1",
					},
					RouteType: RouteTypeUDP,
				}: {},
			},
			currentRouteName:       "udp-route-1",
			expectedAllowed:        true,
			expectedAttached:       true,
			expectedNotConflicting: true,
		},
		{
			name:      "UDP route - different route conflicts",
			routeKind: "UDPRoute",
			existingRoutes: map[L4RouteKey]*L4Route{
				{
					NamespacedName: types.NamespacedName{
						Namespace: "test",
						Name:      "udp-route-1",
					},
					RouteType: RouteTypeUDP,
				}: {},
			},
			currentRouteName:       "udp-route-2",
			expectedAllowed:        true,
			expectedAttached:       true,
			expectedNotConflicting: true,
		},
		{
			name:      "TLS route - multiple routes can attach (has hostname discriminator)",
			routeKind: "TLSRoute",
			existingRoutes: map[L4RouteKey]*L4Route{
				{
					NamespacedName: types.NamespacedName{
						Namespace: "test",
						Name:      "tls-route-1",
					},
					RouteType: RouteTypeTLS,
				}: {},
			},
			currentRouteName:       "tls-route-2",
			expectedAllowed:        true,
			expectedAttached:       true,
			expectedNotConflicting: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			var routeSource client.Object
			var hostnames []gatewayv1.Hostname
			switch test.routeKind {
			case "TCPRoute":
				tcpRoute := createTestTCPRoute(test.currentRouteName, "", 0)
				tcpRoute.Spec.ParentRefs = nil // clear parent refs for this test
				routeSource = tcpRoute
			case "UDPRoute":
				udpRoute := createTestUDPRoute(test.currentRouteName, "", 0)
				udpRoute.Spec.ParentRefs = nil // clear parent refs for this test
				routeSource = udpRoute
			case "TLSRoute":
				tlsRoute := createTestTLSRoute(test.currentRouteName, "app.example.com")
				tlsRoute.Spec.ParentRefs = nil // clear parent refs for this test
				routeSource = tlsRoute
				hostnames = []gatewayv1.Hostname{"app.example.com"}
			}

			route := &L4Route{
				Source: routeSource,
				Spec: L4RouteSpec{
					Hostnames: hostnames,
				},
			}

			gw := &Gateway{
				Source: &gatewayv1.Gateway{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "test",
						Name:      "gateway",
					},
				},
			}

			// Determine supported kinds based on route type
			var supportedKinds []gatewayv1.RouteGroupKind
			switch test.routeKind {
			case "TCPRoute":
				supportedKinds = []gatewayv1.RouteGroupKind{{Kind: gatewayv1.Kind(kinds.TCPRoute)}}
			case "UDPRoute":
				supportedKinds = []gatewayv1.RouteGroupKind{{Kind: gatewayv1.Kind(kinds.UDPRoute)}}
			case "TLSRoute":
				supportedKinds = []gatewayv1.RouteGroupKind{{Kind: gatewayv1.Kind(kinds.TLSRoute)}}
			}

			listener := &Listener{
				Name: "listener-1",
				Source: gatewayv1.Listener{
					Port: 8080,
					AllowedRoutes: &gatewayv1.AllowedRoutes{
						Namespaces: &gatewayv1.RouteNamespaces{
							From: helpers.GetPointer(gatewayv1.NamespacesFromSame),
						},
					},
				},
				SupportedKinds: supportedKinds,
				L4Routes:       test.existingRoutes,
				Valid:          true,
				GatewayName:    client.ObjectKeyFromObject(gw.Source),
			}

			// Copy existing routes to avoid mutation
			if listener.L4Routes == nil {
				listener.L4Routes = make(map[L4RouteKey]*L4Route)
			}

			refStatus := &ParentRefAttachmentStatus{}

			allowed, attached, notConflicting := bindToListenerL4(
				listener,
				route,
				map[types.NamespacedName]*v1.Namespace{
					{Namespace: "test"}: {},
				},
				map[string]struct{}{},
				refStatus,
				"test",
			)

			g.Expect(allowed).To(Equal(test.expectedAllowed), "allowed mismatch")
			g.Expect(attached).To(Equal(test.expectedAttached), "attached mismatch")
			g.Expect(notConflicting).To(Equal(test.expectedNotConflicting), "notConflicting mismatch")
		})
	}
}

type parentRef struct {
	sectionName     *gatewayv1.SectionName
	parentRefNsName types.NamespacedName
}

func TestIsolateL4Listeners(t *testing.T) {
	t.Parallel()
	gw := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "test",
			Name:      "gateway",
		},
	}

	gw1 := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "test",
			Name:      "gateway1",
		},
	}

	// ListenerSet objects for testing ListenerSet listener isolation
	ls := types.NamespacedName{
		Namespace: "test",
		Name:      "listenerset",
	}

	createTLSRouteWithSectionNameAndPort := func(
		name string,
		parentRef []parentRef,
		ns string,
		hostnames ...gatewayv1.Hostname,
	) *gatewayv1.TLSRoute {
		var parentRefs []gatewayv1.ParentReference
		for _, p := range parentRef {
			parentRefs = append(parentRefs, gatewayv1.ParentReference{
				Name:        gatewayv1.ObjectName(p.parentRefNsName.Name),
				SectionName: p.sectionName,
			})
		}
		return &gatewayv1.TLSRoute{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: ns,
				Name:      name,
			},
			Spec: gatewayv1.TLSRouteSpec{
				CommonRouteSpec: gatewayv1.CommonRouteSpec{
					ParentRefs: parentRefs,
				},
				Hostnames: hostnames,
			},
		}
	}

	routeHostnames := []gatewayv1.Hostname{"bar.com", "*.example.com", "*.foo.example.com", "abc.foo.example.com"}
	tr1 := createTLSRouteWithSectionNameAndPort(
		"tr1",
		[]parentRef{
			{
				parentRefNsName: client.ObjectKeyFromObject(gw),
				sectionName:     helpers.GetPointer[gatewayv1.SectionName]("empty-hostname"),
			},
		},
		"test",
		routeHostnames...,
	)
	tr2 := createTLSRouteWithSectionNameAndPort(
		"tr2",
		[]parentRef{
			{
				parentRefNsName: client.ObjectKeyFromObject(gw),
				sectionName:     helpers.GetPointer[gatewayv1.SectionName]("wildcard-example-com"),
			},
		},
		"test",
		routeHostnames...,
	)
	tr3 := createTLSRouteWithSectionNameAndPort(
		"tr3",
		[]parentRef{
			{
				parentRefNsName: client.ObjectKeyFromObject(gw),
				sectionName:     helpers.GetPointer[gatewayv1.SectionName]("foo-wildcard-example-com"),
			},
		},
		"test",
		routeHostnames...,
	)
	tr4 := createTLSRouteWithSectionNameAndPort(
		"tr4",
		[]parentRef{
			{
				parentRefNsName: client.ObjectKeyFromObject(gw),
				sectionName:     helpers.GetPointer[gatewayv1.SectionName]("abc-com"),
			},
		},
		"test",
		routeHostnames...,
	)
	tr5 := createTLSRouteWithSectionNameAndPort(
		"tr5",
		[]parentRef{
			{
				parentRefNsName: client.ObjectKeyFromObject(gw),
				sectionName:     helpers.GetPointer[gatewayv1.SectionName]("no-match"),
			},
		},
		"test",
		routeHostnames...,
	)

	createL4RoutewithAcceptedHostnames := func(
		source *gatewayv1.TLSRoute,
		listenersAttachment []ListenerAttachmentStatus,
		hostnames []gatewayv1.Hostname,
		sectionName *gatewayv1.SectionName,
	) *L4Route {
		return &L4Route{
			Source: source,
			Spec: L4RouteSpec{
				Hostnames: hostnames,
			},
			ParentRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Idx:            0,
					SectionName:    sectionName,
					Attachment: &ParentRefAttachmentStatus{
						Listeners: listenersAttachment,
						Attached:  true,
					},
				},
			},
		}
	}

	createL4RouteWithListenerSetParentRef := func(
		source *gatewayv1.TLSRoute,
		listenersAttachment []ListenerAttachmentStatus,
		hostnames []gatewayv1.Hostname,
		sectionName *gatewayv1.SectionName,
		listenerSetNsName types.NamespacedName,
	) *L4Route {
		return &L4Route{
			Source: source,
			Spec: L4RouteSpec{
				Hostnames: hostnames,
			},
			ParentRefs: []ParentRef{
				{
					NamespacedName: listenerSetNsName,
					Idx:            0,
					SectionName:    sectionName,
					Attachment: &ParentRefAttachmentStatus{
						Listeners: listenersAttachment,
						Attached:  true,
					},
				},
			},
		}
	}

	createL4RouteWithParentRef := func(
		source *gatewayv1.TLSRoute,
		parentRef ParentRef,
		hostnames []gatewayv1.Hostname,
	) *L4Route {
		return &L4Route{
			Source: source,
			Spec: L4RouteSpec{
				Hostnames: hostnames,
			},
			ParentRefs: []ParentRef{parentRef},
		}
	}

	listenersAttachmentEmptyHostname := []ListenerAttachmentStatus{
		{
			Key:  CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "empty-hostname"),
			Port: 80,
			AcceptedHostnames: []string{
				"bar.com", "*.example.com", "*.foo.example.com", "abc.foo.example.com",
			},
		},
	}
	acceptedHostnamesWildcardExample := []ListenerAttachmentStatus{
		{
			Key:  CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "wildcard-example-com"),
			Port: 80,
			AcceptedHostnames: []string{
				"*.example.com", "*.foo.example.com", "abc.foo.example.com",
			},
		},
	}

	acceptedHostnamesFooWildcardExample := []ListenerAttachmentStatus{
		{
			Key:  CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "foo-wildcard-example-com"),
			Port: 80,
			AcceptedHostnames: []string{
				"*.foo.example.com", "abc.foo.example.com",
			},
		},
	}

	acceptedHostnamesAbcCom := []ListenerAttachmentStatus{
		{
			Key:  CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "abc-com"),
			Port: 80,
			AcceptedHostnames: []string{
				"abc.foo.example.com",
			},
		},
	}
	acceptedHostnamesNoMatch := []ListenerAttachmentStatus{
		{
			Key:               CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "no-match"),
			Port:              80,
			AcceptedHostnames: []string{},
		},
	}

	routesHostnameIntersection := []*L4Route{
		createL4RoutewithAcceptedHostnames(
			tr1, listenersAttachmentEmptyHostname,
			routeHostnames,
			helpers.GetPointer[gatewayv1.SectionName]("empty-hostname"),
		),
		createL4RoutewithAcceptedHostnames(
			tr2,
			acceptedHostnamesWildcardExample,
			routeHostnames,
			helpers.GetPointer[gatewayv1.SectionName]("wildcard-example-com"),
		),
		createL4RoutewithAcceptedHostnames(
			tr3,
			acceptedHostnamesFooWildcardExample,
			routeHostnames,
			helpers.GetPointer[gatewayv1.SectionName]("foo-wildcard-example-com"),
		),
		createL4RoutewithAcceptedHostnames(
			tr4,
			acceptedHostnamesAbcCom,
			routeHostnames,
			helpers.GetPointer[gatewayv1.SectionName]("abc-com"),
		),
		createL4RoutewithAcceptedHostnames(
			tr5,
			acceptedHostnamesNoMatch,
			routeHostnames,
			helpers.GetPointer[gatewayv1.SectionName]("no-match"),
		),
	}

	listenerMapHostnameIntersection := map[string]hostPort{
		CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "empty-hostname"): {
			hostname:        "",
			port:            80,
			parentRefNsName: client.ObjectKeyFromObject(gw),
		},
		CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "wildcard-example-com"): {
			hostname:        "*.example.com",
			port:            80,
			parentRefNsName: client.ObjectKeyFromObject(gw),
		},
		CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "foo-wildcard-example-com"): {
			hostname:        "*.foo.example.com",
			port:            80,
			parentRefNsName: client.ObjectKeyFromObject(gw),
		},
		CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "abc-com"): {
			hostname:        "abc.foo.example.com",
			port:            80,
			parentRefNsName: client.ObjectKeyFromObject(gw),
		},
		CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "no-match"): {
			hostname:        "no-match.cafe.com",
			port:            80,
			parentRefNsName: client.ObjectKeyFromObject(gw),
		},
	}

	expectedResultHostnameIntersection := map[string][]ParentRef{
		"tr1": {
			{
				NamespacedName: client.ObjectKeyFromObject(gw),
				Idx:            0,
				SectionName:    tr1.Spec.ParentRefs[0].SectionName,
				Attachment: &ParentRefAttachmentStatus{
					Listeners: []ListenerAttachmentStatus{
						{
							Key: CreateParentRefListenerKey(
								client.ObjectKeyFromObject(gw),
								"empty-hostname",
							),
							Port: 80,
							AcceptedHostnames: []string{
								"bar.com",
							},
						},
					},
					Attached: true,
				},
			},
		},
		"tr2": {
			{
				NamespacedName: client.ObjectKeyFromObject(gw),
				Idx:            0,
				SectionName:    tr2.Spec.ParentRefs[0].SectionName,
				Attachment: &ParentRefAttachmentStatus{
					Listeners: []ListenerAttachmentStatus{
						{
							Key: CreateParentRefListenerKey(
								client.ObjectKeyFromObject(gw),
								"wildcard-example-com",
							),
							Port: 80,
							AcceptedHostnames: []string{
								"*.example.com",
							},
						},
					},
					Attached: true,
				},
			},
		},
		"tr3": {
			{
				NamespacedName: client.ObjectKeyFromObject(gw),
				Idx:            0,
				SectionName:    tr3.Spec.ParentRefs[0].SectionName,
				Attachment: &ParentRefAttachmentStatus{
					Listeners: []ListenerAttachmentStatus{
						{
							Key: CreateParentRefListenerKey(
								client.ObjectKeyFromObject(gw),
								"foo-wildcard-example-com",
							),
							Port: 80,
							AcceptedHostnames: []string{
								"*.foo.example.com",
							},
						},
					},
					Attached: true,
				},
			},
		},
		"tr4": {
			{
				NamespacedName: client.ObjectKeyFromObject(gw),
				Idx:            0,
				SectionName:    tr4.Spec.ParentRefs[0].SectionName,
				Attachment: &ParentRefAttachmentStatus{
					Listeners: []ListenerAttachmentStatus{
						{
							Key: CreateParentRefListenerKey(
								client.ObjectKeyFromObject(gw),
								"abc-com",
							),
							Port: 80,
							AcceptedHostnames: []string{
								"abc.foo.example.com",
							},
						},
					},
					Attached: true,
				},
			},
		},
		"tr5": {
			{
				NamespacedName: client.ObjectKeyFromObject(gw),
				Idx:            0,
				SectionName:    tr5.Spec.ParentRefs[0].SectionName,
				Attachment: &ParentRefAttachmentStatus{
					Listeners: []ListenerAttachmentStatus{
						{
							Key: CreateParentRefListenerKey(
								client.ObjectKeyFromObject(gw),
								"no-match",
							),
							Port:              80,
							AcceptedHostnames: []string{},
						},
					},
					Attached: true,
				},
			},
		},
	}

	routeHostnameNoSectionName := []gatewayv1.Hostname{"tea.example.com", "coffee.example.com", "flavor.example.com"}
	tlsCoffeeRoute := createTLSRouteWithSectionNameAndPort(
		"tls_coffee",
		nil,
		"test",
		routeHostnameNoSectionName...,
	)

	tlsTeaRoute := createTLSRouteWithSectionNameAndPort(
		"tls_tea",
		nil,
		"test",
		routeHostnameNoSectionName...,
	)

	tlsFlavorRoute := createTLSRouteWithSectionNameAndPort(
		"tls_flavor",
		nil,
		"test",
		routeHostnameNoSectionName...,
	)

	acceptedHostnamesNoSectionName := []ListenerAttachmentStatus{
		{
			Key: CreateParentRefListenerKey(
				client.ObjectKeyFromObject(gw),
				"tls_coffee",
			),
			Port: 443,
			AcceptedHostnames: []string{
				"coffee.example.com",
			},
		},
		{
			Key: CreateParentRefListenerKey(
				client.ObjectKeyFromObject(gw1),
				"tls_tea",
			),
			Port: 443,
			AcceptedHostnames: []string{
				"tea.example.com",
			},
		},
		{
			Key: CreateParentRefListenerKey(
				client.ObjectKeyFromObject(gw),
				"tls_flavor",
			),
			Port: 443,
			AcceptedHostnames: []string{
				"flavor.example.com",
			},
		},
	}

	routeHostname := []gatewayv1.Hostname{"coffee.example.com", "flavor.example.com"}

	acceptedHostanamesMultipleGateways := []ListenerAttachmentStatus{
		{
			Key:  CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "tls_coffee"),
			Port: 443,
			AcceptedHostnames: []string{
				"coffee.example.com",
				"flavor.example.com",
			},
		},
		{
			Key:  CreateParentRefListenerKey(client.ObjectKeyFromObject(gw1), "tls_flavor"),
			Port: 443,
			AcceptedHostnames: []string{
				"coffee.example.com",
				"flavor.example.com",
			},
		},
	}

	tlsCoffeeRoute1 := createTLSRouteWithSectionNameAndPort(
		"tls_coffee",
		[]parentRef{
			{
				parentRefNsName: client.ObjectKeyFromObject(gw),
				sectionName:     helpers.GetPointer[gatewayv1.SectionName]("wildcard-example-com"),
			},
			{
				parentRefNsName: client.ObjectKeyFromObject(gw1),
				sectionName:     helpers.GetPointer[gatewayv1.SectionName]("wildcard-example-com"),
			},
		},
		"test",
		routeHostname...,
	)

	tlsFlavorRoute1 := createTLSRouteWithSectionNameAndPort(
		"tls_flavor",
		[]parentRef{
			{
				parentRefNsName: client.ObjectKeyFromObject(gw),
				sectionName:     helpers.GetPointer[gatewayv1.SectionName]("wildcard-example-com"),
			},
			{
				parentRefNsName: client.ObjectKeyFromObject(gw1),
				sectionName:     helpers.GetPointer[gatewayv1.SectionName]("wildcard-example-com"),
			},
		},
		"test",
		routeHostname...,
	)

	tlsCollectorRoute := createTLSRouteWithSectionNameAndPort(
		"tls_collector",
		[]parentRef{
			{
				parentRefNsName: client.ObjectKeyFromObject(gw),
				sectionName:     helpers.GetPointer[gatewayv1.SectionName]("tls-4317"),
			},
		},
		"test",
		"collector.example.com",
	)

	sameGatewayShadowHostnames := []gatewayv1.Hostname{"api.example.com", "web.example.com"}
	gwShadowRouteSource := createTLSRouteWithSectionNameAndPort(
		"tls-gw-shadow-route",
		[]parentRef{
			{
				parentRefNsName: client.ObjectKeyFromObject(gw),
				sectionName:     helpers.GetPointer[gatewayv1.SectionName]("wildcard-listener"),
			},
		},
		"test",
		sameGatewayShadowHostnames...,
	)
	lsShadowRouteSource := createTLSRouteWithSectionNameAndPort(
		"tls-ls-shadow-route",
		[]parentRef{
			{
				parentRefNsName: ls,
				sectionName:     helpers.GetPointer[gatewayv1.SectionName]("api-listener"),
			},
		},
		"test",
		sameGatewayShadowHostnames...,
	)
	otherGwShadowRouteSource := createTLSRouteWithSectionNameAndPort(
		"tls-other-gw-shadow-route",
		[]parentRef{
			{
				parentRefNsName: client.ObjectKeyFromObject(gw1),
				sectionName:     helpers.GetPointer[gatewayv1.SectionName]("wildcard-listener"),
			},
		},
		"test",
		sameGatewayShadowHostnames...,
	)

	sameGatewayRoutes := []*L4Route{
		createL4RouteWithParentRef(
			gwShadowRouteSource,
			ParentRef{
				NamespacedName: client.ObjectKeyFromObject(gw),
				GatewayNsName:  client.ObjectKeyFromObject(gw),
				Idx:            0,
				SectionName:    helpers.GetPointer[gatewayv1.SectionName]("wildcard-listener"),
				Attachment: &ParentRefAttachmentStatus{
					Listeners: []ListenerAttachmentStatus{
						{
							Key:               CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "wildcard-listener"),
							Port:              443,
							AcceptedHostnames: []string{"api.example.com", "web.example.com"},
						},
					},
					Attached: true,
				},
			},
			sameGatewayShadowHostnames,
		),
		createL4RouteWithParentRef(
			lsShadowRouteSource,
			ParentRef{
				NamespacedName: ls,
				GatewayNsName:  client.ObjectKeyFromObject(gw),
				Idx:            0,
				SectionName:    helpers.GetPointer[gatewayv1.SectionName]("api-listener"),
				Attachment: &ParentRefAttachmentStatus{
					Listeners: []ListenerAttachmentStatus{
						{
							Key:               CreateParentRefListenerKey(ls, "api-listener"),
							Port:              443,
							AcceptedHostnames: []string{"api.example.com"},
						},
					},
					Attached: true,
				},
			},
			sameGatewayShadowHostnames,
		),
	}
	sameGatewayListenerMap := map[string]hostPort{
		CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "wildcard-listener"): {
			hostname:        "*.example.com",
			port:            443,
			parentRefNsName: client.ObjectKeyFromObject(gw),
			gatewayNsName:   client.ObjectKeyFromObject(gw),
		},
		CreateParentRefListenerKey(ls, "api-listener"): {
			hostname:        "api.example.com",
			port:            443,
			parentRefNsName: ls,
			gatewayNsName:   client.ObjectKeyFromObject(gw),
		},
	}

	unrelatedGatewayRoutes := []*L4Route{
		createL4RouteWithParentRef(
			gwShadowRouteSource,
			ParentRef{
				NamespacedName: client.ObjectKeyFromObject(gw),
				GatewayNsName:  client.ObjectKeyFromObject(gw),
				Idx:            0,
				SectionName:    helpers.GetPointer[gatewayv1.SectionName]("wildcard-listener"),
				Attachment: &ParentRefAttachmentStatus{
					Listeners: []ListenerAttachmentStatus{
						{
							Key:               CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "wildcard-listener"),
							Port:              443,
							AcceptedHostnames: []string{"api.example.com", "web.example.com"},
						},
					},
					Attached: true,
				},
			},
			sameGatewayShadowHostnames,
		),
		createL4RouteWithParentRef(
			otherGwShadowRouteSource,
			ParentRef{
				NamespacedName: client.ObjectKeyFromObject(gw1),
				GatewayNsName:  client.ObjectKeyFromObject(gw1),
				Idx:            0,
				SectionName:    helpers.GetPointer[gatewayv1.SectionName]("wildcard-listener"),
				Attachment: &ParentRefAttachmentStatus{
					Listeners: []ListenerAttachmentStatus{
						{
							Key: CreateParentRefListenerKey(
								client.ObjectKeyFromObject(gw1),
								"api-listener",
							),
							Port:              443,
							AcceptedHostnames: []string{"api.example.com"},
						},
					},
					Attached: true,
				},
			},
			sameGatewayShadowHostnames,
		),
	}
	unrelatedGatewayListenerMap := map[string]hostPort{
		CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "wildcard-listener"): {
			hostname:        "*.example.com",
			port:            443,
			parentRefNsName: client.ObjectKeyFromObject(gw),
			gatewayNsName:   client.ObjectKeyFromObject(gw),
		},
		CreateParentRefListenerKey(client.ObjectKeyFromObject(gw1), "api-listener"): {
			hostname:        "api.example.com",
			port:            443,
			parentRefNsName: client.ObjectKeyFromObject(gw1),
			gatewayNsName:   client.ObjectKeyFromObject(gw1),
		},
	}

	tests := []struct {
		expectedResult map[string][]ParentRef
		listenerMap    map[string]hostPort
		name           string
		routes         []*L4Route
	}{
		{
			name:           "isolate listeners based on hostname intersection for different routes",
			routes:         routesHostnameIntersection,
			listenerMap:    listenerMapHostnameIntersection,
			expectedResult: expectedResultHostnameIntersection,
		},
		{
			name: "no isolation for listeners with same hostname, different ports",
			routes: []*L4Route{
				createL4RoutewithAcceptedHostnames(
					tlsCollectorRoute,
					[]ListenerAttachmentStatus{
						{
							Key:               CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "tls-4317"),
							Port:              4317,
							AcceptedHostnames: []string{"collector.example.com"},
						},
					},
					[]gatewayv1.Hostname{"collector.example.com"},
					helpers.GetPointer[gatewayv1.SectionName]("tls-4317"),
				),
			},
			listenerMap: map[string]hostPort{
				CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "tls-4317"): {
					hostname:        "collector.example.com",
					port:            4317,
					parentRefNsName: client.ObjectKeyFromObject(gw),
				},
				CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "tls-4318"): {
					hostname:        "collector.example.com",
					port:            4318,
					parentRefNsName: client.ObjectKeyFromObject(gw),
				},
				CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "tls-4320"): {
					hostname:        "collector.example.com",
					port:            4320,
					parentRefNsName: client.ObjectKeyFromObject(gw),
				},
			},
			expectedResult: map[string][]ParentRef{
				"tls_collector": {
					{
						NamespacedName: client.ObjectKeyFromObject(gw),
						Idx:            0,
						SectionName:    tlsCollectorRoute.Spec.ParentRefs[0].SectionName,
						Attachment: &ParentRefAttachmentStatus{
							Listeners: []ListenerAttachmentStatus{
								{
									Key:               CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "tls-4317"),
									Port:              4317,
									AcceptedHostnames: []string{"collector.example.com"},
								},
							},
							Attached: true,
						},
					},
				},
			},
		},
		{
			name: "no listener isolation for routes with no section name, attaches to all listeners",
			routes: []*L4Route{
				createL4RoutewithAcceptedHostnames(
					tlsCoffeeRoute,
					acceptedHostnamesNoSectionName,
					routeHostnameNoSectionName,
					nil, // no section name
				),
				createL4RoutewithAcceptedHostnames(
					tlsTeaRoute,
					acceptedHostnamesNoSectionName,
					routeHostnameNoSectionName,
					nil, // no section name
				),
				createL4RoutewithAcceptedHostnames(
					tlsFlavorRoute,
					acceptedHostnamesNoSectionName,
					routeHostnameNoSectionName,
					nil, // no section name
				),
			},
			listenerMap: map[string]hostPort{
				"tls_coffee,test,gateway": {hostname: "coffee.example.com", port: 443},
				"tls_tea,test,gateway":    {hostname: "tea.example.com", port: 443},
				"tls_flavor,test,gateway": {hostname: "flavor.example.com", port: 443},
			},
			expectedResult: map[string][]ParentRef{
				"tls_coffee": {
					{
						NamespacedName: client.ObjectKeyFromObject(gw),
						Idx:            0,
						Attachment: &ParentRefAttachmentStatus{
							Listeners: []ListenerAttachmentStatus{
								{
									Key: CreateParentRefListenerKey(
										client.ObjectKeyFromObject(gw),
										"tls_coffee",
									),
									Port: 443,
									AcceptedHostnames: []string{
										"coffee.example.com",
									},
								},
								{
									Key: CreateParentRefListenerKey(
										client.ObjectKeyFromObject(gw1),
										"tls_tea",
									),
									Port: 443,
									AcceptedHostnames: []string{
										"tea.example.com",
									},
								},
								{
									Key: CreateParentRefListenerKey(
										client.ObjectKeyFromObject(gw),
										"tls_flavor",
									),
									Port: 443,
									AcceptedHostnames: []string{
										"flavor.example.com",
									},
								},
							},
							Attached: true,
						},
					},
				},
				"tls_tea": {
					{
						NamespacedName: client.ObjectKeyFromObject(gw),
						Idx:            0,
						Attachment: &ParentRefAttachmentStatus{
							Listeners: []ListenerAttachmentStatus{
								{
									Key: CreateParentRefListenerKey(
										client.ObjectKeyFromObject(gw),
										"tls_coffee",
									),
									Port: 443,
									AcceptedHostnames: []string{
										"coffee.example.com",
									},
								},
								{
									Key: CreateParentRefListenerKey(
										client.ObjectKeyFromObject(gw1),
										"tls_tea",
									),
									Port: 443,
									AcceptedHostnames: []string{
										"tea.example.com",
									},
								},
								{
									Key: CreateParentRefListenerKey(
										client.ObjectKeyFromObject(gw),
										"tls_flavor",
									),
									Port: 443,
									AcceptedHostnames: []string{
										"flavor.example.com",
									},
								},
							},
							Attached: true,
						},
					},
				},
				"tls_flavor": {
					{
						NamespacedName: client.ObjectKeyFromObject(gw),
						Idx:            0,
						Attachment: &ParentRefAttachmentStatus{
							Listeners: []ListenerAttachmentStatus{
								{
									Key: CreateParentRefListenerKey(
										client.ObjectKeyFromObject(gw),
										"tls_coffee",
									),
									Port: 443,
									AcceptedHostnames: []string{
										"coffee.example.com",
									},
								},
								{
									Key: CreateParentRefListenerKey(
										client.ObjectKeyFromObject(gw1),
										"tls_tea",
									),
									Port: 443,
									AcceptedHostnames: []string{
										"tea.example.com",
									},
								},
								{
									Key: CreateParentRefListenerKey(
										client.ObjectKeyFromObject(gw),
										"tls_flavor",
									),
									Port: 443,
									AcceptedHostnames: []string{
										"flavor.example.com",
									},
								},
							},
							Attached: true,
						},
					},
				},
			},
		},
		{
			name: "no listener isolation for routes with overlapping hostnames but different gateways",
			routes: []*L4Route{
				{
					Source: tlsCoffeeRoute1,
					Spec: L4RouteSpec{
						Hostnames: routeHostname,
					},
					ParentRefs: []ParentRef{
						{
							NamespacedName: client.ObjectKeyFromObject(gw),
							Idx:            0,
							SectionName:    helpers.GetPointer[gatewayv1.SectionName]("wildcard-example-com"),
							Attachment: &ParentRefAttachmentStatus{
								Listeners: acceptedHostanamesMultipleGateways,
								Attached:  true,
							},
						},
						{
							NamespacedName: client.ObjectKeyFromObject(gw),
							Idx:            0,
							SectionName:    helpers.GetPointer[gatewayv1.SectionName]("wildcard-example-com"),
							Attachment: &ParentRefAttachmentStatus{
								Listeners: acceptedHostanamesMultipleGateways,
								Attached:  true,
							},
						},
					},
				},
				{
					Source: tlsFlavorRoute1,
					Spec: L4RouteSpec{
						Hostnames: routeHostname,
					},
					ParentRefs: []ParentRef{
						{
							NamespacedName: client.ObjectKeyFromObject(gw),
							Idx:            0,
							SectionName:    helpers.GetPointer[gatewayv1.SectionName]("wildcard-example-com"),
							Attachment: &ParentRefAttachmentStatus{
								Listeners: acceptedHostanamesMultipleGateways,
								Attached:  true,
							},
						},
						{
							NamespacedName: client.ObjectKeyFromObject(gw),
							Idx:            0,
							SectionName:    helpers.GetPointer[gatewayv1.SectionName]("wildcard-example-com"),
							Attachment: &ParentRefAttachmentStatus{
								Listeners: acceptedHostanamesMultipleGateways,
								Attached:  true,
							},
						},
					},
				},
			},
			listenerMap: map[string]hostPort{
				"wildcard-example-com,test,gateway": {
					hostname:        "*.example.com",
					port:            443,
					parentRefNsName: client.ObjectKeyFromObject(gw),
				},
				"wildcard-example-com,test,gateway1": {
					hostname:        "*.example.com",
					port:            443,
					parentRefNsName: client.ObjectKeyFromObject(gw),
				},
			},
			expectedResult: map[string][]ParentRef{
				"tls_coffee": {
					{
						NamespacedName: client.ObjectKeyFromObject(gw),
						Idx:            0,
						SectionName:    tlsCoffeeRoute1.Spec.ParentRefs[0].SectionName,
						Attachment: &ParentRefAttachmentStatus{
							Listeners: []ListenerAttachmentStatus{
								{
									Key: CreateParentRefListenerKey(
										client.ObjectKeyFromObject(gw),
										"tls_coffee",
									),
									Port: 443,
									AcceptedHostnames: []string{
										"coffee.example.com", "flavor.example.com",
									},
								},
								{
									Key: CreateParentRefListenerKey(
										client.ObjectKeyFromObject(gw1),
										"tls_flavor",
									),
									Port: 443,
									AcceptedHostnames: []string{
										"coffee.example.com", "flavor.example.com",
									},
								},
							},
							Attached: true,
						},
					},
					{
						NamespacedName: client.ObjectKeyFromObject(gw),
						Idx:            0,
						SectionName:    tlsCoffeeRoute1.Spec.ParentRefs[0].SectionName,
						Attachment: &ParentRefAttachmentStatus{
							Listeners: []ListenerAttachmentStatus{
								{
									Key: CreateParentRefListenerKey(
										client.ObjectKeyFromObject(gw),
										"tls_coffee",
									),
									Port: 443,
									AcceptedHostnames: []string{
										"coffee.example.com", "flavor.example.com",
									},
								},
								{
									Key: CreateParentRefListenerKey(
										client.ObjectKeyFromObject(gw1),
										"tls_flavor",
									),
									Port: 443,
									AcceptedHostnames: []string{
										"coffee.example.com", "flavor.example.com",
									},
								},
							},
							Attached: true,
						},
					},
				},
				"tls_flavor": {
					{
						NamespacedName: client.ObjectKeyFromObject(gw),
						Idx:            0,
						SectionName:    tlsFlavorRoute1.Spec.ParentRefs[0].SectionName,
						Attachment: &ParentRefAttachmentStatus{
							Listeners: []ListenerAttachmentStatus{
								{
									Key: CreateParentRefListenerKey(
										client.ObjectKeyFromObject(gw),
										"tls_coffee",
									),
									Port: 443,
									AcceptedHostnames: []string{
										"coffee.example.com", "flavor.example.com",
									},
								},
								{
									Key: CreateParentRefListenerKey(
										client.ObjectKeyFromObject(gw1),
										"tls_flavor",
									),
									Port: 443,
									AcceptedHostnames: []string{
										"coffee.example.com", "flavor.example.com",
									},
								},
							},
							Attached: true,
						},
					},
					{
						NamespacedName: client.ObjectKeyFromObject(gw),
						Idx:            0,
						SectionName:    tlsCoffeeRoute1.Spec.ParentRefs[0].SectionName,
						Attachment: &ParentRefAttachmentStatus{
							Listeners: []ListenerAttachmentStatus{
								{
									Key: CreateParentRefListenerKey(
										client.ObjectKeyFromObject(gw),
										"tls_coffee",
									),
									Port: 443,
									AcceptedHostnames: []string{
										"coffee.example.com", "flavor.example.com",
									},
								},
								{
									Key: CreateParentRefListenerKey(
										client.ObjectKeyFromObject(gw1),
										"tls_flavor",
									),
									Port: 443,
									AcceptedHostnames: []string{
										"coffee.example.com", "flavor.example.com",
									},
								},
							},
							Attached: true,
						},
					},
				},
			},
		},
		{
			name: "no listener isolation between Gateway and ListenerSet with same hostname and port, " +
				"associated with different parentRefs",
			routes: []*L4Route{
				createL4RoutewithAcceptedHostnames(
					&gatewayv1.TLSRoute{
						ObjectMeta: metav1.ObjectMeta{
							Namespace: "test",
							Name:      "gw-route",
						},
					},
					[]ListenerAttachmentStatus{
						{
							Key:  CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "wildcard-listener"),
							Port: 443,
							AcceptedHostnames: []string{
								"web.example.com", "api.example.com",
							},
						},
					},
					[]gatewayv1.Hostname{"web.example.com", "api.example.com"},
					helpers.GetPointer[gatewayv1.SectionName]("wildcard-listener"),
				),
				createL4RouteWithListenerSetParentRef(
					&gatewayv1.TLSRoute{
						ObjectMeta: metav1.ObjectMeta{
							Namespace: "test",
							Name:      "ls-route",
						},
					},
					[]ListenerAttachmentStatus{
						{
							Key:  CreateParentRefListenerKey(ls, "wildcard-listener"),
							Port: 443,
							AcceptedHostnames: []string{
								"web.example.com", "api.example.com",
							},
						},
					},
					[]gatewayv1.Hostname{"web.example.com", "api.example.com"},
					helpers.GetPointer[gatewayv1.SectionName]("wildcard-listener"),
					ls,
				),
			},
			listenerMap: map[string]hostPort{
				CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "wildcard-listener"): {
					hostname:        "*.example.com",
					port:            443,
					parentRefNsName: client.ObjectKeyFromObject(gw),
				},
				CreateParentRefListenerKey(ls, "wildcard-listener"): {
					hostname:        "*.example.com",
					port:            443,
					parentRefNsName: ls,
				},
			},
			expectedResult: map[string][]ParentRef{
				"gw-route": {
					{
						NamespacedName: client.ObjectKeyFromObject(gw),
						Idx:            0,
						SectionName:    helpers.GetPointer[gatewayv1.SectionName]("wildcard-listener"),
						Attachment: &ParentRefAttachmentStatus{
							Listeners: []ListenerAttachmentStatus{
								{
									Key:  CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "wildcard-listener"),
									Port: 443,
									AcceptedHostnames: []string{
										"web.example.com", "api.example.com",
									},
								},
							},
							Attached: true,
						},
					},
				},
				"ls-route": {
					{
						NamespacedName: ls,
						Idx:            0,
						SectionName:    helpers.GetPointer[gatewayv1.SectionName]("wildcard-listener"),
						Attachment: &ParentRefAttachmentStatus{
							Listeners: []ListenerAttachmentStatus{
								{
									Key:  CreateParentRefListenerKey(ls, "wildcard-listener"),
									Port: 443,
									AcceptedHostnames: []string{
										"web.example.com", "api.example.com",
									},
								},
							},
							Attached: true,
						},
					},
				},
			},
		},
		{
			name: "isolate listeners based on hostname intersection for ListenerSet routes",
			routes: []*L4Route{
				createL4RouteWithListenerSetParentRef(
					&gatewayv1.TLSRoute{
						ObjectMeta: metav1.ObjectMeta{
							Namespace: "test",
							Name:      "ls-route1",
						},
					},
					[]ListenerAttachmentStatus{
						{
							Key:  CreateParentRefListenerKey(ls, "wildcard-listener"),
							Port: 443,
							AcceptedHostnames: []string{
								"web.example.com", "api.example.com",
							},
						},
					},
					[]gatewayv1.Hostname{"api.example.com", "web.example.com"}, // Same hostnames as route2
					helpers.GetPointer[gatewayv1.SectionName]("wildcard-listener"),
					ls,
				),
				createL4RouteWithListenerSetParentRef(
					&gatewayv1.TLSRoute{
						ObjectMeta: metav1.ObjectMeta{
							Namespace: "test",
							Name:      "ls-route2",
						},
					},
					[]ListenerAttachmentStatus{
						{
							Key:  CreateParentRefListenerKey(ls, "api-listener"),
							Port: 443,
							AcceptedHostnames: []string{
								"api.example.com", // Only api.example.com since listener hostname is "api.example.com"
							},
						},
					},
					[]gatewayv1.Hostname{"api.example.com", "web.example.com"}, // Same hostnames as route1
					helpers.GetPointer[gatewayv1.SectionName]("api-listener"),
					ls,
				),
			},
			listenerMap: map[string]hostPort{
				CreateParentRefListenerKey(ls, "wildcard-listener"): {
					hostname:        "*.example.com",
					port:            443,
					parentRefNsName: ls,
				},
				CreateParentRefListenerKey(ls, "api-listener"): {
					hostname:        "api.example.com",
					port:            443,
					parentRefNsName: ls,
				},
			},
			expectedResult: map[string][]ParentRef{
				"ls-route1": {
					{
						NamespacedName: ls,
						Idx:            0,
						SectionName:    helpers.GetPointer[gatewayv1.SectionName]("wildcard-listener"),
						Attachment: &ParentRefAttachmentStatus{
							Listeners: []ListenerAttachmentStatus{
								{
									Key:  CreateParentRefListenerKey(ls, "wildcard-listener"),
									Port: 443,
									AcceptedHostnames: []string{
										"web.example.com", // Isolation removes "api.example.com" conflict
									},
								},
							},
							Attached: true,
						},
					},
				},
				"ls-route2": {
					{
						NamespacedName: ls,
						Idx:            0,
						SectionName:    helpers.GetPointer[gatewayv1.SectionName]("api-listener"),
						Attachment: &ParentRefAttachmentStatus{
							Listeners: []ListenerAttachmentStatus{
								{
									Key:  CreateParentRefListenerKey(ls, "api-listener"),
									Port: 443,
									AcceptedHostnames: []string{
										"api.example.com", // Keeps only what this listener accepts
									},
								},
							},
							Attached: true,
						},
					},
				},
			},
		},
		{
			name:        "isolate Gateway and ListenerSet listeners attached to the same Gateway",
			routes:      sameGatewayRoutes,
			listenerMap: sameGatewayListenerMap,
			expectedResult: map[string][]ParentRef{
				"tls-gw-shadow-route": {
					{
						NamespacedName: client.ObjectKeyFromObject(gw),
						GatewayNsName:  client.ObjectKeyFromObject(gw),
						Idx:            0,
						SectionName:    helpers.GetPointer[gatewayv1.SectionName]("wildcard-listener"),
						Attachment: &ParentRefAttachmentStatus{
							Listeners: []ListenerAttachmentStatus{
								{
									Key:               CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "wildcard-listener"),
									Port:              443,
									AcceptedHostnames: []string{"web.example.com"},
								},
							},
							Attached: true,
						},
					},
				},
				"tls-ls-shadow-route": {
					{
						NamespacedName: ls,
						GatewayNsName:  client.ObjectKeyFromObject(gw),
						Idx:            0,
						SectionName:    helpers.GetPointer[gatewayv1.SectionName]("api-listener"),
						Attachment: &ParentRefAttachmentStatus{
							Listeners: []ListenerAttachmentStatus{
								{
									Key:               CreateParentRefListenerKey(ls, "api-listener"),
									Port:              443,
									AcceptedHostnames: []string{"api.example.com"},
								},
							},
							Attached: true,
						},
					},
				},
			},
		},
		{
			name:        "do not isolate listeners from unrelated Gateways",
			routes:      unrelatedGatewayRoutes,
			listenerMap: unrelatedGatewayListenerMap,
			expectedResult: map[string][]ParentRef{
				"tls-gw-shadow-route": {
					{
						NamespacedName: client.ObjectKeyFromObject(gw),
						GatewayNsName:  client.ObjectKeyFromObject(gw),
						Idx:            0,
						SectionName:    helpers.GetPointer[gatewayv1.SectionName]("wildcard-listener"),
						Attachment: &ParentRefAttachmentStatus{
							Listeners: []ListenerAttachmentStatus{
								{
									Key:               CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "wildcard-listener"),
									Port:              443,
									AcceptedHostnames: []string{"api.example.com", "web.example.com"},
								},
							},
							Attached: true,
						},
					},
				},
				"tls-other-gw-shadow-route": {
					{
						NamespacedName: client.ObjectKeyFromObject(gw1),
						GatewayNsName:  client.ObjectKeyFromObject(gw1),
						Idx:            0,
						SectionName:    helpers.GetPointer[gatewayv1.SectionName]("wildcard-listener"),
						Attachment: &ParentRefAttachmentStatus{
							Listeners: []ListenerAttachmentStatus{
								{
									Key: CreateParentRefListenerKey(
										client.ObjectKeyFromObject(gw1),
										"api-listener",
									),
									Port:              443,
									AcceptedHostnames: []string{"api.example.com"},
								},
							},
							Attached: true,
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
			isolateL4RouteListeners(test.routes, test.listenerMap)

			result := map[string][]ParentRef{}
			for _, route := range test.routes {
				result[route.Source.GetName()] = route.ParentRefs
			}
			g.Expect(helpers.Diff(result, test.expectedResult)).To(BeEmpty())
		})
	}
}

func TestIsolateL7Listeners(t *testing.T) {
	t.Parallel()
	gw := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "test",
			Name:      "gateway",
		},
	}

	gw1 := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "test",
			Name:      "gateway1",
		},
	}

	// ListenerSet objects for testing ListenerSet listener isolation
	ls := types.NamespacedName{
		Namespace: "test",
		Name:      "listenerset",
	}

	createHTTPRouteWithSectionNameAndPort := func(
		name string,
		parentRef []parentRef,
		ns string,
		hostnames ...gatewayv1.Hostname,
	) *gatewayv1.HTTPRoute {
		var parentRefs []gatewayv1.ParentReference
		for _, p := range parentRef {
			parentRefs = append(parentRefs, gatewayv1.ParentReference{
				Name:        gatewayv1.ObjectName(p.parentRefNsName.Name),
				SectionName: p.sectionName,
			})
		}
		return &gatewayv1.HTTPRoute{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: ns,
				Name:      name,
			},
			Spec: gatewayv1.HTTPRouteSpec{
				CommonRouteSpec: gatewayv1.CommonRouteSpec{
					ParentRefs: parentRefs,
				},
				Hostnames: hostnames,
			},
		}
	}

	createL7RoutewithAcceptedHostnames := func(
		source *gatewayv1.HTTPRoute,
		listenersAttachement []ListenerAttachmentStatus,
		hostnames []gatewayv1.Hostname,
		sectionName *gatewayv1.SectionName,
	) *L7Route {
		return &L7Route{
			Source: source,
			Spec: L7RouteSpec{
				Hostnames: hostnames,
			},
			ParentRefs: []ParentRef{
				{
					NamespacedName: client.ObjectKeyFromObject(gw),
					Idx:            0,
					SectionName:    sectionName,
					Attachment: &ParentRefAttachmentStatus{
						Listeners: listenersAttachement,
						Attached:  true,
					},
				},
			},
		}
	}

	createL7RouteWithListenerSetParentRef := func(
		source *gatewayv1.HTTPRoute,
		listenersAttachement []ListenerAttachmentStatus,
		hostnames []gatewayv1.Hostname,
		sectionName *gatewayv1.SectionName,
		listenerSetNsName types.NamespacedName,
	) *L7Route {
		return &L7Route{
			Source: source,
			Spec: L7RouteSpec{
				Hostnames: hostnames,
			},
			ParentRefs: []ParentRef{
				{
					NamespacedName: listenerSetNsName,
					Idx:            0,
					SectionName:    sectionName,
					Attachment: &ParentRefAttachmentStatus{
						Listeners: listenersAttachement,
						Attached:  true,
					},
				},
			},
		}
	}

	createL7RouteWithParentRef := func(
		source *gatewayv1.HTTPRoute,
		parentRef ParentRef,
		hostnames []gatewayv1.Hostname,
	) *L7Route {
		return &L7Route{
			Source: source,
			Spec: L7RouteSpec{
				Hostnames: hostnames,
			},
			ParentRefs: []ParentRef{parentRef},
		}
	}

	routeHostnames := []gatewayv1.Hostname{"bar.com", "*.example.com", "*.foo.example.com", "abc.foo.example.com"}
	hr1 := createHTTPRouteWithSectionNameAndPort(
		"hr1",
		[]parentRef{
			{
				parentRefNsName: client.ObjectKeyFromObject(gw),
				sectionName:     helpers.GetPointer[gatewayv1.SectionName]("empty-hostname"),
			},
		},
		"test",
		routeHostnames...,
	)
	hr2 := createHTTPRouteWithSectionNameAndPort(
		"hr2",
		[]parentRef{
			{
				parentRefNsName: client.ObjectKeyFromObject(gw),
				sectionName:     helpers.GetPointer[gatewayv1.SectionName]("wildcard-example-com"),
			},
		},
		"test",
		routeHostnames...,
	)
	hr3 := createHTTPRouteWithSectionNameAndPort(
		"hr3",
		[]parentRef{
			{
				parentRefNsName: client.ObjectKeyFromObject(gw),
				sectionName:     helpers.GetPointer[gatewayv1.SectionName]("foo-wildcard-example-com"),
			},
		},
		"test",
		routeHostnames...,
	)
	hr4 := createHTTPRouteWithSectionNameAndPort(
		"hr4",
		[]parentRef{
			{
				parentRefNsName: client.ObjectKeyFromObject(gw),
				sectionName:     helpers.GetPointer[gatewayv1.SectionName]("abc-com"),
			},
		},
		"test",
		routeHostnames...,
	)
	hr5 := createHTTPRouteWithSectionNameAndPort(
		"hr5",
		[]parentRef{
			{
				parentRefNsName: client.ObjectKeyFromObject(gw),
				sectionName:     helpers.GetPointer[gatewayv1.SectionName]("no-match"),
			},
		},
		"test",
		routeHostnames..., // no matching hostname
	)

	listenersAttachmentEmptyHostname := []ListenerAttachmentStatus{
		{
			Key:  CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "empty-hostname"),
			Port: 80,
			AcceptedHostnames: []string{
				"bar.com", "*.example.com", "*.foo.example.com", "abc.foo.example.com",
			},
		},
	}
	listenersAttachmentWildcardExample := []ListenerAttachmentStatus{
		{
			Key:  CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "wildcard-example-com"),
			Port: 80,
			AcceptedHostnames: []string{
				"*.example.com", "*.foo.example.com", "abc.foo.example.com",
			},
		},
	}

	listenersAttachmentFooWildcardExample := []ListenerAttachmentStatus{
		{
			Key:  CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "foo-wildcard-example-com"),
			Port: 80,
			AcceptedHostnames: []string{
				"*.foo.example.com", "abc.foo.example.com",
			},
		},
	}

	listenersAttachmentAbcCom := []ListenerAttachmentStatus{
		{
			Key:  CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "abc-com"),
			Port: 80,
			AcceptedHostnames: []string{
				"abc.foo.example.com",
			},
		},
	}
	listenersAttachmentNoMatch := []ListenerAttachmentStatus{
		{
			Key:               CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "no-match"),
			Port:              80,
			AcceptedHostnames: []string{},
		},
	}

	routesHostnameIntersection := []*L7Route{
		createL7RoutewithAcceptedHostnames(
			hr1,
			listenersAttachmentEmptyHostname,
			routeHostnames,
			helpers.GetPointer[gatewayv1.SectionName]("empty-hostname"),
		),
		createL7RoutewithAcceptedHostnames(
			hr2,
			listenersAttachmentWildcardExample,
			routeHostnames,
			helpers.GetPointer[gatewayv1.SectionName]("wildcard-example-com"),
		),
		createL7RoutewithAcceptedHostnames(
			hr3,
			listenersAttachmentFooWildcardExample,
			routeHostnames,
			helpers.GetPointer[gatewayv1.SectionName]("foo-wildcard-example-com"),
		),
		createL7RoutewithAcceptedHostnames(
			hr4,
			listenersAttachmentAbcCom,
			routeHostnames,
			helpers.GetPointer[gatewayv1.SectionName]("abc-com"),
		),
		createL7RoutewithAcceptedHostnames(
			hr5,
			listenersAttachmentNoMatch,
			routeHostnames,
			helpers.GetPointer[gatewayv1.SectionName]("no-match"),
		),
	}

	listenerMapHostnameIntersection := map[string]hostPort{
		CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "empty-hostname"): {
			hostname:        "",
			port:            80,
			parentRefNsName: client.ObjectKeyFromObject(gw),
		},
		CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "wildcard-example-com"): {
			hostname:        "*.example.com",
			port:            80,
			parentRefNsName: client.ObjectKeyFromObject(gw),
		},
		CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "foo-wildcard-example-com"): {
			hostname:        "*.foo.example.com",
			port:            80,
			parentRefNsName: client.ObjectKeyFromObject(gw),
		},
		CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "abc-com"): {
			hostname:        "abc.foo.example.com",
			port:            80,
			parentRefNsName: client.ObjectKeyFromObject(gw),
		},
		CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "no-match"): {
			hostname:        "no-match.cafe.com",
			port:            80,
			parentRefNsName: client.ObjectKeyFromObject(gw),
		},
	}

	expectedResultHostnameIntersection := map[string][]ParentRef{
		"hr1": {
			{
				NamespacedName: client.ObjectKeyFromObject(gw),
				Idx:            0,
				SectionName:    hr1.Spec.ParentRefs[0].SectionName,
				Attachment: &ParentRefAttachmentStatus{
					Listeners: []ListenerAttachmentStatus{
						{
							Key:  CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "empty-hostname"),
							Port: 80,
							AcceptedHostnames: []string{
								"bar.com",
							},
						},
					},
					Attached: true,
				},
			},
		},
		"hr2": {
			{
				NamespacedName: client.ObjectKeyFromObject(gw),
				Idx:            0,
				SectionName:    hr2.Spec.ParentRefs[0].SectionName,
				Attachment: &ParentRefAttachmentStatus{
					Listeners: []ListenerAttachmentStatus{
						{
							Key:  CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "wildcard-example-com"),
							Port: 80,
							AcceptedHostnames: []string{
								"*.example.com",
							},
						},
					},
					Attached: true,
				},
			},
		},
		"hr3": {
			{
				NamespacedName: client.ObjectKeyFromObject(gw),
				Idx:            0,
				SectionName:    hr3.Spec.ParentRefs[0].SectionName,
				Attachment: &ParentRefAttachmentStatus{
					Listeners: []ListenerAttachmentStatus{
						{
							Key:  CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "foo-wildcard-example-com"),
							Port: 80,
							AcceptedHostnames: []string{
								"*.foo.example.com",
							},
						},
					},
					Attached: true,
				},
			},
		},
		"hr4": {
			{
				NamespacedName: client.ObjectKeyFromObject(gw),
				Idx:            0,
				SectionName:    hr4.Spec.ParentRefs[0].SectionName,
				Attachment: &ParentRefAttachmentStatus{
					Listeners: []ListenerAttachmentStatus{
						{
							Key:  CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "abc-com"),
							Port: 80,
							AcceptedHostnames: []string{
								"abc.foo.example.com",
							},
						},
					},
					Attached: true,
				},
			},
		},
		"hr5": {
			{
				NamespacedName: client.ObjectKeyFromObject(gw),
				Idx:            0,
				SectionName:    hr5.Spec.ParentRefs[0].SectionName,
				Attachment: &ParentRefAttachmentStatus{
					Listeners: []ListenerAttachmentStatus{
						{
							Key:               CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "no-match"),
							Port:              80,
							AcceptedHostnames: []string{},
						},
					},
					Attached: true,
				},
			},
		},
	}

	routeHostnameCafeExample := []gatewayv1.Hostname{"cafe.example.com"}
	httpListenerRoute := createHTTPRouteWithSectionNameAndPort(
		"hr_cafe",
		[]parentRef{
			{
				parentRefNsName: client.ObjectKeyFromObject(gw),
				sectionName:     helpers.GetPointer[gatewayv1.SectionName]("http"),
			},
		},
		"test",
		routeHostnameCafeExample...,
	)

	acceptedHostnamesHTTP := []ListenerAttachmentStatus{
		{
			Key:  CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "http"),
			Port: 80,
			AcceptedHostnames: []string{
				"cafe.example.com",
			},
		},
	}

	routeHostnameNoSectionName := []gatewayv1.Hostname{"tea.example.com", "coffee.example.com", "flavor.example.com"}
	hrCoffeeRoute := createHTTPRouteWithSectionNameAndPort(
		"hr_coffee",
		nil,
		"test",
		routeHostnameNoSectionName...,
	)

	hrTeaRoute := createHTTPRouteWithSectionNameAndPort(
		"hr_tea",
		nil,
		"test",
		routeHostnameNoSectionName...,
	)

	hrFlavorRoute := createHTTPRouteWithSectionNameAndPort(
		"hr_flavor",
		nil,
		"test",
		routeHostnameNoSectionName...,
	)

	acceptedHostnamesNoSectionName := []ListenerAttachmentStatus{
		{
			Key:               CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "hr_coffee"),
			Port:              80,
			AcceptedHostnames: []string{"coffee.example.com"},
		},
		{
			Key:               CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "hr_tea"),
			Port:              80,
			AcceptedHostnames: []string{"tea.example.com"},
		},
		{
			Key:               CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "hr_flavor"),
			Port:              80,
			AcceptedHostnames: []string{"flavor.example.com"},
		},
	}

	routeHostname := []gatewayv1.Hostname{"cafe.example.com", "flavor.example.com"}

	acceptedHostnamesForMultipleGateways := []ListenerAttachmentStatus{
		{
			Key:               CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "hr-cafe"),
			Port:              80,
			AcceptedHostnames: []string{"cafe.example.com", "flavor.example.com"},
		},
		{
			Key:               CreateParentRefListenerKey(client.ObjectKeyFromObject(gw1), "hr-flavor"),
			Port:              80,
			AcceptedHostnames: []string{"cafe.example.com", "flavor.example.com"},
		},
	}

	hrCoffeeRoute1 := createHTTPRouteWithSectionNameAndPort(
		"hr_coffee",
		[]parentRef{
			{
				parentRefNsName: client.ObjectKeyFromObject(gw),
				sectionName:     helpers.GetPointer[gatewayv1.SectionName]("wildcard-example-com"),
			},
			{
				parentRefNsName: client.ObjectKeyFromObject(gw1),
				sectionName:     helpers.GetPointer[gatewayv1.SectionName]("wildcard-example-com"),
			},
		},
		"test",
		routeHostname...,
	)

	hrFlavorRoute1 := createHTTPRouteWithSectionNameAndPort(
		"hr_flavor",
		[]parentRef{
			{
				parentRefNsName: client.ObjectKeyFromObject(gw),
				sectionName:     helpers.GetPointer[gatewayv1.SectionName]("wildcard-example-com"),
			},
			{
				parentRefNsName: client.ObjectKeyFromObject(gw1),
				sectionName:     helpers.GetPointer[gatewayv1.SectionName]("wildcard-example-com"),
			},
		},
		"test",
		routeHostname...,
	)

	sameGatewayShadowHostnames := []gatewayv1.Hostname{"api.example.com", "web.example.com"}
	gwShadowRouteSource := createHTTPRouteWithSectionNameAndPort(
		"gw-shadow-route",
		[]parentRef{
			{
				parentRefNsName: client.ObjectKeyFromObject(gw),
				sectionName:     helpers.GetPointer[gatewayv1.SectionName]("wildcard-listener"),
			},
		},
		"test",
		sameGatewayShadowHostnames...,
	)
	lsShadowRouteSource := createHTTPRouteWithSectionNameAndPort(
		"ls-shadow-route",
		[]parentRef{
			{
				parentRefNsName: ls,
				sectionName:     helpers.GetPointer[gatewayv1.SectionName]("api-listener"),
			},
		},
		"test",
		sameGatewayShadowHostnames...,
	)
	otherGwShadowRouteSource := createHTTPRouteWithSectionNameAndPort(
		"other-gw-shadow-route",
		[]parentRef{
			{
				parentRefNsName: client.ObjectKeyFromObject(gw1),
				sectionName:     helpers.GetPointer[gatewayv1.SectionName]("wildcard-listener"),
			},
		},
		"test",
		sameGatewayShadowHostnames...,
	)

	sameGatewayRoutes := []*L7Route{
		createL7RouteWithParentRef(
			gwShadowRouteSource,
			ParentRef{
				NamespacedName: client.ObjectKeyFromObject(gw),
				GatewayNsName:  client.ObjectKeyFromObject(gw),
				Idx:            0,
				SectionName:    helpers.GetPointer[gatewayv1.SectionName]("wildcard-listener"),
				Attachment: &ParentRefAttachmentStatus{
					Listeners: []ListenerAttachmentStatus{
						{
							Key:               CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "wildcard-listener"),
							Port:              80,
							AcceptedHostnames: []string{"api.example.com", "web.example.com"},
						},
					},
					Attached: true,
				},
			},
			sameGatewayShadowHostnames,
		),
		createL7RouteWithParentRef(
			lsShadowRouteSource,
			ParentRef{
				NamespacedName: ls,
				GatewayNsName:  client.ObjectKeyFromObject(gw),
				Idx:            0,
				SectionName:    helpers.GetPointer[gatewayv1.SectionName]("api-listener"),
				Attachment: &ParentRefAttachmentStatus{
					Listeners: []ListenerAttachmentStatus{
						{
							Key:               CreateParentRefListenerKey(ls, "api-listener"),
							Port:              80,
							AcceptedHostnames: []string{"api.example.com"},
						},
					},
					Attached: true,
				},
			},
			sameGatewayShadowHostnames,
		),
	}
	sameGatewayListenerMap := map[string]hostPort{
		CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "wildcard-listener"): {
			hostname:        "*.example.com",
			port:            80,
			parentRefNsName: client.ObjectKeyFromObject(gw),
			gatewayNsName:   client.ObjectKeyFromObject(gw),
		},
		CreateParentRefListenerKey(ls, "api-listener"): {
			hostname:        "api.example.com",
			port:            80,
			parentRefNsName: ls,
			gatewayNsName:   client.ObjectKeyFromObject(gw),
		},
	}

	unrelatedGatewayRoutes := []*L7Route{
		createL7RouteWithParentRef(
			gwShadowRouteSource,
			ParentRef{
				NamespacedName: client.ObjectKeyFromObject(gw),
				GatewayNsName:  client.ObjectKeyFromObject(gw),
				Idx:            0,
				SectionName:    helpers.GetPointer[gatewayv1.SectionName]("wildcard-listener"),
				Attachment: &ParentRefAttachmentStatus{
					Listeners: []ListenerAttachmentStatus{
						{
							Key:               CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "wildcard-listener"),
							Port:              80,
							AcceptedHostnames: []string{"api.example.com", "web.example.com"},
						},
					},
					Attached: true,
				},
			},
			sameGatewayShadowHostnames,
		),
		createL7RouteWithParentRef(
			otherGwShadowRouteSource,
			ParentRef{
				NamespacedName: client.ObjectKeyFromObject(gw1),
				GatewayNsName:  client.ObjectKeyFromObject(gw1),
				Idx:            0,
				SectionName:    helpers.GetPointer[gatewayv1.SectionName]("wildcard-listener"),
				Attachment: &ParentRefAttachmentStatus{
					Listeners: []ListenerAttachmentStatus{
						{
							Key: CreateParentRefListenerKey(
								client.ObjectKeyFromObject(gw1),
								"api-listener",
							),
							Port:              80,
							AcceptedHostnames: []string{"api.example.com"},
						},
					},
					Attached: true,
				},
			},
			sameGatewayShadowHostnames,
		),
	}
	unrelatedGatewayListenerMap := map[string]hostPort{
		CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "wildcard-listener"): {
			hostname:        "*.example.com",
			port:            80,
			parentRefNsName: client.ObjectKeyFromObject(gw),
			gatewayNsName:   client.ObjectKeyFromObject(gw),
		},
		CreateParentRefListenerKey(client.ObjectKeyFromObject(gw1), "api-listener"): {
			hostname:        "api.example.com",
			port:            80,
			parentRefNsName: client.ObjectKeyFromObject(gw1),
			gatewayNsName:   client.ObjectKeyFromObject(gw1),
		},
	}

	nestedWildcardRoute := createHTTPRouteWithSectionNameAndPort(
		"hr-nested",
		[]parentRef{
			{
				parentRefNsName: client.ObjectKeyFromObject(gw),
				sectionName:     helpers.GetPointer[gatewayv1.SectionName]("wildcard"),
			},
		},
		"test",
		"*.team.secure.example.com", "web.example.com",
	)
	nestedWildcardAttachment := func(hostnames []string, port gatewayv1.PortNumber) []ListenerAttachmentStatus {
		return []ListenerAttachmentStatus{
			{
				Key:               CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "wildcard"),
				Port:              port,
				AcceptedHostnames: hostnames,
			},
		}
	}
	nestedWildcardListenerMap := map[string]hostPort{
		CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "wildcard"): {
			hostname:        "*.example.com",
			port:            80,
			parentRefNsName: client.ObjectKeyFromObject(gw),
		},
		CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "secure"): {
			hostname:        "*.secure.example.com",
			port:            80,
			parentRefNsName: client.ObjectKeyFromObject(gw),
		},
	}

	tests := []struct {
		expectedResult map[string][]ParentRef
		listenersMap   map[string]hostPort
		name           string
		routes         []*L7Route
	}{
		{
			name:           "isolate listeners based on hostname intersection for different routes",
			routes:         routesHostnameIntersection,
			listenersMap:   listenerMapHostnameIntersection,
			expectedResult: expectedResultHostnameIntersection,
		},
		{
			name: "remove nested wildcard hostname covered by a more specific wildcard listener",
			routes: []*L7Route{
				createL7RoutewithAcceptedHostnames(
					nestedWildcardRoute,
					nestedWildcardAttachment([]string{"*.team.secure.example.com", "web.example.com"}, 80),
					[]gatewayv1.Hostname{"*.team.secure.example.com", "web.example.com"},
					helpers.GetPointer[gatewayv1.SectionName]("wildcard"),
				),
			},
			listenersMap: nestedWildcardListenerMap,
			expectedResult: map[string][]ParentRef{
				"hr-nested": {
					{
						NamespacedName: client.ObjectKeyFromObject(gw),
						Idx:            0,
						SectionName:    helpers.GetPointer[gatewayv1.SectionName]("wildcard"),
						Attachment: &ParentRefAttachmentStatus{
							Listeners: nestedWildcardAttachment([]string{"web.example.com"}, 80),
							Attached:  true,
						},
					},
				},
			},
		},
		{
			name: "no isolation for nested wildcard hostname when the more specific wildcard listener is on another port",
			routes: []*L7Route{
				createL7RoutewithAcceptedHostnames(
					nestedWildcardRoute,
					nestedWildcardAttachment([]string{"*.team.secure.example.com", "web.example.com"}, 80),
					[]gatewayv1.Hostname{"*.team.secure.example.com", "web.example.com"},
					helpers.GetPointer[gatewayv1.SectionName]("wildcard"),
				),
			},
			listenersMap: map[string]hostPort{
				CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "wildcard"): {
					hostname:        "*.example.com",
					port:            80,
					parentRefNsName: client.ObjectKeyFromObject(gw),
				},
				CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "secure"): {
					hostname:        "*.secure.example.com",
					port:            8080,
					parentRefNsName: client.ObjectKeyFromObject(gw),
				},
			},
			expectedResult: map[string][]ParentRef{
				"hr-nested": {
					{
						NamespacedName: client.ObjectKeyFromObject(gw),
						Idx:            0,
						SectionName:    helpers.GetPointer[gatewayv1.SectionName]("wildcard"),
						Attachment: &ParentRefAttachmentStatus{
							Listeners: nestedWildcardAttachment([]string{"*.team.secure.example.com", "web.example.com"}, 80),
							Attached:  true,
						},
					},
				},
			},
		},
		{
			name: "no isolation for listeners with same hostname, different ports",
			routes: []*L7Route{
				createL7RoutewithAcceptedHostnames(
					httpListenerRoute,
					acceptedHostnamesHTTP,
					[]gatewayv1.Hostname{"cafe.example.com"},
					helpers.GetPointer[gatewayv1.SectionName]("http"),
				),
			},
			listenersMap: map[string]hostPort{
				"http,test,gateway":           {hostname: "cafe.example.com", port: 80},
				"http-different,test,gateway": {hostname: "cafe.example.com", port: 8080},
			},
			expectedResult: map[string][]ParentRef{
				"hr_cafe": {
					{
						NamespacedName: client.ObjectKeyFromObject(gw),
						Idx:            0,
						SectionName:    httpListenerRoute.Spec.ParentRefs[0].SectionName,
						Attachment: &ParentRefAttachmentStatus{
							Listeners: []ListenerAttachmentStatus{
								{
									Key:               CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "http"),
									Port:              80,
									AcceptedHostnames: []string{"cafe.example.com"},
								},
							},
							Attached: true,
						},
					},
				},
			},
		},
		{
			name: "no listener isolation for routes with no section name, attaches to all listeners",
			routes: []*L7Route{
				createL7RoutewithAcceptedHostnames(
					hrCoffeeRoute,
					acceptedHostnamesNoSectionName,
					routeHostnameNoSectionName,
					nil, // no section name
				),
				createL7RoutewithAcceptedHostnames(
					hrTeaRoute,
					acceptedHostnamesNoSectionName,
					routeHostnameNoSectionName,
					nil, // no section name
				),
				createL7RoutewithAcceptedHostnames(
					hrFlavorRoute,
					acceptedHostnamesNoSectionName,
					routeHostnameNoSectionName,
					nil, // no section name
				),
			},
			listenersMap: map[string]hostPort{
				"hr_coffee,test,gateway": {hostname: "coffee.example.com", port: 80},
				"hr_tea,test,gateway":    {hostname: "tea.example.com", port: 80},
				"hr_flavor,test,gateway": {hostname: "flavor.example.com", port: 80},
			},
			expectedResult: map[string][]ParentRef{
				"hr_coffee": {
					{
						NamespacedName: client.ObjectKeyFromObject(gw),
						Idx:            0,
						Attachment: &ParentRefAttachmentStatus{
							Listeners: []ListenerAttachmentStatus{
								{
									Key:               CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "hr_coffee"),
									Port:              80,
									AcceptedHostnames: []string{"coffee.example.com"},
								},
								{
									Key:               CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "hr_tea"),
									Port:              80,
									AcceptedHostnames: []string{"tea.example.com"},
								},
								{
									Key:               CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "hr_flavor"),
									Port:              80,
									AcceptedHostnames: []string{"flavor.example.com"},
								},
							},
							Attached: true,
						},
					},
				},
				"hr_tea": {
					{
						NamespacedName: client.ObjectKeyFromObject(gw),
						Idx:            0,
						Attachment: &ParentRefAttachmentStatus{
							Listeners: []ListenerAttachmentStatus{
								{
									Key:               CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "hr_coffee"),
									Port:              80,
									AcceptedHostnames: []string{"coffee.example.com"},
								},
								{
									Key:               CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "hr_tea"),
									Port:              80,
									AcceptedHostnames: []string{"tea.example.com"},
								},
								{
									Key:               CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "hr_flavor"),
									Port:              80,
									AcceptedHostnames: []string{"flavor.example.com"},
								},
							},
							Attached: true,
						},
					},
				},
				"hr_flavor": {
					{
						NamespacedName: client.ObjectKeyFromObject(gw),
						Idx:            0,
						Attachment: &ParentRefAttachmentStatus{
							Listeners: []ListenerAttachmentStatus{
								{
									Key:               CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "hr_coffee"),
									Port:              80,
									AcceptedHostnames: []string{"coffee.example.com"},
								},
								{
									Key:               CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "hr_tea"),
									Port:              80,
									AcceptedHostnames: []string{"tea.example.com"},
								},
								{
									Key:               CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "hr_flavor"),
									Port:              80,
									AcceptedHostnames: []string{"flavor.example.com"},
								},
							},
							Attached: true,
						},
					},
				},
			},
		},
		{
			name: "no listener isolation for routes with same hostname, associated with different gateways",
			routes: []*L7Route{
				{
					Source: hrCoffeeRoute1,
					Spec: L7RouteSpec{
						Hostnames: routeHostname,
					},
					ParentRefs: []ParentRef{
						{
							NamespacedName: client.ObjectKeyFromObject(gw),
							Idx:            0,
							SectionName:    helpers.GetPointer[gatewayv1.SectionName]("wildcard-example-com"),
							Attachment: &ParentRefAttachmentStatus{
								Listeners: acceptedHostnamesForMultipleGateways,
								Attached:  true,
							},
						},
						{
							NamespacedName: client.ObjectKeyFromObject(gw),
							Idx:            0,
							SectionName:    helpers.GetPointer[gatewayv1.SectionName]("wildcard-example-com"),
							Attachment: &ParentRefAttachmentStatus{
								Listeners: acceptedHostnamesForMultipleGateways,
								Attached:  true,
							},
						},
					},
				},
				{
					Source: hrFlavorRoute1,
					Spec: L7RouteSpec{
						Hostnames: routeHostname,
					},
					ParentRefs: []ParentRef{
						{
							NamespacedName: client.ObjectKeyFromObject(gw),
							Idx:            0,
							SectionName:    helpers.GetPointer[gatewayv1.SectionName]("wildcard-example-com"),
							Attachment: &ParentRefAttachmentStatus{
								Listeners: acceptedHostnamesForMultipleGateways,
								Attached:  true,
							},
						},
						{
							NamespacedName: client.ObjectKeyFromObject(gw),
							Idx:            0,
							SectionName:    helpers.GetPointer[gatewayv1.SectionName]("wildcard-example-com"),
							Attachment: &ParentRefAttachmentStatus{
								Listeners: acceptedHostnamesForMultipleGateways,
								Attached:  true,
							},
						},
					},
				},
			},
			listenersMap: map[string]hostPort{
				"wildcard-example-com,test,gateway": {
					hostname:        "*.example.com",
					port:            80,
					parentRefNsName: client.ObjectKeyFromObject(gw),
				},
				"wildcard-example-com,test,gateway1": {
					hostname:        "*.example.com",
					port:            80,
					parentRefNsName: client.ObjectKeyFromObject(gw1),
				},
			},
			expectedResult: map[string][]ParentRef{
				"hr_coffee": {
					{
						NamespacedName: client.ObjectKeyFromObject(gw),
						Idx:            0,
						SectionName:    hrCoffeeRoute1.Spec.ParentRefs[0].SectionName,
						Attachment: &ParentRefAttachmentStatus{
							Listeners: []ListenerAttachmentStatus{
								{
									Key:  CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "hr-cafe"),
									Port: 80,
									AcceptedHostnames: []string{
										"cafe.example.com",
										"flavor.example.com",
									},
								},
								{
									Key:  CreateParentRefListenerKey(client.ObjectKeyFromObject(gw1), "hr-flavor"),
									Port: 80,
									AcceptedHostnames: []string{
										"cafe.example.com",
										"flavor.example.com",
									},
								},
							},
							Attached: true,
						},
					},
					{
						NamespacedName: client.ObjectKeyFromObject(gw),
						Idx:            0,
						SectionName:    hrCoffeeRoute1.Spec.ParentRefs[1].SectionName,
						Attachment: &ParentRefAttachmentStatus{
							Listeners: []ListenerAttachmentStatus{
								{
									Key:  CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "hr-cafe"),
									Port: 80,
									AcceptedHostnames: []string{
										"cafe.example.com",
										"flavor.example.com",
									},
								},
								{
									Key:  CreateParentRefListenerKey(client.ObjectKeyFromObject(gw1), "hr-flavor"),
									Port: 80,
									AcceptedHostnames: []string{
										"cafe.example.com",
										"flavor.example.com",
									},
								},
							},
							Attached: true,
						},
					},
				},
				"hr_flavor": {
					{
						NamespacedName: client.ObjectKeyFromObject(gw),
						Idx:            0,
						SectionName:    hrFlavorRoute1.Spec.ParentRefs[0].SectionName,
						Attachment: &ParentRefAttachmentStatus{
							Listeners: []ListenerAttachmentStatus{
								{
									Key:  CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "hr-cafe"),
									Port: 80,
									AcceptedHostnames: []string{
										"cafe.example.com",
										"flavor.example.com",
									},
								},
								{
									Key:  CreateParentRefListenerKey(client.ObjectKeyFromObject(gw1), "hr-flavor"),
									Port: 80,
									AcceptedHostnames: []string{
										"cafe.example.com",
										"flavor.example.com",
									},
								},
							},
							Attached: true,
						},
					},
					{
						NamespacedName: client.ObjectKeyFromObject(gw),
						Idx:            0,
						SectionName:    hrFlavorRoute1.Spec.ParentRefs[0].SectionName,
						Attachment: &ParentRefAttachmentStatus{
							Listeners: []ListenerAttachmentStatus{
								{
									Key:  CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "hr-cafe"),
									Port: 80,
									AcceptedHostnames: []string{
										"cafe.example.com",
										"flavor.example.com",
									},
								},
								{
									Key:  CreateParentRefListenerKey(client.ObjectKeyFromObject(gw1), "hr-flavor"),
									Port: 80,
									AcceptedHostnames: []string{
										"cafe.example.com",
										"flavor.example.com",
									},
								},
							},
							Attached: true,
						},
					},
				},
			},
		},
		{
			name: "no listener isolation between Gateway and ListenerSet with same hostname and port, " +
				"associated with different parentRefs",
			routes: []*L7Route{
				// Route referencing Gateway listener
				createL7RoutewithAcceptedHostnames(
					&gatewayv1.HTTPRoute{
						ObjectMeta: metav1.ObjectMeta{
							Namespace: "test",
							Name:      "gateway-route",
						},
					},
					[]ListenerAttachmentStatus{
						{
							Key:  CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "shared-listener"),
							Port: 80,
							AcceptedHostnames: []string{
								"shared.example.com",
							},
						},
					},
					[]gatewayv1.Hostname{"shared.example.com"},
					helpers.GetPointer[gatewayv1.SectionName]("shared-listener"),
				),
				// Route referencing ListenerSet listener
				createL7RouteWithListenerSetParentRef(
					&gatewayv1.HTTPRoute{
						ObjectMeta: metav1.ObjectMeta{
							Namespace: "test",
							Name:      "listenerset-route",
						},
					},
					[]ListenerAttachmentStatus{
						{
							Key:  CreateParentRefListenerKey(ls, "shared-listener"),
							Port: 80,
							AcceptedHostnames: []string{
								"shared.example.com",
							},
						},
					},
					[]gatewayv1.Hostname{"shared.example.com"},
					helpers.GetPointer[gatewayv1.SectionName]("shared-listener"),
					ls,
				),
			},
			listenersMap: map[string]hostPort{
				// Gateway listener
				CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "shared-listener"): {
					hostname:        "shared.example.com",
					port:            80,
					parentRefNsName: client.ObjectKeyFromObject(gw), // Gateway listener
				},
				// ListenerSet listener with same hostname and port but different parentRefNsName
				CreateParentRefListenerKey(ls, "shared-listener"): {
					hostname:        "shared.example.com",
					port:            80,
					parentRefNsName: ls, // ListenerSet listener
				},
			},
			expectedResult: map[string][]ParentRef{
				"gateway-route": {
					{
						NamespacedName: client.ObjectKeyFromObject(gw),
						Idx:            0,
						SectionName:    helpers.GetPointer[gatewayv1.SectionName]("shared-listener"),
						Attachment: &ParentRefAttachmentStatus{
							Listeners: []ListenerAttachmentStatus{
								{
									Key:  CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "shared-listener"),
									Port: 80,
									AcceptedHostnames: []string{
										"shared.example.com", // Should keep hostname since it's a different parentRefNsName
									},
								},
							},
							Attached: true,
						},
					},
				},
				"listenerset-route": {
					{
						NamespacedName: ls,
						Idx:            0,
						SectionName:    helpers.GetPointer[gatewayv1.SectionName]("shared-listener"),
						Attachment: &ParentRefAttachmentStatus{
							Listeners: []ListenerAttachmentStatus{
								{
									Key:  CreateParentRefListenerKey(ls, "shared-listener"),
									Port: 80,
									AcceptedHostnames: []string{
										"shared.example.com", // Should keep hostname since it's a different parentRefNsName
									},
								},
							},
							Attached: true,
						},
					},
				},
			},
		},
		{
			name: "isolate listeners based on hostname intersection for ListenerSet routes",
			routes: []*L7Route{
				// Both routes want the same hostnames but reference different ListenerSet listeners
				createL7RouteWithListenerSetParentRef(
					&gatewayv1.HTTPRoute{
						ObjectMeta: metav1.ObjectMeta{
							Namespace: "test",
							Name:      "ls-route1",
						},
					},
					[]ListenerAttachmentStatus{
						{
							Key:  CreateParentRefListenerKey(ls, "wildcard-listener"),
							Port: 8080,
							AcceptedHostnames: []string{
								"api.example.com", "web.example.com", // Both hostnames initially accepted
							},
						},
					},
					[]gatewayv1.Hostname{"api.example.com", "web.example.com"}, // Same hostnames as route2
					helpers.GetPointer[gatewayv1.SectionName]("wildcard-listener"),
					ls,
				),
				createL7RouteWithListenerSetParentRef(
					&gatewayv1.HTTPRoute{
						ObjectMeta: metav1.ObjectMeta{
							Namespace: "test",
							Name:      "ls-route2",
						},
					},
					[]ListenerAttachmentStatus{
						{
							Key:  CreateParentRefListenerKey(ls, "api-listener"),
							Port: 8080,
							AcceptedHostnames: []string{
								"api.example.com", // Only api.example.com since listener hostname is "api.example.com"
							},
						},
					},
					[]gatewayv1.Hostname{"api.example.com", "web.example.com"}, // Same hostnames as route1
					helpers.GetPointer[gatewayv1.SectionName]("api-listener"),
					ls,
				),
			},
			listenersMap: map[string]hostPort{
				CreateParentRefListenerKey(ls, "wildcard-listener"): {
					hostname:        "*.example.com", // Accepts both api.example.com and web.example.com
					port:            8080,
					parentRefNsName: ls,
				},
				CreateParentRefListenerKey(ls, "api-listener"): {
					hostname:        "api.example.com", // Only accepts api.example.com
					port:            8080,
					parentRefNsName: ls, // Same ListenerSet enables isolation
				},
			},
			expectedResult: map[string][]ParentRef{
				"ls-route1": {
					{
						NamespacedName: ls,
						Idx:            0,
						SectionName:    helpers.GetPointer[gatewayv1.SectionName]("wildcard-listener"),
						Attachment: &ParentRefAttachmentStatus{
							Listeners: []ListenerAttachmentStatus{
								{
									Key:  CreateParentRefListenerKey(ls, "wildcard-listener"),
									Port: 8080,
									AcceptedHostnames: []string{
										"web.example.com", // api.example.com removed due to conflict with route2
									},
								},
							},
							Attached: true,
						},
					},
				},
				"ls-route2": {
					{
						NamespacedName: ls,
						Idx:            0,
						SectionName:    helpers.GetPointer[gatewayv1.SectionName]("api-listener"),
						Attachment: &ParentRefAttachmentStatus{
							Listeners: []ListenerAttachmentStatus{
								{
									Key:  CreateParentRefListenerKey(ls, "api-listener"),
									Port: 8080,
									AcceptedHostnames: []string{
										"api.example.com", // Only api.example.com since listener only accepts this
									},
								},
							},
							Attached: true,
						},
					},
				},
			},
		},
		{
			name:         "isolate Gateway and ListenerSet listeners attached to the same Gateway",
			routes:       sameGatewayRoutes,
			listenersMap: sameGatewayListenerMap,
			expectedResult: map[string][]ParentRef{
				"gw-shadow-route": {
					{
						NamespacedName: client.ObjectKeyFromObject(gw),
						GatewayNsName:  client.ObjectKeyFromObject(gw),
						Idx:            0,
						SectionName:    helpers.GetPointer[gatewayv1.SectionName]("wildcard-listener"),
						Attachment: &ParentRefAttachmentStatus{
							Listeners: []ListenerAttachmentStatus{
								{
									Key:               CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "wildcard-listener"),
									Port:              80,
									AcceptedHostnames: []string{"web.example.com"},
								},
							},
							Attached: true,
						},
					},
				},
				"ls-shadow-route": {
					{
						NamespacedName: ls,
						GatewayNsName:  client.ObjectKeyFromObject(gw),
						Idx:            0,
						SectionName:    helpers.GetPointer[gatewayv1.SectionName]("api-listener"),
						Attachment: &ParentRefAttachmentStatus{
							Listeners: []ListenerAttachmentStatus{
								{
									Key:               CreateParentRefListenerKey(ls, "api-listener"),
									Port:              80,
									AcceptedHostnames: []string{"api.example.com"},
								},
							},
							Attached: true,
						},
					},
				},
			},
		},
		{
			name:         "do not isolate listeners from unrelated Gateways",
			routes:       unrelatedGatewayRoutes,
			listenersMap: unrelatedGatewayListenerMap,
			expectedResult: map[string][]ParentRef{
				"gw-shadow-route": {
					{
						NamespacedName: client.ObjectKeyFromObject(gw),
						GatewayNsName:  client.ObjectKeyFromObject(gw),
						Idx:            0,
						SectionName:    helpers.GetPointer[gatewayv1.SectionName]("wildcard-listener"),
						Attachment: &ParentRefAttachmentStatus{
							Listeners: []ListenerAttachmentStatus{
								{
									Key:               CreateParentRefListenerKey(client.ObjectKeyFromObject(gw), "wildcard-listener"),
									Port:              80,
									AcceptedHostnames: []string{"api.example.com", "web.example.com"},
								},
							},
							Attached: true,
						},
					},
				},
				"other-gw-shadow-route": {
					{
						NamespacedName: client.ObjectKeyFromObject(gw1),
						GatewayNsName:  client.ObjectKeyFromObject(gw1),
						Idx:            0,
						SectionName:    helpers.GetPointer[gatewayv1.SectionName]("wildcard-listener"),
						Attachment: &ParentRefAttachmentStatus{
							Listeners: []ListenerAttachmentStatus{
								{
									Key: CreateParentRefListenerKey(
										client.ObjectKeyFromObject(gw1),
										"api-listener",
									),
									Port:              80,
									AcceptedHostnames: []string{"api.example.com"},
								},
							},
							Attached: true,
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
			isolateL7RouteListeners(test.routes, test.listenersMap)

			result := map[string][]ParentRef{}
			for _, route := range test.routes {
				result[route.Source.GetName()] = route.ParentRefs
			}
			g.Expect(helpers.Diff(result, test.expectedResult)).To(BeEmpty())
		})
	}
}

func TestHostnameCoveredBy(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		hostname  string
		candidate string
		expected  bool
	}{
		{name: "equal hostnames", hostname: "foo.example.com", candidate: "foo.example.com", expected: true},
		{name: "equal wildcards", hostname: "*.example.com", candidate: "*.example.com", expected: true},
		{name: "exact under wildcard", hostname: "foo.example.com", candidate: "*.example.com", expected: true},
		{name: "nested wildcard under wildcard", hostname: "*.team.example.com", candidate: "*.example.com", expected: true},
		{name: "exact under nested wildcard", hostname: "a.team.example.com", candidate: "*.example.com", expected: true},
		{name: "broader wildcard is not covered", hostname: "*.example.com", candidate: "*.secure.example.com"},
		{name: "wildcard not covered by exact", hostname: "*.example.com", candidate: "foo.example.com"},
		{name: "different exact hostnames", hostname: "foo.example.com", candidate: "bar.example.com"},
		{name: "suffix must follow a dot", hostname: "*.xsecure.example.com", candidate: "*.secure.example.com"},
		{name: "other domain", hostname: "foo.other.com", candidate: "*.example.com"},
		{name: "catch-all marker is not covered", hostname: wildcardHostname, candidate: "*.example.com"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			g.Expect(hostnameCoveredBy(tt.hostname, tt.candidate)).To(Equal(tt.expected))
		})
	}
}

func TestBindRoutesToListeners(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	g.Expect(func() {
		bindRoutesToListeners(nil, nil, nil, nil, nil)
	}).ToNot(Panic())
}

func TestFindAttachableListenersWithPort(t *testing.T) {
	t.Parallel()

	port80 := gatewayv1.PortNumber(80)
	port443 := gatewayv1.PortNumber(443)
	port8080 := gatewayv1.PortNumber(8080)

	httpListener := &Listener{
		Name:       "http-80",
		Attachable: true,
		Source: gatewayv1.Listener{
			Name: "http-80",
			Port: port80,
		},
	}

	httpsListener := &Listener{
		Name:       "https-443",
		Attachable: true,
		Source: gatewayv1.Listener{
			Name: "https-443",
			Port: port443,
		},
	}

	nonAttachableListener := &Listener{
		Name:       "http-8080",
		Attachable: false, // not attachable
		Source: gatewayv1.Listener{
			Name: "http-8080",
			Port: port8080,
		},
	}

	tests := []struct {
		name                   string
		parentRef              *ParentRef
		expectedListeners      []*Listener
		expectedListenerExists bool
	}{
		{
			name: "port 80 filter returns only port 80 listener",
			parentRef: &ParentRef{
				Port: &port80,
			},
			expectedListeners:      []*Listener{httpListener},
			expectedListenerExists: true,
		},
		{
			name: "port 443 filter returns only port 443 listener",
			parentRef: &ParentRef{
				Port: &port443,
			},
			expectedListeners:      []*Listener{httpsListener},
			expectedListenerExists: true,
		},
		{
			name: "port 8080 filter returns empty because listener is not attachable",
			parentRef: &ParentRef{
				Port: &port8080,
			},
			expectedListeners:      []*Listener{},
			expectedListenerExists: true,
		},
		{
			name: "port 9999 filter returns empty because no listener has that port",
			parentRef: &ParentRef{
				Port: helpers.GetPointer(gatewayv1.PortNumber(9999)),
			},
			expectedListeners:      []*Listener{},
			expectedListenerExists: false,
		},
		{
			name: "no port specified returns all attachable listeners",
			parentRef: &ParentRef{
				Port: nil,
			},
			expectedListeners:      []*Listener{},
			expectedListenerExists: false,
		},
		{
			name: "sectionName with matching port returns that specific listener",
			parentRef: &ParentRef{
				SectionName: helpers.GetPointer(gatewayv1.SectionName("http-80")),
				Port:        &port80,
			},
			expectedListeners:      []*Listener{httpListener},
			expectedListenerExists: true,
		},
		{
			name: "sectionName with non-matching port returns empty",
			parentRef: &ParentRef{
				SectionName: helpers.GetPointer(gatewayv1.SectionName("http-80")),
				Port:        &port443, // wrong port for http-80 listener
			},
			expectedListeners:      []*Listener{},
			expectedListenerExists: false,
		},
		{
			name: "sectionName that doesn't exist returns empty with false",
			parentRef: &ParentRef{
				SectionName: helpers.GetPointer(gatewayv1.SectionName("nonexistent")),
				Port:        &port80,
			},
			expectedListeners:      []*Listener{},
			expectedListenerExists: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			attachableListeners, listenerExists := findAttachableListeners(
				tt.parentRef,
				[]*Listener{httpListener, httpsListener, nonAttachableListener},
			)

			g.Expect(listenerExists).To(Equal(tt.expectedListenerExists))
			g.Expect(attachableListeners).To(HaveLen(len(tt.expectedListeners)))

			// Compare listeners by name since they're the same instances
			expectedNames := make([]string, len(tt.expectedListeners))
			for i, l := range tt.expectedListeners {
				expectedNames[i] = l.Name
			}

			actualNames := make([]string, len(attachableListeners))
			for i, l := range attachableListeners {
				actualNames[i] = l.Name
			}

			g.Expect(actualNames).To(ConsistOf(expectedNames))
		})
	}
}

func TestProcessSessionPersistenceConfiguration(t *testing.T) {
	t.Parallel()

	createDurationValidator := func(duration *gatewayv1.Duration) *validationfakes.HTTPFieldsValidatorMock {
		v := &validationfakes.HTTPFieldsValidatorMock{}
		if duration == nil {
			v.ValidateDurationFunc = func(string) (string, error) {
				return "", nil
			}
		} else {
			v.ValidateDurationFunc = func(string) (string, error) {
				return string(*duration), nil
			}
		}
		return v
	}

	sessionPersistencePath := field.NewPath("sessionPersistence")
	tests := []struct {
		name               string
		sessionPersistence *gatewayv1.SessionPersistence
		expectedResult     SessionPersistenceConfig
		expectedErrors     routeRuleErrors
	}{
		{
			name: "session persistence has errors in configuration",
			sessionPersistence: &gatewayv1.SessionPersistence{
				Type: helpers.GetPointer(gatewayv1.HeaderBasedSessionPersistence),
			},
			expectedErrors: routeRuleErrors{
				warn: field.ErrorList{
					field.NotSupported(
						sessionPersistencePath.Child("type"),
						helpers.GetPointer(gatewayv1.HeaderBasedSessionPersistence),
						[]string{string(gatewayv1.CookieBasedSessionPersistence)},
					),
					field.Invalid(
						sessionPersistencePath,
						sessionPersistencePath.String(),
						"session persistence is ignored because there are errors in the configuration",
					),
				},
			},
			expectedResult: SessionPersistenceConfig{
				Valid: false,
			},
		},
		{
			name: "when lifetime type of a cookie is Session, timeout is set to 0",
			sessionPersistence: &gatewayv1.SessionPersistence{
				Type:            helpers.GetPointer(gatewayv1.CookieBasedSessionPersistence),
				AbsoluteTimeout: helpers.GetPointer(gatewayv1.Duration("20m")),
				Cookie: &gatewayv1.CookieConfig{
					Name:         helpers.GetPointer[gatewayv1.CookieName]("session-persistence"),
					LifetimeType: helpers.GetPointer(gatewayv1.SessionCookieLifetimeType),
				},
			},
			expectedResult: SessionPersistenceConfig{
				Valid:       true,
				SessionType: gatewayv1.CookieBasedSessionPersistence,
				Name:        "session-persistence",
				Path:        "/",
			},
		},
		{
			name: "valid session persistence configuration for HTTPRoute",
			sessionPersistence: &gatewayv1.SessionPersistence{
				Type:            helpers.GetPointer(gatewayv1.CookieBasedSessionPersistence),
				AbsoluteTimeout: helpers.GetPointer(gatewayv1.Duration("1h")),
				Cookie: &gatewayv1.CookieConfig{
					Name:         helpers.GetPointer[gatewayv1.CookieName]("session-persistence-http"),
					LifetimeType: helpers.GetPointer(gatewayv1.PermanentCookieLifetimeType),
				},
			},
			expectedResult: SessionPersistenceConfig{
				Valid:       true,
				SessionType: gatewayv1.CookieBasedSessionPersistence,
				Name:        "session-persistence-http",
				Expiry:      "1h",
				Path:        "/",
			},
		},
		{
			name: "valid session persistence configuration for GRPCRoute",
			sessionPersistence: &gatewayv1.SessionPersistence{
				Type:            helpers.GetPointer(gatewayv1.CookieBasedSessionPersistence),
				AbsoluteTimeout: helpers.GetPointer(gatewayv1.Duration("30m")),
				Cookie: &gatewayv1.CookieConfig{
					Name:         helpers.GetPointer[gatewayv1.CookieName]("session-persistence-grpc"),
					LifetimeType: helpers.GetPointer(gatewayv1.PermanentCookieLifetimeType),
				},
			},
			expectedResult: SessionPersistenceConfig{
				Valid:       true,
				SessionType: gatewayv1.CookieBasedSessionPersistence,
				Name:        "session-persistence-grpc",
				Expiry:      "30m",
				Path:        "/",
			},
		},
		{
			name: "explicit cookie path overrides the default",
			sessionPersistence: &gatewayv1.SessionPersistence{
				Type:            helpers.GetPointer(gatewayv1.CookieBasedSessionPersistence),
				AbsoluteTimeout: helpers.GetPointer(gatewayv1.Duration("1h")),
				Cookie: &gatewayv1.CookieConfig{
					Name:         helpers.GetPointer[gatewayv1.CookieName]("session-persistence-custom-path"),
					LifetimeType: helpers.GetPointer(gatewayv1.PermanentCookieLifetimeType),
					Path:         helpers.GetPointer("/custom"),
				},
			},
			expectedResult: SessionPersistenceConfig{
				Valid:       true,
				SessionType: gatewayv1.CookieBasedSessionPersistence,
				Name:        "session-persistence-custom-path",
				Expiry:      "1h",
				Path:        "/custom",
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			result, errors := processSessionPersistenceConfig(
				test.sessionPersistence,
				sessionPersistencePath,
				createDurationValidator(test.sessionPersistence.AbsoluteTimeout),
			)

			g.Expect(result).To(HaveValue(Equal(test.expectedResult)))
			g.Expect(errors).To(Equal(test.expectedErrors))
		})
	}
}

func TestValidateSessionPersistence(t *testing.T) {
	t.Parallel()

	createDurationValidator := func() *validationfakes.HTTPFieldsValidatorMock {
		v := &validationfakes.HTTPFieldsValidatorMock{}
		v.ValidateDurationFunc = func(string) (string, error) {
			return "", nil
		}
		return v
	}

	createInvalidDurationValidator := func() *validationfakes.HTTPFieldsValidatorMock {
		v := &validationfakes.HTTPFieldsValidatorMock{}
		v.ValidateDurationFunc = func(string) (string, error) {
			return "", errors.New("invalid duration format")
		}
		return v
	}

	sessionPersistencePath := field.NewPath("sessionPersistence")
	tests := []struct {
		sessionPersistence *gatewayv1.SessionPersistence
		validator          *validationfakes.HTTPFieldsValidatorMock
		name               string
		expectedErrors     routeRuleErrors
	}{
		{
			name: "session persistence returns error for invalid type",
			sessionPersistence: &gatewayv1.SessionPersistence{
				Type: helpers.GetPointer(gatewayv1.HeaderBasedSessionPersistence),
			},
			expectedErrors: routeRuleErrors{
				warn: field.ErrorList{
					field.NotSupported(
						sessionPersistencePath.Child("type"),
						helpers.GetPointer(gatewayv1.HeaderBasedSessionPersistence),
						[]string{string(gatewayv1.CookieBasedSessionPersistence)},
					),
				},
			},
			validator: createDurationValidator(),
		},
		{
			name: "session persistence returns error when absoluteTimeout is invalid",
			sessionPersistence: &gatewayv1.SessionPersistence{
				Type:            helpers.GetPointer(gatewayv1.CookieBasedSessionPersistence),
				AbsoluteTimeout: helpers.GetPointer(gatewayv1.Duration("invalid-duration")),
			},
			expectedErrors: routeRuleErrors{
				warn: field.ErrorList{
					field.Invalid(
						sessionPersistencePath.Child("absoluteTimeout"),
						helpers.GetPointer(gatewayv1.Duration("invalid-duration")),
						"invalid duration format",
					),
				},
			},
			validator: createInvalidDurationValidator(),
		},
		{
			name: "valid session persistence returns no errors",
			sessionPersistence: &gatewayv1.SessionPersistence{
				Type:            helpers.GetPointer(gatewayv1.CookieBasedSessionPersistence),
				AbsoluteTimeout: helpers.GetPointer(gatewayv1.Duration("30m")),
				Cookie: &gatewayv1.CookieConfig{
					Name:         helpers.GetPointer[gatewayv1.CookieName]("session-persistence"),
					LifetimeType: helpers.GetPointer(gatewayv1.PermanentCookieLifetimeType),
				},
			},
			validator: createDurationValidator(),
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			_, errors := validateSessionPersistenceConfig(
				test.sessionPersistence,
				field.NewPath("sessionPersistence"),
				test.validator,
			)
			g.Expect(errors).To(Equal(test.expectedErrors))
		})
	}
}

func TestL4RouteSpec_BackendRefs(t *testing.T) {
	t.Parallel()

	svc1 := types.NamespacedName{Namespace: "test", Name: "svc1"}
	svc2 := types.NamespacedName{Namespace: "test", Name: "svc2"}

	tests := []struct {
		name     string
		expected []BackendRef
		spec     L4RouteSpec
	}{
		{
			name: "multi-backend route returns BackendRefs",
			spec: L4RouteSpec{
				BackendRefs: []BackendRef{
					{SvcNsName: svc1, Valid: true, Weight: 80},
					{SvcNsName: svc2, Valid: true, Weight: 20},
				},
			},
			expected: []BackendRef{
				{SvcNsName: svc1, Valid: true, Weight: 80},
				{SvcNsName: svc2, Valid: true, Weight: 20},
			},
		},
		{
			name: "single backend route with valid BackendRef",
			spec: L4RouteSpec{
				BackendRefs: []BackendRef{
					{
						SvcNsName: svc1,
						Valid:     true,
						Weight:    1,
					},
				},
			},
			expected: []BackendRef{
				{SvcNsName: svc1, Valid: true, Weight: 1},
			},
		},
		{
			name: "single backend route with invalid BackendRef",
			spec: L4RouteSpec{
				BackendRefs: []BackendRef{
					{
						SvcNsName:          svc1,
						Valid:              false,
						InvalidForGateways: map[types.NamespacedName]conditions.Condition{},
					},
				},
			},
			expected: []BackendRef{
				{
					SvcNsName:          svc1,
					Valid:              false,
					InvalidForGateways: map[types.NamespacedName]conditions.Condition{},
				},
			},
		},
		{
			name:     "empty route with no backends has nil BackendRefs",
			spec:     L4RouteSpec{},
			expected: nil,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			result := test.spec.BackendRefs
			g.Expect(result).To(Equal(test.expected))
		})
	}
}
