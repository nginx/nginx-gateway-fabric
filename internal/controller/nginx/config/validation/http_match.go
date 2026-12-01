package validation

import (
	"errors"
	"fmt"
	"strings"

	"github.com/dlclark/regexp2/v2"
	k8svalidation "k8s.io/apimachinery/pkg/util/validation"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/matchkeys"
)

// HTTPMatchValidator validates values used for matching a request.
type HTTPMatchValidator struct{}

func (HTTPMatchValidator) ValidateHeaderNameInMatch(name string) error {
	if err := k8svalidation.IsHTTPHeaderName(name); err != nil {
		return errors.New(err[0])
	}

	return validateCommonMatchPart(name)
}

// ValidateHeaderValueInMatch validates the value of an Exact header match.
func (HTTPMatchValidator) ValidateHeaderValueInMatch(value string) error {
	if err := validateCommonMatchPart(value); err != nil {
		return err
	}

	return validateMapKeyLength(matchkeys.HeaderExactMapKey(value))
}

func (HTTPMatchValidator) ValidateQueryParamNameInMatch(name string) error {
	if err := validateCommonMatchPart(name); err != nil {
		return err
	}

	return validateMapKeyLength(matchkeys.QueryNameMapKey(name))
}

// ValidateQueryParamValueInMatch validates the value of an Exact query parameter match.
func (HTTPMatchValidator) ValidateQueryParamValueInMatch(value string) error {
	if err := validateCommonMatchPart(value); err != nil {
		return err
	}

	return validateMapKeyLength(matchkeys.QueryExactValueMapKey(value))
}

// validateMapKeyLength validates that an encoded map key fits in a single NGINX config token.
func validateMapKeyLength(key string) error {
	if len(key) > matchkeys.MaxMapKeyLength {
		return fmt.Errorf(
			"value is too long once encoded for NGINX (%d bytes, max %d)",
			len(key),
			matchkeys.MaxMapKeyLength,
		)
	}

	return nil
}

// validateCommonMatchPart validates a string value used in map-based matching.
func validateCommonMatchPart(value string) error {
	if value == "" {
		return errors.New("cannot be empty")
	}

	trimmed := strings.TrimSpace(value)
	if len(trimmed) == 0 {
		return errors.New("cannot be empty after trimming whitespace")
	}

	// The value is rendered into the NGINX config, so control characters are rejected; HTAB is made safe at render time.
	if i := strings.IndexFunc(value, isDisallowedControlChar); i != -1 {
		return fmt.Errorf("cannot contain the control character %q at index %d", value[i], i)
	}

	return nil
}

// isDisallowedControlChar reports whether r is a control character other than HTAB.
func isDisallowedControlChar(r rune) bool {
	return r == 0x7f || (r < 0x20 && r != '\t')
}

// NGINX does not support CONNECT, TRACE methods (it will return 405 Not Allowed to clients).
var supportedMethods = map[string]struct{}{
	"GET":     {},
	"HEAD":    {},
	"POST":    {},
	"PUT":     {},
	"DELETE":  {},
	"OPTIONS": {},
	"PATCH":   {},
}

func (HTTPMatchValidator) ValidateMethodInMatch(method string) (valid bool, supportedValues []string) {
	return validateInSupportedValues(method, supportedMethods)
}

// ValidateHeaderRegexInMatch validates the value of a RegularExpression header match.
func (HTTPMatchValidator) ValidateHeaderRegexInMatch(value string) error {
	if err := validateRegexMatchPart(value); err != nil {
		return err
	}

	return validateMapKeyLength(matchkeys.HeaderRegexMapKey(value))
}

// ValidateQueryParamRegexInMatch validates the value of a RegularExpression query parameter match.
func (HTTPMatchValidator) ValidateQueryParamRegexInMatch(value string) error {
	if err := validateRegexMatchPart(value); err != nil {
		return err
	}

	return validateMapKeyLength(matchkeys.QueryRegexValueMapKey(value))
}

// validateRegexMatchPart validates a regular expression used as an NGINX map key, which is emitted as "~" + value.
func validateRegexMatchPart(value string) error {
	if err := validateCommonMatchPart(value); err != nil {
		return err
	}

	for i := range len(value) {
		if value[i] < 0x20 || value[i] == 0x7f {
			return errors.New("cannot contain control characters")
		}
	}

	if strings.HasPrefix(value, "*") {
		return errors.New("cannot start with '*'")
	}

	if _, err := regexp2.Compile(value, regexp2.RE2); err != nil {
		return fmt.Errorf("invalid regular expression: %w", err)
	}

	// The key is quoted, so PCRE receives the value unchanged.
	if err := rejectUnsupportedRegexConstructs(value); err != nil {
		return fmt.Errorf("invalid regular expression: %w", err)
	}

	return nil
}
