package config

import (
	"testing"

	. "github.com/onsi/gomega"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/shared"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/dataplane"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
)

func TestBuildMatchPredicateMaps(t *testing.T) {
	t.Parallel()

	const (
		encTEST = `(?:T|%54)(?:E|%45)(?:S|%53)(?:T|%54)`
		encV2   = `(?:v|%76)(?:2|%32)`
	)

	emptyEntry := shared.MapParameter{Value: `""`, Result: `""`}

	tests := []struct {
		name     string
		serverID string
		match    dataplane.Match
		expected []shared.Map
		guarded  regexGuard
	}{
		{
			name:     "method only",
			serverID: "0",
			match:    dataplane.Match{Method: helpers.GetPointer("GET")},
			expected: []shared.Map{
				{
					Source:     "$request_method",
					Variable:   "$ngf_match_0_1_2_method",
					Parameters: []shared.MapParameter{{Value: `"~^GET$"`, Result: "1"}},
				},
				{
					Source:     `"$ngf_match_0_1_2_method"`,
					Variable:   "$ngf_match_0_1_2",
					Parameters: []shared.MapParameter{{Value: `"1"`, Result: "1"}},
				},
			},
		},
		{
			name:     "header exact doubles backslashes",
			serverID: "0",
			match: dataplane.Match{
				Headers: []dataplane.HTTPHeaderMatch{{Name: "Version", Value: "v2", Type: dataplane.MatchTypeExact}},
			},
			expected: []shared.Map{
				{
					Source:   "$http_version",
					Variable: "$ngf_match_0_1_2_h0",
					Parameters: []shared.MapParameter{
						emptyEntry,
						{Value: `"~(?:^|,)\\s*v2\\s*(?:,|$)"`, Result: "1"},
					},
				},
				{
					Source:     `"$ngf_match_0_1_2_h0"`,
					Variable:   "$ngf_match_0_1_2",
					Parameters: []shared.MapParameter{{Value: `"1"`, Result: "1"}},
				},
			},
		},
		{
			name:     "header name with hyphens",
			serverID: "0",
			match: dataplane.Match{
				Headers: []dataplane.HTTPHeaderMatch{{Name: "X-Api-Key", Value: "a.b", Type: dataplane.MatchTypeExact}},
			},
			expected: []shared.Map{
				{
					Source:   "$http_x_api_key",
					Variable: "$ngf_match_0_1_2_h0",
					Parameters: []shared.MapParameter{
						emptyEntry,
						{Value: `"~(?:^|,)\\s*a\\x2eb\\s*(?:,|$)"`, Result: "1"},
					},
				},
				{
					Source:     `"$ngf_match_0_1_2_h0"`,
					Variable:   "$ngf_match_0_1_2",
					Parameters: []shared.MapParameter{{Value: `"1"`, Result: "1"}},
				},
			},
		},
		{
			name:     "header regular expression",
			serverID: "0",
			match: dataplane.Match{
				Headers: []dataplane.HTTPHeaderMatch{
					{Name: "Version", Value: "header-[a-z]{1}", Type: dataplane.MatchTypeRegularExpression},
				},
			},
			expected: []shared.Map{
				{
					Source:   "$http_version",
					Variable: "$ngf_match_0_1_2_h0",
					Parameters: []shared.MapParameter{
						emptyEntry,
						{Value: `"~header-[a-z]{1}"`, Result: "1"},
					},
				},
				{
					Source:     `"$ngf_match_0_1_2_h0"`,
					Variable:   "$ngf_match_0_1_2",
					Parameters: []shared.MapParameter{{Value: `"1"`, Result: "1"}},
				},
			},
		},
		{
			name:     "duplicate header names, first wins",
			serverID: "0",
			match: dataplane.Match{
				Headers: []dataplane.HTTPHeaderMatch{
					{Name: "Foo", Value: "a", Type: dataplane.MatchTypeExact},
					{Name: "foo", Value: "b", Type: dataplane.MatchTypeExact},
				},
			},
			expected: []shared.Map{
				{
					Source:   "$http_foo",
					Variable: "$ngf_match_0_1_2_h0",
					Parameters: []shared.MapParameter{
						emptyEntry,
						{Value: `"~(?:^|,)\\s*a\\s*(?:,|$)"`, Result: "1"},
					},
				},
				{
					Source:     `"$ngf_match_0_1_2_h0"`,
					Variable:   "$ngf_match_0_1_2",
					Parameters: []shared.MapParameter{{Value: `"1"`, Result: "1"}},
				},
			},
		},
		{
			name:     "query exact",
			serverID: "0",
			match: dataplane.Match{
				QueryParams: []dataplane.HTTPQueryParamMatch{
					{Name: "TEST", Value: "v2", Type: dataplane.MatchTypeExact},
				},
			},
			expected: []shared.Map{
				{
					Source:   "$args",
					Variable: "$ngf_match_0_1_2_qv0",
					Parameters: []shared.MapParameter{
						{Value: `"~(?:^|&)` + encTEST + `(?:=(?<ngf_qv>[^&]*))?(?:&|$)"`, Result: "$ngf_qv"},
					},
				},
				{
					Source:     "$ngf_match_0_1_2_qv0",
					Variable:   "$ngf_match_0_1_2_q0",
					Parameters: []shared.MapParameter{{Value: `"~^` + encV2 + `$"`, Result: "1"}},
				},
				{
					Source:     `"$ngf_match_0_1_2_q0"`,
					Variable:   "$ngf_match_0_1_2",
					Parameters: []shared.MapParameter{{Value: `"1"`, Result: "1"}},
				},
			},
		},
		{
			name:     "query regular expression",
			serverID: "0",
			match: dataplane.Match{
				QueryParams: []dataplane.HTTPQueryParamMatch{
					{Name: "TEST", Value: "query-[a-z]{1}", Type: dataplane.MatchTypeRegularExpression},
				},
			},
			expected: []shared.Map{
				{
					Source:   "$args",
					Variable: "$ngf_match_0_1_2_qv0",
					Parameters: []shared.MapParameter{
						{Value: `"~(?:^|&)` + encTEST + `(?:=(?<ngf_qv>[^&]*))?(?:&|$)"`, Result: "$ngf_qv"},
					},
				},
				{
					Source:   "$ngf_match_0_1_2_qv0",
					Variable: "$ngf_match_0_1_2_q0",
					Parameters: []shared.MapParameter{
						emptyEntry,
						{Value: `"~query-[a-z]{1}"`, Result: "1"},
					},
				},
				{
					Source:     `"$ngf_match_0_1_2_q0"`,
					Variable:   "$ngf_match_0_1_2",
					Parameters: []shared.MapParameter{{Value: `"1"`, Result: "1"}},
				},
			},
		},
		{
			name:     "method, two headers and one query",
			serverID: "0",
			match: dataplane.Match{
				Method: helpers.GetPointer("POST"),
				Headers: []dataplane.HTTPHeaderMatch{
					{Name: "A", Value: "1", Type: dataplane.MatchTypeExact},
					{Name: "B", Value: "b+", Type: dataplane.MatchTypeRegularExpression},
				},
				QueryParams: []dataplane.HTTPQueryParamMatch{
					{Name: "TEST", Value: "v2", Type: dataplane.MatchTypeExact},
				},
			},
			expected: []shared.Map{
				{
					Source:     "$request_method",
					Variable:   "$ngf_match_0_1_2_method",
					Parameters: []shared.MapParameter{{Value: `"~^POST$"`, Result: "1"}},
				},
				{
					Source:   "$http_a",
					Variable: "$ngf_match_0_1_2_h0",
					Parameters: []shared.MapParameter{
						emptyEntry,
						{Value: `"~(?:^|,)\\s*1\\s*(?:,|$)"`, Result: "1"},
					},
				},
				{
					Source:   "$http_b",
					Variable: "$ngf_match_0_1_2_h1",
					Parameters: []shared.MapParameter{
						emptyEntry,
						{Value: `"~b+"`, Result: "1"},
					},
				},
				{
					Source:   "$args",
					Variable: "$ngf_match_0_1_2_qv0",
					Parameters: []shared.MapParameter{
						{Value: `"~(?:^|&)` + encTEST + `(?:=(?<ngf_qv>[^&]*))?(?:&|$)"`, Result: "$ngf_qv"},
					},
				},
				{
					Source:     "$ngf_match_0_1_2_qv0",
					Variable:   "$ngf_match_0_1_2_q0",
					Parameters: []shared.MapParameter{{Value: `"~^` + encV2 + `$"`, Result: "1"}},
				},
				{
					Source:     `"$ngf_match_0_1_2_method:$ngf_match_0_1_2_h0:$ngf_match_0_1_2_h1:$ngf_match_0_1_2_q0"`,
					Variable:   "$ngf_match_0_1_2",
					Parameters: []shared.MapParameter{{Value: `"1:1:1:1"`, Result: "1"}},
				},
			},
		},
		{
			name:     "guarded with a header",
			serverID: "0",
			guarded:  regexGuardOn,
			match: dataplane.Match{
				Headers: []dataplane.HTTPHeaderMatch{{Name: "Version", Value: "v2", Type: dataplane.MatchTypeExact}},
			},
			expected: []shared.Map{
				{
					Source:   "$http_version",
					Variable: "$ngf_match_0_1_2_h0",
					Parameters: []shared.MapParameter{
						emptyEntry,
						{Value: `"~(?:^|,)\\s*v2\\s*(?:,|$)"`, Result: "1"},
					},
				},
				{
					Source:     `"$ngf_match_0_1_2_h0:$ngf_regex_hit_0"`,
					Variable:   "$ngf_match_0_1_2_guarded",
					Parameters: []shared.MapParameter{{Value: `"1:"`, Result: "1"}},
				},
			},
		},
		{
			name:     "guarded path-only",
			serverID: "0",
			guarded:  regexGuardOn,
			match:    dataplane.Match{},
			expected: []shared.Map{
				{
					Source:     "$ngf_regex_hit_0",
					Variable:   "$ngf_match_0_1_2_guarded",
					Parameters: []shared.MapParameter{{Value: `""`, Result: "1"}},
				},
			},
		},
		{
			name:     "unguarded path-only",
			serverID: "0",
			match:    dataplane.Match{},
			expected: nil,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			g.Expect(buildMatchPredicateMaps(test.serverID, 1, 2, test.match, test.guarded)).To(Equal(test.expected))
		})
	}
}

func TestMatchPredicateVariableNames(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	g.Expect(matchPredicateVariableName("my-server", 3, 4, regexGuardOff)).To(Equal("$ngf_match_my_Hserver_3_4"))
	g.Expect(matchPredicateVariableName("0", 3, 4, regexGuardOn)).To(Equal("$ngf_match_0_3_4_guarded"))
	g.Expect(regexHitVariableName("SSL_1")).To(Equal("$ngf_regex_hit_SSL_1"))
}

func TestBuildRegexHitMap(t *testing.T) {
	t.Parallel()

	tests := []struct {
		expected  *shared.Map
		name      string
		pathRules []dataplane.PathRule
	}{
		{
			name: "no regex path rules",
			pathRules: []dataplane.PathRule{
				{Path: "/coffee", PathType: dataplane.PathTypePrefix},
				{Path: "/tea", PathType: dataplane.PathTypeExact},
			},
			expected: nil,
		},
		{
			name: "regex path rules with config escape sequences",
			pathRules: []dataplane.PathRule{
				{Path: `/a\\d+`, PathType: dataplane.PathTypeRegularExpression},
				{Path: `/b\"c\'d`, PathType: dataplane.PathTypeRegularExpression},
				{Path: `/e\d+\.x`, PathType: dataplane.PathTypeRegularExpression},
				{Path: `/f\\\\`, PathType: dataplane.PathTypeRegularExpression},
			},
			expected: &shared.Map{
				Source:   "$uri",
				Variable: "$ngf_regex_hit_SSL_1",
				Parameters: []shared.MapParameter{
					{Value: `"~^/a\\d+"`, Result: "1"},
					{Value: `"~^/b\"c'd"`, Result: "1"},
					{Value: `"~^/e\\d+\\.x"`, Result: "1"},
					{Value: `"~^/f\\\\"`, Result: "1"},
				},
			},
		},
		{
			name: "regex path rules with named capturing groups",
			pathRules: []dataplane.PathRule{
				{Path: `/users/(?<id>[0-9]+)`, PathType: dataplane.PathTypeRegularExpression},
			},
			expected: &shared.Map{
				Source:   "$uri",
				Variable: "$ngf_regex_hit_SSL_1",
				Parameters: []shared.MapParameter{
					{Value: `"~^/users/([0-9]+)"`, Result: "1"},
				},
			},
		},
		{
			name: "two regex path rules",
			pathRules: []dataplane.PathRule{
				{Path: `/coffee/.*\.jpg`, PathType: dataplane.PathTypeRegularExpression},
				{Path: "/coffee", PathType: dataplane.PathTypePrefix},
				{Path: `/tea/"[0-9]+`, PathType: dataplane.PathTypeRegularExpression},
			},
			expected: &shared.Map{
				Source:   "$uri",
				Variable: "$ngf_regex_hit_SSL_1",
				Parameters: []shared.MapParameter{
					{Value: `"~^/coffee/.*\\.jpg"`, Result: "1"},
					{Value: `"~^/tea/\"[0-9]+"`, Result: "1"},
				},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			g.Expect(buildRegexHitMap("SSL_1", test.pathRules)).To(Equal(test.expected))
		})
	}
}
