package graph

import (
	"fmt"
	"regexp"
	"strings"

	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation/field"
	v1 "sigs.k8s.io/gateway-api/apis/v1"

	ngfAPI "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/conditions"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/validation"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/kinds"
)

// The limits below mirror the kubebuilder markers on the MCPRoute API. They are re-checked here because CRD
// validation can be bypassed.
const (
	maxMCPHostnames   = 16
	maxMCPRules       = 8
	maxMCPMatches     = 8
	maxMCPHeaders     = 16
	maxMCPFilters     = 16
	maxMCPBackendRefs = 16
	maxMCPPathLength  = 1024
	maxMCPRuleName    = 253
	maxMCPPrefixLen   = 63
)

// mcpPathRegexp mirrors the CRD pattern of paths: no whitespace, `{`, `}`, `;`, `$` or `\`.
var mcpPathRegexp = regexp.MustCompile(`^/[^\s{};$\\]*$`)

// mcpMemberPathRegexp mirrors the CRD pattern of backendRef paths.
var mcpMemberPathRegexp = regexp.MustCompile(`^(/([A-Za-z0-9\-._~!&'()*+,/:@=]|%[0-9A-Fa-f]{2})*)$`)

// mcpPrefixRegexp mirrors the CRD pattern of backendRef prefixes. It has no underscore, which keeps
// <prefix>__<tool> names parseable.
var mcpPrefixRegexp = regexp.MustCompile(`^[a-z]([-a-z0-9]*[a-z0-9])?$`)

// mcpReservedHeaders are the MCP transport headers (lower case) that a match must not select on.
var mcpReservedHeaders = []string{"mcp-method", "mcp-name", "mcp-protocol-version"}

func buildMCPRoute(
	validator validation.HTTPFieldsValidator,
	mr *ngfAPI.MCPRoute,
	gws map[types.NamespacedName]*Gateway,
	listenerSets map[types.NamespacedName]*ListenerSet,
) *L7Route {
	r := &L7Route{
		Source:    mr,
		RouteType: RouteTypeMCP,
	}

	sectionNameRefs, err := buildSectionNameRefs(mr.Spec.ParentRefs, mr.Namespace, gws, listenerSets)
	if err != nil {
		r.Valid = false

		return r
	}
	// route doesn't belong to any of the Gateways or ListenerSets
	if len(sectionNameRefs) == 0 {
		return nil
	}
	r.ParentRefs = sectionNameRefs

	hostnamesPath := field.NewPath("spec").Child("hostnames")
	hostnamesErr := validateHostnames(mr.Spec.Hostnames, hostnamesPath)
	if hostnamesErr == nil && len(mr.Spec.Hostnames) > maxMCPHostnames {
		hostnamesErr = field.TooMany(hostnamesPath, len(mr.Spec.Hostnames), maxMCPHostnames)
	}
	if hostnamesErr != nil {
		r.Valid = false
		msg := helpers.CapitalizeString(hostnamesErr.Error())
		r.Conditions = append(r.Conditions, conditions.NewRouteUnsupportedValue(msg))

		return r
	}

	r.Spec.Hostnames = mr.Spec.Hostnames
	r.Attachable = true

	rules, valid, conds := processMCPRouteRules(validator, mr.Spec.Rules)
	r.Spec.Rules = rules
	r.Conditions = append(r.Conditions, conds...)
	r.Valid = valid

	return r
}

func processMCPRouteRules(
	validator validation.HTTPFieldsValidator,
	specRules []ngfAPI.MCPRouteRule,
) (rules []RouteRule, valid bool, conds []conditions.Condition) {
	rulesPath := field.NewPath("spec").Child("rules")
	if len(specRules) == 0 || len(specRules) > maxMCPRules {
		err := field.Invalid(rulesPath, len(specRules), fmt.Sprintf("must have between 1 and %d rules", maxMCPRules))

		return nil, false, []conditions.Condition{conditions.NewRouteUnsupportedValue(err.Error())}
	}

	var (
		allErrs         routeRuleErrors
		atLeastOneValid bool
	)

	rules = make([]RouteRule, len(specRules))
	seenNames := make(map[v1.SectionName]struct{}, len(specRules))

	for i, specRule := range specRules {
		rule, errs := processMCPRouteRule(validator, specRule, rulesPath.Index(i))

		if _, dup := seenNames[specRule.Name]; dup && specRule.Name != "" {
			errs.invalid = append(errs.invalid, field.Duplicate(rulesPath.Index(i).Child("name"), specRule.Name))
		}
		seenNames[specRule.Name] = struct{}{}

		if len(errs.invalid) > 0 {
			rule.ValidMatches = false
			rule.RouteBackendRefs = nil
		}
		if rule.ValidMatches {
			atLeastOneValid = true
		}

		allErrs = allErrs.append(errs)
		rules[i] = rule
	}

	valid = true

	if len(allErrs.warn) > 0 {
		conds = append(conds, conditions.NewRouteAcceptedUnsupportedField(allErrs.warn.ToAggregate().Error()))
	}

	if len(allErrs.invalid) > 0 {
		msg := allErrs.invalid.ToAggregate().Error()

		if atLeastOneValid {
			conds = append(conds, conditions.NewRoutePartiallyInvalid(msg))
		} else {
			conds = append(conds, conditions.NewRouteUnsupportedValue("All rules are invalid: "+msg))
			valid = false
		}
	}

	return rules, valid, conds
}

// processMCPRouteRule converts one MCPRoute rule into a RouteRule. The rule's first backendRef is its member.
func processMCPRouteRule(
	validator validation.HTTPFieldsValidator,
	specRule ngfAPI.MCPRouteRule,
	rulePath *field.Path,
) (RouteRule, routeRuleErrors) {
	var errs routeRuleErrors

	if specRule.Name == "" {
		errs.invalid = append(errs.invalid, field.Required(rulePath.Child("name"), "name cannot be empty"))
	} else if len(specRule.Name) > maxMCPRuleName {
		errs.invalid = append(errs.invalid, field.TooLong(rulePath.Child("name"), specRule.Name, maxMCPRuleName))
	}

	matches, matchErrs := convertMCPMatches(validator, specRule.Matches, rulePath.Child("matches"))
	errs.invalid = append(errs.invalid, matchErrs...)

	errs.invalid = append(errs.invalid, validateMCPFilters(specRule.Filters, rulePath.Child("filters"))...)

	backendRefs, backendErrs := convertMCPBackendRefs(specRule.BackendRefs, rulePath.Child("backendRefs"))
	errs = errs.append(backendErrs)

	return RouteRule{
		ValidMatches:     true,
		Matches:          matches,
		RouteBackendRefs: backendRefs,
		Filters:          RouteRuleFilters{Valid: true},
	}, errs
}

func convertMCPMatches(
	validator validation.HTTPFieldsValidator,
	specMatches []ngfAPI.MCPRouteMatch,
	matchesPath *field.Path,
) ([]v1.HTTPRouteMatch, field.ErrorList) {
	var errs field.ErrorList

	if len(specMatches) > maxMCPMatches {
		errs = append(errs, field.TooMany(matchesPath, len(specMatches), maxMCPMatches))
	}

	// matches default to an exact path match on "/", as in the CRD.
	if len(specMatches) == 0 {
		specMatches = []ngfAPI.MCPRouteMatch{{}}
	}

	matches := make([]v1.HTTPRouteMatch, 0, len(specMatches))

	for i, m := range specMatches {
		matchPath := matchesPath.Index(i)
		pathPath := matchPath.Child("path")

		path := m.Path
		if path == nil {
			path = &v1.HTTPPathMatch{Type: helpers.GetPointer(v1.PathMatchExact), Value: helpers.GetPointer("/")}
		}

		switch {
		case path.Type == nil:
			errs = append(errs, field.Required(pathPath.Child("type"), "path type must be Exact"))
		case *path.Type != v1.PathMatchExact:
			errs = append(errs, field.NotSupported(pathPath.Child("type"), *path.Type, []string{string(v1.PathMatchExact)}))
		default:
			errs = append(errs, validatePathMatch(validator, path, pathPath)...)
		}
		if path.Value == nil {
			if path.Type == nil || *path.Type != v1.PathMatchExact { // Exact is covered by validatePathMatch
				errs = append(errs, field.Required(pathPath.Child("value"), "path value cannot be nil"))
			}
		} else {
			errs = append(errs, validateMCPPath(*path.Value, pathPath.Child("value"))...)
		}

		if len(m.Headers) > maxMCPHeaders {
			errs = append(errs, field.TooMany(matchPath.Child("headers"), len(m.Headers), maxMCPHeaders))
		}
		for j, h := range m.Headers {
			headerPath := matchPath.Child("headers").Index(j)
			if slicesContainsFold(mcpReservedHeaders, string(h.Name)) {
				errs = append(errs, field.Forbidden(
					headerPath.Child("name"), fmt.Sprintf("header %q is reserved for the MCP transport", h.Name),
				))
			}
			errs = append(errs, validateHeaderMatch(validator, h.Type, string(h.Name), h.Value, headerPath)...)
		}

		matches = append(matches, v1.HTTPRouteMatch{Path: path, Headers: m.Headers})
	}

	return matches, errs
}

// validateMCPPath re-checks the CRD pattern of a path value. It also covers the backslash, which the shared
// path validator accepts but which would break out of the rewrite target in the NGINX config.
func validateMCPPath(value string, path *field.Path) field.ErrorList {
	if len(value) > maxMCPPathLength {
		return field.ErrorList{field.TooLong(path, value, maxMCPPathLength)}
	}
	if !mcpPathRegexp.MatchString(value) {
		return field.ErrorList{field.Invalid(
			path, value, "must start with / and must not contain whitespace, {, }, ;, $ or \\",
		)}
	}

	return nil
}

// validateMCPMemberPath re-checks the CRD pattern and length of a backendRef path.
func validateMCPMemberPath(value string, path *field.Path) field.ErrorList {
	if len(value) > maxMCPPathLength {
		return field.ErrorList{field.TooLong(path, value, maxMCPPathLength)}
	}
	if !mcpMemberPathRegexp.MatchString(value) {
		return field.ErrorList{field.Invalid(path, value, "must match "+mcpMemberPathRegexp.String())}
	}

	return nil
}

// validateMCPPrefix checks the member's effective prefix (its prefix, or its name when omitted) against the CRD
// pattern and length, and records it in seen to catch duplicates within the rule.
func validateMCPPrefix(
	ref ngfAPI.MCPRouteBackendRef,
	refPath *field.Path,
	seen map[string]struct{},
) field.ErrorList {
	var errs field.ErrorList

	prefix, prefixPath := string(ref.Name), refPath.Child("name")
	if ref.Prefix != nil {
		prefix, prefixPath = *ref.Prefix, refPath.Child("prefix")
	}

	if len(prefix) > maxMCPPrefixLen || !mcpPrefixRegexp.MatchString(prefix) {
		errs = append(errs, field.Invalid(
			prefixPath, prefix,
			fmt.Sprintf("prefix must match %s and be at most %d characters", mcpPrefixRegexp.String(), maxMCPPrefixLen),
		))
	}

	if _, dup := seen[prefix]; dup {
		errs = append(errs, field.Duplicate(prefixPath, prefix))
	}
	seen[prefix] = struct{}{}

	return errs
}

// validateMCPFilters fails closed: filters are not implemented yet, so a rule with a filter is invalid
// rather than served without it. shortcut: remove the unsupported check when filters land (S4).
func validateMCPFilters(filters []ngfAPI.MCPRouteFilter, filtersPath *field.Path) field.ErrorList {
	var errs field.ErrorList

	if len(filters) > maxMCPFilters {
		errs = append(errs, field.TooMany(filtersPath, len(filters), maxMCPFilters))
	}

	for i, f := range filters {
		filterPath := filtersPath.Index(i)

		switch {
		case f.Type != ngfAPI.MCPRouteFilterExtensionRef:
			errs = append(errs, field.NotSupported(
				filterPath.Child("type"), f.Type, []string{string(ngfAPI.MCPRouteFilterExtensionRef)},
			))
		case f.ExtensionRef == nil:
			errs = append(errs, field.Required(filterPath.Child("extensionRef"), "extensionRef cannot be nil"))
		}

		errs = append(errs, field.Forbidden(filterPath, "filters are not yet supported"))
	}

	return errs
}

// convertMCPBackendRefs validates every backendRef, then uses the first one as the member. The others are
// ignored with a warning until multiple members are supported.
func convertMCPBackendRefs(
	specRefs []ngfAPI.MCPRouteBackendRef,
	refsPath *field.Path,
) ([]RouteBackendRef, routeRuleErrors) {
	var errs routeRuleErrors

	// zero backendRefs is valid: requests matching the rule get a 500 response, as with HTTPRoute.
	if len(specRefs) == 0 {
		return nil, errs
	}

	if len(specRefs) > maxMCPBackendRefs {
		errs.invalid = append(errs.invalid, field.TooMany(refsPath, len(specRefs), maxMCPBackendRefs))

		return nil, errs
	}

	seenPrefixes := make(map[string]struct{}, len(specRefs))

	for i, ref := range specRefs {
		refPath := refsPath.Index(i)

		errs.invalid = append(errs.invalid, validateMCPPrefix(ref, refPath, seenPrefixes)...)

		if ref.Path != nil {
			errs.invalid = append(errs.invalid, validateMCPMemberPath(*ref.Path, refPath.Child("path"))...)
		}

		isService := (ref.Group == nil || *ref.Group == "" || *ref.Group == "core") &&
			(ref.Kind == nil || *ref.Kind == kinds.Service)
		if isService && ref.Port == nil {
			errs.invalid = append(errs.invalid, field.Required(refPath.Child("port"), "port is required for a Service"))
		}

		// shortcut: member credentials are not implemented yet, fail closed instead of forwarding the client's
		// Authorization header; remove when credentials land (S5).
		if ref.Credentials != nil {
			errs.invalid = append(errs.invalid, field.Forbidden(
				refPath.Child("credentials"), "credentials are not yet supported",
			))
		}

		if i > 0 {
			errs.warn = append(errs.warn, field.Forbidden(
				refPath,
				fmt.Sprintf("backendRef %q is ignored: only the first backendRef of a rule is used", ref.Name),
			))
		}
	}

	return []RouteBackendRef{{BackendRef: v1.BackendRef{BackendObjectReference: specRefs[0].BackendObjectReference}}}, errs
}

func slicesContainsFold(list []string, s string) bool {
	for _, item := range list {
		if strings.EqualFold(item, s) {
			return true
		}
	}

	return false
}
