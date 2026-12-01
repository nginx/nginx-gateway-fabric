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
		`/api/v[0-9]+`,               // basic char class + quantifier
		`/foo_service/\w+`,           // \w class
		`/foo/bar`,                   // plain literal path
		`/foo/\\$bar`,                // escaped backslash + dollar
		`/foo/(\w+)\1$`,              // numeric backreference
		`/foo(?=bar)/baz`,            // lookahead
		`/(service\/(?!private/).*)`, // negative lookahead
		`/rest/.*/V1/order/get/.*`,   // wildcard match
		`/foo(?<=/foo)\w+`,           // fixed-width lookbehind
		`/foo(?=bar)`,                // lookahead
		`/a(?:b)`,                    // non-capturing group
		`/a\(?<x>`,                   // escaped paren followed by an optional '<'
		`/a[(?<x>]`,                  // named-group syntax inside a character class
		`/a[](?<x>]`,                 // leading ']' is a literal inside a character class
		`/a[^](?<x>]`,                // leading ']' after '^' is a literal inside a character class
		`/a[\](?<x>]`,                // escaped ']' inside a character class
		`/a\Q(?<x>\E`,                // named-group syntax inside a \Q...\E literal
		`/a(?#(?<x>)`,                // named-group syntax inside a comment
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
		`/users/(?<id>[0-9]+)`,      // pcre-style named group
		`/a[x](?<uri>.*)`,           // named group after a character class
		`/a[[:alpha:][](?<uri>a)]`,  // named group after a POSIX class
		`/a\\\\(?<uri>.*)`,          // named group after an escaped backslash (\\ once unescaped by NGINX)
		`/a(?<=b(?<uri>c))d`,        // named group inside a lookbehind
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
