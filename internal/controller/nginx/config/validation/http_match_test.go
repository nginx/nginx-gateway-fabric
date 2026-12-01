package validation

import (
	"strings"
	"testing"

	. "github.com/onsi/gomega"
)

func TestValidateHeaderNameInMatch(t *testing.T) {
	t.Parallel()
	validator := HTTPMatchValidator{}

	testValidValuesForSimpleValidator(
		t,
		validator.ValidateHeaderNameInMatch,
		"header",
		"version",
		"version-2",
	)
	testInvalidValuesForSimpleValidator(
		t,
		validator.ValidateHeaderNameInMatch,
		":",
		"",
		"version%!",
		"version_2",
		"hello$world",
		"   ",
	)
}

func TestValidateHeaderValueInMatch(t *testing.T) {
	t.Parallel()
	validator := HTTPMatchValidator{}

	testValidValuesForSimpleValidator(
		t,
		validator.ValidateHeaderValueInMatch,
		"value",
		"version%!",
		"version-2",
		"https://example.com",
		`^https://zoom\.us(/|$)`,
		"hello$world",
		"has\ta tab",
	)
	testInvalidValuesForSimpleValidator(
		t,
		validator.ValidateHeaderValueInMatch,
		"",
		"   ",
		"has\na newline",
		"has\ra carriage return",
		"has\x00a NUL",
		"has\x7fa DEL",
	)
}

func TestValidateQueryParamNameInMatch(t *testing.T) {
	t.Parallel()
	validator := HTTPMatchValidator{}

	testValidValuesForSimpleValidator(
		t,
		validator.ValidateQueryParamNameInMatch,
		"param",
	)
	testInvalidValuesForSimpleValidator(
		t,
		validator.ValidateQueryParamNameInMatch,
		"",
	)
}

func TestValidateQueryParamValueInMatch(t *testing.T) {
	t.Parallel()
	validator := HTTPMatchValidator{}

	testValidValuesForSimpleValidator(
		t,
		validator.ValidateQueryParamValueInMatch,
		"value",
	)
	testInvalidValuesForSimpleValidator(
		t,
		validator.ValidateQueryParamValueInMatch,
		"",
		"has\na newline",
		"has\x00a NUL",
	)
}

func TestValidateMethodInMatch(t *testing.T) {
	t.Parallel()
	validator := HTTPMatchValidator{}

	testValidValuesForSupportedValuesValidator(
		t,
		validator.ValidateMethodInMatch,
		"GET",
		"HEAD",
		"POST",
		"PUT",
		"DELETE",
		"OPTIONS",
		"PATCH",
	)
	testInvalidValuesForSupportedValuesValidator(
		t,
		validator.ValidateMethodInMatch,
		supportedMethods,
		"GOT",
		"TRACE",
	)
}

func TestValidateCommonMatchPart(t *testing.T) {
	t.Parallel()
	testValidValuesForSimpleValidator(
		t,
		validateCommonMatchPart,
		"test",
		"$",
		"hello$world",
	)
	testInvalidValuesForSimpleValidator(
		t,
		validateCommonMatchPart,
		"",
		" ",
	)
}

func TestValidateHeaderRegexInMatch(t *testing.T) {
	t.Parallel()
	validator := HTTPMatchValidator{}

	testValidValuesForSimpleValidator(
		t,
		validator.ValidateHeaderRegexInMatch,
		"header-[a-z]{1}",
		"^v[0-9]+$",
		"(?<=a)b",
	)
	testInvalidValuesForSimpleValidator(
		t,
		validator.ValidateHeaderRegexInMatch,
		"",
		"  ",
		"a((",
		"a\x00b",
		"a\x7fb",
		"a\tb",
		"[z-a]",
		"*abc",
		"(?<uri>.*)",
	)
}

func TestValidateQueryParamRegexInMatch(t *testing.T) {
	t.Parallel()
	validator := HTTPMatchValidator{}

	testValidValuesForSimpleValidator(t, validator.ValidateQueryParamRegexInMatch, "header-[a-z]{1}", "(?<=a)b")
	testInvalidValuesForSimpleValidator(t, validator.ValidateQueryParamRegexInMatch, "a((", "(?<uri>.*)")
}

func TestValidateMatchEncodedKeyLength(t *testing.T) {
	t.Parallel()
	validator := HTTPMatchValidator{}

	// Header Exact: 25 bytes of pattern and quotes, plus 1 byte per letter or digit and 5 bytes (\\xHH) per other byte.
	testValidValuesForSimpleValidator(
		t,
		validator.ValidateHeaderValueInMatch,
		strings.Repeat("a", 3975),
		strings.Repeat("-", 795),
	)
	testInvalidValuesForSimpleValidator(
		t,
		validator.ValidateHeaderValueInMatch,
		strings.Repeat("a", 3976),
		strings.Repeat("-", 796),
	)

	// Header RegularExpression: "~ plus the value plus ".
	testValidValuesForSimpleValidator(t, validator.ValidateHeaderRegexInMatch, strings.Repeat("a", 3997))
	testInvalidValuesForSimpleValidator(t, validator.ValidateHeaderRegexInMatch, strings.Repeat("a", 3998))

	// Query name: 39 bytes of pattern and quotes, plus 16 bytes per '-' ((?:\\x2d|%2[dD])).
	testValidValuesForSimpleValidator(t, validator.ValidateQueryParamNameInMatch, strings.Repeat("-", 247))
	testInvalidValuesForSimpleValidator(t, validator.ValidateQueryParamNameInMatch, strings.Repeat("-", 248))

	// Query Exact value: 5 bytes of anchors and quotes, plus 9 bytes per digit ((?:1|%31)).
	testValidValuesForSimpleValidator(t, validator.ValidateQueryParamValueInMatch, strings.Repeat("1", 443))
	testInvalidValuesForSimpleValidator(t, validator.ValidateQueryParamValueInMatch, strings.Repeat("1", 444))

	// Query RegularExpression value: "~ plus the value plus ", with each backslash doubled.
	testValidValuesForSimpleValidator(t, validator.ValidateQueryParamRegexInMatch, strings.Repeat(`\d`, 1332)+"a")
	testInvalidValuesForSimpleValidator(t, validator.ValidateQueryParamRegexInMatch, strings.Repeat(`\d`, 1332)+"ab")
}

func TestValidateMatchEncodedKeyLengthError(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	err := HTTPMatchValidator{}.ValidateQueryParamValueInMatch(strings.Repeat("1", 444))
	g.Expect(err).To(MatchError("value is too long once encoded for NGINX (4001 bytes, max 4000)"))
}
