package validation

import (
	"strings"
	"testing"
)

func TestValidateSingleQuotedString(t *testing.T) {
	t.Parallel()
	validator := func(value string) error { return validateSingleQuotedString(value, []string{"example"}) }

	testValidValuesForSimpleValidator(
		t,
		validator,
		`$remote_addr - $remote_user [$time_local] "$request" $status`,
		`{"remote_addr": "$remote_addr", "status": "$status"}`,
		`$request\t$status`,
		`test test`,
		`test`,
		``,
		`value with "double quotes"`,
		`value with \backslash`,
		`value;with;semicolons`,
		`value{with}braces`,
	)
	testInvalidValuesForSimpleValidator(
		t,
		validator,
		`format with 'single' quotes`,
		`'; bad stuff; #`,
		`$remote_addr'`,
		`'`,
		"format with\nnewline",
	)
}

func TestValidateEscapedString(t *testing.T) {
	t.Parallel()
	validator := func(value string) error { return validateEscapedString(value, []string{"example"}) }

	testValidValuesForSimpleValidator(
		t,
		validator,
		`test`,
		`test test`,
		`\"`,
		`\\`,
	)
	testInvalidValuesForSimpleValidator(
		t,
		validator,
		`\`,
		`test"test`,
	)
}

func TestValidateEscapedStringNoVarExpansion(t *testing.T) {
	t.Parallel()
	validator := func(value string) error { return validateEscapedStringNoVarExpansion(value, []string{"example"}) }

	testValidValuesForSimpleValidator(
		t,
		validator,
		`test`,
		`test test`,
		`\"`,
		`\\`,
	)
	testInvalidValuesForSimpleValidator(
		t,
		validator,
		`\`,
		`test"test`,
		`$test`,
	)
}

func TestValidateEscapedStringWithNginxVars(t *testing.T) {
	t.Parallel()
	validator := func(value string) error { return validateEscapedStringWithNginxVars(value, []string{"example"}) }

	testValidValuesForSimpleValidator(
		t,
		validator,
		`test`,
		`test test`,
		`\"`,
		`\\`,
		`$remote_addr`,
		`$http_x_forwarded_for`,
		`$http2`,
		`${remote_addr}`,
	)
	testInvalidValuesForSimpleValidator(
		t,
		validator,
		`\`,
		`test"test`,
		`$`,
		`$Uppercase`,
		`$123invalid`,
		`${Uppercase}`,
		`${}`,
		`Bearer $jwt_token`,
		`prefix-$remote_addr`,
		`$remote_addr;`,
		`$_internal`,
		`${_internal_var}`,
	)
}

func TestValidateValidHeaderName(t *testing.T) {
	t.Parallel()
	validator := validateHeaderName

	testValidValuesForSimpleValidator(
		t,
		validator,
		`Content-Encoding`,
		`X-Forwarded-For`,
		// max supported length is 256, generate string with 16*16 chars (256)
		strings.Repeat("very-long-header", 16),
	)
	testInvalidValuesForSimpleValidator(
		t,
		validator,
		`\`,
		`test test`,
		`test"test`,
		`$test`,
		"Host",
		"host",
		"connection",
		"upgrade",
		"my-header[]",
		"my-header&",
		strings.Repeat("very-long-header", 16)+"1",
	)
}

func TestValidatePathForFilters(t *testing.T) {
	t.Parallel()
	validator := validatePath

	testValidValuesForSimpleValidator(
		t,
		validator,
		`/path`,
		`/longer/path`,
		`/trailing/`,
	)

	testInvalidValuesForSimpleValidator(
		t,
		validator,
		`path`,
		`$path`,
		"/path$",
	)
}

func TestValidatePathInMatch(t *testing.T) {
	t.Parallel()
	validator := validatePathInMatch

	testValidValuesForSimpleValidator(
		t,
		validator,
		"/",
		"/path",
		"/path/subpath-123",
		"/_ngf-internal-route0-rule0",
	)
	testInvalidValuesForSimpleValidator(
		t,
		validator,
		"/ ",
		"/path{",
		"/path}",
		"/path;",
		"path",
		"",
	)
}

func TestValidatePathInRegexMatch(t *testing.T) {
	t.Parallel()
	validator := validatePathInRegexMatch

	testValidValuesForSimpleValidator(
		t,
		validator,
		`/api/v[0-9]+`,                 // basic char class + quantifier
		`/users/(?P<id>[0-9]+)`,        // re2-style named group
		`/users/(?<id>[0-9]+)`,         // pcre-style named group
		`/foo_service/\w+`,             // \w class
		`/foo/bar`,                     // plain literal path
		`/foo/\\$bar`,                  // escaped backslash + dollar
		`/foo/(\w+)\1$`,                // numeric backreference
		`/foo(?=bar)/baz`,              // lookahead
		`/(service\/(?!private/).*)`,   // negative lookahead
		`/rest/.*/V1/order/get/.*`,     // wildcard match
		`/users/(?P<id>[0-9]+)/\k<id>`, // named backreference
		`/foo(?<=/foo)\w+`,             // fixed-width lookbehind
		`/foo(?<=\w+)bar`,              // variable-width lookbehind
		`/foo(?=bar)`,                  // lookahead
		`/users/(?=admin|staff)\w+`,    // alternation in lookahead
		`/api/v1(?=/)`,                 // lookahead for slash
	)

	testInvalidValuesForSimpleValidator(
		t,
		validator,
		``,                          // empty: must be non-empty
		`(foo`,                      // unbalanced parenthesis
		`/path with space`,          // whitespace forbidden by pathFmt
		`/foo;bar`,                  // ';' forbidden by pathFmt
		`/foo{2}`,                   // '{' '}' forbidden by pathFmt
		`(\w+)\2$`,                  // invalid backref: group 2 doesn't exist
		`/foo/(?P<bad-name>[0-9]+)`, // invalid group name: hyphen not allowed
		`/foo/(?P<bad name>[0-9]+)`, // invalid group name: space not allowed
		`(\w+)\2$`,                  // invalid backref: group 2 doesn't exist
		`/users/\k<nonexistent>`,    // invalid named backreference
		`^(([a-z])+)+$`,             // nested quantifiers not allowed
	)
}

func TestValidateDurationCanBeConvertedToNginxFormat(t *testing.T) {
	t.Parallel()
	validator := HTTPDurationValidator{}

	testValidValuesForResultValidator[string, string](
		t,
		validator.validateDurationCanBeConvertedToNginxFormat,
		resultTestCase[string, string]{input: "24h", expected: "24h"},
		resultTestCase[string, string]{input: "1ms", expected: "1ms"},
		resultTestCase[string, string]{input: "1.1ms", expected: "2ms"},
		resultTestCase[string, string]{input: "100s", expected: "100s"},
		resultTestCase[string, string]{input: "1m", expected: "1m"},
		resultTestCase[string, string]{input: "1h", expected: "1h"},
		resultTestCase[string, string]{input: "9999s", expected: "9999s"},
		resultTestCase[string, string]{input: "10000s", expected: "167m"},
	)

	testInvalidValuesForResultValidator[string, string](
		t,
		validator.validateDurationCanBeConvertedToNginxFormat,
		"",
		"foo",
		"-1s",
		"1000000h", // too large
		"9999h1s",  // just over max
	)
}

func TestValidateCookieName(t *testing.T) {
	t.Parallel()

	testValidValuesForSimpleValidator(
		t,
		validateCookieName,
		"session-id",
		"SESSIONID",
		"my.cookie",
		"a",
		"abc123",
		"cookie_name",
		"cookie~name",
		"cookie!name",
	)

	testInvalidValuesForSimpleValidator(
		t,
		validateCookieName,
		"#affinity",   // # starts an NGINX comment
		"session$id",  // $ triggers NGINX variable expansion
		"'affinity",   // ' produces an unterminated NGINX quoted argument
		"name value",  // whitespace
		"name;value",  // semicolon ends NGINX directive
		"name{value}", // braces delimit NGINX blocks
		"",            // empty
	)
}
