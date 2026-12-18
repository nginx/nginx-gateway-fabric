// Package mcp generates the NGINX configuration that fills OpenTelemetry span attributes from
// MCP (Model Context Protocol) JSON-RPC traffic.
//
// A span attribute whose key is one of the reserved MCP keys and whose value is empty is filled
// by NGINX: request-side values come from the request body (native JSON module), response-side
// values come from the response body (njs body filter).
package mcp

import (
	"slices"
	"strconv"
	"strings"
)

// Reserved MCP span attribute keys.
const (
	KeyMethodName      = "mcp.method.name"
	KeyToolName        = "gen_ai.tool.name"
	KeyOperationName   = "gen_ai.operation.name"
	KeyErrorType       = "error.type"
	KeyRPCStatusCode   = "rpc.status_code"
	KeyRequestID       = "jsonrpc.request.id"
	KeyProtocolVersion = "mcp.protocol.version"
	KeyClientName      = "mcp.client.name"
	KeyServerName      = "mcp.server.name"
)

// NGINX variables that hold the MCP attribute values.
const (
	VarMethodName      = "$ngf_mcp_method"
	VarToolName        = "$ngf_mcp_tool_name"
	VarOperationName   = "$ngf_mcp_operation_name"
	VarErrorType       = "$ngf_mcp_error_type"
	VarRPCStatusCode   = "$ngf_mcp_rpc_status_code"
	VarRequestID       = "$ngf_mcp_request_id"
	VarProtocolVersion = "$ngf_mcp_protocol_version"
	VarClientName      = "$ngf_mcp_client_name"
	VarServerName      = "$ngf_mcp_server_name"
	// VarResponseError holds the error type read from the response body: the JSON-RPC error code, or _OTHER
	// for a result with isError set to true. VarErrorType uses a JSON-RPC error code over the HTTP status,
	// and the HTTP status over _OTHER.
	VarResponseError = "$ngf_mcp_response_error"
	// VarSpanName holds "{method} {tool}" for tools/call, "{method}" for other MCP requests,
	// and the request path for requests that are not MCP.
	VarSpanName = "$ngf_mcp_span_name"
)

// BodyFilter is the js_body_filter handler that reads response-side values.
const BodyFilter = "ngf_mcp.observe"

// VarSampled holds the location's otel_trace value, so the body filter can skip requests that aren't traced.
// It's set with set, not js_var, in each location that has the body filter, because a js_var value applies to
// every location, so the last one in the configuration would win.
const VarSampled = "$ngf_mcp_sampled"

// ClientBodyBufferSize is the in-memory request body buffer size set on locations that read
// request-side values. A body larger than the buffer is written to a temporary file, which the
// JSON module can't read, so its attributes are empty.
const ClientBodyBufferSize = "64k"

// MaxValueLength is the maximum length of an attribute value read from the request. Longer values are truncated.
// Values are set by the client, so this bounds the size of the exported spans.
const MaxValueLength = 256

// OtherMethod replaces any method name outside of Methods, to bound attribute and span name cardinality.
const OtherMethod = "_OTHER"

// OtherError is the error.type value for a result with isError set to true.
const OtherError = "_OTHER"

type keyInfo struct {
	variable     string
	responseSide bool
}

var reservedKeys = map[string]keyInfo{
	KeyMethodName:      {variable: VarMethodName},
	KeyToolName:        {variable: VarToolName},
	KeyOperationName:   {variable: VarOperationName},
	KeyErrorType:       {variable: VarErrorType, responseSide: true},
	KeyRPCStatusCode:   {variable: VarRPCStatusCode, responseSide: true},
	KeyRequestID:       {variable: VarRequestID},
	KeyProtocolVersion: {variable: VarProtocolVersion},
	KeyClientName:      {variable: VarClientName},
	KeyServerName:      {variable: VarServerName, responseSide: true},
}

// Methods are the MCP method names from the OpenTelemetry MCP semantic conventions registry,
// plus server/discover.
var Methods = []string{
	"notifications/cancelled", //nolint:misspell // MCP method name
	"initialize",
	"notifications/initialized",
	"notifications/progress",
	"ping",
	"resources/list",
	"resources/templates/list",
	"resources/read",
	"notifications/resources/list_changed",
	"resources/subscribe",
	"resources/unsubscribe",
	"notifications/resources/updated",
	"prompts/list",
	"prompts/get",
	"notifications/prompts/list_changed",
	"tools/list",
	"tools/call",
	"notifications/tools/list_changed",
	"logging/setLevel",
	"notifications/message",
	"sampling/createMessage",
	"completion/complete",
	"roots/list",
	"notifications/roots/list_changed",
	"elicitation/create",
	"server/discover",
}

// ReservedKeys returns the reserved MCP span attribute keys, sorted.
func ReservedKeys() []string {
	keys := make([]string, 0, len(reservedKeys))
	for k := range reservedKeys {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	return keys
}

// IsGenerated returns true if NGINX fills in the value for an attribute with this key and value,
// meaning the key is a reserved MCP key and the value is empty.
func IsGenerated(key, value string) bool {
	if value != "" {
		return false
	}
	_, ok := reservedKeys[key]

	return ok
}

// Variable returns the NGINX variable for a reserved MCP key, or an empty string if the key isn't reserved.
func Variable(key string) string {
	return reservedKeys[key].variable
}

// IsResponseSide returns true if the value of the reserved MCP key is read from the response body.
func IsResponseSide(key string) bool {
	return reservedKeys[key].responseSide
}

// HTTPConfig returns the http context configuration that defines the MCP variables.
// The variables are evaluated lazily, only on sampled requests in locations that reference them.
func HTTPConfig() string {
	var b strings.Builder

	b.WriteString(httpConfigHeader)

	b.WriteString("map $ngf_mcp_body_jsonrpc:$ngf_mcp_body_method " + VarMethodName + " {\n")
	b.WriteString("    default \"" + OtherMethod + "\";\n")
	b.WriteString("    \"~^(?!2\\.0:)\" \"\";\n")
	b.WriteString("    \"2.0:\" \"\";\n")
	// Regexes, because map string matching is case-insensitive and MCP method names are not.
	for _, m := range Methods {
		b.WriteString("    \"~^2\\.0:" + m + "$\" \"" + m + "\";\n")
	}
	b.WriteString("}\n")

	for _, v := range []struct{ source, target string }{
		{source: "$ngf_mcp_body_tool", target: "$ngf_mcp_tool_value"},
		{source: "$ngf_mcp_body_id", target: "$ngf_mcp_id_value"},
		{source: "$ngf_mcp_body_client", target: "$ngf_mcp_client_value"},
		{source: "$ngf_mcp_any_version", target: "$ngf_mcp_version_value"},
	} {
		writeScalarMap(&b, v.source, v.target)
	}

	b.WriteString(httpConfigFooter)

	return b.String()
}

// writeScalarMap writes a map that copies source to target, truncated to at most MaxValueLength bytes. Objects and
// arrays become empty, since json_set returns them as JSON text. A string that looks like an object or array
// (such as "{a}") can't be told apart from one, so it's empty too.
func writeScalarMap(b *strings.Builder, source, target string) {
	capture := "ngf_mcp_" + strings.TrimSuffix(strings.TrimPrefix(target, "$ngf_mcp_"), "_value") + "_prefix"

	b.WriteString("\nmap " + source + " " + target + " {\n")
	b.WriteString("    \"~(?s)^(\\{.*\\}|\\[.*\\])$\" \"\";\n")
	// The lookahead backs off from a UTF-8 continuation byte, so a multi-byte character isn't split.
	b.WriteString("    \"~(?s)^(?<" + capture + ">.{0," + strconv.Itoa(MaxValueLength) + "})(?![\\x80-\\xbf])\" $" +
		capture + ";\n")
	b.WriteString("}\n")
}

const httpConfigHeader = `
# MCP span attributes. Request-side values come from the request body.
js_import ngf_mcp from modules/njs/mcpobserver.js;
js_var ` + VarRPCStatusCode + `;
js_var ` + VarServerName + `;
js_var ` + VarResponseError + `;

json_set $ngf_mcp_body_jsonrpc $request_body jsonrpc;
json_set $ngf_mcp_body_method $request_body method;
json_set $ngf_mcp_body_tool $request_body params.name;
json_set $ngf_mcp_body_id $request_body id;
json_set $ngf_mcp_body_meta_version $request_body 'params._meta["io.modelcontextprotocol/protocolVersion"]';
json_set $ngf_mcp_body_init_version $request_body params.protocolVersion;
json_set $ngf_mcp_body_meta_client $request_body 'params._meta["io.modelcontextprotocol/clientInfo"].name';
json_set $ngf_mcp_body_init_client $request_body params.clientInfo.name;

`

const httpConfigFooter = `
map ` + VarMethodName + ` ` + VarToolName + ` {
    "tools/call" $ngf_mcp_tool_value;
    default "";
}

map ` + VarMethodName + ` ` + VarOperationName + ` {
    "tools/call" "execute_tool";
    default "";
}

map "` + VarMethodName + `|` + VarToolName + `" ` + VarSpanName + ` {
    "~^\|" $request_uri_path;
    "~^(?<ngf_mcp_span_method>[^|]+)\|$" $ngf_mcp_span_method;
    "~(?s)^(?<ngf_mcp_span_method>[^|]+)\|(?<ngf_mcp_span_tool>.+)$" "$ngf_mcp_span_method $ngf_mcp_span_tool";
}

# The OpenTelemetry MCP semantic conventions say not to record jsonrpc.request.id when the id is null or omitted.
# json_set returns "null" for both a null id and the string "null", so the string "null" is left out too.
map "$ngf_mcp_body_jsonrpc|$ngf_mcp_id_value" $ngf_mcp_request_id_value {
    "~^2\.0\|null$" "";
    "~(?s)^2\.0\|(?<ngf_mcp_request_id>.*)$" $ngf_mcp_request_id;
    default "";
}

map ` + VarMethodName + ` ` + VarRequestID + ` {
    "" "";
    default $ngf_mcp_request_id_value;
}

map $ngf_mcp_body_meta_version $ngf_mcp_body_version {
    "" $ngf_mcp_body_init_version;
    default $ngf_mcp_body_meta_version;
}

map $http_mcp_protocol_version $ngf_mcp_any_version {
    "" $ngf_mcp_body_version;
    default $http_mcp_protocol_version;
}

map ` + VarMethodName + ` ` + VarProtocolVersion + ` {
    "" "";
    default $ngf_mcp_version_value;
}

map $ngf_mcp_body_meta_client $ngf_mcp_body_client {
    "" $ngf_mcp_body_init_client;
    default $ngf_mcp_body_meta_client;
}

map ` + VarMethodName + ` ` + VarClientName + ` {
    "" "";
    default $ngf_mcp_client_value;
}

# error.type follows the OpenTelemetry MCP semantic conventions: the JSON-RPC error code, otherwise the
# HTTP status when it is 4xx or 5xx, otherwise _OTHER for a result with isError set to true.
map "` + VarResponseError + `|$status" ` + VarErrorType + ` {
    volatile;
    "~^` + OtherError + `\|(?<ngf_mcp_error_other_status>[45]\d\d)$" $ngf_mcp_error_other_status;
    "~^(?<ngf_mcp_error_response>[^|]+)\|" $ngf_mcp_error_response;
    "~^\|(?<ngf_mcp_error_status>[45]\d\d)$" $ngf_mcp_error_status;
    default "";
}
`
