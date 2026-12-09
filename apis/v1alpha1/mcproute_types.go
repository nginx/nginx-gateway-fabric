package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
)

// +genclient
// +kubebuilder:object:root=true
// +kubebuilder:storageversion
// +kubebuilder:subresource:status
// +kubebuilder:resource:categories=nginx-gateway-fabric,scope=Namespaced
// +kubebuilder:printcolumn:name="Hostnames",type=string,JSONPath=`.spec.hostnames`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// MCPRoute defines how Model Context Protocol (MCP) requests are routed to MCP servers.
type MCPRoute struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec defines the desired state of the MCPRoute.
	Spec MCPRouteSpec `json:"spec"`

	// Status defines the state of the MCPRoute.
	Status MCPRouteStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// MCPRouteList contains a list of MCPRoutes.
type MCPRouteList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []MCPRoute `json:"items"`
}

// MCPRouteSpec defines the desired state of an MCPRoute.
type MCPRouteSpec struct {
	// ParentRefs references the resources that this Route wants to be attached to.
	// When the same parent is referenced more than once, each reference must carry a distinct sectionName.
	//
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=32
	// +kubebuilder:validation:XValidation:message="sectionName must be specified when parentRefs includes 2 or more references to the same parent",rule="self.all(p1, self.all(p2, p1.group == p2.group && p1.kind == p2.kind && p1.name == p2.name && (((!has(p1.__namespace__) || p1.__namespace__ == '') && (!has(p2.__namespace__) || p2.__namespace__ == '')) || (has(p1.__namespace__) && has(p2.__namespace__) && p1.__namespace__ == p2.__namespace__ )) ? ((!has(p1.sectionName) || p1.sectionName == '') == (!has(p2.sectionName) || p2.sectionName == '')) : true))"
	// +kubebuilder:validation:XValidation:message="sectionName must be unique when parentRefs includes 2 or more references to the same parent",rule="self.all(p1, self.exists_one(p2, p1.group == p2.group && p1.kind == p2.kind && p1.name == p2.name && (((!has(p1.__namespace__) || p1.__namespace__ == '') && (!has(p2.__namespace__) || p2.__namespace__ == '')) || (has(p1.__namespace__) && has(p2.__namespace__) && p1.__namespace__ == p2.__namespace__ )) && (((!has(p1.sectionName) || p1.sectionName == '') && (!has(p2.sectionName) || p2.sectionName == '')) || (has(p1.sectionName) && has(p2.sectionName) && p1.sectionName == p2.sectionName))))"
	//nolint:lll
	ParentRefs []gatewayv1.ParentReference `json:"parentRefs,omitempty"`

	// Hostnames qualifies this route's endpoints, as on HTTPRoute. When omitted, the route takes
	// the hostname of the listener it attaches to.
	//
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=16
	Hostnames []gatewayv1.Hostname `json:"hostnames,omitempty"`

	// Rules are independent merged endpoints sharing the route's hostnames, selected by their matches.
	// Rule order breaks ties between equally specific matches.
	//
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=8
	// +listType=atomic
	// +kubebuilder:validation:XValidation:message="Rule name must be unique within the route",rule="self.all(l1, self.exists_one(l2, l1.name == l2.name))"
	//nolint:lll
	Rules []MCPRouteRule `json:"rules"`
}

// MCPRouteRule is one merged endpoint: its matches select it and its backendRefs are its members.
//
// +kubebuilder:validation:XValidation:message="backendRef prefix, or its name when prefix is omitted, must start with a lowercase letter, contain only lowercase letters, digits and hyphens, not end with a hyphen, and be at most 63 characters",rule="!has(self.backendRefs) || self.backendRefs.all(b, (has(b.prefix) ? b.prefix : b.name).matches('^[a-z]([-a-z0-9]*[a-z0-9])?$') && size(has(b.prefix) ? b.prefix : b.name) <= 63)"
// +kubebuilder:validation:XValidation:message="backendRef prefixes, or their names when prefix is omitted, must be unique within the rule",rule="!has(self.backendRefs) || self.backendRefs.all(b1, self.backendRefs.exists_one(b2, (has(b1.prefix) ? b1.prefix : b1.name) == (has(b2.prefix) ? b2.prefix : b2.name)))"
//
//nolint:lll
type MCPRouteRule struct {
	// Name is the name of the route rule. It MUST be unique within the Route.
	// Policies target rules by this name, and it identifies the rule in status.
	Name gatewayv1.SectionName `json:"name"`

	// Matches select this rule. A request matching several rules gets the HTTPRoute precedence:
	// more header matches wins, then rule order.
	//
	// If no matches are specified, the default is an exact path match on "/".
	//
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=8
	// +kubebuilder:default={{path:{type: "Exact", value: "/"}}}
	Matches []MCPRouteMatch `json:"matches,omitempty"`

	// Filters process the rule's requests before they are forwarded.
	//
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=16
	Filters []MCPRouteFilter `json:"filters,omitempty"`

	// BackendRefs are this endpoint's members. They are not a weighted traffic split.
	// As with HTTPRoute, a request matching a rule with no backendRefs receives a 500 response.
	//
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=16
	BackendRefs []MCPRouteBackendRef `json:"backendRefs,omitempty"`
}

// MCPRouteMatch selects a rule: an exact endpoint path, optionally narrowed by ordinary request headers.
//
// +kubebuilder:validation:XValidation:message="MCP route matches cannot match MCP transport headers",rule="!has(self.headers) || self.headers.all(h, !(h.name.lowerAscii() in ['mcp-method', 'mcp-name', 'mcp-protocol-version']))"
//
//nolint:lll
type MCPRouteMatch struct {
	// Path is the endpoint URL clients POST JSON-RPC requests to. Only type Exact is supported.
	// When path is omitted, it defaults to an exact match on "/". When path is set, type must be
	// set to Exact explicitly; an unset type defaults to PathPrefix and is rejected.
	//
	// +kubebuilder:validation:XValidation:message="MCP route path matches must be type Exact",rule="has(self.type) && self.type == 'Exact'"
	// +kubebuilder:validation:XValidation:message="path value must start with / and must not contain whitespace, {, }, ;, $ or \\",rule="!has(self.value) || self.value.matches('^/[^\\\\s{};$\\\\\\\\]*$')"
	//nolint:lll
	//
	// +optional
	// +kubebuilder:default={type: "Exact", value: "/"}
	Path *gatewayv1.HTTPPathMatch `json:"path,omitempty"`

	// Headers are ANDed with the path and with each other. They select an endpoint; they are not
	// access control.
	//
	// +optional
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=16
	Headers []gatewayv1.HTTPHeaderMatch `json:"headers,omitempty"`
}

// MCPRouteFilterType is the type of an MCPRouteFilter.
//
// +kubebuilder:validation:Enum=ExtensionRef
type MCPRouteFilterType string

const (
	// MCPRouteFilterExtensionRef references an implementation filter such as an AuthenticationFilter.
	MCPRouteFilterExtensionRef MCPRouteFilterType = "ExtensionRef"
)

// MCPRouteFilter references request processing to apply to one rule's endpoint.
//
// +kubebuilder:validation:XValidation:message="filter.extensionRef must be specified for ExtensionRef filter.type",rule="!(!has(self.extensionRef) && self.type == 'ExtensionRef')"
//
//nolint:lll
type MCPRouteFilter struct {
	// ExtensionRef references an implementation filter such as an AuthenticationFilter.
	//
	// +optional
	ExtensionRef *gatewayv1.LocalObjectReference `json:"extensionRef,omitempty"`

	// Type is the type of the filter.
	//
	// +required
	Type MCPRouteFilterType `json:"type"`
}

// MCPRouteBackendRef names one MCP server (member) of a rule and its endpoint-side attributes.
type MCPRouteBackendRef struct {
	// BackendObjectReference identifies the member with the same fields and rules as an HTTPRoute
	// backendRef: group, kind, name, namespace and port. There is no weight.
	gatewayv1.BackendObjectReference `json:",inline"`

	// Prefix is the member's tool-name prefix; tool names read <prefix>__<tool>. Unique within the rule.
	// The pattern has no underscore, which is what makes prefixes parseable. Defaults to the backend name,
	// which must then satisfy the same pattern and length.
	//
	// +optional
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z]([-a-z0-9]*[a-z0-9])?$`
	Prefix *string `json:"prefix,omitempty"`

	// Path is the member's MCP endpoint path; requests are rewritten to it. Defaults to "/".
	//
	// +optional
	// +kubebuilder:validation:MaxLength=1024
	// +kubebuilder:validation:Pattern=`^(/([A-Za-z0-9\-._~!&'()*+,/:@=]|%[0-9A-Fa-f]{2})*)$`
	Path *string `json:"path,omitempty"`

	// Credentials is a credential injected into requests to this member only.
	//
	// +optional
	Credentials *MemberCredentials `json:"credentials,omitempty"`
}

// MemberCredentials names the credential to inject into requests for one member.
// The referenced Secret must contain a "token" data key whose value is the raw Bearer token.
// The controller sets the Authorization header to "Bearer <token>" on proxied requests.
type MemberCredentials struct {
	// SecretRef names a Secret in the route's namespace whose "token" entry is the raw Bearer token.
	SecretRef LocalObjectReference `json:"secretRef"`
}

// MCPRouteStatus defines the observed state of an MCPRoute.
type MCPRouteStatus struct {
	gatewayv1.RouteStatus `json:",inline"`
}
