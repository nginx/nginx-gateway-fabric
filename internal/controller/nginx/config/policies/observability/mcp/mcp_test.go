package mcp_test

import (
	"strings"
	"testing"

	. "github.com/onsi/gomega"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies/observability/mcp"
)

func TestIsGenerated(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		key      string
		value    string
		expected bool
	}{
		{name: "reserved key, empty value", key: mcp.KeyMethodName, expected: true},
		{name: "reserved key, literal value", key: mcp.KeyServerName, value: "srv", expected: false},
		{name: "other key, empty value", key: "team", expected: false},
		{name: "other key, literal value", key: "team", value: "a", expected: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			g.Expect(mcp.IsGenerated(test.key, test.value)).To(Equal(test.expected))
		})
	}
}

func TestReservedKeys(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	keys := mcp.ReservedKeys()
	g.Expect(keys).To(ConsistOf(
		mcp.KeyMethodName,
		mcp.KeyToolName,
		mcp.KeyOperationName,
		mcp.KeyErrorType,
		mcp.KeyRPCStatusCode,
		mcp.KeyRequestID,
		mcp.KeyProtocolVersion,
		mcp.KeyClientName,
		mcp.KeyServerName,
	))

	for _, k := range keys {
		g.Expect(mcp.Variable(k)).To(HavePrefix("$ngf_mcp_"))
	}

	g.Expect(mcp.Variable("team")).To(BeEmpty())
	g.Expect(mcp.IsResponseSide(mcp.KeyRPCStatusCode)).To(BeTrue())
	g.Expect(mcp.IsResponseSide(mcp.KeyServerName)).To(BeTrue())
	g.Expect(mcp.IsResponseSide(mcp.KeyErrorType)).To(BeTrue())
	g.Expect(mcp.IsResponseSide(mcp.KeyMethodName)).To(BeFalse())
}

func TestHTTPConfig(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	conf := mcp.HTTPConfig()

	g.Expect(mcp.Methods).To(HaveLen(26))
	for _, m := range mcp.Methods {
		g.Expect(conf).To(ContainSubstring("\"~^2\\.0:" + m + "$\" \"" + m + "\";"))
	}

	for _, str := range []string{
		"js_import ngf_mcp from modules/njs/mcpobserver.js;",
		"js_var $ngf_mcp_rpc_status_code;",
		"js_var $ngf_mcp_server_name;",
		"js_var $ngf_mcp_response_error;",
		"json_set $ngf_mcp_body_method $request_body method;",
		"default \"_OTHER\";",
		"map $ngf_mcp_method $ngf_mcp_tool_name {",
		"map $ngf_mcp_method $ngf_mcp_operation_name {",
		"\"tools/call\" \"execute_tool\";",
		"map \"$ngf_mcp_method|$ngf_mcp_tool_name\" $ngf_mcp_span_name {",
		"map \"$ngf_mcp_response_error|$status\" $ngf_mcp_error_type {\n    volatile;\n" +
			"    \"~^_OTHER\\|(?<ngf_mcp_error_other_status>[45]\\d\\d)$\" $ngf_mcp_error_other_status;\n" +
			"    \"~^(?<ngf_mcp_error_response>[^|]+)\\|\" $ngf_mcp_error_response;\n" +
			"    \"~^\\|(?<ngf_mcp_error_status>[45]\\d\\d)$\" $ngf_mcp_error_status;\n    default \"\";\n}",
		"map $ngf_mcp_method $ngf_mcp_request_id {",
		"map $ngf_mcp_method $ngf_mcp_protocol_version {",
		"map $ngf_mcp_method $ngf_mcp_client_name {",
		"\"~(?s)^(?<ngf_mcp_span_method>[^|]+)\\|(?<ngf_mcp_span_tool>.+)$\"",
		"map $ngf_mcp_body_tool $ngf_mcp_tool_value {\n    \"~(?s)^(\\{.*\\}|\\[.*\\])$\" \"\";\n" +
			"    \"~(?s)^(?<ngf_mcp_tool_prefix>.{0,256})(?![\\x80-\\xbf])\" $ngf_mcp_tool_prefix;\n}",
		"map $ngf_mcp_body_id $ngf_mcp_id_value {",
		"map \"$ngf_mcp_body_jsonrpc|$ngf_mcp_id_value\" $ngf_mcp_request_id_value {\n" +
			"    \"~^2\\.0\\|null$\" \"\";\n" +
			"    \"~(?s)^2\\.0\\|(?<ngf_mcp_request_id>.*)$\" $ngf_mcp_request_id;\n    default \"\";\n}",
		"map $ngf_mcp_body_client $ngf_mcp_client_value {",
		"map $ngf_mcp_any_version $ngf_mcp_version_value {",
		"\"tools/call\" $ngf_mcp_tool_value;",
	} {
		g.Expect(conf).To(ContainSubstring(str))
	}

	// every map defined once
	g.Expect(strings.Count(conf, "$ngf_mcp_method {")).To(Equal(1))
}
