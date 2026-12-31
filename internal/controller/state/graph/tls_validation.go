package graph

import (
	"fmt"
	"slices"

	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation/field"
	apiv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph/shared/secrets"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/resolver"
)

// TLSValidationResult holds the validated CA certificate configuration.
// Exactly one of CaCertRef or WellKnownCACerts will be set.
type TLSValidationResult struct {
	// CaCertRef is the resolved ConfigMap or Secret containing the CA certificate.
	CaCertRef types.NamespacedName
	// WellKnownCACerts indicates system trust store should be used.
	WellKnownCACerts bool
}

// validateTLSValidation validates the hostname and CA certificate configuration for backend TLS.
// It is shared by both BackendTLSPolicy and XBackend TLS validation, accepting individual fields
// rather than a Gateway API struct so it remains decoupled from any specific upstream type.
// basePath is the field.Path prefix for error messages (e.g. "validation" for BTP, "spec.tls.validation" for Backend).
func validateTLSValidation(
	hostname string,
	caCertRefs []apiv1.LocalObjectReference,
	wellKnownCerts *apiv1.WellKnownCACertificatesType,
	namespace string,
	resourceResolver resolver.Resolver,
	basePath *field.Path,
) (*TLSValidationResult, field.ErrorList) {
	var allErrs field.ErrorList

	// Validate hostname.
	if err := validateHostname(hostname); err != nil {
		allErrs = append(allErrs, field.Invalid(basePath.Child("hostname"), hostname, err.Error()))
	}

	result := &TLSValidationResult{}

	switch {
	case len(caCertRefs) > 0:
		certErrs := validateCACertRefs(caCertRefs, namespace, resourceResolver, basePath, result)
		allErrs = append(allErrs, certErrs...)

	case wellKnownCerts != nil:
		if *wellKnownCerts != apiv1.WellKnownCACertificatesSystem {
			allErrs = append(allErrs, field.NotSupported(
				basePath.Child("wellKnownCACertificates"),
				*wellKnownCerts,
				[]string{string(apiv1.WellKnownCACertificatesSystem)},
			))
		} else {
			result.WellKnownCACerts = true
		}

	default:
		allErrs = append(allErrs, field.Required(
			basePath,
			"Either CACertificateRefs or WellKnownCACertificates must be specified",
		))
	}

	if len(allErrs) > 0 {
		return nil, allErrs
	}
	return result, nil
}

// validateCACertRefs validates the CA certificate references and populates result.CaCertRef.
func validateCACertRefs(
	caCertRefs []apiv1.LocalObjectReference,
	namespace string,
	resourceResolver resolver.Resolver,
	basePath *field.Path,
	result *TLSValidationResult,
) field.ErrorList {
	var allErrs field.ErrorList
	refsPath := basePath.Child("caCertificateRefs")

	if len(caCertRefs) != 1 {
		return append(allErrs, field.TooMany(refsPath, len(caCertRefs), 1))
	}

	certRef := caCertRefs[0]
	refPath := refsPath.Index(0)
	allowedKinds := []apiv1.Kind{"ConfigMap", "Secret"}

	if !slices.Contains(allowedKinds, certRef.Kind) {
		return append(allErrs, field.NotSupported(refPath.Child("kind"), certRef.Kind, allowedKinds))
	}
	if certRef.Group != "" && certRef.Group != "core" {
		return append(allErrs, field.NotSupported(refPath.Child("group"), certRef.Group, []string{"", "core"}))
	}

	nsName := types.NamespacedName{
		Namespace: namespace,
		Name:      string(certRef.Name),
	}

	var resolveOpts []resolver.ResolveOption
	if certRef.Kind == "Secret" {
		resolveOpts = append(resolveOpts, resolver.WithExpectedSecretKey(secrets.CAKey))
	}

	if err := resourceResolver.Resolve(resolver.ResourceType(certRef.Kind), nsName, resolveOpts...); err != nil {
		return append(allErrs, field.Invalid(refPath, certRef, err.Error()))
	}

	result.CaCertRef = nsName
	return nil
}

// tlsValidationErrorMessage formats a TLS validation field.ErrorList into a single error message string
// with the given prefix. This is used by the Backend TLS path which returns string error messages.
func tlsValidationErrorMessage(prefix string, errs field.ErrorList) string {
	if len(errs) == 0 {
		return ""
	}
	return fmt.Sprintf("%s: %s", prefix, errs.ToAggregate().Error())
}
