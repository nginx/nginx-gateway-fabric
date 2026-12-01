package matchkeys

import (
	"testing"

	. "github.com/onsi/gomega"
)

func TestPCRELiteral(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{name: "letters and digits", input: "abc123", expected: "abc123"},
		{name: "dot", input: "a.b", expected: `a\x2eb`},
		{name: "multi-byte UTF-8", input: "ü", expected: `\xc3\xbc`},
		{name: "config metacharacters", input: `"\$;{`, expected: `\x22\x5c\x24\x3b\x7b`},
		{name: "empty", input: "", expected: ""},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			g.Expect(pcreLiteral(test.input)).To(Equal(test.expected))
		})
	}
}

func TestQuoteMapKey(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{name: "backslash doubled", input: `~^a\x2eb$`, expected: `"~^a\\x2eb$"`},
		{name: "quote escaped", input: `a"b`, expected: `"a\"b"`},
		{name: "empty", input: "", expected: `""`},
		{name: "backslash before quote", input: `\"`, expected: `"\\\""`},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			g.Expect(QuoteMapKey(test.input)).To(Equal(test.expected))
		})
	}
}

func TestEncodingTolerantPattern(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		input    string
		expected string
		part     queryPart
	}{
		{
			name:     "letters",
			input:    "foo",
			part:     queryPartValue,
			expected: `(?:f|%66)(?:o|%6[fF])(?:o|%6[fF])`,
		},
		{name: "digit", input: "0", part: queryPartValue, expected: `(?:0|%30)`},
		{name: "space", input: " ", part: queryPartValue, expected: `(?:\+|%20)`},
		{name: "plus", input: "+", part: queryPartValue, expected: `(?:%2[bB])`},
		{name: "equals in value", input: "=", part: queryPartValue, expected: `(?:\x3d|%3[dD])`},
		{name: "equals in name", input: "=", part: queryPartName, expected: `(?:%3[dD])`},
		{name: "ampersand in value", input: "&", part: queryPartValue, expected: `(?:%26)`},
		{name: "ampersand in name", input: "&", part: queryPartName, expected: `(?:%26)`},
		{name: "percent", input: "%", part: queryPartValue, expected: `(?:%25)`},
		{name: "slash", input: "/", part: queryPartValue, expected: `(?:\x2f|%2[fF])`},
		{name: "multi-byte UTF-8", input: "ü", part: queryPartValue, expected: `(?:\xc3|%[cC]3)(?:\xbc|%[bB][cC])`},
		{name: "uppercase name", input: "TEST", part: queryPartName, expected: `(?:T|%54)(?:E|%45)(?:S|%53)(?:T|%54)`},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			g.Expect(encodingTolerantPattern(test.input, test.part)).To(Equal(test.expected))
		})
	}
}
