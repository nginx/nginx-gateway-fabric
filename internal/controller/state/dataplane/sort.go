package dataplane

import (
	"sort"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/ngfsort"
)

// sortPathRules sorts path rules by descending path length so that longer (more specific) paths appear first
// in the generated NGINX config. This is critical for regex locations where NGINX uses config-file order
// (first match wins). For exact and prefix locations, NGINX resolves matches by its own algorithm regardless
// of config order, so reordering them has no behavioral impact.
func sortPathRules(pathRules []PathRule) {
	sort.SliceStable(pathRules, func(i, j int) bool {
		if len(pathRules[i].Path) != len(pathRules[j].Path) {
			return len(pathRules[i].Path) > len(pathRules[j].Path)
		}
		if pathRules[i].Path != pathRules[j].Path {
			return pathRules[i].Path < pathRules[j].Path
		}
		// PathType string values sort in desired order: exact < prefix < regularExpression
		return pathRules[i].PathType < pathRules[j].PathType
	})
}

func sortMatchRules(matchRules []MatchRule) {
	// stable sort is used so that the order of matches (as defined in each Route rule) is preserved
	// this is important, because the winning match is the first match to win.
	sort.SliceStable(
		matchRules, func(i, j int) bool {
			return higherPriority(matchRules[i], matchRules[j])
		},
	)
}

/*
Returns true if rule1 has a higher priority than rule2.

From the spec:
Precedence must be given to the Rule with the largest number of (Continuing on ties):
(HTTPRoute)
- Characters in a matching non-wildcard hostname.
- Characters in a matching hostname.
- Characters in a matching path.
- Method match.
- Header matches.
- Query param matches.
or
(GRPCRoute)
- Characters in a matching non-wildcard hostname.
- Characters in a matching hostname.
- Characters in a matching service.
- Characters in a matching method.
- Header matches.

If ties still exist across multiple Routes, matching precedence MUST be determined in order of the following criteria,
continuing on ties:
- The oldest Route based on creation timestamp.
- The Route appearing first in alphabetical order by “{namespace}/{name}”.

If ties still exist within the Route that has been given precedence,
matching precedence MUST be granted to the first matching rule meeting the above criteria.

higherPriority will determine precedence by comparing len(headers), len(query parameters), creation timestamp,
and namespace name. It gives higher priority to rules with a method match. The other criteria are handled by NGINX.
For GRPCRoute rules, match.Method and match.QueryParams are always nil/ 0 len. Our representation combines service
and method into a path so that we perform "characters in a matching path" for GRPCRoute.

MCPRoute rules come before the rules of other route kinds. On a path shared with other kinds, MCP rules only match
requests carrying the MCP transport headers, so MCP requests reach the MCPRoute and other requests fall through.
*/
func higherPriority(rule1, rule2 MatchRule) bool {
	if rule1.MCP != nil && rule2.MCP == nil {
		return true
	}
	if rule2.MCP != nil && rule1.MCP == nil {
		return false
	}

	// Compare if a method exists on one of the matches but not the other.
	// The match with the method specified wins.
	if rule1.Match.Method != nil && rule2.Match.Method == nil {
		return true
	}
	if rule2.Match.Method != nil && rule1.Match.Method == nil {
		return false
	}

	// Compare the number of header matches.
	// The match with the largest number of header matches wins.
	l1 := len(rule1.Match.Headers)
	l2 := len(rule2.Match.Headers)

	if l1 != l2 {
		return l1 > l2
	}
	// If the number of headers is equal then compare the number of query param matches.
	// The match with the most query param matches wins.
	l1 = len(rule1.Match.QueryParams)
	l2 = len(rule2.Match.QueryParams)

	if l1 != l2 {
		return l1 > l2
	}

	// If still tied, compare the object meta of the two routes.
	return ngfsort.LessObjectMeta(rule1.Source, rule2.Source)
}
