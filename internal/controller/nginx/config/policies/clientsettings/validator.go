package clientsettings

import (
	"k8s.io/apimachinery/pkg/util/validation/field"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	ngfAPI "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/conditions"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/validation"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/kinds"
)

// Validator validates a ClientSettingsPolicy.
// Implements policies.Validator interface.
type Validator struct {
	genericValidator validation.GenericValidator
}

// NewValidator returns a new instance of Validator.
func NewValidator(genericValidator validation.GenericValidator) *Validator {
	return &Validator{genericValidator: genericValidator}
}

// Validate validates the spec of a ClientSettingsPolicy.
func (v *Validator) Validate(policy policies.Policy) []conditions.Condition {
	csp := helpers.MustCastObject[*ngfAPI.ClientSettingsPolicy](policy)

	targetRefPath := field.NewPath("spec").Child("targetRef")
	supportedKinds := []gatewayv1.Kind{kinds.Gateway, kinds.HTTPRoute, kinds.GRPCRoute, kinds.ListenerSet}
	supportedGroups := []gatewayv1.Group{gatewayv1.GroupName}

	if err := policies.ValidateTargetRef(
		csp.Spec.TargetRef.LocalPolicyTargetReference, targetRefPath, supportedGroups, supportedKinds,
	); err != nil {
		return []conditions.Condition{conditions.NewPolicyInvalid(err.Error())}
	}

	if csp.Spec.TargetRef.SectionName != nil &&
		csp.Spec.TargetRef.Kind != kinds.Gateway &&
		csp.Spec.TargetRef.Kind != kinds.ListenerSet {
		path := targetRefPath.Child("sectionName")
		return []conditions.Condition{
			conditions.NewPolicyInvalid(
				field.Invalid(path, *csp.Spec.TargetRef.SectionName,
					"sectionName can only be set when kind is Gateway or ListenerSet").Error(),
			),
		}
	}

	if err := v.validateSettings(csp.Spec); err != nil {
		return []conditions.Condition{conditions.NewPolicyInvalid(err.Error())}
	}

	return nil
}

// ValidateGlobalSettings validates a ClientSettingsPolicy with respect to the NginxProxy global settings.
func (v *Validator) ValidateGlobalSettings(
	_ policies.Policy,
	_ *policies.GlobalSettings,
) []conditions.Condition {
	return nil
}

// Conflicts returns true if the two ClientSettingsPolicies conflict.
func (v *Validator) Conflicts(polA, polB policies.Policy) bool {
	cspA := helpers.MustCastObject[*ngfAPI.ClientSettingsPolicy](polA)
	cspB := helpers.MustCastObject[*ngfAPI.ClientSettingsPolicy](polB)

	return conflicts(cspA.Spec, cspB.Spec)
}

func conflicts(a, b ngfAPI.ClientSettingsPolicySpec) bool {
	if a.Body != nil && b.Body != nil && bodyConflicts(*a.Body, *b.Body) {
		return true
	}

	if a.KeepAlive != nil && b.KeepAlive != nil && keepAliveConflicts(*a.KeepAlive, *b.KeepAlive) {
		return true
	}

	return false
}

func bodyConflicts(a, b ngfAPI.ClientBody) bool {
	return (a.Timeout != nil && b.Timeout != nil) ||
		(a.MaxSize != nil && b.MaxSize != nil) ||
		(a.BufferSize != nil && b.BufferSize != nil)
}

func keepAliveConflicts(a, b ngfAPI.ClientKeepAlive) bool {
	return (a.Requests != nil && b.Requests != nil) ||
		(a.Time != nil && b.Time != nil) ||
		(a.MinTimeout != nil && b.MinTimeout != nil) ||
		(a.Timeout != nil && b.Timeout != nil)
}

// validateSettings performs validation on fields in the spec that are vulnerable to code injection.
// For all other fields, we rely on the CRD validation.
func (v *Validator) validateSettings(spec ngfAPI.ClientSettingsPolicySpec) error {
	var allErrs field.ErrorList
	fieldPath := field.NewPath("spec")

	if spec.Body != nil {
		allErrs = append(allErrs, v.validateClientBody(*spec.Body, fieldPath.Child("body"))...)
	}

	if spec.KeepAlive != nil {
		allErrs = append(allErrs, v.validateClientKeepAlive(*spec.KeepAlive, fieldPath.Child("keepAlive"))...)
	}

	return allErrs.ToAggregate()
}

func (v *Validator) validateClientBody(body ngfAPI.ClientBody, fieldPath *field.Path) field.ErrorList {
	var allErrs field.ErrorList
	if body.Timeout != nil {
		if err := v.genericValidator.ValidateNginxDuration(string(*body.Timeout)); err != nil {
			path := fieldPath.Child("timeout")

			allErrs = append(allErrs, field.Invalid(path, body.Timeout, err.Error()))
		}
	}

	if body.MaxSize != nil {
		if err := v.genericValidator.ValidateNginxSize(string(*body.MaxSize)); err != nil {
			path := fieldPath.Child("maxSize")

			allErrs = append(allErrs, field.Invalid(path, body.MaxSize, err.Error()))
		}
	}

	if body.BufferSize != nil {
		if err := v.genericValidator.ValidateNginxSize(string(*body.BufferSize)); err != nil {
			path := fieldPath.Child("bufferSize")

			allErrs = append(allErrs, field.Invalid(path, body.BufferSize, err.Error()))
		}
	}

	return allErrs
}

func (v *Validator) validateClientKeepAlive(keepAlive ngfAPI.ClientKeepAlive, fieldPath *field.Path) field.ErrorList {
	var allErrs field.ErrorList

	if keepAlive.Time != nil {
		if err := v.genericValidator.ValidateNginxDuration(string(*keepAlive.Time)); err != nil {
			path := fieldPath.Child("time")

			allErrs = append(allErrs, field.Invalid(path, *keepAlive.Time, err.Error()))
		}
	}

	if keepAlive.MinTimeout != nil {
		if err := v.genericValidator.ValidateNginxDuration(string(*keepAlive.MinTimeout)); err != nil {
			path := fieldPath.Child("minTimeout")

			allErrs = append(allErrs, field.Invalid(path, *keepAlive.MinTimeout, err.Error()))
		}
	}

	if keepAlive.Timeout != nil {
		timeout := keepAlive.Timeout

		if timeout.Server != nil {
			if err := v.genericValidator.ValidateNginxDuration(string(*timeout.Server)); err != nil {
				path := fieldPath.Child("timeout").Child("server")

				allErrs = append(
					allErrs,
					field.Invalid(path, *keepAlive.Timeout.Server, err.Error()),
				)
			}
		}

		if timeout.Header != nil {
			if err := v.genericValidator.ValidateNginxDuration(string(*timeout.Header)); err != nil {
				path := fieldPath.Child("timeout").Child("header")

				allErrs = append(
					allErrs,
					field.Invalid(path, *keepAlive.Timeout.Header, err.Error()),
				)
			}
		}

		// This is a special case. The keepalive_timeout directive takes two parameters:
		// keepalive_timeout server [header], where header is optional. If header is provided and server is not,
		// we can't properly configure the directive.
		if keepAlive.Timeout.Header != nil && keepAlive.Timeout.Server == nil {
			path := fieldPath.Child("timeout")

			allErrs = append(
				allErrs,
				field.Invalid(
					path,
					nil,
					"server timeout must be set if header timeout is set",
				),
			)
		}
	}

	return allErrs
}
