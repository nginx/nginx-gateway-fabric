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
	gatewayv1.CommonRouteSpec `json:",inline"`

	// Hostnames qualifies this route's endpoints, as on HTTPRoute. When omitted, the route takes
	// the hostname of the listener it attaches to.
	//
	// +optional
	// +kubebuilder:validation:MaxItems=16
	Hostnames []gatewayv1.Hostname `json:"hostnames,omitempty"`

	// Rules are independent merged endpoints sharing the route's hostnames, selected by their matches.
	//
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=8
	// +listType=map
	// +listMapKey=name
	Rules []MCPRouteRule `json:"rules"`
}

// MCPRouteRule is one merged endpoint: its matches select it and its backendRefs are its members.
type MCPRouteRule struct {
	// Name identifies this rule within the route.
	Name gatewayv1.SectionName `json:"name"`

	// Matches select this rule. A request matching several rules gets the HTTPRoute precedence:
	// more header matches wins, then rule order.
	//
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=8
	Matches []MCPRouteMatch `json:"matches"`

	// Filters process the rule's requests before they are forwarded.
	//
	// +optional
	// +kubebuilder:validation:MaxItems=16
	Filters []MCPRouteFilter `json:"filters,omitempty"`

	// BackendRefs are this endpoint's members. They are not a weighted traffic split.
	//
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=16
	// +listType=atomic
	BackendRefs []MCPRouteBackendRef `json:"backendRefs"`
}

// MCPRouteMatch selects a rule: an exact endpoint path, optionally narrowed by ordinary request headers.
//
// +kubebuilder:validation:XValidation:message="MCP route matches cannot match MCP transport headers",rule="!has(self.headers) || self.headers.all(h, !(h.name.lowerAscii() in ['mcp-method', 'mcp-name', 'mcp-protocol-version']))"
//
//nolint:lll
type MCPRouteMatch struct {
	// Path is the endpoint URL clients POST JSON-RPC requests to. Only type Exact is supported.
	// The embedded type defaults to PathPrefix, so the type must be written.
	//
	// +kubebuilder:validation:XValidation:message="MCP route path matches must be type Exact",rule="has(self.type) && self.type == 'Exact'"
	// +kubebuilder:validation:XValidation:message="path value must start with / and must not contain whitespace, {, }, ;, $ or \\",rule="!has(self.value) || self.value.matches('^/[^\\\\s{};$\\\\\\\\]*$')"
	//nolint:lll
	Path gatewayv1.HTTPPathMatch `json:"path"`

	// Headers are ANDed with the path and with each other. They select an endpoint; they are not
	// access control.
	//
	// +optional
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
// +kubebuilder:validation:XValidation:message="extensionRef must be set when type is ExtensionRef",rule="(self.type == 'ExtensionRef') == has(self.extensionRef)"
//
//nolint:lll
type MCPRouteFilter struct {
	// ExtensionRef references an implementation filter such as an AuthenticationFilter.
	//
	// +optional
	ExtensionRef *gatewayv1.LocalObjectReference `json:"extensionRef,omitempty"`

	// Type is the type of the filter.
	Type MCPRouteFilterType `json:"type"`
}

// MCPRouteBackendRef names one MCP server (member) of a rule and its endpoint-side attributes.
type MCPRouteBackendRef struct {
	// BackendObjectReference identifies the member with the same fields and rules as an HTTPRoute
	// backendRef: group, kind, name, namespace and port. There is no weight.
	gatewayv1.BackendObjectReference `json:",inline"`

	// Path is the member's MCP endpoint path; requests are rewritten to it. Defaults to "/".
	//
	// +optional
	// +kubebuilder:validation:MaxLength=1024
	// +kubebuilder:validation:Pattern=`^/[^\s{};$\\]*$`
	Path *string `json:"path,omitempty"`

	// Credentials is a credential injected into requests to this member only.
	//
	// +optional
	Credentials *MemberCredentials `json:"credentials,omitempty"`
}

// MemberCredentials names the credential to inject into requests for one member.
type MemberCredentials struct {
	// SecretRef names a Secret in the route's namespace.
	SecretRef LocalObjectReference `json:"secretRef"`
}

// MCPRouteStatus defines the observed state of an MCPRoute.
type MCPRouteStatus struct {
	gatewayv1.RouteStatus `json:",inline"`
}
