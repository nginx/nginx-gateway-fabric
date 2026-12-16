package config

import (
	"fmt"
	"strings"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/http"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/matchkeys"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/shared"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/validation"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/dataplane"
)

// alwaysTrueVariable always evaluates to 1; it is the predicate for path-only matches.
const alwaysTrueVariable = "$ngf_true"

// regexGuard controls whether a predicate is ANDed with the regex-precedence guard.
type regexGuard int

const (
	regexGuardOff regexGuard = iota
	// regexGuardOn additionally requires that no regex location matched.
	regexGuardOn
)

// emptyMapParameter keeps a regex that matches "" from matching a missing input.
var emptyMapParameter = shared.MapParameter{Value: `""`, Result: `""`}

// buildMatchPredicateMaps returns the maps that evaluate the predicate for one match rule,
// or nil for an unguarded path-only match.
func buildMatchPredicateMaps(
	serverID string,
	pathRuleIdx,
	matchRuleIdx int,
	match dataplane.Match,
	guarded regexGuard,
) []shared.Map {
	base := matchPredicateVariableName(serverID, pathRuleIdx, matchRuleIdx, regexGuardOff)
	variable := matchPredicateVariableName(serverID, pathRuleIdx, matchRuleIdx, guarded)

	maps := make([]shared.Map, 0, 2+len(match.Headers)+2*len(match.QueryParams))
	conditions := make([]string, 0, 1+len(match.Headers)+len(match.QueryParams))

	if match.Method != nil {
		v := base + "_method"
		maps = append(maps, shared.Map{
			Source:   "$request_method",
			Variable: v,
			Parameters: []shared.MapParameter{
				{Value: matchkeys.MethodMapKey(*match.Method), Result: "1"},
			},
		})
		conditions = append(conditions, v)
	}

	seenHeaders := make(map[string]struct{}, len(match.Headers))
	for _, h := range match.Headers {
		lower := strings.ToLower(h.Name)
		if _, ok := seenHeaders[lower]; ok {
			continue
		}
		seenHeaders[lower] = struct{}{}

		v := fmt.Sprintf("%s_h%d", base, len(seenHeaders)-1)
		maps = append(maps, shared.Map{
			Source:     "$http_" + httpHeaderVariableName(h.Name),
			Variable:   v,
			Parameters: []shared.MapParameter{emptyMapParameter, headerMatchParameter(h)},
		})
		conditions = append(conditions, v)
	}

	for i, q := range match.QueryParams {
		valueVar := fmt.Sprintf("%s_qv%d", base, i)
		testVar := fmt.Sprintf("%s_q%d", base, i)
		maps = append(maps,
			shared.Map{
				Source:   "$args",
				Variable: valueVar,
				Parameters: []shared.MapParameter{
					{Value: matchkeys.QueryNameMapKey(q.Name), Result: "$" + matchkeys.QueryValueCaptureName},
				},
			},
			shared.Map{
				Source:     valueVar,
				Variable:   testVar,
				Parameters: queryValueParameters(q),
			},
		)
		conditions = append(conditions, testVar)
	}

	if len(conditions) == 0 {
		if guarded != regexGuardOn {
			return nil
		}

		return []shared.Map{
			{
				Source:     regexHitVariableName(serverID),
				Variable:   variable,
				Parameters: []shared.MapParameter{{Value: `""`, Result: "1"}},
			},
		}
	}

	keys := make([]string, 0, len(conditions)+1)
	for range conditions {
		keys = append(keys, "1")
	}

	if guarded == regexGuardOn {
		conditions = append(conditions, regexHitVariableName(serverID))
		keys = append(keys, "")
	}

	maps = append(maps, shared.Map{
		Source:     `"` + strings.Join(conditions, ":") + `"`,
		Variable:   variable,
		Parameters: []shared.MapParameter{{Value: matchkeys.QuoteMapKey(strings.Join(keys, ":")), Result: "1"}},
	})

	return maps
}

// headerMatchParameter returns the map parameter that sets the header condition to 1.
func headerMatchParameter(h dataplane.HTTPHeaderMatch) shared.MapParameter {
	if h.Type == dataplane.MatchTypeRegularExpression {
		return shared.MapParameter{Value: matchkeys.HeaderRegexMapKey(h.Value), Result: "1"}
	}

	return shared.MapParameter{Value: matchkeys.HeaderExactMapKey(h.Value), Result: "1"}
}

// queryValueParameters returns the map parameters that test an extracted query value.
func queryValueParameters(q dataplane.HTTPQueryParamMatch) []shared.MapParameter {
	if q.Type == dataplane.MatchTypeRegularExpression {
		return []shared.MapParameter{
			emptyMapParameter,
			{Value: matchkeys.QueryRegexValueMapKey(q.Value), Result: "1"},
		}
	}

	return []shared.MapParameter{
		{Value: matchkeys.QueryExactValueMapKey(q.Value), Result: "1"},
	}
}

// buildRegexHitMap returns the map set when any regex location of the server matches $uri, or nil without regex
// PathRules. Each key compiles to the same regex as the location createPath creates, so a path is used the way
// createPath uses it: with its capturing group names removed, and skipped when it cannot be written at all.
// Map values are cached per request, so the guard reflects the first location lookup.
func buildRegexHitMap(serverID string, pathRules []dataplane.PathRule) *shared.Map {
	if !hasRegexPathRule(pathRules) {
		return nil
	}

	var params []shared.MapParameter

	for _, rule := range pathRules {
		if rule.PathType != dataplane.PathTypeRegularExpression {
			continue
		}

		pattern, err := validation.NginxRegexLocationPattern(rule.Path)
		if err != nil {
			continue
		}

		params = append(params, shared.MapParameter{
			Value:  matchkeys.QuoteMapKey("~^" + matchkeys.UnescapeNginxConfigWord(pattern)),
			Result: "1",
		})
	}

	return &shared.Map{
		Source:     "$uri",
		Variable:   regexHitVariableName(serverID),
		Parameters: params,
	}
}

// hasRegexPathRule reports whether any PathRule has a regular expression path that gets a location.
func hasRegexPathRule(pathRules []dataplane.PathRule) bool {
	for _, rule := range pathRules {
		if rule.PathType == dataplane.PathTypeRegularExpression && !isUnsafeRegexPath(rule) {
			return true
		}
	}

	return false
}

// serverRegexGuard returns regexGuardOn exactly when buildRegexHitMap returns a map.
func serverRegexGuard(pathRules []dataplane.PathRule) regexGuard {
	if hasRegexPathRule(pathRules) {
		return regexGuardOn
	}

	return regexGuardOff
}

// outerLocationRegexGuard returns the guard for predicates nested in a PathRule's outer location. Only prefix
// locations are guarded, because nginx prefers their nested predicate over a server-level regex location.
func outerLocationRegexGuard(rule dataplane.PathRule, loc http.Location, serverGuard regexGuard) regexGuard {
	if rule.PathType != dataplane.PathTypePrefix || strings.HasPrefix(loc.Path, "= ") {
		return regexGuardOff
	}

	return serverGuard
}
