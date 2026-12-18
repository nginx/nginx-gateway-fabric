package status

import (
	"fmt"
	"slices"
	"testing"

	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	inference "sigs.k8s.io/gateway-api-inference-extension/api/v1"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	ngfAPI "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/kinds"
)

func TestNewNginxGatewayStatusSetter(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name              string
		status, newStatus ngfAPI.NginxGatewayStatus
		expStatusSet      bool
	}{
		{
			name:         "NginxGateway has no status",
			expStatusSet: true,
			newStatus: ngfAPI.NginxGatewayStatus{
				Conditions: []metav1.Condition{{Message: "some condition"}},
			},
			status: ngfAPI.NginxGatewayStatus{},
		},
		{
			name:         "NginxGateway has old status",
			expStatusSet: true,
			newStatus: ngfAPI.NginxGatewayStatus{
				Conditions: []metav1.Condition{{Message: "new condition"}},
			},
			status: ngfAPI.NginxGatewayStatus{
				Conditions: []metav1.Condition{{Message: "old condition"}},
			},
		},
		{
			name:         "NginxGateway has same status",
			expStatusSet: false,
			newStatus: ngfAPI.NginxGatewayStatus{
				Conditions: []metav1.Condition{{Message: "same condition"}},
			},
			status: ngfAPI.NginxGatewayStatus{
				Conditions: []metav1.Condition{{Message: "same condition"}},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			setter := newNginxGatewayStatusSetter(test.newStatus)
			obj := &ngfAPI.NginxGateway{Status: test.status}

			statusSet := setter(obj)

			g.Expect(statusSet).To(Equal(test.expStatusSet))
			g.Expect(obj.Status).To(Equal(test.newStatus))
		})
	}
}

func TestNewGatewayStatusSetter(t *testing.T) {
	t.Parallel()
	expAddress := gatewayv1.GatewayStatusAddress{
		Type:  helpers.GetPointer(gatewayv1.IPAddressType),
		Value: "10.0.0.0",
	}

	const foreignType = "example.com/Foreign"

	newCond := metav1.Condition{Type: string(gatewayv1.GatewayConditionAccepted), Message: "new condition"}
	oldCond := metav1.Condition{Type: string(gatewayv1.GatewayConditionAccepted), Message: "old condition"}
	sameCond := metav1.Condition{Type: string(gatewayv1.GatewayConditionAccepted), Message: "same condition"}
	foreignCond := metav1.Condition{Type: foreignType, Status: metav1.ConditionTrue, Reason: "Seeded"}

	newListenerCond := metav1.Condition{Type: string(gatewayv1.ListenerConditionAccepted), Message: "new condition"}
	foreignListenerCond := metav1.Condition{Type: foreignType, Status: metav1.ConditionTrue, Reason: "Seeded"}

	tests := []struct {
		status       gatewayv1.GatewayStatus
		newStatus    gatewayv1.GatewayStatus
		expStatus    gatewayv1.GatewayStatus
		name         string
		expStatusSet bool
	}{
		{
			name: "Gateway has no status",
			newStatus: gatewayv1.GatewayStatus{
				Conditions: []metav1.Condition{newCond},
				Addresses:  []gatewayv1.GatewayStatusAddress{expAddress},
			},
			status: gatewayv1.GatewayStatus{},
			expStatus: gatewayv1.GatewayStatus{
				Conditions: []metav1.Condition{newCond},
				Addresses:  []gatewayv1.GatewayStatusAddress{expAddress},
			},
			expStatusSet: true,
		},
		{
			name: "Gateway has old status",
			newStatus: gatewayv1.GatewayStatus{
				Conditions: []metav1.Condition{newCond},
				Addresses:  []gatewayv1.GatewayStatusAddress{expAddress},
			},
			status: gatewayv1.GatewayStatus{
				Conditions: []metav1.Condition{oldCond},
				Addresses:  []gatewayv1.GatewayStatusAddress{expAddress},
			},
			expStatus: gatewayv1.GatewayStatus{
				Conditions: []metav1.Condition{newCond},
				Addresses:  []gatewayv1.GatewayStatusAddress{expAddress},
			},
			expStatusSet: true,
		},
		{
			name: "Gateway has same status",
			newStatus: gatewayv1.GatewayStatus{
				Conditions: []metav1.Condition{sameCond},
				Addresses:  []gatewayv1.GatewayStatusAddress{expAddress},
			},
			status: gatewayv1.GatewayStatus{
				Conditions: []metav1.Condition{sameCond},
				Addresses:  []gatewayv1.GatewayStatusAddress{expAddress},
			},
			expStatus: gatewayv1.GatewayStatus{
				Conditions: []metav1.Condition{sameCond},
				Addresses:  []gatewayv1.GatewayStatusAddress{expAddress},
			},
			expStatusSet: false,
		},
		{
			name: "Gateway has foreign condition which is preserved",
			newStatus: gatewayv1.GatewayStatus{
				Conditions: []metav1.Condition{newCond},
			},
			status: gatewayv1.GatewayStatus{
				Conditions: []metav1.Condition{oldCond, foreignCond},
			},
			expStatus: gatewayv1.GatewayStatus{
				Conditions: []metav1.Condition{newCond, foreignCond},
			},
			expStatusSet: true,
		},
		{
			name: "Gateway has foreign condition and same owned conditions, no update",
			newStatus: gatewayv1.GatewayStatus{
				Conditions: []metav1.Condition{sameCond},
			},
			status: gatewayv1.GatewayStatus{
				Conditions: []metav1.Condition{sameCond, foreignCond},
			},
			expStatus: gatewayv1.GatewayStatus{
				Conditions: []metav1.Condition{sameCond, foreignCond},
			},
			expStatusSet: false,
		},
		{
			name: "Listener has foreign condition which is preserved",
			newStatus: gatewayv1.GatewayStatus{
				Listeners: []gatewayv1.ListenerStatus{
					{Name: "http", Conditions: []metav1.Condition{newListenerCond}},
					{Name: "https", Conditions: []metav1.Condition{newListenerCond}},
				},
			},
			status: gatewayv1.GatewayStatus{
				Listeners: []gatewayv1.ListenerStatus{
					{Name: "http", Conditions: []metav1.Condition{foreignListenerCond}},
				},
			},
			expStatus: gatewayv1.GatewayStatus{
				Listeners: []gatewayv1.ListenerStatus{
					{Name: "http", Conditions: []metav1.Condition{newListenerCond, foreignListenerCond}},
					{Name: "https", Conditions: []metav1.Condition{newListenerCond}},
				},
			},
			expStatusSet: true,
		},
		{
			name: "Listener has foreign condition and same owned conditions, no update",
			newStatus: gatewayv1.GatewayStatus{
				Listeners: []gatewayv1.ListenerStatus{
					{Name: "http", Conditions: []metav1.Condition{newListenerCond}},
				},
			},
			status: gatewayv1.GatewayStatus{
				Listeners: []gatewayv1.ListenerStatus{
					{Name: "http", Conditions: []metav1.Condition{newListenerCond, foreignListenerCond}},
				},
			},
			expStatus: gatewayv1.GatewayStatus{
				Listeners: []gatewayv1.ListenerStatus{
					{Name: "http", Conditions: []metav1.Condition{newListenerCond, foreignListenerCond}},
				},
			},
			expStatusSet: false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			setter := newGatewayStatusSetter(test.newStatus)
			obj := &gatewayv1.Gateway{Status: test.status}

			statusSet := setter(obj)

			g.Expect(statusSet).To(Equal(test.expStatusSet))
			g.Expect(obj.Status).To(Equal(test.expStatus))
		})
	}
}

// testOwnedEntriesSetter runs the cases that a Setter, which writes only the status entries of its own controller,
// must pass for every kind of object it supports. Each of newObjects returns a new object and its status entries.
func testOwnedEntriesSetter[T any](
	t *testing.T,
	newSetter func(entries []T) Setter,
	entry func(controllerName, message string) T,
	newObjects ...func() (client.Object, *[]T),
) {
	t.Helper()

	ours := func(message string) T { return entry(gatewayCtlrName, message) }
	other := entry("other-controller", "other condition")

	tests := []struct {
		name             string
		live, newEntries []T
		expEntries       []T
		expStatusSet     bool
	}{
		{
			name:         "no status",
			newEntries:   []T{ours("new")},
			expEntries:   []T{ours("new")},
			expStatusSet: true,
		},
		{
			name:         "old status",
			live:         []T{ours("old")},
			newEntries:   []T{ours("new")},
			expEntries:   []T{ours("new")},
			expStatusSet: true,
		},
		{
			name:         "old status and other controller status",
			live:         []T{other, ours("old")},
			newEntries:   []T{ours("new")},
			expEntries:   []T{ours("new"), other},
			expStatusSet: true,
		},
		{
			name:       "same status",
			live:       []T{ours("same")},
			newEntries: []T{ours("same")},
			expEntries: []T{ours("same")},
		},
		{
			name:         "cleanup keeps other controller status",
			live:         []T{other, ours("old")},
			expEntries:   []T{other},
			expStatusSet: true,
		},
	}

	for _, test := range tests {
		for _, newObject := range newObjects {
			obj, entries := newObject()

			t.Run(fmt.Sprintf("%s %T", test.name, obj), func(t *testing.T) {
				t.Parallel()
				g := NewWithT(t)

				*entries = slices.Clone(test.live)
				setter := newSetter(test.newEntries)

				g.Expect(setter(obj)).To(Equal(test.expStatusSet))
				g.Expect(*entries).To(ConsistOf(test.expEntries))

				// A retry after a conflict runs the same Setter again, which must not duplicate any entry.
				g.Expect(setter(obj)).To(BeFalse())
				g.Expect(*entries).To(ConsistOf(test.expEntries))
			})
		}
	}
}

func TestNewRouteStatusSetter(t *testing.T) {
	t.Parallel()

	testOwnedEntriesSetter(
		t,
		func(parents []gatewayv1.RouteParentStatus) Setter {
			return newRouteStatusSetter(gatewayv1.RouteStatus{Parents: parents}, gatewayCtlrName)
		},
		func(controllerName, message string) gatewayv1.RouteParentStatus {
			return gatewayv1.RouteParentStatus{
				ControllerName: gatewayv1.GatewayController(controllerName),
				Conditions:     []metav1.Condition{{Message: message}},
			}
		},
		func() (client.Object, *[]gatewayv1.RouteParentStatus) {
			r := &gatewayv1.HTTPRoute{}
			return r, &r.Status.Parents
		},
		func() (client.Object, *[]gatewayv1.RouteParentStatus) {
			r := &gatewayv1.GRPCRoute{}
			return r, &r.Status.Parents
		},
		func() (client.Object, *[]gatewayv1.RouteParentStatus) {
			r := &gatewayv1.TLSRoute{}
			return r, &r.Status.Parents
		},
		func() (client.Object, *[]gatewayv1.RouteParentStatus) {
			r := &gatewayv1.TCPRoute{}
			return r, &r.Status.Parents
		},
		func() (client.Object, *[]gatewayv1.RouteParentStatus) {
			r := &gatewayv1.UDPRoute{}
			return r, &r.Status.Parents
		},
		func() (client.Object, *[]gatewayv1.RouteParentStatus) {
			r := &ngfAPI.MCPRoute{}
			return r, &r.Status.Parents
		},
	)
}

func TestNewPolicyStatusSetter(t *testing.T) {
	t.Parallel()

	testOwnedEntriesSetter(
		t,
		func(ancestors []gatewayv1.PolicyAncestorStatus) Setter {
			return newPolicyStatusSetter(gatewayv1.PolicyStatus{Ancestors: ancestors}, gatewayCtlrName)
		},
		func(controllerName, message string) gatewayv1.PolicyAncestorStatus {
			return gatewayv1.PolicyAncestorStatus{
				ControllerName: gatewayv1.GatewayController(controllerName),
				Conditions:     []metav1.Condition{{Message: message}},
			}
		},
		func() (client.Object, *[]gatewayv1.PolicyAncestorStatus) {
			p := &gatewayv1.BackendTLSPolicy{}
			return p, &p.Status.Ancestors
		},
		func() (client.Object, *[]gatewayv1.PolicyAncestorStatus) {
			p := &ngfAPI.ClientSettingsPolicy{}
			return p, &p.Status.Ancestors
		},
	)
}

func TestNewControllerStatusSetter(t *testing.T) {
	t.Parallel()

	testOwnedEntriesSetter(
		t,
		func(controllers []ngfAPI.ControllerStatus) Setter {
			return newControllerStatusSetter(controllers, gatewayCtlrName)
		},
		func(controllerName, message string) ngfAPI.ControllerStatus {
			return ngfAPI.ControllerStatus{
				ControllerName: gatewayv1.GatewayController(controllerName),
				Conditions:     []metav1.Condition{{Message: message}},
			}
		},
		func() (client.Object, *[]ngfAPI.ControllerStatus) {
			f := &ngfAPI.SnippetsFilter{}
			return f, &f.Status.Controllers
		},
		func() (client.Object, *[]ngfAPI.ControllerStatus) {
			f := &ngfAPI.AuthenticationFilter{}
			return f, &f.Status.Controllers
		},
		func() (client.Object, *[]ngfAPI.ControllerStatus) {
			lb := &ngfAPI.ExternalLoadBalancer{}
			return lb, &lb.Status.Controllers
		},
	)
}

func TestNewGatewayClassStatusSetter(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name              string
		status, newStatus gatewayv1.GatewayClassStatus
		expStatusSet      bool
	}{
		{
			name: "GatewayClass has no status",
			newStatus: gatewayv1.GatewayClassStatus{
				Conditions: []metav1.Condition{{Message: "new condition"}},
			},
			expStatusSet: true,
		},
		{
			name: "GatewayClass has old status",
			newStatus: gatewayv1.GatewayClassStatus{
				Conditions: []metav1.Condition{{Message: "new condition"}},
			},
			status: gatewayv1.GatewayClassStatus{
				Conditions: []metav1.Condition{{Message: "old condition"}},
			},
			expStatusSet: true,
		},
		{
			name: "GatewayClass has same status",
			newStatus: gatewayv1.GatewayClassStatus{
				Conditions: []metav1.Condition{{Message: "same condition"}},
			},
			status: gatewayv1.GatewayClassStatus{
				Conditions: []metav1.Condition{{Message: "same condition"}},
			},
			expStatusSet: false,
		},
		{
			name: "GatewayClass has same conditions but different SupportedFeatures",
			newStatus: gatewayv1.GatewayClassStatus{
				Conditions:        []metav1.Condition{{Message: "same condition"}},
				SupportedFeatures: []gatewayv1.SupportedFeature{{Name: "Feature1"}},
			},
			status: gatewayv1.GatewayClassStatus{
				Conditions:        []metav1.Condition{{Message: "same condition"}},
				SupportedFeatures: []gatewayv1.SupportedFeature{{Name: "Feature2"}},
			},
			expStatusSet: true,
		},
		{
			name: "GatewayClass has same conditions and same SupportedFeatures",
			newStatus: gatewayv1.GatewayClassStatus{
				Conditions:        []metav1.Condition{{Message: "same condition"}},
				SupportedFeatures: []gatewayv1.SupportedFeature{{Name: "Feature1"}},
			},
			status: gatewayv1.GatewayClassStatus{
				Conditions:        []metav1.Condition{{Message: "same condition"}},
				SupportedFeatures: []gatewayv1.SupportedFeature{{Name: "Feature1"}},
			},
			expStatusSet: false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			setter := newGatewayClassStatusSetter(test.newStatus)
			obj := &gatewayv1.GatewayClass{Status: test.status}

			statusSet := setter(obj)

			g.Expect(statusSet).To(Equal(test.expStatusSet))
			g.Expect(obj.Status).To(Equal(test.newStatus))
		})
	}
}

func TestGWStatusEqual(t *testing.T) {
	t.Parallel()
	getDefaultStatus := func() gatewayv1.GatewayStatus {
		return gatewayv1.GatewayStatus{
			Addresses: []gatewayv1.GatewayStatusAddress{
				{
					Type:  helpers.GetPointer(gatewayv1.IPAddressType),
					Value: "10.0.0.0",
				},
				{
					Type:  helpers.GetPointer(gatewayv1.IPAddressType),
					Value: "11.0.0.0",
				},
			},
			Conditions: []metav1.Condition{
				{
					Type: "type", /* conditions are covered by another test*/
				},
			},
			Listeners: []gatewayv1.ListenerStatus{
				{
					Name: "listener1",
					SupportedKinds: []gatewayv1.RouteGroupKind{
						{
							Group: helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName),
							Kind:  kinds.HTTPRoute,
						},
						{
							Group: helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName),
							Kind:  "TCPRoute",
						},
					},
					AttachedRoutes: 1,
					Conditions: []metav1.Condition{
						{
							Type: "type", /* conditions are covered by another test*/
						},
					},
				},
				{
					Name: "listener2",
					SupportedKinds: []gatewayv1.RouteGroupKind{
						{
							Group: helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName),
							Kind:  kinds.HTTPRoute,
						},
					},
					AttachedRoutes: 1,
					Conditions: []metav1.Condition{
						{
							Type: "type", /* conditions are covered by another test*/
						},
					},
				},
				{
					Name: "listener3",
					SupportedKinds: []gatewayv1.RouteGroupKind{
						{
							Group: helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName),
							Kind:  kinds.HTTPRoute,
						},
					},
					AttachedRoutes: 1,
					Conditions: []metav1.Condition{
						{
							Type: "type", /* conditions are covered by another test*/
						},
					},
				},
			},
			AttachedListenerSets: helpers.GetPointer(int32(1)),
		}
	}

	getModifiedStatus := func(mod func(gatewayv1.GatewayStatus) gatewayv1.GatewayStatus) gatewayv1.GatewayStatus {
		return mod(getDefaultStatus())
	}

	tests := []struct {
		prevStatus gatewayv1.GatewayStatus
		curStatus  gatewayv1.GatewayStatus
		name       string
		expEqual   bool
	}{
		{
			name:       "different number of addresses",
			prevStatus: getDefaultStatus(),
			curStatus: getModifiedStatus(func(status gatewayv1.GatewayStatus) gatewayv1.GatewayStatus {
				status.Addresses = status.Addresses[:1]
				return status
			}),
			expEqual: false,
		},
		{
			name:       "different address type",
			prevStatus: getDefaultStatus(),
			curStatus: getModifiedStatus(func(status gatewayv1.GatewayStatus) gatewayv1.GatewayStatus {
				status.Addresses[1].Type = helpers.GetPointer(gatewayv1.HostnameAddressType)
				return status
			}),
			expEqual: false,
		},
		{
			name:       "different address value",
			prevStatus: getDefaultStatus(),
			curStatus: getModifiedStatus(func(status gatewayv1.GatewayStatus) gatewayv1.GatewayStatus {
				status.Addresses[0].Value = "12.0.0.0"
				return status
			}),
			expEqual: false,
		},
		{
			name:       "different conditions",
			prevStatus: getDefaultStatus(),
			curStatus: getModifiedStatus(func(status gatewayv1.GatewayStatus) gatewayv1.GatewayStatus {
				status.Conditions[0].Type = "different"
				return status
			}),
			expEqual: false,
		},
		{
			name:       "different number of listener statuses",
			prevStatus: getDefaultStatus(),
			curStatus: getModifiedStatus(func(status gatewayv1.GatewayStatus) gatewayv1.GatewayStatus {
				status.Listeners = status.Listeners[:2]
				return status
			}),
			expEqual: false,
		},
		{
			name:       "different listener status name",
			prevStatus: getDefaultStatus(),
			curStatus: getModifiedStatus(func(status gatewayv1.GatewayStatus) gatewayv1.GatewayStatus {
				status.Listeners[2].Name = "different"
				return status
			}),
			expEqual: false,
		},
		{
			name:       "different listener status attached routes",
			prevStatus: getDefaultStatus(),
			curStatus: getModifiedStatus(func(status gatewayv1.GatewayStatus) gatewayv1.GatewayStatus {
				status.Listeners[1].AttachedRoutes++
				return status
			}),
			expEqual: false,
		},
		{
			name:       "different listener status conditions",
			prevStatus: getDefaultStatus(),
			curStatus: getModifiedStatus(func(status gatewayv1.GatewayStatus) gatewayv1.GatewayStatus {
				status.Listeners[0].Conditions[0].Type = "different"
				return status
			}),
			expEqual: false,
		},
		{
			name:       "different listener status supported kinds (different number)",
			prevStatus: getDefaultStatus(),
			curStatus: getModifiedStatus(func(status gatewayv1.GatewayStatus) gatewayv1.GatewayStatus {
				status.Listeners[0].SupportedKinds = status.Listeners[0].SupportedKinds[:1]
				return status
			}),
			expEqual: false,
		},
		{
			name:       "different listener status supported kinds (different kind)",
			prevStatus: getDefaultStatus(),
			curStatus: getModifiedStatus(func(status gatewayv1.GatewayStatus) gatewayv1.GatewayStatus {
				status.Listeners[1].SupportedKinds[0].Kind = "TCPRoute"
				return status
			}),
			expEqual: false,
		},
		{
			name:       "different listener status supported kinds (different group)",
			prevStatus: getDefaultStatus(),
			curStatus: getModifiedStatus(func(status gatewayv1.GatewayStatus) gatewayv1.GatewayStatus {
				status.Listeners[1].SupportedKinds[0].Group = helpers.GetPointer[gatewayv1.Group]("different")
				return status
			}),
			expEqual: false,
		},
		{
			name:       "different attached listener sets count",
			prevStatus: getDefaultStatus(),
			curStatus: getModifiedStatus(func(status gatewayv1.GatewayStatus) gatewayv1.GatewayStatus {
				status.AttachedListenerSets = helpers.GetPointer(int32(3))
				return status
			}),
			expEqual: false,
		},
		{
			name:       "equal",
			prevStatus: getDefaultStatus(),
			curStatus:  getDefaultStatus(),
			expEqual:   true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			equal := gwStatusEqual(test.prevStatus, test.curStatus)
			g.Expect(equal).To(Equal(test.expEqual))
		})
	}
}

func TestHRStatusEqual(t *testing.T) {
	t.Parallel()
	testConds := []metav1.Condition{
		{
			Type: "type", /* conditions are covered by another test*/
		},
	}

	previousStatus := gatewayv1.HTTPRouteStatus{
		RouteStatus: gatewayv1.RouteStatus{
			Parents: []gatewayv1.RouteParentStatus{
				{
					ParentRef: gatewayv1.ParentReference{
						Namespace:   helpers.GetPointer[gatewayv1.Namespace]("test"),
						Name:        "our-parent",
						SectionName: helpers.GetPointer[gatewayv1.SectionName]("section1"),
					},
					ControllerName: "ours",
					Conditions:     testConds,
				},
				{
					ParentRef: gatewayv1.ParentReference{
						Namespace:   helpers.GetPointer[gatewayv1.Namespace]("test"),
						Name:        "not-our-parent",
						SectionName: helpers.GetPointer[gatewayv1.SectionName]("section1"),
					},
					ControllerName: "not-ours",
					Conditions:     testConds,
				},
				{
					ParentRef: gatewayv1.ParentReference{
						Namespace:   helpers.GetPointer[gatewayv1.Namespace]("test"),
						Name:        "our-parent",
						SectionName: helpers.GetPointer[gatewayv1.SectionName]("section2"),
					},
					ControllerName: "ours",
					Conditions:     testConds,
				},
				{
					ParentRef: gatewayv1.ParentReference{
						Namespace:   helpers.GetPointer[gatewayv1.Namespace]("test"),
						Name:        "not-our-parent",
						SectionName: helpers.GetPointer[gatewayv1.SectionName]("section2"),
					},
					ControllerName: "not-ours",
					Conditions:     testConds,
				},
			},
		},
	}

	getDefaultStatus := func() gatewayv1.HTTPRouteStatus {
		return gatewayv1.HTTPRouteStatus{
			RouteStatus: gatewayv1.RouteStatus{
				Parents: []gatewayv1.RouteParentStatus{
					{
						ParentRef: gatewayv1.ParentReference{
							Namespace:   helpers.GetPointer[gatewayv1.Namespace]("test"),
							Name:        "our-parent",
							SectionName: helpers.GetPointer[gatewayv1.SectionName]("section1"),
						},
						ControllerName: "ours",
						Conditions:     testConds,
					},
					{
						ParentRef: gatewayv1.ParentReference{
							Namespace:   helpers.GetPointer[gatewayv1.Namespace]("test"),
							Name:        "our-parent",
							SectionName: helpers.GetPointer[gatewayv1.SectionName]("section2"),
						},
						ControllerName: "ours",
						Conditions:     testConds,
					},
				},
			},
		}
	}

	newParentStatus := gatewayv1.RouteParentStatus{
		ParentRef: gatewayv1.ParentReference{
			Namespace:   helpers.GetPointer[gatewayv1.Namespace]("test"),
			Name:        "our-parent",
			SectionName: helpers.GetPointer[gatewayv1.SectionName]("section3"),
		},
		ControllerName: "ours",
		Conditions:     testConds,
	}

	getModifiedStatus := func(
		mod func(status gatewayv1.HTTPRouteStatus) gatewayv1.HTTPRouteStatus,
	) gatewayv1.HTTPRouteStatus {
		return mod(getDefaultStatus())
	}

	tests := []struct {
		name       string
		prevStatus gatewayv1.HTTPRouteStatus
		curStatus  gatewayv1.HTTPRouteStatus
		expEqual   bool
	}{
		{
			name:       "stale status",
			prevStatus: previousStatus,
			curStatus: getModifiedStatus(func(status gatewayv1.HTTPRouteStatus) gatewayv1.HTTPRouteStatus {
				// remove last parent status
				status.Parents = status.Parents[:1]
				return status
			}),
			expEqual: false,
		},
		{
			name:       "new status",
			prevStatus: previousStatus,
			curStatus: getModifiedStatus(func(status gatewayv1.HTTPRouteStatus) gatewayv1.HTTPRouteStatus {
				// add another parent status
				status.Parents = append(status.Parents, newParentStatus)
				return status
			}),
			expEqual: false,
		},
		{
			name:       "equal",
			prevStatus: previousStatus,
			curStatus:  getDefaultStatus(),
			expEqual:   true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			equal := routeStatusEqual("ours", test.prevStatus.Parents, test.curStatus.Parents)
			g.Expect(equal).To(Equal(test.expEqual))
		})
	}
}

func TestGroupsEqual(t *testing.T) {
	t.Parallel()

	empty := gatewayv1.Group("")
	core := gatewayv1.Group("core")
	other := gatewayv1.Group("example.com")

	tests := []struct {
		g1, g2   *gatewayv1.Group
		name     string
		expEqual bool
	}{
		{
			name:     "both nil",
			expEqual: true,
		},
		{
			name:     "nil and empty",
			g2:       &empty,
			expEqual: true,
		},
		{
			name:     "nil and core",
			g2:       &core,
			expEqual: true,
		},
		{
			name:     "empty and core",
			g1:       &empty,
			g2:       &core,
			expEqual: true,
		},
		{
			name:     "core and core",
			g1:       &core,
			g2:       &core,
			expEqual: true,
		},
		{
			name:     "nil and other",
			g2:       &other,
			expEqual: false,
		},
		{
			name:     "core and other",
			g1:       &core,
			g2:       &other,
			expEqual: false,
		},
		{
			name:     "empty and other",
			g1:       &empty,
			g2:       &other,
			expEqual: false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			g.Expect(groupsEqual(test.g1, test.g2)).To(Equal(test.expEqual))
			g.Expect(groupsEqual(test.g2, test.g1)).To(Equal(test.expEqual))
		})
	}
}

func TestRouteParentStatusEqual(t *testing.T) {
	t.Parallel()
	getDefaultStatus := func() gatewayv1.RouteParentStatus {
		return gatewayv1.RouteParentStatus{
			ParentRef: gatewayv1.ParentReference{
				Namespace:   helpers.GetPointer[gatewayv1.Namespace]("test"),
				Name:        "parent",
				SectionName: helpers.GetPointer[gatewayv1.SectionName]("section"),
			},
			ControllerName: "controller",
			Conditions: []metav1.Condition{
				{
					Type: "type", /* conditions are covered by another test*/
				},
			},
		}
	}

	getModifiedStatus := func(
		mod func(gatewayv1.RouteParentStatus) gatewayv1.RouteParentStatus,
	) gatewayv1.RouteParentStatus {
		return mod(getDefaultStatus())
	}

	tests := []struct {
		name     string
		p1       gatewayv1.RouteParentStatus
		p2       gatewayv1.RouteParentStatus
		expEqual bool
	}{
		{
			name: "different controller name",
			p1:   getDefaultStatus(),
			p2: getModifiedStatus(func(status gatewayv1.RouteParentStatus) gatewayv1.RouteParentStatus {
				status.ControllerName = "different"
				return status
			}),
			expEqual: false,
		},
		{
			name: "different parentRef name",
			p1:   getDefaultStatus(),
			p2: getModifiedStatus(func(status gatewayv1.RouteParentStatus) gatewayv1.RouteParentStatus {
				status.ParentRef.Name = "different"
				return status
			}),
			expEqual: false,
		},
		{
			name: "different parentRef namespace",
			p1:   getDefaultStatus(),
			p2: getModifiedStatus(func(status gatewayv1.RouteParentStatus) gatewayv1.RouteParentStatus {
				status.ParentRef.Namespace = helpers.GetPointer[gatewayv1.Namespace]("different")
				return status
			}),
			expEqual: false,
		},
		{
			name: "different parentRef section name",
			p1:   getDefaultStatus(),
			p2: getModifiedStatus(func(status gatewayv1.RouteParentStatus) gatewayv1.RouteParentStatus {
				status.ParentRef.SectionName = helpers.GetPointer[gatewayv1.SectionName]("different")
				return status
			}),
			expEqual: false,
		},
		{
			name: "different parentRef kind",
			p1:   getDefaultStatus(),
			p2: getModifiedStatus(func(status gatewayv1.RouteParentStatus) gatewayv1.RouteParentStatus {
				status.ParentRef.Kind = helpers.GetPointer[gatewayv1.Kind]("different")
				return status
			}),
			expEqual: false,
		},
		{
			name: "different conditions",
			p1:   getDefaultStatus(),
			p2: getModifiedStatus(func(status gatewayv1.RouteParentStatus) gatewayv1.RouteParentStatus {
				status.Conditions[0].Type = "different"
				return status
			}),
			expEqual: false,
		},
		{
			name:     "equal",
			p1:       getDefaultStatus(),
			p2:       getDefaultStatus(),
			expEqual: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			equal := routeParentStatusEqual(test.p1, test.p2)
			g.Expect(equal).To(Equal(test.expEqual))
		})
	}
}

func TestPolicyStatusEqual(t *testing.T) {
	t.Parallel()
	getPolicyStatus := func() gatewayv1.PolicyStatus {
		return gatewayv1.PolicyStatus{
			Ancestors: []gatewayv1.PolicyAncestorStatus{
				{
					AncestorRef: gatewayv1.ParentReference{
						Namespace: helpers.GetPointer[gatewayv1.Namespace]("ns1"),
						Name:      "ancestor1",
						Group:     helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName),
						Kind:      helpers.GetPointer[gatewayv1.Kind](kinds.Gateway),
					},
					ControllerName: "ctlr1",
					Conditions:     []metav1.Condition{{Type: "otherType", Status: "otherStatus"}},
				},
			},
		}
	}

	type modFunc func(s gatewayv1.PolicyStatus) gatewayv1.PolicyStatus

	getModifiedPolicyStatus := func(mod modFunc) gatewayv1.PolicyStatus {
		return mod(getPolicyStatus())
	}

	prevMultiple := getPolicyStatus()
	prevMultiple.Ancestors = append(
		prevMultiple.Ancestors,
		getModifiedPolicyStatus(func(s gatewayv1.PolicyStatus) gatewayv1.PolicyStatus {
			ns := "ns2"
			s.Ancestors[0].AncestorRef.Name = "ancestor2"
			s.Ancestors[0].AncestorRef.Namespace = (*gatewayv1.Namespace)(&ns)
			s.Ancestors[0].ControllerName = "ctlr2"
			return s
		}).Ancestors...)

	currMultiple := getPolicyStatus()
	currMultiple.Ancestors = append(
		currMultiple.Ancestors,
		getModifiedPolicyStatus(func(s gatewayv1.PolicyStatus) gatewayv1.PolicyStatus {
			ns := "ns3"
			s.Ancestors[0].AncestorRef.Name = "ancestor3"
			s.Ancestors[0].AncestorRef.Namespace = (*gatewayv1.Namespace)(&ns)
			s.Ancestors[0].ControllerName = "ctlr3"
			return s
		}).Ancestors...)

	tests := []struct {
		name           string
		controllerName string
		previous       gatewayv1.PolicyStatus
		current        gatewayv1.PolicyStatus
		expEqual       bool
	}{
		{
			name:           "status equal",
			previous:       getPolicyStatus(),
			current:        getPolicyStatus(),
			controllerName: "ctlr1",
			expEqual:       true,
		},
		{
			name:     "status not equal, different ancestor name",
			previous: getPolicyStatus(),
			current: getModifiedPolicyStatus(func(s gatewayv1.PolicyStatus) gatewayv1.PolicyStatus {
				s.Ancestors[0].AncestorRef.Name = "diff"
				return s
			}),
			controllerName: "ctlr1",
			expEqual:       false,
		},
		{
			name:     "status not equal, different ancestor namespace",
			previous: getPolicyStatus(),
			current: getModifiedPolicyStatus(func(s gatewayv1.PolicyStatus) gatewayv1.PolicyStatus {
				ns := "diff"
				s.Ancestors[0].AncestorRef.Namespace = (*gatewayv1.Namespace)(&ns)
				return s
			}),
			controllerName: "ctlr1",
			expEqual:       false,
		},
		{
			name:     "status not equal, different ancestor kind",
			previous: getPolicyStatus(),
			current: getModifiedPolicyStatus(func(s gatewayv1.PolicyStatus) gatewayv1.PolicyStatus {
				s.Ancestors[0].AncestorRef.Kind = helpers.GetPointer[gatewayv1.Kind]("diff")
				return s
			}),
			controllerName: "ctlr1",
			expEqual:       false,
		},
		{
			name:     "status not equal, different ancestor group",
			previous: getPolicyStatus(),
			current: getModifiedPolicyStatus(func(s gatewayv1.PolicyStatus) gatewayv1.PolicyStatus {
				s.Ancestors[0].AncestorRef.Group = helpers.GetPointer[gatewayv1.Group]("diff")
				return s
			}),
			controllerName: "ctlr1",
			expEqual:       false,
		},
		{
			name: "status equal, ancestor group empty string and core are equivalent",
			previous: getModifiedPolicyStatus(func(s gatewayv1.PolicyStatus) gatewayv1.PolicyStatus {
				s.Ancestors[0].AncestorRef.Group = helpers.GetPointer[gatewayv1.Group]("")
				return s
			}),
			current: getModifiedPolicyStatus(func(s gatewayv1.PolicyStatus) gatewayv1.PolicyStatus {
				s.Ancestors[0].AncestorRef.Group = helpers.GetPointer[gatewayv1.Group]("core")
				return s
			}),
			controllerName: "ctlr1",
			expEqual:       true,
		},
		{
			name: "status equal, ancestor group nil and core are equivalent",
			previous: getModifiedPolicyStatus(func(s gatewayv1.PolicyStatus) gatewayv1.PolicyStatus {
				s.Ancestors[0].AncestorRef.Group = nil
				return s
			}),
			current: getModifiedPolicyStatus(func(s gatewayv1.PolicyStatus) gatewayv1.PolicyStatus {
				s.Ancestors[0].AncestorRef.Group = helpers.GetPointer[gatewayv1.Group]("core")
				return s
			}),
			controllerName: "ctlr1",
			expEqual:       true,
		},
		{
			name:     "status not equal, different controller name on current",
			previous: getPolicyStatus(),
			current: getModifiedPolicyStatus(func(s gatewayv1.PolicyStatus) gatewayv1.PolicyStatus {
				s.Ancestors[0].ControllerName = "diff"
				return s
			}),
			controllerName: "ctlr1",
			expEqual:       false,
		},
		{
			name:     "status not equal, different conds",
			previous: getPolicyStatus(),
			current: getModifiedPolicyStatus(func(s gatewayv1.PolicyStatus) gatewayv1.PolicyStatus {
				s.Ancestors[0].Conditions = nil
				return s
			}),
			controllerName: "ctlr1",
			expEqual:       false,
		},
		{
			name: "status not equal, different controller name on previous",
			previous: getModifiedPolicyStatus(func(s gatewayv1.PolicyStatus) gatewayv1.PolicyStatus {
				s.Ancestors[0].ControllerName = "diff"
				return s
			}),
			current:        getPolicyStatus(),
			controllerName: "ctlr1",
			expEqual:       false,
		},
		{
			name:           "status not equal, different controller ancestor changed",
			previous:       prevMultiple,
			current:        currMultiple,
			controllerName: "ctlr1",
			expEqual:       false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			equal := policyStatusEqual(test.controllerName, test.previous, test.current)
			g.Expect(equal).To(Equal(test.expEqual))
		})
	}
}

func TestInferencePoolStatusSetter(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name                         string
		status, newStatus, expStatus inference.InferencePoolStatus
		expStatusSet                 bool
	}{
		{
			name: "InferencePool has no status",
			newStatus: inference.InferencePoolStatus{
				Parents: []inference.ParentStatus{
					{
						Conditions: []metav1.Condition{{Message: "gateway1 is valid parent ref"}},
						ParentRef: inference.ParentReference{
							Name:      "gateway1",
							Namespace: "test",
						},
					},
				},
			},
			expStatus: inference.InferencePoolStatus{
				Parents: []inference.ParentStatus{
					{
						Conditions: []metav1.Condition{{Message: "gateway1 is valid parent ref"}},
						ParentRef: inference.ParentReference{
							Name:      "gateway1",
							Namespace: "test",
						},
					},
				},
			},
			expStatusSet: true,
		},
		{
			name: "InferencePool updates condition of an existing parent status",
			status: inference.InferencePoolStatus{
				Parents: []inference.ParentStatus{
					{
						Conditions: []metav1.Condition{{Message: "old condition"}},
						ParentRef: inference.ParentReference{
							Name:      "gateway1",
							Namespace: "test",
						},
					},
				},
			},
			newStatus: inference.InferencePoolStatus{
				Parents: []inference.ParentStatus{
					{
						Conditions: []metav1.Condition{{Message: "gateway1 is valid parent ref"}},
						ParentRef: inference.ParentReference{
							Name:      "gateway1",
							Namespace: "test",
						},
					},
				},
			},
			expStatus: inference.InferencePoolStatus{
				Parents: []inference.ParentStatus{
					{
						Conditions: []metav1.Condition{{Message: "gateway1 is valid parent ref"}},
						ParentRef: inference.ParentReference{
							Name:      "gateway1",
							Namespace: "test",
						},
					},
				},
			},
			expStatusSet: true,
		},
		{
			name: "InferencePool has new parent statuses along with existing ones",
			status: inference.InferencePoolStatus{
				Parents: []inference.ParentStatus{
					{
						Conditions: []metav1.Condition{{Message: "gateway1 is valid parent ref"}},
						ParentRef: inference.ParentReference{
							Name:      "gateway1",
							Namespace: "test",
						},
					},
				},
			},
			newStatus: inference.InferencePoolStatus{
				Parents: []inference.ParentStatus{
					{
						Conditions: []metav1.Condition{{Message: "gateway1 is valid parent ref"}},
						ParentRef: inference.ParentReference{
							Name:      "gateway1",
							Namespace: "test",
						},
					},
					{
						Conditions: []metav1.Condition{{Message: "gateway2 is valid parent ref"}},
						ParentRef: inference.ParentReference{
							Name:      "gateway2",
							Namespace: "test",
						},
					},
				},
			},
			expStatus: inference.InferencePoolStatus{
				Parents: []inference.ParentStatus{
					{
						Conditions: []metav1.Condition{{Message: "gateway1 is valid parent ref"}},
						ParentRef: inference.ParentReference{
							Name:      "gateway1",
							Namespace: "test",
						},
					},
					{
						Conditions: []metav1.Condition{{Message: "gateway2 is valid parent ref"}},
						ParentRef: inference.ParentReference{
							Name:      "gateway2",
							Namespace: "test",
						},
					},
				},
			},
			expStatusSet: true,
		},
		{
			name: "InferencePool has parent statuses and one is removed",
			status: inference.InferencePoolStatus{
				Parents: []inference.ParentStatus{
					{
						Conditions: []metav1.Condition{{Message: "gateway1 is valid parent ref"}},
						ParentRef: inference.ParentReference{
							Name:      "gateway1",
							Namespace: "test",
						},
					},
					{
						Conditions: []metav1.Condition{{Message: "gateway2 is valid parent ref"}},
						ParentRef: inference.ParentReference{
							Name:      "gateway2",
							Namespace: "test",
						},
					},
				},
			},
			newStatus: inference.InferencePoolStatus{
				Parents: []inference.ParentStatus{
					{
						Conditions: []metav1.Condition{{Message: "gateway1 is valid parent ref"}},
						ParentRef: inference.ParentReference{
							Name:      "gateway1",
							Namespace: "test",
						},
					},
				},
			},
			expStatus: inference.InferencePoolStatus{
				Parents: []inference.ParentStatus{
					{
						Conditions: []metav1.Condition{{Message: "gateway1 is valid parent ref"}},
						ParentRef: inference.ParentReference{
							Name:      "gateway1",
							Namespace: "test",
						},
					},
				},
			},
			expStatusSet: true,
		},
		{
			name: "InferencePool has existing multiple parent statuses, one gets changed condition",
			status: inference.InferencePoolStatus{
				Parents: []inference.ParentStatus{
					{
						Conditions: []metav1.Condition{{Message: "parent ref gateway1 is valid"}},
						ParentRef: inference.ParentReference{
							Name:      "gateway1",
							Namespace: "test",
						},
					},
					{
						Conditions: []metav1.Condition{{Message: "parent ref gateway2 is valid"}},
						ParentRef: inference.ParentReference{
							Name:      "gateway2",
							Namespace: "test",
						},
					},
					{
						Conditions: []metav1.Condition{{Message: "parent ref gateway3 is valid"}},
						ParentRef: inference.ParentReference{
							Name:      "gateway3",
							Namespace: "test",
						},
					},
				},
			},
			newStatus: inference.InferencePoolStatus{
				Parents: []inference.ParentStatus{
					{
						Conditions: []metav1.Condition{{Message: "parent ref gateway1 is valid"}},
						ParentRef: inference.ParentReference{
							Name:      "gateway1",
							Namespace: "test",
						},
					},
					{
						Conditions: []metav1.Condition{{Message: "parent ref gateway2 is invalid"}},
						ParentRef: inference.ParentReference{
							Name:      "gateway2",
							Namespace: "test",
						},
					},
					{
						Conditions: []metav1.Condition{{Message: "parent ref gateway3 is valid"}},
						ParentRef: inference.ParentReference{
							Name:      "gateway3",
							Namespace: "test",
						},
					},
				},
			},
			expStatus: inference.InferencePoolStatus{
				Parents: []inference.ParentStatus{
					{
						Conditions: []metav1.Condition{{Message: "parent ref gateway1 is valid"}},
						ParentRef: inference.ParentReference{
							Name:      "gateway1",
							Namespace: "test",
						},
					},
					{
						Conditions: []metav1.Condition{{Message: "parent ref gateway2 is invalid"}},
						ParentRef: inference.ParentReference{
							Name:      "gateway2",
							Namespace: "test",
						},
					},
					{
						Conditions: []metav1.Condition{{Message: "parent ref gateway3 is valid"}},
						ParentRef: inference.ParentReference{
							Name:      "gateway3",
							Namespace: "test",
						},
					},
				},
			},
			expStatusSet: true,
		},
		{
			name: "InferencePool has same status",
			status: inference.InferencePoolStatus{
				Parents: []inference.ParentStatus{
					{
						Conditions: []metav1.Condition{{Message: "gateway1 is valid parent ref"}},
						ParentRef: inference.ParentReference{
							Name:      "gateway1",
							Namespace: "test",
						},
					},
				},
			},
			newStatus: inference.InferencePoolStatus{
				Parents: []inference.ParentStatus{
					{
						Conditions: []metav1.Condition{{Message: "gateway1 is valid parent ref"}},
						ParentRef: inference.ParentReference{
							Name:      "gateway1",
							Namespace: "test",
						},
					},
				},
			},
			expStatus: inference.InferencePoolStatus{
				Parents: []inference.ParentStatus{
					{
						Conditions: []metav1.Condition{{Message: "gateway1 is valid parent ref"}},
						ParentRef: inference.ParentReference{
							Name:      "gateway1",
							Namespace: "test",
						},
					},
				},
			},
			expStatusSet: false,
		},
		{
			name: "InferencePool has same status, parent ref group empty string and core are equivalent",
			status: inference.InferencePoolStatus{
				Parents: []inference.ParentStatus{
					{
						Conditions: []metav1.Condition{{Message: "gateway1 is valid parent ref"}},
						ParentRef: inference.ParentReference{
							Name:      "gateway1",
							Namespace: "test",
							Group:     helpers.GetPointer(inference.Group("")),
						},
					},
				},
			},
			newStatus: inference.InferencePoolStatus{
				Parents: []inference.ParentStatus{
					{
						Conditions: []metav1.Condition{{Message: "gateway1 is valid parent ref"}},
						ParentRef: inference.ParentReference{
							Name:      "gateway1",
							Namespace: "test",
							Group:     helpers.GetPointer(inference.Group("core")),
						},
					},
				},
			},
			expStatus: inference.InferencePoolStatus{
				Parents: []inference.ParentStatus{
					{
						Conditions: []metav1.Condition{{Message: "gateway1 is valid parent ref"}},
						ParentRef: inference.ParentReference{
							Name:      "gateway1",
							Namespace: "test",
							Group:     helpers.GetPointer(inference.Group("")),
						},
					},
				},
			},
			expStatusSet: false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			setter := newInferencePoolStatusSetter(test.newStatus)
			obj := &inference.InferencePool{Status: test.status}

			statusSet := setter(obj)

			g.Expect(statusSet).To(Equal(test.expStatusSet))
			g.Expect(obj.Status).To(Equal(test.expStatus))
		})
	}

	t.Run("cleanup preserves other controller ancestor statuses", func(t *testing.T) {
		t.Parallel()
		g := NewWithT(t)
		const (
			controllerName      = "controller"
			otherControllerName = "other-controller"
		)

		setter := newPolicyStatusSetter(gatewayv1.PolicyStatus{}, controllerName)
		obj := &ngfAPI.ClientSettingsPolicy{Status: gatewayv1.PolicyStatus{Ancestors: []gatewayv1.PolicyAncestorStatus{
			{
				ControllerName: otherControllerName,
				AncestorRef:    gatewayv1.ParentReference{Name: "other-ancestor"},
				Conditions:     []metav1.Condition{{Message: "other condition"}},
			},
			{
				ControllerName: controllerName,
				AncestorRef:    gatewayv1.ParentReference{Name: "ngf-ancestor"},
				Conditions:     []metav1.Condition{{Message: "ngf condition"}},
			},
		}}}

		statusSet := setter(obj)

		g.Expect(statusSet).To(BeTrue())
		g.Expect(obj.Status.Ancestors).To(Equal([]gatewayv1.PolicyAncestorStatus{
			{
				ControllerName: otherControllerName,
				AncestorRef:    gatewayv1.ParentReference{Name: "other-ancestor"},
				Conditions:     []metav1.Condition{{Message: "other condition"}},
			},
		}))
	})
}

func TestNewListenerSetStatusSetter(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name                         string
		status, newStatus, expStatus gatewayv1.ListenerSetStatus
		expStatusSet                 bool
	}{
		{
			name:         "ListenerSet has no status",
			expStatusSet: true,
			newStatus: gatewayv1.ListenerSetStatus{
				Conditions: []metav1.Condition{{Message: "new condition"}},
				Listeners: []gatewayv1.ListenerEntryStatus{
					{
						Name:           "listener-1",
						AttachedRoutes: 2,
						SupportedKinds: []gatewayv1.RouteGroupKind{
							{Kind: gatewayv1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName)},
						},
						Conditions: []metav1.Condition{{Message: "listener condition"}},
					},
				},
			},
			expStatus: gatewayv1.ListenerSetStatus{
				Conditions: []metav1.Condition{{Message: "new condition"}},
				Listeners: []gatewayv1.ListenerEntryStatus{
					{
						Name:           "listener-1",
						AttachedRoutes: 2,
						SupportedKinds: []gatewayv1.RouteGroupKind{
							{Kind: gatewayv1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName)},
						},
						Conditions: []metav1.Condition{{Message: "listener condition"}},
					},
				},
			},
			status: gatewayv1.ListenerSetStatus{},
		},
		{
			name:         "ListenerSet has old status",
			expStatusSet: true,
			newStatus: gatewayv1.ListenerSetStatus{
				Conditions: []metav1.Condition{{Message: "new condition"}},
				Listeners: []gatewayv1.ListenerEntryStatus{
					{
						Name:           "listener-1",
						AttachedRoutes: 2,
						SupportedKinds: []gatewayv1.RouteGroupKind{
							{Kind: gatewayv1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName)},
						},
						Conditions: []metav1.Condition{{Message: "listener condition"}},
					},
				},
			},
			expStatus: gatewayv1.ListenerSetStatus{
				Conditions: []metav1.Condition{{Message: "new condition"}},
				Listeners: []gatewayv1.ListenerEntryStatus{
					{
						Name:           "listener-1",
						AttachedRoutes: 2,
						SupportedKinds: []gatewayv1.RouteGroupKind{
							{Kind: gatewayv1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName)},
						},
						Conditions: []metav1.Condition{{Message: "listener condition"}},
					},
				},
			},
			status: gatewayv1.ListenerSetStatus{
				Conditions: []metav1.Condition{{Message: "old condition"}},
				Listeners: []gatewayv1.ListenerEntryStatus{
					{
						Name:           "listener-1",
						AttachedRoutes: 1,
						SupportedKinds: []gatewayv1.RouteGroupKind{
							{Kind: gatewayv1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName)},
						},
						Conditions: []metav1.Condition{{Message: "old listener condition"}},
					},
				},
			},
		},
		{
			name:         "ListenerSet has multiple listeners, updates some while keeping others",
			expStatusSet: true,
			newStatus: gatewayv1.ListenerSetStatus{
				Conditions: []metav1.Condition{{Message: "updated condition"}},
				Listeners: []gatewayv1.ListenerEntryStatus{
					{
						Name:           "listener-1",
						AttachedRoutes: 3,
						SupportedKinds: []gatewayv1.RouteGroupKind{
							{Kind: gatewayv1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName)},
						},
						Conditions: []metav1.Condition{{Message: "updated listener-1 condition"}},
					},
					{
						Name:           "listener-2",
						AttachedRoutes: 1,
						SupportedKinds: []gatewayv1.RouteGroupKind{
							{Kind: gatewayv1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName)},
						},
						Conditions: []metav1.Condition{{Message: "existing listener-2 condition"}},
					},
				},
			},
			expStatus: gatewayv1.ListenerSetStatus{
				Conditions: []metav1.Condition{{Message: "updated condition"}},
				Listeners: []gatewayv1.ListenerEntryStatus{
					{
						Name:           "listener-1",
						AttachedRoutes: 3,
						SupportedKinds: []gatewayv1.RouteGroupKind{
							{Kind: gatewayv1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName)},
						},
						Conditions: []metav1.Condition{{Message: "updated listener-1 condition"}},
					},
					{
						Name:           "listener-2",
						AttachedRoutes: 1,
						SupportedKinds: []gatewayv1.RouteGroupKind{
							{Kind: gatewayv1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName)},
						},
						Conditions: []metav1.Condition{{Message: "existing listener-2 condition"}},
					},
				},
			},
			status: gatewayv1.ListenerSetStatus{
				Conditions: []metav1.Condition{{Message: "old condition"}},
				Listeners: []gatewayv1.ListenerEntryStatus{
					{
						Name:           "listener-1",
						AttachedRoutes: 1,
						SupportedKinds: []gatewayv1.RouteGroupKind{
							{Kind: gatewayv1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName)},
						},
						Conditions: []metav1.Condition{{Message: "old listener-1 condition"}},
					},
					{
						Name:           "listener-2",
						AttachedRoutes: 1,
						SupportedKinds: []gatewayv1.RouteGroupKind{
							{Kind: gatewayv1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName)},
						},
						Conditions: []metav1.Condition{{Message: "existing listener-2 condition"}},
					},
				},
			},
		},
		{
			name:         "ListenerSet has same status",
			expStatusSet: false,
			newStatus: gatewayv1.ListenerSetStatus{
				Conditions: []metav1.Condition{{Message: "same condition"}},
				Listeners: []gatewayv1.ListenerEntryStatus{
					{
						Name:           "listener-1",
						AttachedRoutes: 2,
						SupportedKinds: []gatewayv1.RouteGroupKind{
							{Kind: gatewayv1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName)},
						},
						Conditions: []metav1.Condition{{Message: "listener condition"}},
					},
				},
			},
			expStatus: gatewayv1.ListenerSetStatus{
				Conditions: []metav1.Condition{{Message: "same condition"}},
				Listeners: []gatewayv1.ListenerEntryStatus{
					{
						Name:           "listener-1",
						AttachedRoutes: 2,
						SupportedKinds: []gatewayv1.RouteGroupKind{
							{Kind: gatewayv1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName)},
						},
						Conditions: []metav1.Condition{{Message: "listener condition"}},
					},
				},
			},
			status: gatewayv1.ListenerSetStatus{
				Conditions: []metav1.Condition{{Message: "same condition"}},
				Listeners: []gatewayv1.ListenerEntryStatus{
					{
						Name:           "listener-1",
						AttachedRoutes: 2,
						SupportedKinds: []gatewayv1.RouteGroupKind{
							{Kind: gatewayv1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName)},
						},
						Conditions: []metav1.Condition{{Message: "listener condition"}},
					},
				},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			ls := &gatewayv1.ListenerSet{
				Status: test.status,
			}
			setter := newListenerSetStatusSetter(test.newStatus)
			wasSet := setter(ls)
			g.Expect(wasSet).To(Equal(test.expStatusSet))
			g.Expect(ls.Status).To(Equal(test.expStatus))
		})
	}
}

func TestListenerSetStatusEqual(t *testing.T) {
	t.Parallel()

	getDefaultStatus := func() gatewayv1.ListenerSetStatus {
		return gatewayv1.ListenerSetStatus{
			Conditions: []metav1.Condition{{Message: "default condition"}},
			Listeners: []gatewayv1.ListenerEntryStatus{
				{
					Name:           "listener-1",
					AttachedRoutes: 2,
					SupportedKinds: []gatewayv1.RouteGroupKind{
						{Kind: gatewayv1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName)},
						{Kind: gatewayv1.Kind(kinds.GRPCRoute), Group: helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName)},
					},
					Conditions: []metav1.Condition{{Message: "listener condition"}},
				},
				{
					Name:           "listener-2",
					AttachedRoutes: 1,
					SupportedKinds: []gatewayv1.RouteGroupKind{
						{Kind: gatewayv1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[gatewayv1.Group](gatewayv1.GroupName)},
					},
					Conditions: []metav1.Condition{{Message: "listener2 condition"}},
				},
			},
		}
	}

	getModifiedStatus := func(mod func(
		gatewayv1.ListenerSetStatus,
	) gatewayv1.ListenerSetStatus,
	) gatewayv1.ListenerSetStatus {
		return mod(getDefaultStatus())
	}

	tests := []struct {
		name       string
		prevStatus gatewayv1.ListenerSetStatus
		curStatus  gatewayv1.ListenerSetStatus
		expEqual   bool
	}{
		{
			name:       "different conditions",
			prevStatus: getDefaultStatus(),
			curStatus: getModifiedStatus(func(status gatewayv1.ListenerSetStatus) gatewayv1.ListenerSetStatus {
				status.Conditions = []metav1.Condition{{Message: "different condition"}}
				return status
			}),
			expEqual: false,
		},
		{
			name:       "different number of listeners",
			prevStatus: getDefaultStatus(),
			curStatus: getModifiedStatus(func(status gatewayv1.ListenerSetStatus) gatewayv1.ListenerSetStatus {
				status.Listeners = status.Listeners[:1] // remove one listener
				return status
			}),
			expEqual: false,
		},
		{
			name:       "different listener name",
			prevStatus: getDefaultStatus(),
			curStatus: getModifiedStatus(func(status gatewayv1.ListenerSetStatus) gatewayv1.ListenerSetStatus {
				status.Listeners[0].Name = "different-name"
				return status
			}),
			expEqual: false,
		},
		{
			name:       "different listener attached routes",
			prevStatus: getDefaultStatus(),
			curStatus: getModifiedStatus(func(status gatewayv1.ListenerSetStatus) gatewayv1.ListenerSetStatus {
				status.Listeners[0].AttachedRoutes = 5
				return status
			}),
			expEqual: false,
		},
		{
			name:       "different number of supported kinds",
			prevStatus: getDefaultStatus(),
			curStatus: getModifiedStatus(func(status gatewayv1.ListenerSetStatus) gatewayv1.ListenerSetStatus {
				status.Listeners[0].SupportedKinds = status.Listeners[0].SupportedKinds[:1]
				return status
			}),
			expEqual: false,
		},
		{
			name:       "different supported kind",
			prevStatus: getDefaultStatus(),
			curStatus: getModifiedStatus(func(status gatewayv1.ListenerSetStatus) gatewayv1.ListenerSetStatus {
				status.Listeners[0].SupportedKinds[0].Kind = gatewayv1.Kind(kinds.TLSRoute)
				return status
			}),
			expEqual: false,
		},
		{
			name:       "different supported kind group",
			prevStatus: getDefaultStatus(),
			curStatus: getModifiedStatus(func(status gatewayv1.ListenerSetStatus) gatewayv1.ListenerSetStatus {
				status.Listeners[0].SupportedKinds[0].Group = helpers.GetPointer[gatewayv1.Group]("different.group")
				return status
			}),
			expEqual: false,
		},
		{
			name:       "different listener conditions",
			prevStatus: getDefaultStatus(),
			curStatus: getModifiedStatus(func(status gatewayv1.ListenerSetStatus) gatewayv1.ListenerSetStatus {
				status.Listeners[0].Conditions = []metav1.Condition{{Message: "different listener condition"}}
				return status
			}),
			expEqual: false,
		},
		{
			name:       "equal",
			prevStatus: getDefaultStatus(),
			curStatus:  getDefaultStatus(),
			expEqual:   true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			equal := listenerSetStatusEqual(test.prevStatus, test.curStatus)
			g.Expect(equal).To(Equal(test.expEqual))
		})
	}
}
