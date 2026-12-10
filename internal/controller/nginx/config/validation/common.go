package validation

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dlclark/regexp2/v2"
	k8svalidation "k8s.io/apimachinery/pkg/util/validation"
)

const (
	pathFmt    = `/[^\s{};]*`
	pathErrMsg = "must start with / and must not include any whitespace character, `{`, `}` or `;`"
)

var (
	// \z rather than $: in regexp2, as in Perl, $ also matches before a newline at the end, which would let a
	// path end with a newline.
	pathRegexp   = regexp2.MustCompile(`^`+pathFmt+`\z`, regexp2.None)
	pathExamples = []string{"/", "/path", "/path/subpath-123"}
)

const (
	singleQuotedStringFmt    = `[^']*`
	singleQuotedStringErrMsg = `must not contain single quotes (')`
	lineBreakErrMsg          = "must not contain line breaks"
)

var singleQuotedStringFmtRegexp = regexp.MustCompile("^" + singleQuotedStringFmt + "$")

// validateSingleQuotedString validates a string that will be placed inside single quotes
// in the NGINX config. Single quotes cannot be escaped in NGINX single-quoted strings,
// so they must not be present.
// If the value is invalid, the function returns an error that includes the specified examples of valid values.
func validateSingleQuotedString(value string, examples []string) error {
	if err := validateNoLineBreaks(value); err != nil {
		return err
	}

	if !singleQuotedStringFmtRegexp.MatchString(value) {
		msg := k8svalidation.RegexError(singleQuotedStringErrMsg, singleQuotedStringFmt, examples...)
		return errors.New(msg)
	}
	return nil
}

func validateNoLineBreaks(value string) error {
	if strings.ContainsAny(value, "\r\n") {
		return errors.New(lineBreakErrMsg)
	}

	return nil
}

const (
	escapedStringsFmt    = `([^"\\]|\\.)*`
	escapedStringsErrMsg = `must have all '"' (double quotes) escaped and must not end with an unescaped '\' ` +
		`(backslash)`
)

var escapedStringsFmtRegexp = regexp.MustCompile("^" + escapedStringsFmt + "$")

// validateEscapedString is used to validate a string that is surrounded by " in the NGINX config for a directive
// that doesn't support any regex rules or variables (it doesn't try to expand the variable name behind $).
// For example, server_name "hello $not_a_var world"
// If the value is invalid, the function returns an error that includes the specified examples of valid values.
func validateEscapedString(value string, examples []string) error {
	if err := validateNoLineBreaks(value); err != nil {
		return err
	}

	if !escapedStringsFmtRegexp.MatchString(value) {
		msg := k8svalidation.RegexError(escapedStringsErrMsg, escapedStringsFmt, examples...)
		return errors.New(msg)
	}
	return nil
}

const (
	escapedStringsNoVarExpansionFmt           = `([^"$\\]|\\[^$])*`
	escapedStringsNoVarExpansionErrMsg string = `a valid value must have all '"' escaped and must not contain any ` +
		`'$' or end with an unescaped '\'`
)

var escapedStringsNoVarExpansionFmtRegexp = regexp.MustCompile("^" + escapedStringsNoVarExpansionFmt + "$")

// validateEscapedStringNoVarExpansion is the same as validateEscapedString except it doesn't allow $ to
// prevent variable expansion.
// If the value is invalid, the function returns an error that includes the specified examples of valid values.
func validateEscapedStringNoVarExpansion(value string, examples []string) error {
	if err := validateNoLineBreaks(value); err != nil {
		return err
	}

	if !escapedStringsNoVarExpansionFmtRegexp.MatchString(value) {
		msg := k8svalidation.RegexError(
			escapedStringsNoVarExpansionErrMsg,
			escapedStringsNoVarExpansionFmt,
			examples...,
		)
		return errors.New(msg)
	}
	return nil
}

// validateEscapedStringWithNginxVars validates that value is either a valid escaped string
// (no '$') or a valid NGINX variable reference (e.g. $remote_addr or ${remote_addr}).
func validateEscapedStringWithNginxVars(value string, examples []string) error {
	if err := validateEscapedStringNoVarExpansion(value, examples); err != nil {
		if varErr := (GenericValidator{}).ValidateNginxVariableName(value); varErr != nil {
			if strings.HasPrefix(value, "$") {
				return varErr
			}
			return err
		}
	}
	return nil
}

const (
	invalidHeadersErrMsg string = "unsupported header name configured, unsupported names are: "
	maxHeaderLength      int    = 256
)

var invalidHeaders = map[string]struct{}{
	"host":       {},
	"connection": {},
	"upgrade":    {},
}

func validateHeaderName(name string) error {
	if len(name) > maxHeaderLength {
		return errors.New(k8svalidation.MaxLenError(maxHeaderLength))
	}
	if msg := k8svalidation.IsHTTPHeaderName(name); msg != nil {
		return errors.New(msg[0])
	}
	if valid, invalidHeadersAsStrings := validateNoUnsupportedValues(strings.ToLower(name), invalidHeaders); !valid {
		return errors.New(invalidHeadersErrMsg + strings.Join(invalidHeadersAsStrings, ", "))
	}
	return nil
}

func validatePath(path string) error {
	if path == "" {
		return nil
	}

	if valid, err := pathRegexp.MatchString(path); err != nil {
		return fmt.Errorf("failed to validate path %q: %w", path, err)
	} else if !valid {
		msg := k8svalidation.RegexError(pathErrMsg, pathFmt, pathExamples...)
		return errors.New(msg)
	}

	if strings.Contains(path, "$") {
		return errors.New("cannot contain $")
	}

	return nil
}

// validatePathInMatch a path used in the location directive.
func validatePathInMatch(path string) error {
	if path == "" {
		return errors.New("cannot be empty")
	}
	if valid, err := pathRegexp.MatchString(path); err != nil {
		return fmt.Errorf("failed to validate path in match %q: %w", path, err)
	} else if !valid {
		msg := k8svalidation.RegexError(pathErrMsg, pathFmt, pathExamples...)
		return errors.New(msg)
	}

	return nil
}

// validatePathInRegexMatch validates a path used in a regex location directive.
//
// It uses Perl5 compatible regexp2 package along with RE2 compatibility.
//
// Checks:
//  1. Non-empty.
//  2. Satisfies NGINX location path shape.
//  3. Compiles as a regexp2 regular expression with RE2 option.
//  4. Can be written into the NGINX configuration without named capturing groups; see
//     NginxRegexLocationPattern.
//  5. What is written defines no named capturing groups and as many capturing groups as the path does.
//
// Checks 3 to 5 run on the path as PCRE receives it, after NGINX has unescaped it; see
// unescapeNginxConfigToken. Check 5 compiles the rewritten pattern with a second parser, regexp2, so a
// mistake in the walk NginxRegexLocationPattern makes is caught here instead of reaching NGINX.
//
// There are no extra bans on backrefs, lookarounds or '$'.
func validatePathInRegexMatch(path string) error {
	if path == "" {
		return errors.New("cannot be empty")
	}

	if valid, err := pathRegexp.MatchString(path); err != nil {
		return fmt.Errorf("failed to validate path %q: %w", path, err)
	} else if !valid {
		msg := k8svalidation.RegexError(pathErrMsg, pathFmt, pathExamples...)
		return errors.New(msg)
	}

	pattern := unescapeNginxConfigToken(path)

	re, err := CompileUserRegex(pattern)
	if err != nil {
		return fmt.Errorf("invalid regex for path %q: %w", path, err)
	}

	nginxPattern, err := NginxRegexLocationPattern(path)
	if err != nil {
		return err
	}

	return validateRewrittenPattern(re, unescapeNginxConfigToken(nginxPattern))
}

// CompileUserRegex compiles a regular expression that comes from a user, with regexp2 and its RE2 option.
//
// regexp2 panics on some malformed patterns instead of returning an error, for example /((?(?P=0))(?<7>)). The
// panic is returned as an error, so that a Route with such a pattern is reported as invalid rather than
// crashing the controller.
func CompileUserRegex(pattern string) (re *regexp2.Regexp, err error) {
	defer func() {
		if r := recover(); r != nil {
			re, err = nil, fmt.Errorf("error parsing regexp: %v", r)
		}
	}()

	return regexp2.Compile(pattern, regexp2.RE2)
}

// CompileNginxRegexLocation compiles, with CompileUserRegex, a regex that matches the same requests as the
// location NGINX creates for a RegularExpression path: "^" followed by the path as NGINX reads it from the
// configuration file. It is the pattern validatePathInRegexMatch checks. NGINX compiles the path with its group
// names removed (see NginxRegexLocationPattern), which does not change what it matches, but regexp2 cannot
// compile the numbered back references that the removal can write, such as \g1.
func CompileNginxRegexLocation(path string) (*regexp2.Regexp, error) {
	return CompileUserRegex("^" + unescapeNginxConfigToken(path))
}

// validateRewrittenPattern checks the pattern NGINX compiles for a path, after NginxRegexLocationPattern
// has removed its group names: it must define no named capturing groups, which NGINX would register as
// variables, and must have as many capturing groups as the original, so that it matches the same requests.
func validateRewrittenPattern(original *regexp2.Regexp, rewritten string) error {
	re, err := CompileUserRegex(rewritten)
	if err != nil {
		return fmt.Errorf("cannot remove the capturing group names: %w", err)
	}

	for _, name := range re.GetGroupNames() {
		if !isCaptureGroupNumber(name) {
			return fmt.Errorf("cannot remove the capturing group name %q", name)
		}
	}

	if len(re.GetGroupNumbers()) != len(original.GetGroupNumbers()) {
		return errors.New("cannot remove the capturing group names without renumbering the groups")
	}

	return nil
}

// unescapeNginxConfigToken returns the value NGINX produces when it reads token from its configuration
// file, which is the string a location regex is compiled from. It mirrors ngx_conf_read_token: \", \'
// and \\ become the escaped character, \t, \r and \n become the control character, and any other
// backslash is kept.
func unescapeNginxConfigToken(token string) string {
	if !strings.Contains(token, `\`) {
		return token
	}

	var b strings.Builder
	b.Grow(len(token))

	for i := 0; i < len(token); i++ {
		if token[i] != '\\' || i+1 == len(token) {
			b.WriteByte(token[i])
			continue
		}

		switch token[i+1] {
		case '"', '\'', '\\':
			b.WriteByte(token[i+1])
		case 't':
			b.WriteByte('\t')
		case 'r':
			b.WriteByte('\r')
		case 'n':
			b.WriteByte('\n')
		default:
			b.WriteByte(token[i])
			continue
		}
		i++
	}

	return b.String()
}

func isASCIIDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

// isCaptureGroupNumber returns true for the group names regexp2 reports for the whole match and for
// capturing groups that were not given a name. Those are numbered references only and do not create
// NGINX variables. regexp2 also reports a group explicitly named with digits, such as (?<1>x), this
// way; NginxRegexLocationPattern rejects those.
func isCaptureGroupNumber(name string) bool {
	if name == "" {
		return true
	}

	_, err := strconv.Atoi(name)
	return err == nil
}

type HTTPDurationValidator struct{}

func (d HTTPDurationValidator) ValidateDuration(duration string) (string, error) {
	return d.validateDurationCanBeConvertedToNginxFormat(duration)
}

// validateDurationCanBeConvertedToNginxFormat parses a Gateway API duration and returns a single-unit,
// NGINX-friendly duration that matches `^[0-9]{1,4}(ms|s|m|h)?$`
// The conversion rules are:
//   - duration must be > 0
//   - ceil to the next millisecond
//   - choose the smallest unit (ms→s→m→h) whose ceil value fits in 1–4 digits
//   - always include a unit suffix
func (d HTTPDurationValidator) validateDurationCanBeConvertedToNginxFormat(in string) (string, error) {
	// if the input already matches the NGINX format, return it as is
	if durationStringFmtRegexp.MatchString(in) {
		return in, nil
	}

	td, err := time.ParseDuration(in)
	if err != nil {
		return "", fmt.Errorf("invalid duration: %w", err)
	}
	if td <= 0 {
		return "", errors.New("duration must be > 0")
	}

	ns := td.Nanoseconds()
	ceilDivision := func(a, b int64) int64 {
		return (a + b - 1) / b
	}

	totalMS := ceilDivision(ns, int64(time.Millisecond))

	type unit struct {
		suffix string
		step   int64
	}

	units := []unit{
		{"ms", 1},
		{"s", 1000},
		{"m", 60 * 1000},
		{"h", 60 * 60 * 1000},
	}

	const maxValue = 9999
	var out string
	for _, u := range units {
		v := ceilDivision(totalMS, u.step)
		if v >= 1 && v <= maxValue {
			out = fmt.Sprintf("%d%s", v, u.suffix)
			break
		}
	}
	if out == "" {
		return "", fmt.Errorf("duration is too large for NGINX format (exceeds %dh)", maxValue)
	}

	if !durationStringFmtRegexp.MatchString(out) {
		return "", fmt.Errorf("computed duration %q does not match NGINX format", out)
	}
	return out, nil
}
