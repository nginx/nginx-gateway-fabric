package validation

import (
	"errors"
	"fmt"
	"strings"
)

// NginxRegexLocationPattern returns the value to write after "~ ^" in the NGINX location directive for a
// RegularExpression path match.
//
// NGINX registers every named capturing group in a location regex as a variable ($name) that is shared by
// every server and location in the http context, so a group name could overwrite a variable that NGINX or
// NGF defines, such as $uri or $path. NGF only uses the regex to match requests, never its captures, so the
// names are removed instead: each named group becomes an unnamed group, and each reference to a name
// becomes a reference to the number of that group. PCRE numbers named and unnamed groups together, in the
// order of their opening parentheses, so the numbers, and so the requests the regex matches, do not change.
//
// The result is escaped for the NGINX configuration file so that NGINX reads it as exactly the pattern PCRE is
// meant to compile; see escapeNginxConfigToken. A path with no group names is returned as written, so its
// configuration does not change, unless it ends with an unpaired backslash, which would join the space that
// ends the token; the path is then escaped too.
//
// An error is returned for a path that cannot be written safely; validatePathInRegexMatch rejects those paths.
func NginxRegexLocationPattern(path string) (string, error) {
	pattern := unescapeNginxConfigToken(path)

	scan, err := scanRegexGroups(pattern)
	if err != nil {
		return "", err
	}

	rewritten := scan.apply(pattern)
	if rewritten == pattern && !endsWithUnpairedBackslash(path) {
		return path, nil
	}

	return escapeNginxConfigToken(rewritten), nil
}

// endsWithUnpairedBackslash reports whether token ends with an odd number of backslashes, so that NGINX would
// read the last one together with the space that ends the token.
func endsWithUnpairedBackslash(token string) bool {
	trimmed := strings.TrimRight(token, `\`)
	return (len(token)-len(trimmed))%2 == 1
}

const (
	digitGroupNameErrMsg = "must not include groups named with digits"
	groupNameErrMsg      = "group names must start with an ASCII letter or underscore and contain only " +
		"ASCII letters, digits and underscores"
	duplicateGroupErrMsg   = "must not reuse a capturing group name"
	noAutoCaptureErrMsg    = "must not combine named capturing groups with the n inline option"
	unsupportedRefErrMsg   = "unsupported reference to a named capturing group"
	branchResetErrMsg      = "must not use branch reset groups"
	extendedModeErrMsg     = "must not use extended mode (the x inline option) together with '#' or whitespace"
	unterminatedNameErrMsg = "unterminated group name"
)

// regexEdit replaces pattern[start:end] with text, or, if name is set, with the text made by format from
// the number of the group with that name. If no group has that name, the text is kept as it is: a reference
// does not create an NGINX variable, and regexp2 has already rejected a reference to an undefined name
// anywhere but inside an extended mode comment, where it has no effect.
type regexEdit struct {
	format func(int) string
	text   string
	name   string
	start  int
	end    int
}

// regexGroupScan is the result of scanRegexGroups.
type regexGroupScan struct {
	// names maps each group name to the number of its group.
	names map[string]int
	// edits are the replacements that remove the group names, in order of position.
	edits []regexEdit
	// scopes holds, for each group that is open at the current position, whether extended mode was on where
	// the group opened, so that it can be restored at the group's ')'.
	scopes []bool
	// captures counts the capturing groups.
	captures int
	// extended records whether an inline option group turns on extended mode (x).
	extended bool
	// extendedOn records whether extended mode is on at the current position.
	extendedOn bool
	// noAutoCapture records whether an inline option group turns on the n option, under which unnamed
	// groups do not capture.
	noAutoCapture bool
	// namedAfterNoAutoCapture records whether a named group follows an inline option group that turns on
	// the n option.
	namedAfterNoAutoCapture bool
	// branchReset records whether the pattern contains a branch reset group, (?|, which renumbers groups.
	branchReset bool
}

// scanRegexGroups walks pattern, the regex as PCRE receives it, the way PCRE tokenizes it. Text that only looks
// like a group or a reference, because it is escaped, quoted with \Q...\E, inside a character class or inside
// a (?#...) comment or an extended mode comment, is ignored. It numbers the capturing groups, records the
// edits that remove group names and returns an error for anything that cannot be rewritten safely, or that
// PCRE would refuse to compile.
// PCRE verbs such as (*CR) are not recognized here; regexp2 fails to compile them.
func scanRegexGroups(pattern string) (*regexGroupScan, error) {
	s := &regexGroupScan{names: make(map[string]int)}
	inClass := false

	for i := 0; i < len(pattern); {
		var (
			next int
			err  error
		)

		switch c := pattern[i]; {
		case c == '\\':
			next, err = s.scanEscape(pattern, i, inClass)
		case inClass:
			next = i + 1
			switch c {
			case ']':
				inClass = false
			case '[':
				if end, ok := posixClassEnd(pattern, i); ok {
					next = end
				}
			}
		case c == '[':
			inClass = true
			next = skipClassStart(pattern, i+1)
		case c == '(':
			next, err = s.scanGroupOpening(pattern, i)
		case c == ')':
			s.closeGroup()
			next = i + 1
		case c == '#' && s.extendedOn:
			// An extended mode comment. check rejects any pattern in which a newline could end it, so it runs
			// to the end of the pattern and nothing in it is a group or a reference.
			next = len(pattern)
		default:
			next = i + 1
		}

		if err != nil {
			return nil, err
		}
		i = next
	}

	if err := s.check(pattern); err != nil {
		return nil, err
	}

	s.resolve(pattern)

	return s, nil
}

// check rejects the combinations of options and groups that the rewrite cannot handle.
func (s *regexGroupScan) check(pattern string) error {
	// In extended mode PCRE treats an unescaped '#' outside a character class as the start of a comment that
	// runs to the next newline, and which bytes count as a newline depends on how PCRE was built. If the
	// pattern has none of those bytes, a comment runs to the end of the pattern whatever the build, which is
	// where the walk above stops at such a '#', so it finds exactly the groups PCRE finds.
	//
	// PCRE also ignores whitespace in extended mode. Outside a character class that cannot change where a
	// class, a quoted run, a comment or a group starts, since PCRE does not join tokens across whitespace,
	// but under the xx option whitespace is ignored inside a character class too, which can change where the
	// class ends. Which bytes count as whitespace depends on the build and its character tables.
	if s.extended &&
		((strings.Contains(pattern, "#") && strings.ContainsFunc(pattern, isPossibleNewline)) ||
			(strings.Contains(pattern, "[") && strings.ContainsFunc(pattern, isPossibleSpace))) {
		return errors.New(extendedModeErrMsg)
	}

	if len(s.names) == 0 {
		return nil
	}

	// Under the n option unnamed groups do not capture, so removing the name of a group that follows it
	// would stop that group from capturing and renumber the groups after it.
	if s.namedAfterNoAutoCapture {
		return errors.New(noAutoCaptureErrMsg)
	}

	// A branch reset group gives several groups the same number, so the numbers counted here are wrong.
	if s.branchReset {
		return errors.New(branchResetErrMsg)
	}

	return nil
}

// isPossibleNewline reports whether r contains a byte that ends a comment in extended mode under some PCRE
// newline convention: LF, VT, FF, CR, NUL, or NEL (0x85). NGINX does not enable UTF mode, so PCRE reads the
// pattern as bytes; any character outside ASCII is treated as a possible newline, since its UTF-8 encoding may
// contain the byte 0x85.
func isPossibleNewline(r rune) bool {
	return (r >= '\n' && r <= '\r') || r == 0 || r > 0x7f
}

// isPossibleSpace reports whether r contains a byte that PCRE ignores in extended mode in some build: ASCII
// whitespace, NUL, or any byte outside ASCII, which includes NEL (0x85), always ignored, and bytes that
// character tables built for a locale may count as space.
func isPossibleSpace(r rune) bool {
	return r == ' ' || (r >= '\t' && r <= '\r') || r == 0 || r > 0x7f
}

// resolve turns the name in each edit into the number of its group.
func (s *regexGroupScan) resolve(pattern string) {
	for i, e := range s.edits {
		if e.name == "" {
			continue
		}

		if num, ok := s.names[e.name]; ok {
			s.edits[i].text = e.format(num)
		} else {
			s.edits[i].text = pattern[e.start:e.end]
		}
	}
}

// apply returns pattern with every edit applied.
func (s *regexGroupScan) apply(pattern string) string {
	var b strings.Builder
	b.Grow(len(pattern))

	last := 0
	for _, e := range s.edits {
		b.WriteString(pattern[last:e.start])
		b.WriteString(e.text)
		last = e.end
	}
	b.WriteString(pattern[last:])

	return b.String()
}

// scanEscape handles the escape sequence that starts with the backslash at i and returns the index just past
// it. Outside a character class \k<name>, \k'name', \g<name> and \g'name' refer to a group by name.
func (s *regexGroupScan) scanEscape(pattern string, i int, inClass bool) (int, error) {
	if i+1 >= len(pattern) {
		return len(pattern), nil
	}

	if !inClass && (pattern[i+1] == 'k' || pattern[i+1] == 'g') {
		return s.scanNamedEscape(pattern, i)
	}

	// Inside a character class \k and \g are not references; PCRE reads them as literal letters.
	return skipRegexEscape(pattern, i), nil
}

// scanNamedEscape handles \k or \g at i. A back reference by name, \k<name> or \k'name', becomes a back
// reference by number, (?:\gN). PCRE reads \gN as a back reference whatever N is, where it would read \10 as an
// octal escape unless ten groups come before it, and the group stops a following digit from extending N. A
// subroutine call by name, \g<name> or \g'name', becomes \g<N> or \g'N'. Other forms, such as \g1 or \g<-1>,
// do not use a name and are kept.
func (s *regexGroupScan) scanNamedEscape(pattern string, i int) (int, error) {
	kind := pattern[i+1]
	open := i + 2

	if open >= len(pattern) || (pattern[open] != '<' && pattern[open] != '\'') {
		return i + 2, nil
	}

	closing := byte('>')
	if pattern[open] == '\'' {
		closing = '\''
	}

	if kind == 'g' && open+1 < len(pattern) && !isGroupNameStart(pattern[open+1]) {
		return i + 2, nil
	}

	name, end, err := readGroupName(pattern, open+1, closing)
	if err != nil {
		return 0, err
	}

	edit := regexEdit{start: i, end: end, name: name}
	if kind == 'k' {
		edit.format = func(n int) string { return fmt.Sprintf(`(?:\g%d)`, n) }
	} else {
		edit.format = func(n int) string { return fmt.Sprintf(`\g%c%d%c`, pattern[open], n, closing) }
	}
	s.edits = append(s.edits, edit)

	return end, nil
}

// scanGroupOpening handles the '(' at i and returns the index from which the walk continues.
func (s *regexGroupScan) scanGroupOpening(pattern string, i int) (int, error) {
	rest := pattern[i+1:]

	switch {
	case !strings.HasPrefix(rest, "?"):
		// A '(' not followed by '?' opens a capturing group, unless it starts a verb such as (*CR).
		if !strings.HasPrefix(rest, "*") {
			s.captures++
		}
		s.openGroup()
		return i + 1, nil
	case strings.HasPrefix(rest, "?#"):
		// A comment runs to the next ')'; nothing inside it is special.
		if end := strings.IndexByte(rest, ')'); end >= 0 {
			return i + 1 + end + 1, nil
		}
		return len(pattern), nil
	case strings.HasPrefix(rest, "?P<"):
		s.openGroup()
		return s.scanNamedGroup(pattern, i, i+4, '>')
	case strings.HasPrefix(rest, "?<") && !strings.HasPrefix(rest, "?<=") && !strings.HasPrefix(rest, "?<!"):
		s.openGroup()
		return s.scanNamedGroup(pattern, i, i+3, '>')
	case strings.HasPrefix(rest, "?'"):
		s.openGroup()
		return s.scanNamedGroup(pattern, i, i+3, '\'')
	case strings.HasPrefix(rest, "?("):
		s.openGroup()
		return s.scanCondition(pattern, i)
	default:
		return s.scanOtherGroupOpening(pattern, i)
	}
}

// scanOtherGroupOpening handles a "(?" at i that does not open a comment, a named group or a conditional
// group: a reference to a group by name, a branch reset group, or an inline option setting.
func (s *regexGroupScan) scanOtherGroupOpening(pattern string, i int) (int, error) {
	rest := pattern[i+2:]

	switch {
	case strings.HasPrefix(rest, "P="):
		return s.scanNamedCall(pattern, i, i+4, func(n int) string { return fmt.Sprintf(`(?:\g%d)`, n) })
	case strings.HasPrefix(rest, "P>"):
		return s.scanNamedCall(pattern, i, i+4, func(n int) string { return fmt.Sprintf("(?%d)", n) })
	case strings.HasPrefix(rest, "&"):
		return s.scanNamedCall(pattern, i, i+3, func(n int) string { return fmt.Sprintf("(?%d)", n) })
	case strings.HasPrefix(rest, "|"):
		s.branchReset = true
		s.openGroup()
		return i + 3, nil
	}

	end, ok := optionSettingEnd(rest)
	if !ok {
		// Any other group, such as (?: or a lookaround.
		s.openGroup()
		return i + 2, nil
	}

	s.extended = s.extended || turnsOptionOn(rest, 'x')
	s.noAutoCapture = s.noAutoCapture || turnsOptionOn(rest, 'n')

	extendedOn := extendedAfter(rest[:end], s.extendedOn)
	if rest[end] == ':' {
		// (?x:...) is a group whose content uses the options; they end with the group.
		s.openGroup()
	}
	s.extendedOn = extendedOn

	return i + 2 + end + 1, nil
}

// openGroup records that a group opens at the current position.
func (s *regexGroupScan) openGroup() {
	s.scopes = append(s.scopes, s.extendedOn)
}

// closeGroup records that the innermost open group closes at the current position: an option setting inside
// the group, such as (?x), ends with it.
func (s *regexGroupScan) closeGroup() {
	if len(s.scopes) == 0 {
		// An unmatched ')'; regexp2 rejects the pattern.
		return
	}

	s.extendedOn = s.scopes[len(s.scopes)-1]
	s.scopes = s.scopes[:len(s.scopes)-1]
}

// scanNamedGroup handles a named group that opens at i and whose name starts at nameStart. The opening,
// such as (?<name>, becomes a plain '('.
func (s *regexGroupScan) scanNamedGroup(pattern string, i, nameStart int, closing byte) (int, error) {
	name, end, err := readGroupName(pattern, nameStart, closing)
	if err != nil {
		return 0, err
	}

	if _, exists := s.names[name]; exists {
		return 0, fmt.Errorf("%s, found: %s", duplicateGroupErrMsg, name)
	}

	s.namedAfterNoAutoCapture = s.namedAfterNoAutoCapture || s.noAutoCapture

	s.captures++
	s.names[name] = s.captures
	s.edits = append(s.edits, regexEdit{start: i, end: end, text: "("})

	return end, nil
}

// scanNamedCall handles a group that refers to another group by name, such as (?P=name), that opens at i and
// whose name starts at nameStart. The whole group, up to its ')', is replaced with what format returns.
func (s *regexGroupScan) scanNamedCall(pattern string, i, nameStart int, format func(int) string) (int, error) {
	name, end, err := readGroupName(pattern, nameStart, ')')
	if err != nil {
		return 0, err
	}

	s.edits = append(s.edits, regexEdit{start: i, end: end, name: name, format: format})

	return end, nil
}

// scanCondition handles a conditional group, (?(condition)yes|no), that opens at i. A condition that names a
// group, (?(<name>), (?('name') or (?(name), becomes (?(N). The rest of the conditional group is walked as
// usual.
func (s *regexGroupScan) scanCondition(pattern string, i int) (int, error) {
	condStart := i + 3
	rest := pattern[condStart:]

	switch {
	case strings.HasPrefix(rest, "?") || strings.HasPrefix(rest, "*"):
		// The condition is an assertion, such as (?(?=a)...; walk it as a group.
		return condStart - 1, nil
	case strings.HasPrefix(rest, "<"):
		return s.scanNamedCondition(pattern, i, condStart+1, '>')
	case strings.HasPrefix(rest, "'"):
		return s.scanNamedCondition(pattern, i, condStart+1, '\'')
	case strings.HasPrefix(rest, "R&"):
		// A test for recursion into a named group becomes a test for recursion into its number, (?(RN).
		name, end, err := readGroupName(pattern, condStart+2, ')')
		if err != nil {
			return 0, err
		}

		s.edits = append(s.edits, regexEdit{
			start:  i,
			end:    end,
			name:   name,
			format: func(n int) string { return fmt.Sprintf("(?(R%d)", n) },
		})

		return end, nil
	}

	end := strings.IndexByte(rest, ')')
	if end < 0 {
		return len(pattern), nil
	}

	name := rest[:end]
	condEnd := condStart + end + 1

	// PCRE reads a bare name as a reference to the group with that name if there is one, even a name such as
	// R, R1 or VERSION that otherwise has its own meaning; DEFINE is the exception and always starts a group
	// of definitions. Otherwise the condition, such as (?(R), is kept as written.
	if isGroupName(name) && name != "DEFINE" {
		s.edits = append(s.edits, regexEdit{
			start:  i,
			end:    condEnd,
			name:   name,
			format: func(n int) string { return fmt.Sprintf("(?(%d)", n) },
		})
	}

	return condEnd, nil
}

// scanNamedCondition handles (?(<name>) or (?('name') that opens at i and whose name starts at nameStart.
func (s *regexGroupScan) scanNamedCondition(pattern string, i, nameStart int, closing byte) (int, error) {
	name, end, err := readGroupName(pattern, nameStart, closing)
	if err != nil {
		return 0, err
	}

	if end >= len(pattern) || pattern[end] != ')' {
		return 0, errors.New(unsupportedRefErrMsg)
	}

	s.edits = append(s.edits, regexEdit{
		start:  i,
		end:    end + 1,
		name:   name,
		format: func(n int) string { return fmt.Sprintf("(?(%d)", n) },
	})

	return end + 1, nil
}

// readGroupName reads the group name that starts at start and ends with closing, and returns the name and
// the index just past closing. PCRE only accepts ASCII letters, digits and underscores in group names, and
// refuses names that start with a digit.
func readGroupName(pattern string, start int, closing byte) (string, int, error) {
	end := strings.IndexByte(pattern[start:], closing)
	if end < 0 {
		return "", 0, errors.New(unterminatedNameErrMsg)
	}

	name := pattern[start : start+end]

	if name != "" && isASCIIDigit(name[0]) {
		return "", 0, errors.New(digitGroupNameErrMsg)
	}

	if !isGroupName(name) {
		return "", 0, fmt.Errorf("%s, found: %q", groupNameErrMsg, name)
	}

	return name, start + end + 1, nil
}

func isGroupName(name string) bool {
	if name == "" || !isGroupNameStart(name[0]) {
		return false
	}

	for i := 1; i < len(name); i++ {
		if !isGroupNameStart(name[i]) && !isASCIIDigit(name[i]) {
			return false
		}
	}

	return true
}

func isGroupNameStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// turnsOptionOn reports whether rest, the text after "(?", is an inline option setting, such as "ix)" or
// "i-s:", that leaves option on. Letters before a '-' are turned on and letters after it are turned off. A
// '^' turns the options off and the letters after it on; a '+' turns the letters after it on. Text that is
// not an option setting, such as "=" of a lookahead, returns false.
func turnsOptionOn(rest string, option byte) bool {
	on, set := true, false

	for i := range len(rest) {
		switch c := rest[i]; {
		case c == ':' || c == ')':
			return set
		case c == '^':
			// PCRE2: (?^ unsets i, m, n, s and x before applying the letters after it.
			on, set = true, false
		case c == '+':
			on = true
		case c == '-':
			on = false
		case c == option:
			set = on
		case (c < 'a' || c > 'z') && (c < 'A' || c > 'Z'):
			return false
		}
	}

	return false
}

// optionSettingEnd reports whether rest, the text after "(?", is an inline option setting, such as "ix)" or
// "i-s:", and returns the index of the ':' or ')' that ends it.
func optionSettingEnd(rest string) (int, bool) {
	for i := range len(rest) {
		switch c := rest[i]; {
		case c == ':' || c == ')':
			return i, true
		case c == '^' || c == '+' || c == '-':
		case (c < 'a' || c > 'z') && (c < 'A' || c > 'Z'):
			return 0, false
		}
	}

	return 0, false
}

// extendedAfter returns whether extended mode is on after the option letters in setting, such as "i-x", are
// applied to a position where it is on if on is true. It reads the letters the way turnsOptionOn does.
func extendedAfter(setting string, on bool) bool {
	turnOn := true

	for i := range len(setting) {
		switch c := setting[i]; c {
		case '^':
			turnOn, on = true, false
		case '+':
			turnOn = true
		case '-':
			turnOn = false
		case 'x':
			on = turnOn
		}
	}

	return on
}

// skipRegexEscape returns the index just past the escape sequence that starts with the backslash at i. A
// \Q starts a quoted run that ends after the next \E, or at the end of the pattern, and \c takes the
// following character as its argument, even if that is a bracket or a parenthesis.
func skipRegexEscape(pattern string, i int) int {
	if i+1 >= len(pattern) {
		return len(pattern)
	}

	switch pattern[i+1] {
	case 'Q':
		if end := strings.Index(pattern[i+2:], `\E`); end >= 0 {
			return i + 2 + end + 2
		}
		return len(pattern)
	case 'c':
		return min(i+3, len(pattern))
	default:
		return i + 2
	}
}

// skipClassStart returns the index of the first character of a character class whose content starts at
// i, past a leading '^' and any \E or \Q\E, which PCRE skips there. If that character is ']', it is a
// literal rather than the end of the class, so the returned index is past it.
func skipClassStart(pattern string, i int) int {
	negated := false

	for i < len(pattern) {
		switch {
		case strings.HasPrefix(pattern[i:], `\E`):
			i += 2
		case strings.HasPrefix(pattern[i:], `\Q\E`):
			i += 4
		case pattern[i] == '^' && !negated:
			negated = true
			i++
		default:
			if pattern[i] == ']' {
				i++
			}
			return i
		}
	}

	return i
}

// posixClassEnd reports whether the '[' at i, inside a character class, opens a POSIX class such as
// [:alpha:], [.a.] or [=a=], and returns the index just past it. It follows check_posix_syntax in PCRE.
func posixClassEnd(pattern string, i int) (int, bool) {
	if i+1 >= len(pattern) || !strings.ContainsRune(":.=", rune(pattern[i+1])) {
		return 0, false
	}
	terminator := pattern[i+1]

	for j := i + 2; j+1 < len(pattern); j++ {
		switch {
		case pattern[j] == '\\' && (pattern[j+1] == ']' || pattern[j+1] == '\\'):
			j++
		case (pattern[j] == '[' && pattern[j+1] == terminator) || pattern[j] == ']':
			return 0, false
		case pattern[j] == terminator && pattern[j+1] == ']':
			return j + 2, true
		}
	}

	return 0, false
}

// nginxUnescapedChars are the characters after which NGINX reads a backslash as an escape when it reads a token
// from its configuration file; see unescapeNginxConfigToken.
const nginxUnescapedChars = "\"'\\trn"

// escapeNginxConfigToken returns a token that NGINX reads as pattern; it is the inverse of
// unescapeNginxConfigToken. Tabs, carriage returns and newlines are written as \t, \r and \n, and a backslash
// is doubled where NGINX would otherwise read it together with what follows it in the token: one of
// nginxUnescapedChars, a tab, carriage return or newline, whose escape also starts with a backslash, or the
// space that ends the token. Any other backslash is kept as it is, so a pattern that needs no escaping is
// written unchanged.
func escapeNginxConfigToken(pattern string) string {
	var b strings.Builder
	b.Grow(len(pattern))

	for i := range len(pattern) {
		switch c := pattern[i]; c {
		case '\\':
			if i+1 == len(pattern) || strings.IndexByte(nginxUnescapedChars+"\t\r\n", pattern[i+1]) >= 0 {
				b.WriteString(`\\`)
			} else {
				b.WriteByte(c)
			}
		case '\t':
			b.WriteString(`\t`)
		case '\r':
			b.WriteString(`\r`)
		case '\n':
			b.WriteString(`\n`)
		default:
			b.WriteByte(c)
		}
	}

	return b.String()
}
