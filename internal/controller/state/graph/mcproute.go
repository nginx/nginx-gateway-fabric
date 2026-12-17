package graph

import (
	"fmt"
	"regexp"

	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation/field"
	v1 "sigs.k8s.io/gateway-api/apis/v1"

	ngfAPI "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/conditions"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph/shared/secrets"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/resolver"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/validation"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
)

const (
	// defaultMCPPath is the path an MCPRoute rule matches when it has no matches, and the path of a member
	// that doesn't set one.
	defaultMCPPath = "/"
)

// mcpMemberPathRegexp mirrors the CRD pattern of a member path. The path is written to an NGINX rewrite directive,
// and the shared path validator accepts characters (such as quotes and backslashes) that would break it.
var mcpMemberPathRegexp = regexp.MustCompile(`^(/([A-Za-z0-9\-._~!&'()*+,/:@=]|%[0-9A-Fa-f]{2})*)$`)

// MCPRuleSettings holds the MCPRoute-specific settings of a RouteRule.
// Single member support: the settings belong to the first backendRef of the rule.
type MCPRuleSettings struct {
	// CredentialSecret is the Secret holding the Bearer token of the member. It is nil if the member has no credential.
	CredentialSecret *types.NamespacedName
	// Path is the path of the member's MCP endpoint. Requests are rewritten to it.
	Path string
	// Token is the Bearer token of the member. It is empty if the member has no credential or it is unusable.
	Token string
}

// hasInvalidCredential reports whether the member has a credential that is missing or unusable, so it must not be
// programmed. It is safe to call on rules of other route types, which have no MCP settings.
func (s *MCPRuleSettings) hasInvalidCredential() bool {
	return s != nil && s.CredentialSecret != nil && s.Token == ""
}

func buildMCPRoute(
	validator validation.HTTPFieldsValidator,
	mcp *ngfAPI.MCPRoute,
	gws map[types.NamespacedName]*Gateway,
	resourceResolver resolver.Resolver,
	listenerSets map[types.NamespacedName]*ListenerSet,
) *L7Route {
	r := newL7Route(mcp, RouteTypeMCP, mcp.Spec.ParentRefs, mcp.Spec.Hostnames, gws, listenerSets)
	if r == nil || !r.Attachable {
		return r
	}

	rules, valid, conds := processMCPRouteRules(mcp.Spec.Rules, mcp.Namespace, validator, resourceResolver)

	r.Spec.Rules = rules
	r.Valid = valid
	r.Conditions = append(r.Conditions, conds...)

	return r
}

func processMCPRouteRules(
	specRules []ngfAPI.MCPRouteRule,
	routeNamespace string,
	validator validation.HTTPFieldsValidator,
	resourceResolver resolver.Resolver,
) (rules []RouteRule, valid bool, conds []conditions.Condition) {
	rules = make([]RouteRule, len(specRules))

	var (
		allRulesErrors  routeRuleErrors
		credentialConds []conditions.Condition
		atLeastOneValid bool
	)

	for ruleIdx, specRule := range specRules {
		rr, errors, ruleConds := processMCPRouteRule(specRule, ruleIdx, routeNamespace, validator, resourceResolver)

		if rr.ValidMatches && rr.Filters.Valid {
			atLeastOneValid = true
		}

		allRulesErrors = allRulesErrors.append(errors)
		credentialConds = append(credentialConds, ruleConds...)

		rules[ruleIdx] = rr
	}

	conds, valid = routeConditionsForRuleErrors(allRulesErrors, atLeastOneValid)

	// credential errors do not invalidate routes
	conds = append(conds, credentialConds...)

	return rules, valid, conds
}

func processMCPRouteRule(
	specRule ngfAPI.MCPRouteRule,
	ruleIdx int,
	routeNamespace string,
	validator validation.HTTPFieldsValidator,
	resourceResolver resolver.Resolver,
) (RouteRule, routeRuleErrors, []conditions.Condition) {
	rulePath := field.NewPath("spec").Child("rules").Index(ruleIdx)
	validMatches := true

	var errors routeRuleErrors

	// Filters are not supported yet.
	if len(specRule.Filters) > 0 {
		errors.warn = append(errors.warn, field.Forbidden(
			rulePath.Child("filters"),
			"filters are not supported",
		))
	}

	for j, match := range specRule.Matches {
		matchErrs := validateMCPMatch(validator, match, rulePath.Child("matches").Index(j))
		if len(matchErrs) > 0 {
			validMatches = false
			errors.invalid = append(errors.invalid, matchErrs...)
		}
	}

	settings := &MCPRuleSettings{Path: defaultMCPPath}
	rule := RouteRule{
		ValidMatches: validMatches,
		Matches:      convertMCPMatches(specRule.Matches),
		Filters:      RouteRuleFilters{Valid: true},
		MCP:          settings,
	}

	// A rule has a single member for now: the first backendRef. The others are ignored.
	if len(specRule.BackendRefs) == 0 {
		return rule, errors, nil
	}

	for i := 1; i < len(specRule.BackendRefs); i++ {
		errors.warn = append(errors.warn, field.Forbidden(
			rulePath.Child("backendRefs").Index(i),
			"only the first backendRef is supported; this backendRef is ignored",
		))
	}

	member := specRule.BackendRefs[0]
	memberPath := rulePath.Child("backendRefs").Index(0)

	rule.RouteBackendRefs = []RouteBackendRef{
		{BackendRef: v1.BackendRef{BackendObjectReference: member.BackendObjectReference}},
	}

	if member.Path != nil {
		settings.Path = *member.Path

		err := validator.ValidatePath(settings.Path)
		if err == nil && !mcpMemberPathRegexp.MatchString(settings.Path) {
			err = fmt.Errorf("must match %s", mcpMemberPathRegexp.String())
		}

		if err != nil {
			// A path that can't be rendered into the NGINX configuration invalidates the rule.
			rule.ValidMatches = false
			errors.invalid = append(
				errors.invalid,
				field.Invalid(memberPath.Child("path"), settings.Path, err.Error()),
			)
		}
	}

	var conds []conditions.Condition
	if member.Credentials != nil {
		secretNsName := types.NamespacedName{Namespace: routeNamespace, Name: member.Credentials.SecretRef.Name}
		settings.CredentialSecret = &secretNsName

		token, cond := resolveMCPCredential(
			secretNsName,
			resourceResolver,
			memberPath.Child("credentials", "secretRef", "name"),
		)
		if cond != nil {
			conds = append(conds, *cond)
		}
		settings.Token = token
	}

	return rule, errors, conds
}

// resolveMCPCredential returns the Bearer token held in the credential Secret of a member, or a condition if the
// Secret is missing or its token can't be written to the NGINX configuration.
// The condition never includes any part of the Secret data.
func resolveMCPCredential(
	secretNsName types.NamespacedName,
	resourceResolver resolver.Resolver,
	path *field.Path,
) (string, *conditions.Condition) {
	if err := resourceResolver.Resolve(
		resolver.ResourceTypeSecret,
		secretNsName,
		resolver.WithExpectedSecretKey(secrets.MCPTokenKey),
	); err != nil {
		secret, exists := resourceResolver.GetSecrets()[secretNsName]
		if !exists || secret.Source == nil {
			cond := conditions.NewRouteResolvedRefsSecretNotFound(
				field.NotFound(path, secretNsName.Name).Error(),
			)

			return "", &cond
		}

		cond := conditions.NewRouteResolvedRefsInvalidSecret(
			field.Invalid(path, secretNsName.Name, err.Error()).Error(),
		)

		return "", &cond
	}

	secret := resourceResolver.GetSecrets()[secretNsName]
	token, err := secrets.ParseBearerToken(secret.Source.Data[secrets.MCPTokenKey])
	if err != nil {
		cond := conditions.NewRouteResolvedRefsInvalidSecret(
			field.Invalid(path, secretNsName.Name, fmt.Sprintf("invalid %q key: %v", secrets.MCPTokenKey, err)).Error(),
		)

		return "", &cond
	}

	return token, nil
}

func validateMCPMatch(
	validator validation.HTTPFieldsValidator,
	match ngfAPI.MCPRouteMatch,
	matchPath *field.Path,
) field.ErrorList {
	var allErrs field.ErrorList

	pathPath := matchPath.Child("path")
	if match.Path != nil && match.Path.Type != nil && *match.Path.Type != v1.PathMatchExact {
		allErrs = append(allErrs, field.NotSupported(
			pathPath.Child("type"),
			*match.Path.Type,
			[]string{string(v1.PathMatchExact)},
		))
	} else {
		allErrs = append(allErrs, validatePathMatch(validator, match.Path, pathPath)...)
	}

	for i, h := range match.Headers {
		allErrs = append(
			allErrs,
			validateHeaderMatch(validator, h.Type, string(h.Name), h.Value, matchPath.Child("headers").Index(i))...,
		)
	}

	return allErrs
}

// convertMCPMatches converts the matches of an MCPRoute rule to HTTPRouteMatches. All paths are exact matches.
// A rule with no matches gets an exact match on the default path.
func convertMCPMatches(matches []ngfAPI.MCPRouteMatch) []v1.HTTPRouteMatch {
	if len(matches) == 0 {
		matches = []ngfAPI.MCPRouteMatch{{}}
	}

	converted := make([]v1.HTTPRouteMatch, 0, len(matches))

	for _, match := range matches {
		pathValue := defaultMCPPath
		if match.Path != nil && match.Path.Value != nil {
			pathValue = *match.Path.Value
		}

		converted = append(converted, v1.HTTPRouteMatch{
			Path: &v1.HTTPPathMatch{
				Type:  helpers.GetPointer(v1.PathMatchExact),
				Value: helpers.GetPointer(pathValue),
			},
			Headers: match.Headers,
		})
	}

	return converted
}
