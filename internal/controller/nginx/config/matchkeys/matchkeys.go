// Package matchkeys builds the NGINX map keys that match headers, query parameters, and methods.
package matchkeys

import (
	"strings"
)

// MaxMapKeyLength is the maximum length of a quoted map key; NGINX rejects tokens over 4096 bytes.
const MaxMapKeyLength = 4000

// QueryValueCaptureName is the capture group QueryNameMapKey uses to extract the value; it defines $ngf_qv.
const QueryValueCaptureName = "ngf_qv"

// queryPart identifies a query parameter name or value.
type queryPart int

const (
	// queryPartName is the name of a query parameter.
	queryPartName queryPart = iota
	// queryPartValue is the value of a query parameter.
	queryPartValue
)

const hexDigits = "0123456789abcdef"

// MethodMapKey returns the map key matching the request method exactly.
func MethodMapKey(method string) string {
	return QuoteMapKey("~^" + pcreLiteral(method) + "$")
}

// HeaderExactMapKey returns the map key matching a header value, or one of its comma-separated values, equal to value.
func HeaderExactMapKey(value string) string {
	return QuoteMapKey(`~(?:^|,)\s*` + pcreLiteral(value) + `\s*(?:,|$)`)
}

// HeaderRegexMapKey returns the map key matching a header against the regular expression value.
func HeaderRegexMapKey(value string) string {
	return QuoteMapKey("~" + value)
}

// QueryNameMapKey returns the map key, applied to $args, that matches the parameter name and captures its value.
func QueryNameMapKey(name string) string {
	return QuoteMapKey(
		"~(?:^|&)" + encodingTolerantPattern(name, queryPartName) +
			"(?:=(?<" + QueryValueCaptureName + ">[^&]*))?(?:&|$)",
	)
}

// QueryExactValueMapKey returns the map key matching an extracted query value equal to value.
func QueryExactValueMapKey(value string) string {
	return QuoteMapKey("~^" + encodingTolerantPattern(value, queryPartValue) + "$")
}

// QueryRegexValueMapKey returns the map key matching an extracted query value against the regular expression value.
func QueryRegexValueMapKey(value string) string {
	return QuoteMapKey("~" + value)
}

// QuoteMapKey wraps s in double quotes, doubling every backslash and escaping every double quote.
func QuoteMapKey(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')

	for i := range len(s) {
		switch s[i] {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		default:
			b.WriteByte(s[i])
		}
	}

	b.WriteByte('"')

	return b.String()
}

// pcreLiteral returns a PCRE pattern matching s literally.
func pcreLiteral(s string) string {
	var b strings.Builder
	b.Grow(len(s) * 4)

	for i := range len(s) {
		c := s[i]
		if isASCIIAlphanumeric(c) {
			b.WriteByte(c)
		} else {
			writePCREByte(&b, c)
		}
	}

	return b.String()
}

// encodingTolerantPattern returns a PCRE pattern matching s either raw or percent-encoded.
func encodingTolerantPattern(s string, part queryPart) string {
	var b strings.Builder
	b.Grow(len(s) * 16)

	for i := range len(s) {
		c := s[i]
		b.WriteString("(?:")

		switch {
		case c == ' ':
			b.WriteString(`\+|%20`)
		case c == '+', c == '%', c == '&', c == '=' && part == queryPartName:
			writePercentClass(&b, c)
		case isASCIIAlphanumeric(c):
			b.WriteByte(c)
			b.WriteByte('|')
			writePercentClass(&b, c)
		default:
			writePCREByte(&b, c)
			b.WriteByte('|')
			writePercentClass(&b, c)
		}

		b.WriteByte(')')
	}

	return b.String()
}

// writePCREByte writes c as a PCRE hex escape.
func writePCREByte(b *strings.Builder, c byte) {
	b.WriteString(`\x`)
	b.WriteByte(hexDigits[c>>4])
	b.WriteByte(hexDigits[c&0x0f])
}

// writePercentClass writes c as %HH, matching either case of each hex letter.
func writePercentClass(b *strings.Builder, c byte) {
	b.WriteByte('%')
	writeHexDigitClass(b, hexDigits[c>>4])
	writeHexDigitClass(b, hexDigits[c&0x0f])
}

// writeHexDigitClass writes a hex digit, as a two-case class if it is a letter.
func writeHexDigitClass(b *strings.Builder, d byte) {
	if d >= 'a' && d <= 'f' {
		b.WriteByte('[')
		b.WriteByte(d)
		b.WriteByte(d - 'a' + 'A')
		b.WriteByte(']')

		return
	}

	b.WriteByte(d)
}

// isASCIIAlphanumeric reports whether c is an ASCII letter or digit.
func isASCIIAlphanumeric(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

// UnescapeNginxConfigWord returns s as nginx's config tokenizer reads a raw word: \\, \" and \' lose the backslash.
// \t, \r and \n stay escaped, which PCRE matches identically.
func UnescapeNginxConfigWord(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}

	var b strings.Builder
	b.Grow(len(s))

	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && (s[i+1] == '\\' || s[i+1] == '"' || s[i+1] == '\'') {
			i++
		}

		b.WriteByte(s[i])
	}

	return b.String()
}
