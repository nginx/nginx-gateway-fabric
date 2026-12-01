package validation

import (
	"errors"
	"strings"
)

var (
	errNamedCaptureGroup   = errors.New("named capture groups are not supported")
	errUnboundedLookbehind = errors.New(
		"lookbehind assertions must have a bounded length (no '*', '+' or '{n,}' inside a lookbehind)",
	)
)

// groupKind identifies the kind of an open group in a regular expression.
type groupKind int

const (
	// groupOther is any group that is not a lookaround assertion.
	groupOther groupKind = iota
	// groupLookahead is a lookahead assertion: (?= or (?!.
	groupLookahead
	// groupLookbehind is a lookbehind assertion: (?<= or (?<!.
	groupLookbehind
)

// regexScanner walks a PCRE pattern, skipping escapes, literals, comments, and character classes.
type regexScanner struct {
	pattern string
	groups  []groupKind
	pos     int
}

// rejectUnsupportedRegexConstructs rejects named capture groups, which NGINX turns into http-level variables,
// and lookbehinds with an unbounded quantifier, which PCRE rejects. The pattern is the text as PCRE receives it.
func rejectUnsupportedRegexConstructs(pattern string) error {
	s := regexScanner{pattern: pattern}

	return s.scan()
}

func (s *regexScanner) scan() error {
	for s.pos < len(s.pattern) {
		var err error

		switch s.pattern[s.pos] {
		case '\\':
			s.skipEscape()
		case '[':
			s.skipCharacterClass()
		case '(':
			err = s.openGroup()
		case ')':
			s.closeGroup()
		case '*', '+', '?', '{':
			err = s.quantifier()
		default:
			s.pos++
		}

		if err != nil {
			return err
		}
	}

	return nil
}

// skipEscape skips an escape sequence starting at a backslash, including a whole \Q...\E literal and \cX.
func (s *regexScanner) skipEscape() {
	if s.pos+1 >= len(s.pattern) {
		s.pos++
		return
	}

	switch s.pattern[s.pos+1] {
	case 'Q':
		end := strings.Index(s.pattern[s.pos+2:], `\E`)
		if end < 0 {
			s.pos = len(s.pattern)
			return
		}

		s.pos += 2 + end + 2
	case 'c':
		s.pos += 3
	default:
		s.pos += 2
	}
}

// skipCharacterClass skips a character class starting at '['; a ']' right after '[' or '[^' is a literal.
func (s *regexScanner) skipCharacterClass() {
	s.pos++
	if s.pos < len(s.pattern) && s.pattern[s.pos] == '^' {
		s.pos++
	}

	if s.pos < len(s.pattern) && s.pattern[s.pos] == ']' {
		s.pos++
	}

	for s.pos < len(s.pattern) {
		switch {
		case s.pattern[s.pos] == '\\':
			s.skipEscape()
		case s.pattern[s.pos] == ']':
			s.pos++
			return
		case strings.HasPrefix(s.pattern[s.pos:], "[:"):
			s.skipPOSIXClass()
		default:
			s.pos++
		}
	}
}

// skipPOSIXClass skips a POSIX class such as [:alpha:].
func (s *regexScanner) skipPOSIXClass() {
	end := strings.Index(s.pattern[s.pos+2:], ":]")
	if end < 0 {
		s.pos++
		return
	}

	name := strings.TrimPrefix(s.pattern[s.pos+2:s.pos+2+end], "^")
	if name == "" || strings.IndexFunc(name, func(r rune) bool { return r < 'a' || r > 'z' }) >= 0 {
		s.pos++
		return
	}

	s.pos += 2 + end + 2
}

// openGroup records the kind of the group a '(' opens and rejects named capture groups.
func (s *regexScanner) openGroup() error {
	rest := s.pattern[s.pos+1:]

	switch {
	case strings.HasPrefix(rest, "?#"):
		// A comment ends at the first ')'.
		end := strings.IndexByte(rest, ')')
		if end < 0 {
			s.pos = len(s.pattern)
		} else {
			s.pos += 1 + end + 1
		}

		return nil
	case strings.HasPrefix(rest, "*"):
		// A verb such as (*MARK:name) ends at the first ')'.
		end := strings.IndexByte(rest, ')')
		if end < 0 {
			s.pos = len(s.pattern)
		} else {
			s.pos += 1 + end + 1
		}

		return nil
	case strings.HasPrefix(rest, "?<=") || strings.HasPrefix(rest, "?<!"):
		s.groups = append(s.groups, groupLookbehind)
		s.pos += 4
	case strings.HasPrefix(rest, "?=") || strings.HasPrefix(rest, "?!"):
		s.groups = append(s.groups, groupLookahead)
		s.pos += 3
	case strings.HasPrefix(rest, "?<") || strings.HasPrefix(rest, "?P<") || strings.HasPrefix(rest, "?'"):
		return errNamedCaptureGroup
	default:
		s.groups = append(s.groups, groupOther)
		s.pos++
	}

	return nil
}

func (s *regexScanner) closeGroup() {
	if len(s.groups) > 0 {
		s.groups = s.groups[:len(s.groups)-1]
	}

	s.pos++
}

// quantifier handles a quantifier and its modifier, and rejects an unbounded one inside a lookbehind.
func (s *regexScanner) quantifier() error {
	unbounded := false

	switch s.pattern[s.pos] {
	case '*', '+':
		unbounded = true
		s.pos++
	case '?':
		s.pos++
	default:
		length, isQuantifier, isUnbounded := parseBraceQuantifier(s.pattern[s.pos:])
		if !isQuantifier {
			s.pos++
			return nil
		}

		unbounded = isUnbounded
		s.pos += length
	}

	if s.pos < len(s.pattern) && (s.pattern[s.pos] == '?' || s.pattern[s.pos] == '+') {
		s.pos++
	}

	if unbounded && s.inLookbehind() {
		return errUnboundedLookbehind
	}

	return nil
}

// inLookbehind reports whether the innermost enclosing lookaround assertion is a lookbehind.
func (s *regexScanner) inLookbehind() bool {
	for i := len(s.groups) - 1; i >= 0; i-- {
		switch s.groups[i] {
		case groupLookbehind:
			return true
		case groupLookahead:
			return false
		case groupOther:
		}
	}

	return false
}

// parseBraceQuantifier parses a brace quantifier at the start of s. It returns its length, whether s starts
// with one, and whether it is unbounded.
func parseBraceQuantifier(s string) (length int, isQuantifier, unbounded bool) {
	end := strings.IndexByte(s, '}')
	if end < 0 {
		return 0, false, false
	}

	lower, upper, hasComma := strings.Cut(s[1:end], ",")
	lower = strings.TrimSpace(lower)
	upper = strings.TrimSpace(upper)

	if !isDigits(lower) && !isDigits(upper) {
		return 0, false, false
	}

	if (lower != "" && !isDigits(lower)) || (upper != "" && !isDigits(upper)) {
		return 0, false, false
	}

	return end + 1, true, hasComma && upper == ""
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}

	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}

	return true
}
