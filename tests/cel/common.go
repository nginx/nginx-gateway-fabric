package cel

import (
	"context"
	"crypto/rand"
	"fmt"
	"testing"

	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/runtime"
	controllerruntime "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	ngfAPIv1alpha1 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	ngfAPIv1alpha2 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha2"
	"github.com/nginx/nginx-gateway-fabric/v2/tests/framework"
)

const (
	gatewayKind   = "Gateway"
	httpRouteKind = "HTTPRoute"
	grpcRouteKind = "GRPCRoute"
	tcpRouteKind  = "TCPRoute"
	invalidKind   = "InvalidKind"
	serviceKind   = "Service"
	infPoolKind   = "InferencePool"
)

const (
	gatewayGroup   = "gateway.networking.k8s.io"
	inferenceGroup = "inference.networking.k8s.io"
	invalidGroup   = "invalid.networking.k8s.io"
	discoveryGroup = "discovery.k8s.io/v1"
	coreGroup      = "core"
	emptyGroup     = ""
)

const (
	// AuthenticationFilter validation errors.
	expectedBasicRequiredError           = "type Basic requires spec.basic to be set"
	expectedBasicOnlyNoJWTError          = "type Basic must not set spec.jwt"
	expectedBasicOnlyNoOIDCError         = "type Basic must not set spec.oidc"
	expectedBasicOnlyNoAPIKeyError       = "type Basic must not set spec.apiKey" //nolint:gosec // not credentials
	expectedOIDCRequiredError            = "type OIDC requires spec.oidc to be set"
	expectedOIDCNotAllowedWithBasicError = "type OIDC must not set spec.basic"
	expectedOIDCNotAllowedWithJWTError   = "type OIDC must not set spec.jwt"
	expectedOIDCNotAllowedWithAPIKeyErr  = "type OIDC must not set spec.apiKey" //nolint:gosec // not credentials
	expectedJWTRequiredError             = "type JWT requires spec.jwt to be set"
	expectedJWTOnlyNoBasicError          = "type JWT must not set spec.basic"
	expectedJWTOnlyNoOIDCError           = "type JWT must not set spec.oidc"
	expectedJWTOnlyNoAPIKeyError         = "type JWT must not set spec.apiKey" //nolint:gosec // not credentials
	expectedJWTFileRequiredError         = "source File requires spec.file to be set"
	expectedJWTFileOnlyError             = "source File must not set spec.remote"
	expectedJWTRemoteRequiredError       = "source Remote requires spec.remote to be set"
	expectedJWTRemoteOnlyError           = "source Remote must not set spec.file"
	expectedDuplicateClaimNamesError     = "claim names must be unique within a rule"
	expectedAPIKeyRequiredError          = "type APIKey requires spec.apiKey to be set" //nolint:gosec // not credentials
	expectedAPIKeyOnlyNoBasicError       = "type APIKey must not set spec.basic"        //nolint:gosec // not credentials
	expectedAPIKeyOnlyNoJWTError         = "type APIKey must not set spec.jwt"          //nolint:gosec // not credentials
	expectedAPIKeyOnlyNoOIDCError        = "type APIKey must not set spec.oidc"         //nolint:gosec // not credentials

	expectedTargetRefKindMustBeGatewayOrHTTPRouteOrGrpcRouteError = "TargetRef Kind must be one of: " +
		"Gateway, HTTPRoute, or GRPCRoute"
	expectedTargetRefKindMustBeHTTPRouteOrGrpcRouteError = "TargetRef Kind must be: HTTPRoute or GRPCRoute"
	expectedTargetRefKindServiceError                    = "TargetRefs Kind must be one of: Service, InferencePool"
	expectedTargetRefKindGatewayError                    = "TargetRef Kind must be: Gateway"
	expectedTargetRefAllSameKindError                    = "All TargetRefs must be the same Kind"
	expectedTargetRefKindGatewayOrHTTPRouteError         = "TargetRef Kind must be Gateway or HTTPRoute"

	// Group validation errors.
	expectedTargetRefGroupError     = "TargetRef Group must be gateway.networking.k8s.io"
	expectedTargetRefGroupCoreError = "TargetRefs Group must be core for Service and " +
		"inference.networking.k8s.io for InferencePool"

	// Name uniqueness validation errors.
	expectedTargetRefNameUniqueError              = "TargetRef Name must be unique"
	expectedTargetRefKindAndNameComboMustBeUnique = "TargetRef Kind and Name combination must be unique"

	// Header validation error.
	expectedHeaderWithoutServerError = "header can only be specified if server is specified"

	// Deployment/DaemonSet validation error.
	expectedOneOfDeploymentOrDaemonSetError = "only one of deployment or daemonSet can be set"

	expectedIfModeSetTrustedAddressesError = "if mode is set, trustedAddresses is a required field"

	// Logging validation error.
	expectedJSONNotSupportedWithDebugError = "JSON-formatted error logs are not supported when errorLevel is debug"

	// Replicas validation error.
	expectedMinReplicasLessThanOrEqualError = "minReplicas must be less than or equal to maxReplicas"

	// Strategy validation error.
	expectedStrategyMustBeOfTypeRatio = "ratio can only be specified if strategy is of type ratio"

	// PodDisruptionBudget validation error.
	expectedPDBExactlyOneFieldError = "exactly one of minAvailable or maxUnavailable must be set"

	// WorkerProcesses validation errors.
	expectedWorkerProcessesMinError = "workerProcesses in body should be greater than or equal to 1"
	expectedWorkerProcessesMaxError = "workerProcesses in body should be less than or equal to 1024"

	// Service validation errors.
	expectedLoadBalancerClassRequiresLBTypeError = "loadBalancerClass can only be set when service type is LoadBalancer"

	// Compression validation errors.
	expectedCompressionGzipRequiredError = "type 'gzip' requires spec.compression.gzip to be set"
	// ServerTokens validation error.
	expectedServerTokensPatternError = `serverTokens in body should match`

	// AccessLog format validation error.
	expectedAccessLogFormatPatternError = `format in body should match`

	// AccessLog destination validation errors.
	expectedAccessLogDestinationFileError   = "destination.file must be set if and only if type is file"
	expectedAccessLogDestinationSyslogError = "destination.syslog must be set if and only if type is syslog"

	// ExtraAuthArgs validation error.
	expectedExtraAuthArgsKeyError = "extraAuthArgs keys must contain only alphanumeric characters, hyphens, " +
		"underscores, or dots"

	// Snippets validation errors.
	expectedSnippetsContextError = "Only one snippet allowed per context"

	// HashMethodKey validation error.
	expectedHashKeyLoadBalancingTypeError = `hashMethodKey is required when loadBalancingMethod ` +
		`is 'hash' or 'hash consistent'`

	// UpstreamSettingsPolicy InferencePool validation error.
	expectedInferencePoolUnsupportedFieldsError = "loadBalancingMethod, hashMethodKey, useClusterIP, " +
		"and healthCheck are not supported when targeting an InferencePool"

	// ActiveHealthCheck validation errors.
	expectedPathNotSetError          = "path must not be set when grpc is set"
	expectedMatchNotSetError         = "match must not be set when grpc is set"
	expectedMandatoryPersistentError = "persistent can only be true when mandatory is true"

	// WAFPolicy errors.
	expectedWAFFileIfAndOnlyIfFileTypeError     = "destination.file must be set if and only if type is file"
	expectedWAFSyslogIfAndOnlyIfSyslogType      = "destination.syslog must be set if and only if type is syslog"
	expectedWAFPolicySourceNotSetForPLMError    = "policySource must not be set when type is PLM"
	expectedWAFPolicyRefNotSetForNonPLMError    = "policyRef must not be set when type is not PLM"
	expectedWAFPolicySourceTypeMatchError       = "type must match the configured policy source"
	expectedWAFPolicyRefRequiredForPLMError     = "policyRef.apPolicyRef is required when type is PLM"
	expectedWAFPolicySourceMutualExclusionError = "exactly one of httpSource, nimSource, " +
		"or n1cSource must be set"
	expectedWAFLogSourceOrLogRefError        = "exactly one of logSource or logRef must be set"
	expectedWAFLogSourceMutualExclusionError = "exactly one of defaultProfile, httpSource, " +
		"nimSource, or n1cSource must be set"

	expectedWAFN1CLogProfileMutualExclusionError = "exactly one of profileName or profileObjectID must be set"
	expectedWAFN1CLogProfileObjectIDPatternError = `^lp_[A-Za-z0-9_-]+$`
	expectedWAFValidationMutualExclusionError    = "verifyChecksum and expectedChecksum are mutually exclusive"
	expectedWAFVerifyChecksumHTTPOnlyError       = "policySource.validation.verifyChecksum is only supported for type HTTP"
	expectedWAFAPResourceNamePatternError        = `^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`
	expectedWAFAPResourceNamespacePatternError   = `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	expectedWAFPLMLogSourceTypeError             = "securityLogs[*].logRef.apLogConfRef is only allowed when type is PLM"
	expectedWAFNIMPolicyUIDPatternError          = `^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`
	expectedWAFN1CPolicyObjectIDPatternError     = `^pol_[A-Za-z0-9_-]+$`
	expectedWAFN1CPolicyVersionIDPatternError    = `^pv_[A-Za-z0-9_-]+$`

	// ExternalLoadBalancer validation errors.
	expectedELBBackendRequiredError                         = "exactly one external load balancer backend must be set"
	expectedELBTargetRefKindGatewayError                    = "TargetRef Kind must be Gateway"
	expectedELBAdditionalSpecTypeError                      = "must be of type object"
	expectedELBTargetRefsMinItemsError                      = "spec.targetRefs in body should have at least 1 items"
	expectedELBTargetRefsMaxItemsError                      = "spec.targetRefs: Too many: 2: must have at most 1"
	expectedELBVirtualServerAddressIPAMLabelExclusiveError  = "virtualServerAddress and ipamLabel are mutually exclusive"
	expectedELBVirtualServerAddressOrIPAMLabelRequiredError = "one of virtualServerAddress or ipamLabel must be set"
	expectedELBPartitionCommonError                         = "partition cannot be Common"
	expectedELBPartitionImmutableError                      = "partition cannot be modified"

	// PayloadProcessor validation errors.
	expectedProcessorExtProcessRequiredError = "extProcess must be set when type is ExtProcess"
	expectedBackendRefNameEmptyError         = "backendRef.name must not be empty"
	expectedBackendRefKindServiceError       = "backendRef.kind must be Service"
	expectedBackendRefGroupCoreError         = "backendRef.group must be core"
	expectedPortMinimumError                 = "port in body should be greater than or equal to 1"
	expectedPortMaximumError                 = "port in body should be less than or equal to 65535"
	expectedPortRequiredError                = "backendRef.port must be set"

	// AccessPolicy validation errors.
	expectedAccessRuleNamesUniqueError        = "AccessRule names must be unique"
	expectedAccessRuleSourceIPAddressSetError = "ipAddress must be set when type is IPAddress"

	// Namespace for tests.
	defaultNamespace = "default"

	// Test resource names.
	testResourceName  = "test-resource"
	testTargetRefName = "test-targetRef"

	// Content Caching validation errors.
	expectedUseStaleError   = "useStale cannot contain 'off' with other values"
	expectedTimeNotSetError = "time is required when codes is specified"
)

// getKubernetesClient returns a client connected to a real Kubernetes cluster.
func getKubernetesClient(t *testing.T) (k8sClient client.Client) {
	t.Helper()
	g := NewWithT(t)
	// Use controller-runtime to get cluster connection
	k8sConfig, err := controllerruntime.GetConfig()
	g.Expect(err).ToNot(HaveOccurred())

	// Set up scheme with NGF types
	scheme := runtime.NewScheme()
	g.Expect(ngfAPIv1alpha1.AddToScheme(scheme)).To(Succeed())
	g.Expect(ngfAPIv1alpha2.AddToScheme(scheme)).To(Succeed())

	k8sClient, err = client.New(k8sConfig, client.Options{Scheme: scheme})
	g.Expect(err).ToNot(HaveOccurred())

	return k8sClient
}

// randomPrimeNumber generates a random prime number of 64 bits.
// It panics if it fails to generate a random prime number.
func randomPrimeNumber() int64 {
	primeNum, err := rand.Prime(rand.Reader, 64)
	if err != nil {
		panic(fmt.Errorf("failed to generate random prime number: %w", err))
	}
	return primeNum.Int64()
}

// uniqueResourceName generates a unique resource name by appending a random prime number to the given name.
func uniqueResourceName(name string) string {
	return fmt.Sprintf("%s-%d", name, randomPrimeNumber())
}

// validateCrd creates a k8s resource and validates it against the expected errors.
func validateCrd(t *testing.T, wantErrors []string, crd client.Object, k8sClient client.Client) {
	t.Helper()
	g := NewWithT(t)

	timeoutConfig := framework.DefaultTimeoutConfig()
	ctx, cancel := context.WithTimeout(context.Background(), timeoutConfig.KubernetesClientTimeout)
	defer cancel()
	err := k8sClient.Create(ctx, crd)

	// Check for expected errors
	if len(wantErrors) == 0 {
		g.Expect(err).ToNot(HaveOccurred())
		// Clean up after test
		// Resources only need to be deleted if they were created successfully
		g.Expect(k8sClient.Delete(ctx, crd)).To(Succeed())
	} else {
		g.Expect(err).To(HaveOccurred())
		for _, wantError := range wantErrors {
			g.Expect(err.Error()).To(ContainSubstring(wantError), "Expected error '%s' not found in: %s", wantError, err.Error())
		}
	}
}

// validateCrdUpdate creates a k8s resource, applies mutate to it, and validates the update against
// the expected errors. Transition rules compare a field against oldSelf, so they only fire on an
// update and cannot be exercised by validateCrd, which only creates.
func validateCrdUpdate(
	t *testing.T,
	wantErrors []string,
	crd client.Object,
	mutate func(client.Object),
	k8sClient client.Client,
) {
	t.Helper()
	g := NewWithT(t)

	timeoutConfig := framework.DefaultTimeoutConfig()
	ctx, cancel := context.WithTimeout(context.Background(), timeoutConfig.KubernetesClientTimeout)
	defer cancel()

	g.Expect(k8sClient.Create(ctx, crd)).To(Succeed())
	defer func() {
		g.Expect(k8sClient.Delete(ctx, crd)).To(Succeed())
	}()

	mutate(crd)
	err := k8sClient.Update(ctx, crd)

	if len(wantErrors) == 0 {
		g.Expect(err).ToNot(HaveOccurred())
		return
	}

	g.Expect(err).To(HaveOccurred())
	for _, wantError := range wantErrors {
		g.Expect(err.Error()).To(ContainSubstring(wantError), "Expected error '%s' not found in: %s", wantError, err.Error())
	}
}
