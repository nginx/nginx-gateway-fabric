package validation

import (
	"testing"

	"github.com/dlclark/regexp2/v2"
	. "github.com/onsi/gomega"
)

func TestNginxRegexLocationPattern(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		path     string
		expected string
	}{
		{
			name:     "no groups",
			path:     `/api/v[0-9]+`,
			expected: `/api/v[0-9]+`,
		},
		{
			name:     "unnamed groups are kept",
			path:     `/foo/(bar)/(baz)`,
			expected: `/foo/(bar)/(baz)`,
		},
		{
			name:     "pcre-style named group",
			path:     `/users/(?<id>[0-9]+)`,
			expected: `/users/([0-9]+)`,
		},
		{
			name:     "re2-style named group",
			path:     `/users/(?P<id>[0-9]+)`,
			expected: `/users/([0-9]+)`,
		},
		{
			name:     ".NET-style named group",
			path:     `/users/(?'id'[0-9]+)`,
			expected: `/users/([0-9]+)`,
		},
		{
			name:     ".NET-style named group with quotes escaped for NGINX",
			path:     `/users/(?\'id\'[0-9]+)`,
			expected: `/users/([0-9]+)`,
		},
		{
			name:     "group name that collides with a built-in variable",
			path:     `/(?<uri>.*)`,
			expected: `/(.*)`,
		},
		{
			name:     "named groups are numbered with unnamed groups in order of their opening parenthesis",
			path:     `/(a)(?<n>b)(c)\k<n>`,
			expected: `/(a)(b)(c)(?:\g2)`,
		},
		{
			name:     "nested groups",
			path:     `/((?<n>a)b)(c)\k<n>`,
			expected: `/((a)b)(c)(?:\g2)`,
		},
		{
			name:     "named back reference with angle brackets",
			path:     `/(?<a>x)(b)\k<a>`,
			expected: `/(x)(b)(?:\g1)`,
		},
		{
			name:     "named back reference with quotes",
			path:     `/(a)(?<n>b)\k'n'`,
			expected: `/(a)(b)(?:\g2)`,
		},
		{
			name:     "python-style named back reference followed by a digit",
			path:     `/(?<n>a)(?P=n)1`,
			expected: `/(a)(?:\g1)1`,
		},
		{
			name:     "named back reference followed by a quantifier",
			path:     `/(?<n>a)\k<n>+`,
			expected: `/(a)(?:\g1)+`,
		},
		{
			name:     "named subroutine call with angle brackets",
			path:     `/(?<n>a)\g<n>`,
			expected: `/(a)\g<1>`,
		},
		{
			name:     "named subroutine call with quotes",
			path:     `/(?<n>a)\g'n'`,
			expected: `/(a)\g'1'`,
		},
		{
			name:     "relative subroutine call is kept",
			path:     `/(?<n>a)\g<-1>`,
			expected: `/(a)\g<-1>`,
		},
		{
			name:     "condition on a named group with angle brackets",
			path:     `/(?<n>a)?(?(<n>)b|c)`,
			expected: `/(a)?(?(1)b|c)`,
		},
		{
			name:     "condition on a named group with quotes",
			path:     `/(?<n>a)?(?('n')b|c)`,
			expected: `/(a)?(?(1)b|c)`,
		},
		{
			name:     "condition on a bare group name",
			path:     `/(?<n>a)?(?(n)b|c)`,
			expected: `/(a)?(?(1)b|c)`,
		},
		{
			name:     "condition on a group named like a recursion test refers to the group",
			path:     `/(?<R>a)?(?(R)b|c)`,
			expected: `/(a)?(?(1)b|c)`,
		},
		{
			name:     "condition on a group named like a numbered recursion test refers to the group",
			path:     `/(?<R1>a)?(?(R1)b|c)`,
			expected: `/(a)?(?(1)b|c)`,
		},
		{
			name:     "DEFINE condition is kept even if a group is named DEFINE",
			path:     `/(?<DEFINE>)(?(DEFINE)x)a`,
			expected: `/()(?(DEFINE)x)a`,
		},
		{
			name:     "recursion test without a group of that name is kept",
			path:     `/(?<n>a)?(?(R)b|c)`,
			expected: `/(a)?(?(R)b|c)`,
		},
		{
			name:     "recursion test on a named group",
			path:     `/(?<n>a)(?(R&n)b|c)`,
			expected: `/(a)(?(R1)b|c)`,
		},
		{
			name:     "named back reference to group 10, which PCRE would read as an octal escape if written \\10",
			path:     `/(?:\k<j>|(a)(a)(a)(a)(a)(a)(a)(a)(a)(?<j>b))+`,
			expected: `/(?:(?:\g10)|(a)(a)(a)(a)(a)(a)(a)(a)(a)(b))+`,
		},
		{
			name:     "escaped backslash before a tab keeps the tab",
			path:     `/(?<n>a)\\\\\t`,
			expected: `/(a)\\\\\t`,
		},
		{
			name:     "escaped backslash before a newline and a carriage return keeps them",
			path:     `/(?<n>a)\\\\\n\\\\\r`,
			expected: `/(a)\\\\\n\\\\\r`,
		},
		{
			name:     "path without named groups but with an odd trailing backslash is escaped",
			path:     `/a\\\`,
			expected: `/a\\\\`,
		},
		{
			name:     "path without named groups keeps escapes NGINX does not need",
			path:     `/a\"b\\d\'c`,
			expected: `/a\"b\\d\'c`,
		},
		{
			name:     "path without named groups but with a single trailing backslash is escaped",
			path:     `/a\`,
			expected: `/a\\`,
		},
		{
			name:     "multiple named groups",
			path:     `/(?<a>x)(?<b>y)\k<b>\k<a>`,
			expected: `/(x)(y)(?:\g2)(?:\g1)`,
		},
		{
			name:     "lookbehinds are not named groups",
			path:     `/foo(?<=/foo)(?<!x)\w+`,
			expected: `/foo(?<=/foo)(?<!x)\w+`,
		},
		{
			name:     "group-like text inside a character class is kept",
			path:     `/foo/[(?<n>]`,
			expected: `/foo/[(?<n>]`,
		},
		{
			name:     "escaped paren is kept",
			path:     `/foo/\(?<n>bar/`,
			expected: `/foo/\(?<n>bar/`,
		},
		{
			name:     "quoted text is kept",
			path:     `/foo/\Q(?<n>\E`,
			expected: `/foo/\Q(?<n>\E`,
		},
		{
			name:     "pattern comment is kept",
			path:     `/(?#(?<n>)a`,
			expected: `/(?#(?<n>)a`,
		},
		{
			name:     "escaped backslash before a named group keeps its NGINX escaping",
			path:     `/\\\(?<n>x)`,
			expected: `/\\\(x)`,
		},
		{
			name:     "extended mode without comments or whitespace is kept",
			path:     `/(?<n>a)(?x)b`,
			expected: `/(a)(?x)b`,
		},
		{
			name:     "extended mode with a comment that runs to the end is kept",
			path:     `/(?<n>a)(?x)b#c`,
			expected: `/(a)(?x)b#c`,
		},
		{
			name:     "group-like text inside an extended mode comment is kept",
			path:     `/(?<id>foo)(?x)#(?<id>bar)`,
			expected: `/(foo)(?x)#(?<id>bar)`,
		},
		{
			name:     "named back reference inside an extended mode comment is kept",
			path:     `/(?<n>a)(?x)#\k<n>(?P=n)`,
			expected: `/(a)(?x)#\k<n>(?P=n)`,
		},
		{
			name:     "extended mode set inside a group ends with the group",
			path:     `/((?x))#(?<n>a)`,
			expected: `/((?x))#(a)`,
		},
		{
			name:     "extended mode for a group's content ends with the group",
			path:     `/(?x:a)#(?<n>b)`,
			expected: `/(?x:a)#(b)`,
		},
		{
			name:     "extended mode turned off again",
			path:     `/(?x)(?-x)#(?<n>a)`,
			expected: `/(?x)(?-x)#(a)`,
		},
		{
			name:     "'#' inside a character class in extended mode is not a comment",
			path:     `/(?x)[#](?<n>a)`,
			expected: `/(?x)[#](a)`,
		},
		{
			name:     "escaped '#' in extended mode is not a comment",
			path:     `/(?x)\#(?<n>a)`,
			expected: `/(?x)\#(a)`,
		},
		{
			name:     "named back reference inside a character class is not a reference",
			path:     `/(?<n>a)[\k<n>]`,
			expected: `/(a)[\k<n>]`,
		},
		{
			name:     "n inline option after the last group",
			path:     `/(?<m>a)(?n)`,
			expected: `/(a)(?n)`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			pattern, err := NginxRegexLocationPattern(test.path)
			g.Expect(err).ToNot(HaveOccurred())
			g.Expect(pattern).To(Equal(test.expected))
		})
	}
}

func TestNginxRegexLocationPatternErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		path     string
		expected string
	}{
		{
			name:     "extended mode with a comment that a carriage return may end",
			path:     `/(?x)a#b\rc`,
			expected: "must not use extended mode (the x inline option) together with '#' or whitespace",
		},
		{
			name:     "extended mode with a comment ended by an NGINX-unescaped newline",
			path:     `/(?x)#\n(?<a>[^/]+)`,
			expected: "must not use extended mode (the x inline option) together with '#' or whitespace",
		},
		{
			name:     "extended mode with whitespace and a character class",
			path:     `/(?xx)[a\t]b`,
			expected: "must not use extended mode (the x inline option) together with '#' or whitespace",
		},
		{
			name:     "group named with digits",
			path:     `/(?<1>x)`,
			expected: "must not include groups named with digits",
		},
		{
			name:     "group name that PCRE does not accept",
			path:     `/(?<é>x)`,
			expected: "group names must start with an ASCII letter or underscore",
		},
		{
			name:     "duplicate group names",
			path:     `/(?<n>a)|(?<n>b)`,
			expected: "must not reuse a capturing group name, found: n",
		},
		{
			name:     "named groups with the n inline option",
			path:     `/(?n)(?<n>a)(b)\k<n>`,
			expected: "must not combine named capturing groups with the n inline option",
		},
		{
			name:     "named group after the n inline option",
			path:     `/(?n)(?<n>a)`,
			expected: "must not combine named capturing groups with the n inline option",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			_, err := NginxRegexLocationPattern(test.path)
			g.Expect(err).To(HaveOccurred())
			g.Expect(err.Error()).To(ContainSubstring(test.expected))
		})
	}
}

// FuzzNginxRegexLocationPattern checks, for any path that validates, that the pattern written into the NGINX
// configuration defines no named groups and has the same number of capturing groups as the path.
func FuzzNginxRegexLocationPattern(f *testing.F) {
	for _, seed := range []string{
		`/users/(?<id>[0-9]+)/\k<id>`,
		`/(a)(?P<n>b)(?P=n)`,
		`/[(?<n>](?'m'x)\g'm'`,
		`/\Q(?<n>\E(?<n>a)`,
		`/(?#(?<n>)(?<n>a)?(?(n)b|c)`,
		`/\\\(?<n>x)`,
		`/(?x)(?<n>a)`,
		`/(?:\k<j>|(a)(a)(a)(a)(a)(a)(a)(a)(a)(?<j>b))+`,
		`/(?<n>a)\\\\\t`,
		`/a\\\`,
		`/(?<id>foo)(?x)#(?<id>bar)`,
		`/((?x))#(?<n>a)`,
	} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, path string) {
		if validatePathInRegexMatch(path) != nil {
			return
		}

		pattern, err := NginxRegexLocationPattern(path)
		if err != nil {
			t.Fatalf("path %q validates but has no NGINX pattern: %v", path, err)
		}

		if unescapeNginxConfigToken(escapeNginxConfigToken(unescapeNginxConfigToken(pattern))) !=
			unescapeNginxConfigToken(pattern) {
			t.Fatalf("pattern %q for path %q does not survive escaping for NGINX", pattern, path)
		}

		original := regexp2.MustCompile(unescapeNginxConfigToken(path), regexp2.RE2)
		emitted, err := regexp2.Compile(unescapeNginxConfigToken(pattern), regexp2.RE2)
		if err != nil {
			t.Fatalf("pattern %q for path %q does not compile: %v", pattern, path, err)
		}

		for _, name := range emitted.GetGroupNames() {
			if !isCaptureGroupNumber(name) {
				t.Fatalf("pattern %q for path %q defines named group %q", pattern, path, name)
			}
		}

		if len(emitted.GetGroupNumbers()) != len(original.GetGroupNumbers()) {
			t.Fatalf("pattern %q for path %q changes the number of capturing groups", pattern, path)
		}
	})
}

// TestEscapeNginxConfigTokenRoundTrip checks that NGINX reads every escaped token back as the pattern it was
// made from, including backslashes next to the characters NGINX unescapes.
func TestEscapeNginxConfigTokenRoundTrip(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	chars := []byte{'\\', '"', '\'', 't', 'r', 'n', '\t', '\r', '\n', 'a', '(', ')'}

	for _, a := range chars {
		for _, b := range chars {
			for _, c := range chars {
				pattern := string([]byte{'/', a, b, c})
				token := escapeNginxConfigToken(pattern)

				g.Expect(unescapeNginxConfigToken(token)).To(Equal(pattern), "token %q", token)
				g.Expect(token).ToNot(ContainSubstring("\t"))
				g.Expect(token).ToNot(ContainSubstring("\r"))
				g.Expect(token).ToNot(ContainSubstring("\n"))
			}
		}
	}
}

// TestValidatePathInRegexMatchDoesNotPanic covers patterns on which regexp2 panics while compiling. They must
// be reported as invalid rather than crash the controller.
func TestValidatePathInRegexMatchDoesNotPanic(t *testing.T) {
	t.Parallel()

	for _, path := range []string{
		`/((?(?P=0))(?<7>))`,
		`/((?(?P=0))(?<n>))`,
	} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			var err error
			g.Expect(func() { err = validatePathInRegexMatch(path) }).ToNot(Panic())
			g.Expect(err).To(HaveOccurred())
		})
	}
}
