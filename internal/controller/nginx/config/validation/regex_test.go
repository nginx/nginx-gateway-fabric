package validation

import (
	"testing"
)

func TestRejectUnsupportedRegexConstructs(t *testing.T) {
	t.Parallel()

	testValidValuesForSimpleValidator(
		t,
		rejectUnsupportedRegexConstructs,
		`a`,
		`(?<=a)b`,
		`(?<!a)b`,
		`(?=a)b`,
		`(?!a)b`,
		`(?:a)`,
		`(a)`,
		`\(?<x>`,
		`[(?<x>]`,
		`[](?<x>]`,
		`[^](?<x>]`,
		`[\](?<x>]`,
		`[[:alpha:](?<x>]`,
		`\Q(?<x>\E`,
		`\Q(?<x>`,
		`(?#(?<x>)`,
		`\k<x>`,
		`(?<=a{2,5})b`,
		`(?<=(?=a+)b)c`,
		`(?<=a)b{1,}`,
		`(?<=a{3})b`,
		`(?<=\p{L})b`,
	)
	testInvalidValuesForSimpleValidator(
		t,
		rejectUnsupportedRegexConstructs,
		`(?<x>a)`,
		`(?P<x>a)`,
		`(?'x'a)`,
		`(?<uri>.*)`,
		`(?P<host>.*)`,
		`(?<ngf_true>.*)`,
		`a(?<_x>b)`,
		`\\(?<x>a)`,
		`[a](?<x>a)`,
		`[[:alpha:][](?<x>a)]`,
		`\c[(?<x>a)`,
		`\Q[\E(?<x>a)`,
		`(?#[)(?<x>a)`,
		`((?<x>a))`,
		`(?<=a+)b`,
		`(?<=a*)b`,
		`(?<=a{1,})b`,
		`(?<=a{1, })b`,
		`(?<=a|b+)c`,
		`(?<!a+)b`,
		`(?<=(a+))b`,
		`(?<=\\+)b`,
		`(?<=a{1,}+)b`,
	)
}
