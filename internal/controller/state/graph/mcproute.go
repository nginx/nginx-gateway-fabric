package graph

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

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
var mcpMemberPathRegexp = regexp.MustCompile(`^(/[A-Za-z0-9\-._~!&'()*+,/:@=]*)$`)

// MCPRuleSettings holds the MCPRoute-specific settings of a RouteRule.
type MCPRuleSettings struct {
	// Generation changes whenever the rule's members change, so cursors of a merged list can't outlive them.
	Generation string
	// Members holds one entry per backendRef of the rule, in order.
	Members []MCPMember
}

// MCPMember holds the settings of one member (backendRef) of an MCPRoute rule.
type MCPMember struct {
	// CredentialSecret is the Secret holding the Bearer token of the member. It is nil if the member has no credential.
	CredentialSecret *types.NamespacedName
	// Prefix is the member's prefix, or its backend name when unset.
	Prefix string
	// Path is the path of the member's MCP endpoint. Requests are rewritten to it.
	Path string
	// Token is the Bearer token of the member. It is empty if the member has no credential or it is unusable.
	Token string
}

// hasInvalidCredential reports whether the member at idx has a credential that is missing or unusable, so it must
// not be programmed. It is safe to call on rules of other route types, which have no MCP settings.
func (s *MCPRuleSettings) hasInvalidCredential(idx int) bool {
	if s == nil || idx >= len(s.Members) {
		return false
	}

	return s.Members[idx].CredentialSecret != nil && s.Members[idx].Token == ""
}

func buildMCPRoute(
	validator validation.HTTPFieldsValidator,
	mcp *ngfAPI.MCPRoute,
	gws map[types.NamespacedName]*Gateway,
	snippetsFilters map[types.NamespacedName]*SnippetsFilter,
	authenticationFilters map[types.NamespacedName]*AuthenticationFilter,
	resourceResolver resolver.Resolver,
	listenerSets map[types.NamespacedName]*ListenerSet,
) *L7Route {
	r := newL7Route(mcp, RouteTypeMCP, mcp.Spec.ParentRefs, mcp.Spec.Hostnames, gws, listenerSets)
	if r == nil || !r.Attachable {
		return r
	}

	extRefFilterResolvers := buildExtRefFilterResolvers(mcp.Namespace, snippetsFilters, authenticationFilters)

	rules, valid, conds := processMCPRouteRules(
		mcp.Spec.Rules,
		types.NamespacedName{Namespace: mcp.Namespace, Name: mcp.Name},
		validator,
		extRefFilterResolvers,
		resourceResolver,
	)

	r.Spec.Rules = rules
	r.Valid = valid
	r.Conditions = append(r.Conditions, conds...)

	return r
}

func processMCPRouteRules(
	specRules []ngfAPI.MCPRouteRule,
	routeNsName types.NamespacedName,
	validator validation.HTTPFieldsValidator,
	extRefFilterResolvers map[string]resolveExtRefFilter,
	resourceResolver resolver.Resolver,
) (rules []RouteRule, valid bool, conds []conditions.Condition) {
	rules = make([]RouteRule, len(specRules))

	var (
		allRulesErrors  routeRuleErrors
		credentialConds []conditions.Condition
		atLeastOneValid bool
	)

	for ruleIdx, specRule := range specRules {
		rr, errors, ruleConds := processMCPRouteRule(
			specRule,
			ruleIdx,
			routeNsName,
			validator,
			extRefFilterResolvers,
			resourceResolver,
		)

		if rr.ValidMatches && rr.Filters.Valid {
			atLeastOneValid = true
		}

		allRulesErrors = allRulesErrors.append(errors)
		credentialConds = append(credentialConds, ruleConds...)

		rules[ruleIdx] = rr
	}

	conds, valid = routeConditionsForRuleErrors(allRulesErrors, atLeastOneValid)

	// resolve errors do not invalidate routes
	if len(allRulesErrors.resolve) > 0 {
		msg := helpers.CapitalizeString(allRulesErrors.resolve.ToAggregate().Error())
		conds = append(conds, conditions.NewRouteResolvedRefsInvalidFilter(msg))
	}

	// credential errors do not invalidate routes
	conds = append(conds, credentialConds...)

	return rules, valid, conds
}

func processMCPRouteRule(
	specRule ngfAPI.MCPRouteRule,
	ruleIdx int,
	routeNsName types.NamespacedName,
	validator validation.HTTPFieldsValidator,
	extRefFilterResolvers map[string]resolveExtRefFilter,
	resourceResolver resolver.Resolver,
) (RouteRule, routeRuleErrors, []conditions.Condition) {
	rulePath := field.NewPath("spec").Child("rules").Index(ruleIdx)
	validMatches := true

	var errors routeRuleErrors

	for j, match := range specRule.Matches {
		matchErrs := validateMCPMatch(validator, match, rulePath.Child("matches").Index(j))
		if len(matchErrs) > 0 {
			validMatches = false
			errors.invalid = append(errors.invalid, matchErrs...)
		}
	}

	routeFilters, filterErrors := processRouteRuleFilters(
		convertMCPRouteFilters(specRule.Filters),
		rulePath.Child("filters"),
		validator,
		extRefFilterResolvers,
		routeRuleID{ruleIdx: ruleIdx, routeNsName: routeNsName},
	)
	errors = errors.append(filterErrors)

	settings := &MCPRuleSettings{
		Generation: mcpGeneration(routeNsName, specRule),
		Members:    make([]MCPMember, 0, len(specRule.BackendRefs)),
	}
	rule := RouteRule{
		ValidMatches:     validMatches,
		Matches:          convertMCPMatches(specRule.Matches),
		Filters:          routeFilters,
		MCP:              settings,
		RouteBackendRefs: make([]RouteBackendRef, 0, len(specRule.BackendRefs)),
	}

	var (
		conds         []conditions.Condition
		anyCredential bool
	)

	for i, ref := range specRule.BackendRefs {
		member, pathErr, cond := processMCPMember(
			ref,
			rulePath.Child("backendRefs").Index(i),
			routeNsName.Namespace,
			validator,
			resourceResolver,
		)
		if pathErr != nil {
			// A path that can't be rendered into the NGINX configuration invalidates the rule.
			rule.ValidMatches = false
			errors.invalid = append(errors.invalid, pathErr)
		}
		if cond != nil {
			conds = append(conds, *cond)
		}
		anyCredential = anyCredential || member.Token != ""

		settings.Members = append(settings.Members, member)
		rule.RouteBackendRefs = append(rule.RouteBackendRefs, RouteBackendRef{
			BackendRef: v1.BackendRef{BackendObjectReference: ref.BackendObjectReference},
		})
	}

	// An invalid filter makes the rule return 500, so its Authorization mapping is not worth a warning.
	if anyCredential && rule.Filters.Valid {
		errors.warn = append(errors.warn, authorizationHeaderWarnings(rule.Filters.Filters, rulePath.Child("filters"))...)
	}

	return rule, errors, conds
}

func processMCPMember(
	ref ngfAPI.MCPRouteBackendRef,
	memberPath *field.Path,
	routeNamespace string,
	validator validation.HTTPFieldsValidator,
	resourceResolver resolver.Resolver,
) (MCPMember, *field.Error, *conditions.Condition) {
	member := MCPMember{Prefix: string(ref.Name), Path: defaultMCPPath}
	if ref.Prefix != nil {
		member.Prefix = *ref.Prefix
	}

	var pathErr *field.Error
	if ref.Path != nil {
		member.Path = *ref.Path

		err := validator.ValidatePath(member.Path)
		if err == nil && !mcpMemberPathRegexp.MatchString(member.Path) {
			err = fmt.Errorf("must match %s", mcpMemberPathRegexp.String())
		}

		if err != nil {
			pathErr = field.Invalid(memberPath.Child("path"), member.Path, err.Error())
		}
	}

	if ref.Credentials == nil {
		return member, pathErr, nil
	}

	secretNsName := types.NamespacedName{Namespace: routeNamespace, Name: ref.Credentials.SecretRef.Name}
	member.CredentialSecret = &secretNsName

	var cond *conditions.Condition
	member.Token, cond = resolveMCPCredential(
		secretNsName,
		resourceResolver,
		memberPath.Child("credentials", "secretRef", "name"),
	)

	return member, pathErr, cond
}

// mcpGeneration hashes the identity of a rule and its members.
func mcpGeneration(routeNsName types.NamespacedName, rule ngfAPI.MCPRouteRule) string {
	data, err := json.Marshal([]any{routeNsName.String(), rule.Name, rule.BackendRefs})
	if err != nil {
		panic(fmt.Errorf("marshaling MCPRoute rule: %w", err))
	}

	sum := sha256.Sum256(data)

	return hex.EncodeToString(sum[:8])
}

// authorizationHeaderWarnings warns for each JWT/OIDC filter that maps a claim to Authorization; the data plane
// drops it for a member with a credential, which is the only Authorization header the member gets.
func authorizationHeaderWarnings(filters []Filter, path *field.Path) field.ErrorList {
	var warns field.ErrorList

	for i, f := range filters {
		if f.ResolvedExtensionRef == nil || f.ResolvedExtensionRef.AuthenticationFilter == nil {
			continue
		}

		spec := f.ResolvedExtensionRef.AuthenticationFilter.Source.Spec

		var authz *ngfAPI.Authorization

		switch {
		case spec.JWT != nil:
			authz = spec.JWT.Authorization
		case spec.OIDC != nil:
			authz = spec.OIDC.Authorization
		}

		if authz == nil || !mapsAuthorizationHeader(authz) {
			continue
		}

		warns = append(warns, field.Forbidden(
			path.Index(i),
			fmt.Sprintf(
				"AuthenticationFilter %q sets the Authorization header, which is not sent to a member with a credential; "+
					"the member's credential is sent instead",
				f.ExtensionRef.Name,
			),
		))
	}

	return warns
}

func mapsAuthorizationHeader(authz *ngfAPI.Authorization) bool {
	for _, rule := range authz.Rules {
		for _, claim := range rule.Claims {
			if claim.ProxySetHeader != nil && strings.EqualFold(*claim.ProxySetHeader, "Authorization") {
				return true
			}
		}
	}

	return false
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

// convertMCPRouteFilters converts the filters of an MCPRoute rule to the shared Filter. Only ExtensionRef exists.
func convertMCPRouteFilters(filters []ngfAPI.MCPRouteFilter) []Filter {
	routeFilters := make([]Filter, 0, len(filters))

	for _, filter := range filters {
		routeFilters = append(routeFilters, Filter{
			RouteType:    RouteTypeMCP,
			FilterType:   FilterType(filter.Type),
			ExtensionRef: filter.ExtensionRef,
		})
	}

	return routeFilters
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
