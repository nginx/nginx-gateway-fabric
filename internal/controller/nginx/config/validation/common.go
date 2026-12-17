package validation

import (
	"errors"
	"fmt"
	"regexp"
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
	pathRegexp   = regexp2.MustCompile("^"+pathFmt+"$", regexp2.None)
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

	if strings.Contains(path, `\`) {
		return errors.New(`cannot contain \`)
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
//  3. Compiles as a regexp2 regular expression with RE2 option to support named capturing group.
//     No extra bans on backrefs, lookarounds, '$'.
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

	if _, err := regexp2.Compile(path, regexp2.RE2); err != nil {
		return fmt.Errorf("invalid regex for path %q: %w", path, err)
	}

	return nil
}

const (
	// cookieNameFmt is the CRD cookie-name token pattern minus '#' (NGINX comment) and '$' (NGINX variable).
	cookieNameFmt    = `[A-Za-z0-9!%&'*+\-.^_` + "`" + `|~]+`
	cookieNameErrMsg = "must contain only RFC 6265 token characters and must not contain '#' or '$'"
)

var (
	cookieNameRegexp   = regexp.MustCompile("^" + cookieNameFmt + "$")
	cookieNameExamples = []string{"session-id", "SESSIONID", "my.cookie"}
)

func validateCookieName(name string) error {
	if !cookieNameRegexp.MatchString(name) {
		return errors.New(k8svalidation.RegexError(cookieNameErrMsg, cookieNameFmt, cookieNameExamples...))
	}
	return nil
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
