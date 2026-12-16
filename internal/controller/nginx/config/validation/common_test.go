package validation

import (
	"strings"
	"testing"

	. "github.com/onsi/gomega"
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
		"/path\n", // a trailing newline is whitespace too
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
		"/path\n", // a trailing newline is whitespace too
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
		`/users/(?<=admin|staff)\w+`, // alternation in lookbehind
		`/users/(?=admin|staff)\w+`,  // alternation in lookahead
		`/api/v1(?=/)`,               // lookahead for slash
		`/foo/(bar)/(baz)`,           // unnamed capturing groups are allowed
		`/foo/(?:a|b)`,               // non-capturing group
		`/foo/[(?<n>]`,               // "(?<n>" inside a character class is literal
		`/foo/\(?<n>bar/`,            // escaped paren is a literal paren
		`/(?#comment)(?:a)/`,         // pattern comment without a named group
		`/(?i)foo`,                   // inline option other than extended mode
		`/(?i-s:foo)`,                // scoped inline options
		`/foo\nbar`,                  // NGINX turns \n into a newline, which is a literal in the regex
		`/foo/\\(?<n>bar/`,           // NGINX turns \\ into \, so PCRE sees an escaped (literal) paren
		// Option groups that do not leave extended mode on are allowed.
		`/(?i-x:foo)`, // x explicitly turned off
		`/(?-x)foo`,   // x explicitly turned off
		`/(?x-x)foo`,  // x turned on, then off
		`/(?i:foo)`,   // scoped option other than x
		// Group-like text that is not a group opening is ignored.
		`/[(?x)]`,           // "(?x)" inside a character class is literal
		`/foo/[(?<1>]`,      // "(?<1>" inside a character class is literal
		`/foo/[(?'1']`,      // "(?'1'" inside a character class is literal
		`/foo/[^(?x)]`,      // negated character class
		`/foo/[](?<1>x)]`,   // a leading ']' is a literal, so the class continues
		`/foo/[^](?x)]`,     // a leading ']' after '^' is a literal, so the class continues
		`/foo/[^](?<1>x]`,   // a named group after a leading ']' is still inside the class
		`/foo/[\](?<1>x]`,   // an escaped ']' does not close the class, so the group is inside it
		`/foo/[[:alpha:]]`,  // POSIX class inside a character class
		`/foo/\(?x\)`,       // escaped parens are literal parens
		`/foo/\(?<1>`,       // escaped paren is a literal paren
		`/foo/\Q(?x)\E`,     // quoted literal text
		`/foo/\Q(?<1>x)\E`,  // quoted literal text
		`/foo/[\Q]\E(?x)]`,  // quoted ']' inside a character class does not end it
		`/(?#(?<1>)a`,       // group-like text inside a pattern comment
		`/foo(?=x)(?!x)bar`, // lookarounds are not option settings
		// Named capturing groups are allowed: the names are removed when the NGINX configuration is
		// generated, so they do not create NGINX variables; see NginxRegexLocationPattern.
		`/users/(?P<id>[0-9]+)`,         // re2-style named group
		`/users/(?<id>[0-9]+)`,          // pcre-style named group
		`/users/(?'id'[0-9]+)`,          // .NET-style named group
		`/users/(?P<id>[0-9]+)/\k<id>`,  // named group with named backreference
		`/(?<uri>.*)`,                   // name of the built-in $uri variable
		`/(?<gw_api_compliant_host>.*)`, // name of an NGF-generated map variable
		`/(?<path>.*)`,                  // name of the NGF-generated $path capture
		`/(?<a>x)(?<b>y)`,               // multiple named groups
		`/foo/(?<outer>a(b))`,           // unnamed group nested inside a named group
		`/(?#comment)(?<n>a)/`,          // named group after a pattern comment
		`/(?<n>a)?(?(n)b|c)`,            // condition on a named group
		// Extended mode is allowed when the pattern has no '#' and no whitespace, since it then changes
		// nothing.
		`/a/(?x)bar(?<authres>.*)`,
		`/(?x)foo`,
		`/(?xx)foo`,
		`/(?ix:foo)`,
		`/(?i-x)(?x)foo`,
		`/[a](?x)foo`,
		`/\Q(\E(?x)foo`,
		`/[[:alpha:]](?x)a`,
		`/(?#c)(?x)foo`, // the '#' is before extended mode is turned on
		`/#(?x)foo`,     // the '#' is before extended mode is turned on
		`/(?x)a#b`,      // the comment runs to the end of the pattern
		`/(?x)a\tb`,     // escaped whitespace outside a character class
		`/(?x)café`,     // bytes outside ASCII without a comment or a character class
		`/(?x)#\g'n'`,   // a reference inside a comment has no effect
		`/(?x)a[#]b`,    // '#' inside a character class is a literal
		`/(?x)a\#b`,     // escaped '#' is a literal
		// The n option is allowed with named groups if no group follows it.
		`/(?<m>a)(?n)`,
		`/(?<m>a)(?n:b)`,
		`/(?<n>a)(?n)(b)`, // (b) does not capture whether or not the name is removed
		// \k inside a character class is not a reference.
		`/(?<n>a)[\k<n>]`,
	)

	testInvalidValuesForSimpleValidator(
		t,
		validator,
		``,                          // empty: must be non-empty
		"/foo\n",                    // trailing newline: whitespace forbidden by pathFmt
		"/(?<n>x)\n",                // trailing newline after a named group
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
		// Extended mode is rejected when the pattern has a '#' or whitespace, including whitespace from
		// escapes that NGINX unescapes (\n, \r, \t).
		`/a/(?x)#[\n(?<b>.*)`,
		`/(?x)#\n(?<a>[^/]+)`,
		`/(?x)#\t\n(?<a>x)`,
		`/(?x)#\r(?<a>x)`,
		`/(?xx)[a ]b`,        // whitespace inside a character class under xx
		`/(?x)#[\r(?<b>x)`,   // a carriage return ends the comment in some PCRE builds
		`/(?x)#é(?<b>x)`,     // so does NEL (0x85) in some PCRE builds
		`/(?x:a)#[\n(?<b>x)`, // extended mode may still be on at the '#'
		// Named groups that cannot be rewritten without changing the regex are rejected.
		`/(?<n>a)|(?<n>b)`,     // duplicate name
		`/(?n)(?<n>a)(b)\k<n>`, // n option: unnamed groups do not capture
		`/(?n)(?<n>a)`,         // n option: removing the name would stop the group capturing
		`/(?<é>x)`,             // group name that PCRE does not accept
		// PCRE does not accept group names made only of digits.
		`/(?<1>x)`,
		`/(?'1'x)`,
		`/(?P<1>x)`,
		`/[]](?<1>x)`,  // a leading ']' is a literal, so the class closes before the group
		`/\\\(?<1>x)`,  // NGINX turns \\ into \, so PCRE sees \\ then a real group
		`/\c[(?<1>x)`,  // \c takes '[' as its argument, so no class is opened
		`/[\]](?<1>x)`, // escaped ']' inside a character class does not end it
		// PCRE rejects a lookbehind assertion whose length is not bounded.
		`/foo(?<=\w+)bar`, // variable-width lookbehind
		`/a(?<=b{2,})c`,   // unbounded brace quantifier inside a lookbehind
	)
}

func TestValidatePathInRegexMatchNamedGroupError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		path     string
		expected string
	}{
		{
			name:     "duplicate group name",
			path:     `/(?<a>x)(?<a>y)`,
			expected: "must not reuse a capturing group name, found: a",
		},
		{
			name:     "extended mode",
			path:     `/(?x)#\n(?<a>[^/]+)`,
			expected: "must not use extended mode",
		},
		{
			name:     "numeric group name",
			path:     `/(?<1>x)`,
			expected: "must not include groups named with digits",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			err := validatePathInRegexMatch(test.path)
			g.Expect(err).To(HaveOccurred())
			g.Expect(err.Error()).To(ContainSubstring(test.expected))
		})
	}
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
