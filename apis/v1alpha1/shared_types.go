package v1alpha1

// LocalObjectReference specifies a local Kubernetes object.
type LocalObjectReference struct {
	// Name is the name of the referenced object.
	Name string `json:"name"`
}

// Duration is a string value representing a duration in time.
// Duration can be specified in milliseconds (ms), seconds (s), minutes (m), hours (h).
// A value without a suffix is seconds.
// Examples: 120s, 50ms, 5m, 1h.
//
// +kubebuilder:validation:Pattern=`^[0-9]{1,4}(ms|s|m|h)?$`
type Duration string

// SpanAttribute is a key value pair to be added to a tracing span.
type SpanAttribute struct {
	// Key is the key for a span attribute.
	// Format: must have all '"' escaped and must not contain any '$' or end with an unescaped '\'
	//
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=255
	// +kubebuilder:validation:Pattern=`^([^"$\\]|\\[^$])*$`
	Key string `json:"key"`

	// Value is the value for a span attribute.
	// Format: must have all '"' escaped and must not contain any '$' or end with an unescaped '\'
	//
	// When the value is omitted or empty and the key is one of the following MCP
	// (Model Context Protocol) attributes, NGINX fills in the value from each request's
	// JSON-RPC body and response:
	// mcp.method.name, gen_ai.tool.name, gen_ai.operation.name, error.type, rpc.status_code,
	// jsonrpc.request.id, mcp.protocol.version, mcp.client.name, mcp.server.name.
	// For any other key, an empty value adds an attribute with an empty value.
	//
	// +optional
	// +kubebuilder:validation:MaxLength=255
	// +kubebuilder:validation:Pattern=`^([^"$\\]|\\[^$])*$`
	Value string `json:"value,omitempty"`
}

// Size is a string value representing a size. Size can be specified in bytes, kilobytes (k), megabytes (m),
// or gigabytes (g).
// Examples: 1024, 8k, 1m.
//
// +kubebuilder:validation:Pattern=`^\d{1,4}(k|m|g)?$`
type Size string

// ZoneSize is a string value representing the size of an NGINX upstream shared memory zone.
// ZoneSize can be specified in bytes, kilobytes (k), megabytes (m), or gigabytes (g), or set to
// the special value "auto" to enable automatic sizing.
// Examples: 1024, 8k, 1m, auto.
//
// +kubebuilder:validation:Pattern=`^(auto|\d{1,4}(k|m|g)?)$`
type ZoneSize string
