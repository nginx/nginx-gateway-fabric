package state

import (
	"context"
	"testing"

	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/format"
	certificatesv1 "k8s.io/api/certificates/v1"
	apiv1 "k8s.io/api/core/v1"
	discoveryV1 "k8s.io/api/discovery/v1"
	apiext "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	inference "sigs.k8s.io/gateway-api-inference-extension/api/v1"
	v1 "sigs.k8s.io/gateway-api/apis/v1"
	"sigs.k8s.io/gateway-api/pkg/consts"

	ngfAPIv1alpha1 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	ngfAPIv1alpha2 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha2"
	validationpolicies "github.com/nginx/nginx-gateway-fabric/v2/internal/controller/nginx/config/policies"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/conditions"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph/shared/secrets"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/resolver"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/validation"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/validation/validationfakes"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/controller/index"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/events"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/kinds"
	ngftypes "github.com/nginx/nginx-gateway-fabric/v2/internal/framework/types"
)

const (
	controllerName    = "my.controller"
	gcName            = "test-class"
	httpListenerName  = "listener-80-1"
	httpsListenerName = "listener-443-1"
	tlsListenerName   = "listener-8443-1"
)

func createHTTPRoute(
	name string,
	gateway string,
	hostname string,
	backendRefs ...v1.HTTPBackendRef,
) *v1.HTTPRoute {
	return &v1.HTTPRoute{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:  "test",
			Name:       name,
			Generation: 1,
		},
		Spec: v1.HTTPRouteSpec{
			CommonRouteSpec: v1.CommonRouteSpec{
				ParentRefs: []v1.ParentReference{
					{
						Kind:        (*v1.Kind)(helpers.GetPointer(kinds.Gateway)),
						Namespace:   (*v1.Namespace)(helpers.GetPointer("test")),
						Name:        v1.ObjectName(gateway),
						SectionName: (*v1.SectionName)(helpers.GetPointer(httpListenerName)),
					},
					{
						Kind:        (*v1.Kind)(helpers.GetPointer(kinds.Gateway)),
						Namespace:   (*v1.Namespace)(helpers.GetPointer("test")),
						Name:        v1.ObjectName(gateway),
						SectionName: (*v1.SectionName)(helpers.GetPointer(httpsListenerName)),
					},
				},
			},
			Hostnames: []v1.Hostname{
				v1.Hostname(hostname),
			},
			Rules: []v1.HTTPRouteRule{
				{
					Matches: []v1.HTTPRouteMatch{
						{
							Path: &v1.HTTPPathMatch{
								Type:  helpers.GetPointer(v1.PathMatchPathPrefix),
								Value: helpers.GetPointer("/"),
							},
						},
					},
					BackendRefs: backendRefs,
				},
			},
		},
	}
}

func createGRPCRoute(
	name string,
	gateway string,
	hostname string,
	backendRefs ...v1.GRPCBackendRef,
) *v1.GRPCRoute {
	return &v1.GRPCRoute{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:  "test",
			Name:       name,
			Generation: 1,
		},
		Spec: v1.GRPCRouteSpec{
			CommonRouteSpec: v1.CommonRouteSpec{
				ParentRefs: []v1.ParentReference{
					{
						Kind:        (*v1.Kind)(helpers.GetPointer(kinds.Gateway)),
						Namespace:   (*v1.Namespace)(helpers.GetPointer("test")),
						Name:        v1.ObjectName(gateway),
						SectionName: (*v1.SectionName)(helpers.GetPointer(httpListenerName)),
					},
					{
						Kind:        (*v1.Kind)(helpers.GetPointer(kinds.Gateway)),
						Namespace:   (*v1.Namespace)(helpers.GetPointer("test")),
						Name:        v1.ObjectName(gateway),
						SectionName: (*v1.SectionName)(helpers.GetPointer(httpsListenerName)),
					},
				},
			},
			Hostnames: []v1.Hostname{
				v1.Hostname(hostname),
			},
			Rules: []v1.GRPCRouteRule{
				{
					Matches: []v1.GRPCRouteMatch{
						{
							Method: &v1.GRPCMethodMatch{
								Type:    helpers.GetPointer(v1.GRPCMethodMatchExact),
								Service: helpers.GetPointer("my-svc"),
								Method:  helpers.GetPointer("Hello"),
							},
						},
					},
					BackendRefs: backendRefs,
				},
			},
		},
	}
}

func createTLSRoute(name, gateway, hostname string, backendRefs ...v1.BackendRef) *v1.TLSRoute {
	return &v1.TLSRoute{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:  "test",
			Name:       name,
			Generation: 1,
		},
		Spec: v1.TLSRouteSpec{
			CommonRouteSpec: v1.CommonRouteSpec{
				ParentRefs: []v1.ParentReference{
					{
						Kind:        (*v1.Kind)(helpers.GetPointer(kinds.Gateway)),
						Namespace:   (*v1.Namespace)(helpers.GetPointer("test")),
						Name:        v1.ObjectName(gateway),
						SectionName: (*v1.SectionName)(helpers.GetPointer(tlsListenerName)),
					},
				},
			},
			Hostnames: []v1.Hostname{
				v1.Hostname(hostname),
			},
			Rules: []v1.TLSRouteRule{
				{
					BackendRefs: backendRefs,
				},
			},
		},
	}
}

func createHTTPListener() v1.Listener {
	return v1.Listener{
		Name:     v1.SectionName(httpListenerName),
		Hostname: nil,
		Port:     80,
		Protocol: v1.HTTPProtocolType,
	}
}

func createHTTPSListener(tlsSecret *apiv1.Secret) v1.Listener {
	return v1.Listener{
		Name:     v1.SectionName(httpsListenerName),
		Hostname: nil,
		Port:     443,
		Protocol: v1.HTTPSProtocolType,
		TLS: &v1.ListenerTLSConfig{
			Mode: helpers.GetPointer(v1.TLSModeTerminate),
			CertificateRefs: []v1.SecretObjectReference{
				{
					Kind:      (*v1.Kind)(helpers.GetPointer("Secret")),
					Name:      v1.ObjectName(tlsSecret.Name),
					Namespace: (*v1.Namespace)(&tlsSecret.Namespace),
				},
			},
		},
	}
}

func createTLSListener(name string) v1.Listener {
	return v1.Listener{
		Name:     v1.SectionName(name),
		Hostname: nil,
		Port:     8443,
		Protocol: v1.TLSProtocolType,
		TLS: &v1.ListenerTLSConfig{
			Mode: helpers.GetPointer(v1.TLSModePassthrough),
		},
	}
}

type deleteBatchEntry struct {
	obj    client.Object
	nsname types.NamespacedName
}

func upsertEventBatch(objs ...client.Object) events.EventBatch {
	batch := make(events.EventBatch, 0, len(objs))
	for _, obj := range objs {
		batch = append(batch, &events.UpsertEvent{Resource: obj})
	}
	return batch
}

func deleteEventBatch(entries ...deleteBatchEntry) events.EventBatch {
	batch := make(events.EventBatch, 0, len(entries))
	for _, entry := range entries {
		batch = append(batch, &events.DeleteEvent{Type: entry.obj, NamespacedName: entry.nsname})
	}
	return batch
}

func createListenerSet(name string, gatewayName string, listeners ...v1.ListenerEntry) *v1.ListenerSet {
	return &v1.ListenerSet{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:  "test",
			Name:       name,
			Generation: 1,
		},
		Spec: v1.ListenerSetSpec{
			ParentRef: v1.ParentGatewayReference{
				Name:      v1.ObjectName(gatewayName),
				Namespace: helpers.GetPointer(v1.Namespace("test")),
			},
			Listeners: listeners,
		},
	}
}

func createHTTPListenerEntry() v1.ListenerEntry {
	return v1.ListenerEntry{
		Name:     v1.SectionName(httpListenerName),
		Port:     80,
		Protocol: v1.HTTPProtocolType,
	}
}

func createGateway(name string, allowedListeners v1.AllowedListeners, listeners ...v1.Listener) *v1.Gateway {
	return &v1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:  "test",
			Name:       name,
			Generation: 1,
		},
		Spec: v1.GatewaySpec{
			GatewayClassName: gcName,
			Listeners:        listeners,
			AllowedListeners: &allowedListeners,
		},
	}
}

func createRouteWithMultipleRules(
	name, gateway, hostname string,
	rules []v1.HTTPRouteRule,
) *v1.HTTPRoute {
	hr := createHTTPRoute(name, gateway, hostname)
	hr.Spec.Rules = rules

	return hr
}

func createHTTPRule(path string, backendRefs ...v1.HTTPBackendRef) v1.HTTPRouteRule {
	return v1.HTTPRouteRule{
		Matches: []v1.HTTPRouteMatch{
			{
				Path: &v1.HTTPPathMatch{
					Type:  helpers.GetPointer(v1.PathMatchPathPrefix),
					Value: &path,
				},
			},
		},
		BackendRefs: backendRefs,
	}
}

func createHTTPBackendRef(
	kind *v1.Kind,
	name v1.ObjectName,
	namespace *v1.Namespace,
) v1.HTTPBackendRef {
	return v1.HTTPBackendRef{
		BackendRef: v1.BackendRef{
			BackendObjectReference: createBackendRefObj(kind, name, namespace),
		},
	}
}

func createTLSBackendRef(name, namespace string) v1.BackendRef {
	kindSvc := v1.Kind("Service")
	ns := v1.Namespace(namespace)
	return v1.BackendRef{
		BackendObjectReference: createBackendRefObj(&kindSvc, v1.ObjectName(name), &ns),
	}
}

func createBackendRefObj(
	kind *v1.Kind,
	name v1.ObjectName,
	namespace *v1.Namespace,
) v1.BackendObjectReference {
	return v1.BackendObjectReference{
		Kind:      kind,
		Name:      name,
		Namespace: namespace,
		Port:      helpers.GetPointer[v1.PortNumber](80),
	}
}

func createRouteBackendRefs(refs []v1.HTTPBackendRef) []graph.RouteBackendRef {
	rbrs := make([]graph.RouteBackendRef, 0, len(refs))
	for _, ref := range refs {
		rbr := graph.RouteBackendRef{
			BackendRef: ref.BackendRef,
		}
		rbrs = append(rbrs, rbr)
	}
	return rbrs
}

func createGRPCRouteBackendRefs(refs []v1.GRPCBackendRef) []graph.RouteBackendRef {
	rbrs := make([]graph.RouteBackendRef, 0, len(refs))
	for _, ref := range refs {
		rbr := graph.RouteBackendRef{
			BackendRef: ref.BackendRef,
		}
		rbrs = append(rbrs, rbr)
	}
	return rbrs
}

func createAlwaysValidValidators() validation.Validators {
	return validation.Validators{
		HTTPFieldsValidator: &validationfakes.HTTPFieldsValidatorMock{
			SkipValidationFunc:                 func() bool { return false },
			ValidatePathInMatchFunc:            func(string) error { return nil },
			ValidatePathInRegexMatchFunc:       func(string) error { return nil },
			ValidateHeaderNameInMatchFunc:      func(string) error { return nil },
			ValidateHeaderValueInMatchFunc:     func(string) error { return nil },
			ValidateQueryParamNameInMatchFunc:  func(string) error { return nil },
			ValidateQueryParamValueInMatchFunc: func(string) error { return nil },
			ValidateMethodInMatchFunc:          func(string) (bool, []string) { return true, nil },
			ValidateRedirectSchemeFunc:         func(string) (bool, []string) { return true, nil },
			ValidateRedirectPortFunc:           func(int32) error { return nil },
			ValidateHostnameFunc:               func(string) error { return nil },
			ValidateFilterHeaderNameFunc:       func(string) error { return nil },
			ValidateFilterHeaderValueFunc:      func(string) error { return nil },
			ValidatePathFunc:                   func(string) error { return nil },
			ValidateDurationFunc:               func(string) (string, error) { return "", nil },
		},
		GenericValidator: &validationfakes.GenericValidatorMock{
			ValidateAccessLogFormatStringFunc:       func(string) error { return nil },
			ValidateEndpointFunc:                    func(string) error { return nil },
			ValidateEscapedStringNoVarExpansionFunc: func(string) error { return nil },
			ValidateNginxDurationFunc:               func(string) error { return nil },
			ValidateNginxSizeFunc:                   func(string) error { return nil },
			ValidateNginxVariableNameFunc:           func(string) error { return nil },
			ValidateServiceNameFunc:                 func(string) error { return nil },
		},
		PolicyValidator: &validationfakes.PolicyValidatorMock{
			ValidateFunc: func(validationpolicies.Policy) []conditions.Condition {
				return nil
			},
			ValidateGlobalSettingsFunc: func(validationpolicies.Policy, *validationpolicies.GlobalSettings,
			) []conditions.Condition {
				return nil
			},
			ConflictsFunc: func(validationpolicies.Policy, validationpolicies.Policy) bool {
				return false
			},
		},
	}
}

func createScheme() *runtime.Scheme {
	scheme := runtime.NewScheme()

	utilruntime.Must(v1.Install(scheme))
	utilruntime.Must(apiv1.AddToScheme(scheme))
	utilruntime.Must(discoveryV1.AddToScheme(scheme))
	utilruntime.Must(certificatesv1.AddToScheme(scheme))
	utilruntime.Must(apiext.AddToScheme(scheme))
	utilruntime.Must(ngfAPIv1alpha1.AddToScheme(scheme))
	utilruntime.Must(ngfAPIv1alpha2.AddToScheme(scheme))
	utilruntime.Must(inference.Install(scheme))

	return scheme
}

func getListenerByName(gw *graph.Gateway, name string) *graph.Listener {
	for _, l := range gw.Listeners {
		if l.Name == name {
			return l
		}
	}

	return nil
}

var (
	cert = []byte(`-----BEGIN CERTIFICATE-----
MIIDLjCCAhYCCQDAOF9tLsaXWjANBgkqhkiG9w0BAQsFADBaMQswCQYDVQQGEwJV
UzELMAkGA1UECAwCQ0ExITAfBgNVBAoMGEludGVybmV0IFdpZGdpdHMgUHR5IEx0
ZDEbMBkGA1UEAwwSY2FmZS5leGFtcGxlLmNvbSAgMB4XDTE4MDkxMjE2MTUzNVoX
DTIzMDkxMTE2MTUzNVowWDELMAkGA1UEBhMCVVMxCzAJBgNVBAgMAkNBMSEwHwYD
VQQKDBhJbnRlcm5ldCBXaWRnaXRzIFB0eSBMdGQxGTAXBgNVBAMMEGNhZmUuZXhh
bXBsZS5jb20wggEiMA0GCSqGSIb3DQEBAQUAA4IBDwAwggEKAoIBAQCp6Kn7sy81
p0juJ/cyk+vCAmlsfjtFM2muZNK0KtecqG2fjWQb55xQ1YFA2XOSwHAYvSdwI2jZ
ruW8qXXCL2rb4CZCFxwpVECrcxdjm3teViRXVsYImmJHPPSyQgpiobs9x7DlLc6I
BA0ZjUOyl0PqG9SJexMV73WIIa5rDVSF2r4kSkbAj4Dcj7LXeFlVXH2I5XwXCptC
n67JCg42f+k8wgzcRVp8XZkZWZVjwq9RUKDXmFB2YyN1XEWdZ0ewRuKYUJlsm692
skOrKQj0vkoPn41EE/+TaVEpqLTRoUY3rzg7DkdzfdBizFO2dsPNFx2CW0jXkNLv
Ko25CZrOhXAHAgMBAAEwDQYJKoZIhvcNAQELBQADggEBAKHFCcyOjZvoHswUBMdL
RdHIb383pWFynZq/LuUovsVA58B0Cg7BEfy5vWVVrq5RIkv4lZ81N29x21d1JH6r
jSnQx+DXCO/TJEV5lSCUpIGzEUYaUPgRyjsM/NUdCJ8uHVhZJ+S6FA+CnOD9rn2i
ZBePCI5rHwEXwnnl8ywij3vvQ5zHIuyBglWr/Qyui9fjPpwWUvUm4nv5SMG9zCV7
PpuwvuatqjO1208BjfE/cZHIg8Hw9mvW9x9C+IQMIMDE7b/g6OcK7LGTLwlFxvA8
7WjEequnayIphMhKRXVf1N349eN98Ez38fOTHTPbdJjFA/PcC+Gyme+iGt5OQdFh
yRE=
-----END CERTIFICATE-----`)
	key = []byte(`-----BEGIN RSA PRIVATE KEY-----
MIIEowIBAAKCAQEAqeip+7MvNadI7if3MpPrwgJpbH47RTNprmTStCrXnKhtn41k
G+ecUNWBQNlzksBwGL0ncCNo2a7lvKl1wi9q2+AmQhccKVRAq3MXY5t7XlYkV1bG
CJpiRzz0skIKYqG7Pcew5S3OiAQNGY1DspdD6hvUiXsTFe91iCGuaw1Uhdq+JEpG
wI+A3I+y13hZVVx9iOV8FwqbQp+uyQoONn/pPMIM3EVafF2ZGVmVY8KvUVCg15hQ
dmMjdVxFnWdHsEbimFCZbJuvdrJDqykI9L5KD5+NRBP/k2lRKai00aFGN684Ow5H
c33QYsxTtnbDzRcdgltI15DS7yqNuQmazoVwBwIDAQABAoIBAQCPSdSYnQtSPyql
FfVFpTOsoOYRhf8sI+ibFxIOuRauWehhJxdm5RORpAzmCLyL5VhjtJme223gLrw2
N99EjUKb/VOmZuDsBc6oCF6QNR58dz8cnORTewcotsJR1pn1hhlnR5HqJJBJask1
ZEnUQfcXZrL94lo9JH3E+Uqjo1FFs8xxE8woPBqjZsV7pRUZgC3LhxnwLSExyFo4
cxb9SOG5OmAJozStFoQ2GJOes8rJ5qfdvytgg9xbLaQL/x0kpQ62BoFMBDdqOePW
KfP5zZ6/07/vpj48yA1Q32PzobubsBLd3Kcn32jfm1E7prtWl+JeOFiOznBQFJbN
4qPVRz5hAoGBANtWyxhNCSLu4P+XgKyckljJ6F5668fNj5CzgFRqJ09zn0TlsNro
FTLZcxDqnR3HPYM42JERh2J/qDFZynRQo3cg3oeivUdBVGY8+FI1W0qdub/L9+yu
edOZTQ5XmGGp6r6jexymcJim/OsB3ZnYOpOrlD7SPmBvzNLk4MF6gxbXAoGBAMZO
0p6HbBmcP0tjFXfcKE77ImLm0sAG4uHoUx0ePj/2qrnTnOBBNE4MvgDuTJzy+caU
k8RqmdHCbHzTe6fzYq/9it8sZ77KVN1qkbIcuc+RTxA9nNh1TjsRne74Z0j1FCLk
hHcqH0ri7PYSKHTE8FvFCxZYdbuB84CmZihvxbpRAoGAIbjqaMYPTYuklCda5S79
YSFJ1JzZe1Kja//tDw1zFcgVCKa31jAwciz0f/lSRq3HS1GGGmezhPVTiqLfeZqc
R0iKbhgbOcVVkJJ3K0yAyKwPTumxKHZ6zImZS0c0am+RY9YGq5T7YrzpzcfvpiOU
ffe3RyFT7cfCmfoOhDCtzukCgYB30oLC1RLFOrqn43vCS51zc5zoY44uBzspwwYN
TwvP/ExWMf3VJrDjBCH+T/6sysePbJEImlzM+IwytFpANfiIXEt/48Xf60Nx8gWM
uHyxZZx/NKtDw0V8vX1POnq2A5eiKa+8jRARYKJLYNdfDuwolxvG6bZhkPi/4EtT
3Y18sQKBgHtKbk+7lNJVeswXE5cUG6EDUsDe/2Ua7fXp7FcjqBEoap1LSw+6TXp0
ZgrmKE8ARzM47+EJHUviiq/nupE15g0kJW3syhpU9zZLO7ltB0KIkO9ZRcmUjo8Q
cpLlHMAqbLJ8WYGJCkhiWxyal6hYTyWY4cVkC0xtTl/hUE9IeNKo
-----END RSA PRIVATE KEY-----`)
)

var _ = Describe("ChangeProcessor", func() {
	// graph outputs are large, so allow gomega to print everything on test failure
	format.MaxLength = 0
	Describe("Normal cases of processing changes", func() {
		var (
			gc = &v1.GatewayClass{
				ObjectMeta: metav1.ObjectMeta{
					Name:       gcName,
					Generation: 1,
				},
				Spec: v1.GatewayClassSpec{
					ControllerName: controllerName,
				},
			}
			processor ChangeProcessor
		)

		testUpsertTriggersChange := func(obj client.Object) {
			Expect(processor.Process(context.Background(), logr.Discard(), events.EventBatch{
				&events.UpsertEvent{Resource: obj},
			})).ToNot(BeNil())
		}

		testUpsertDoesNotTriggerChange := func(obj client.Object) {
			Expect(processor.Process(context.Background(), logr.Discard(), events.EventBatch{
				&events.UpsertEvent{Resource: obj},
			})).To(BeNil())
		}

		testDeleteTriggersChange := func(obj client.Object, nsname types.NamespacedName) {
			Expect(processor.Process(context.Background(), logr.Discard(), events.EventBatch{
				&events.DeleteEvent{Type: obj, NamespacedName: nsname},
			})).ToNot(BeNil())
		}

		testDeleteDoesNotTriggerChange := func(obj client.Object, nsname types.NamespacedName) {
			Expect(processor.Process(context.Background(), logr.Discard(), events.EventBatch{
				&events.DeleteEvent{Type: obj, NamespacedName: nsname},
			})).To(BeNil())
		}

		BeforeEach(OncePerOrdered, func() {
			processor = NewChangeProcessorImpl(ChangeProcessorConfig{
				GatewayCtlrName:  controllerName,
				GatewayClassName: gcName,
				Validators:       createAlwaysValidValidators(),
				MustExtractGVK:   kinds.NewMustExtractGKV(createScheme()),
				Snippets:         true,
				PayloadProcessor: true,
			})
		})

		Describe("Process gateway resources", Ordered, func() {
			var (
				gcUpdated                                                  *v1.GatewayClass
				diffNsTLSSecret, sameNsTLSSecret                           *apiv1.Secret
				diffNsTLSCert, sameNsTLSCert                               *secrets.CertificateBundle
				hr1, hr1Updated, hr2                                       *v1.HTTPRoute
				gr1, gr1Updated, gr2                                       *v1.GRPCRoute
				tr1, tr1Updated, tr2                                       *v1.TLSRoute
				ls1, ls1Updated, ls2                                       *v1.ListenerSet
				gw1, gw1Updated, gw2, gw2Updated                           *v1.Gateway
				secretRefGrant, hrServiceRefGrant                          *v1.ReferenceGrant
				grServiceRefGrant, trServiceRefGrant                       *v1.ReferenceGrant
				expGraph, expGraph2                                        *graph.Graph
				expRouteHR1, expRouteHR2                                   *graph.L7Route
				expRouteGR1, expRouteGR2                                   *graph.L7Route
				expRouteTR1, expRouteTR2                                   *graph.L4Route
				gatewayAPICRD, gatewayAPICRDUpdated                        *metav1.PartialObjectMetadata
				httpRouteKey1, httpRouteKey2, grpcRouteKey1, grpcRouteKey2 graph.RouteKey // gitleaks:allow not a secret
				trKey1, trKey2                                             graph.L4RouteKey
				refSvc, refGRPCSvc, refTLSSvc                              types.NamespacedName
			)

			processAndValidateGraph := func(expGraph *graph.Graph, batch ...events.EventBatch) {
				var processBatch events.EventBatch
				if len(batch) > 0 {
					processBatch = batch[0]
				}

				graphCfg := processor.Process(context.Background(), logr.Discard(), processBatch)

				// Handle ListenerFactory separately due to complex internal structure
				for gwNsName, expectedGW := range expGraph.Gateways {
					actualGW := graphCfg.Gateways[gwNsName]

					// Verify ListenerFactory status matches expected validity
					if expectedGW.Valid {
						Expect(actualGW.ListenerFactory).ToNot(BeNil(), "Expected non-nil ListenerFactory for valid gateway")
					} else {
						Expect(actualGW.ListenerFactory).To(BeNil(), "Expected nil ListenerFactory for invalid gateway")
					}

					// Set both to nil for graph comparison to avoid complex factory structure diffs
					expectedGW.ListenerFactory = nil
					actualGW.ListenerFactory = nil
				}

				Expect(helpers.Diff(expGraph, graphCfg)).To(BeEmpty())
				Expect(helpers.Diff(expGraph, processor.GetLatestGraph())).To(BeEmpty())
			}

			BeforeAll(func() {
				gcUpdated = gc.DeepCopy()
				gcUpdated.Generation++

				refSvc = types.NamespacedName{Namespace: "service-ns", Name: "service"}
				refGRPCSvc = types.NamespacedName{Namespace: "grpc-service-ns", Name: "grpc-service"}
				refTLSSvc = types.NamespacedName{Namespace: "tls-service-ns", Name: "tls-service"}

				crossNsHTTPBackendRef := v1.HTTPBackendRef{
					BackendRef: v1.BackendRef{
						BackendObjectReference: v1.BackendObjectReference{
							Kind:      helpers.GetPointer[v1.Kind]("Service"),
							Name:      v1.ObjectName(refSvc.Name),
							Namespace: helpers.GetPointer(v1.Namespace(refSvc.Namespace)),
							Port:      helpers.GetPointer[v1.PortNumber](80),
						},
					},
				}

				grpcBackendRef := v1.GRPCBackendRef{
					BackendRef: v1.BackendRef{
						BackendObjectReference: v1.BackendObjectReference{
							Kind:      helpers.GetPointer[v1.Kind]("Service"),
							Name:      v1.ObjectName(refGRPCSvc.Name),
							Namespace: helpers.GetPointer(v1.Namespace(refGRPCSvc.Namespace)),
							Port:      helpers.GetPointer[v1.PortNumber](80),
						},
					},
				}

				hr1 = createHTTPRoute("hr-1", "gateway-1", "foo.example.com", crossNsHTTPBackendRef)
				httpRouteKey1 = graph.CreateRouteKey(hr1)
				hr1Updated = hr1.DeepCopy()
				hr1Updated.Generation++

				hr2 = createHTTPRoute("hr-2", "gateway-2", "bar.example.com", crossNsHTTPBackendRef)
				httpRouteKey2 = graph.CreateRouteKey(hr2)

				gr1 = createGRPCRoute("gr-1", "gateway-1", "foo.example.com", grpcBackendRef)
				grpcRouteKey1 = graph.CreateRouteKey(gr1)
				gr1Updated = gr1.DeepCopy()
				gr1Updated.Generation++

				gr2 = createGRPCRoute("gr-2", "gateway-2", "bar.example.com", grpcBackendRef)
				grpcRouteKey2 = graph.CreateRouteKey(gr2)

				tlsBackendRef := createTLSBackendRef(refTLSSvc.Name, refTLSSvc.Namespace)
				tr1 = createTLSRoute("tr-1", "gateway-1", "foo.tls.com", tlsBackendRef)
				trKey1 = graph.CreateRouteKeyL4(tr1)
				tr1Updated = tr1.DeepCopy()
				tr1Updated.Generation++

				tr2 = createTLSRoute("tr-2", "gateway-2", "bar.tls.com", tlsBackendRef)
				trKey2 = graph.CreateRouteKeyL4(tr2)

				ls1 = createListenerSet("listenerset-1", "gateway-1", v1.ListenerEntry{
					Name:     "listener-8080-1",
					Port:     8080,
					Protocol: v1.HTTPProtocolType,
				})
				ls1Updated = ls1.DeepCopy()
				ls1Updated.Generation++

				ls2 = createListenerSet("listenerset-2", "gateway-2", createHTTPListenerEntry())

				secretRefGrant = &v1.ReferenceGrant{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "cert-ns",
						Name:      "ref-grant",
					},
					Spec: v1.ReferenceGrantSpec{
						From: []v1.ReferenceGrantFrom{
							{
								Group:     v1.GroupName,
								Kind:      kinds.Gateway,
								Namespace: "test",
							},
						},
						To: []v1.ReferenceGrantTo{
							{
								Kind: "Secret",
							},
						},
					},
				}

				hrServiceRefGrant = &v1.ReferenceGrant{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "service-ns",
						Name:      "ref-grant",
					},
					Spec: v1.ReferenceGrantSpec{
						From: []v1.ReferenceGrantFrom{
							{
								Group:     v1.GroupName,
								Kind:      kinds.HTTPRoute,
								Namespace: "test",
							},
						},
						To: []v1.ReferenceGrantTo{
							{
								Kind: "Service",
							},
						},
					},
				}

				grServiceRefGrant = &v1.ReferenceGrant{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "grpc-service-ns",
						Name:      "ref-grant",
					},
					Spec: v1.ReferenceGrantSpec{
						From: []v1.ReferenceGrantFrom{
							{
								Group:     v1.GroupName,
								Kind:      kinds.GRPCRoute,
								Namespace: "test",
							},
						},
						To: []v1.ReferenceGrantTo{
							{
								Kind: "Service",
							},
						},
					},
				}

				trServiceRefGrant = &v1.ReferenceGrant{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "tls-service-ns",
						Name:      "ref-grant",
					},
					Spec: v1.ReferenceGrantSpec{
						From: []v1.ReferenceGrantFrom{
							{
								Group:     v1.GroupName,
								Kind:      kinds.TLSRoute,
								Namespace: "test",
							},
						},
						To: []v1.ReferenceGrantTo{
							{
								Kind: "Service",
							},
						},
					},
				}

				sameNsTLSSecret = &apiv1.Secret{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "tls-secret",
						Namespace: "test",
					},
					Type: apiv1.SecretTypeTLS,
					Data: map[string][]byte{
						apiv1.TLSCertKey:       cert,
						apiv1.TLSPrivateKeyKey: key,
					},
				}
				sameNsTLSCert = secrets.NewCertificateBundle(
					types.NamespacedName{Namespace: sameNsTLSSecret.Namespace, Name: sameNsTLSSecret.Name},
					"Secret",
					&secrets.Certificate{
						TLSCert:       cert,
						TLSPrivateKey: key,
					},
				)

				diffNsTLSSecret = &apiv1.Secret{
					TypeMeta: metav1.TypeMeta{
						Kind: "Secret",
					},
					ObjectMeta: metav1.ObjectMeta{
						Name:      "different-ns-tls-secret",
						Namespace: "cert-ns",
					},
					Type: apiv1.SecretTypeTLS,
					Data: map[string][]byte{
						apiv1.TLSCertKey:       cert,
						apiv1.TLSPrivateKeyKey: key,
					},
				}

				diffNsTLSCert = secrets.NewCertificateBundle(
					types.NamespacedName{Namespace: diffNsTLSSecret.Namespace, Name: diffNsTLSSecret.Name},
					"Secret",
					&secrets.Certificate{
						TLSCert:       cert,
						TLSPrivateKey: key,
					},
				)

				gw1 = createGateway(
					"gateway-1",
					v1.AllowedListeners{Namespaces: &v1.ListenerNamespaces{From: helpers.GetPointer(v1.NamespacesFromAll)}},
					createHTTPListener(),
					createHTTPSListener(diffNsTLSSecret),
					createTLSListener(tlsListenerName),
				)

				gw1Updated = gw1.DeepCopy()
				gw1Updated.Generation++

				gw2 = createGateway(
					"gateway-2",
					v1.AllowedListeners{},
					createHTTPListener(),
					createHTTPSListener(sameNsTLSSecret),
					createTLSListener(tlsListenerName),
				)

				gw2Updated = gw2.DeepCopy()
				gw2Updated.Generation++

				gatewayAPICRD = &metav1.PartialObjectMetadata{
					TypeMeta: metav1.TypeMeta{
						Kind:       "CustomResourceDefinition",
						APIVersion: "apiextensions.k8s.io/v1",
					},
					ObjectMeta: metav1.ObjectMeta{
						Name: "gatewayclasses.gateway.networking.k8s.io",
						Annotations: map[string]string{
							consts.BundleVersionAnnotation: consts.BundleVersion,
						},
					},
				}

				gatewayAPICRDUpdated = gatewayAPICRD.DeepCopy()
				gatewayAPICRDUpdated.Annotations[consts.BundleVersionAnnotation] = "v1.99.0"
			})
			BeforeEach(func() {
				expRouteHR1 = &graph.L7Route{
					Source:    hr1,
					RouteType: graph.RouteTypeHTTP,
					ParentRefs: []graph.ParentRef{
						{
							Kind:           kinds.Gateway,
							NamespacedName: client.ObjectKeyFromObject(gw1),
							GatewayNsName:  client.ObjectKeyFromObject(gw1),
							Attachment: &graph.ParentRefAttachmentStatus{
								Listeners: []graph.ListenerAttachmentStatus{{
									Key: graph.CreateParentRefListenerKey(
										client.ObjectKeyFromObject(gw1),
										httpListenerName,
									),
									AcceptedHostnames: []string{"foo.example.com"},
									Port:              80,
								}},
								Attached: true,
							},
							SectionName: hr1.Spec.ParentRefs[0].SectionName,
						},
						{
							Kind:           kinds.Gateway,
							NamespacedName: client.ObjectKeyFromObject(gw1),
							GatewayNsName:  client.ObjectKeyFromObject(gw1),
							Attachment: &graph.ParentRefAttachmentStatus{
								Listeners: []graph.ListenerAttachmentStatus{{
									Key: graph.CreateParentRefListenerKey(
										client.ObjectKeyFromObject(gw1),
										httpsListenerName,
									),
									AcceptedHostnames: []string{"foo.example.com"},
									Port:              443,
								}},
								Attached: true,
							},
							Idx:         1,
							SectionName: hr1.Spec.ParentRefs[1].SectionName,
						},
					},
					Spec: graph.L7RouteSpec{
						Hostnames: hr1.Spec.Hostnames,
						Rules: []graph.RouteRule{
							{
								BackendRefs: []graph.BackendRef{
									{
										SvcNsName:          refSvc,
										Weight:             1,
										InvalidForGateways: map[types.NamespacedName]conditions.Condition{},
									},
								},
								ValidMatches: true,
								Filters: graph.RouteRuleFilters{
									Filters: []graph.Filter{},
									Valid:   true,
								},
								Matches:          hr1.Spec.Rules[0].Matches,
								RouteBackendRefs: createRouteBackendRefs(hr1.Spec.Rules[0].BackendRefs),
							},
						},
					},
					Valid:      true,
					Attachable: true,
					Conditions: []conditions.Condition{
						conditions.NewRouteBackendRefRefBackendNotFound(
							"spec.rules[0].backendRefs[0].name: Not found: \"service\"",
						),
					},
				}

				expRouteHR2 = &graph.L7Route{
					Source:    hr2,
					RouteType: graph.RouteTypeHTTP,
					ParentRefs: []graph.ParentRef{
						{
							Kind:           kinds.Gateway,
							NamespacedName: client.ObjectKeyFromObject(gw2),
							GatewayNsName:  client.ObjectKeyFromObject(gw2),
							Attachment: &graph.ParentRefAttachmentStatus{
								Listeners: []graph.ListenerAttachmentStatus{{
									Key: graph.CreateParentRefListenerKey(
										client.ObjectKeyFromObject(gw2),
										httpListenerName,
									),
									AcceptedHostnames: []string{"bar.example.com"},
									Port:              80,
								}},
								Attached: true,
							},
							SectionName: hr2.Spec.ParentRefs[0].SectionName,
						},
						{
							Kind:           kinds.Gateway,
							NamespacedName: client.ObjectKeyFromObject(gw2),
							GatewayNsName:  client.ObjectKeyFromObject(gw2),
							Attachment: &graph.ParentRefAttachmentStatus{
								Listeners: []graph.ListenerAttachmentStatus{{
									Key: graph.CreateParentRefListenerKey(
										client.ObjectKeyFromObject(gw2),
										httpsListenerName,
									),
									AcceptedHostnames: []string{"bar.example.com"},
									Port:              443,
								}},
								Attached: true,
							},
							Idx:         1,
							SectionName: hr2.Spec.ParentRefs[1].SectionName,
						},
					},
					Spec: graph.L7RouteSpec{
						Hostnames: hr2.Spec.Hostnames,
						Rules: []graph.RouteRule{
							{
								BackendRefs: []graph.BackendRef{
									{
										SvcNsName:          refSvc,
										Weight:             1,
										InvalidForGateways: map[types.NamespacedName]conditions.Condition{},
									},
								},
								ValidMatches: true,
								Filters: graph.RouteRuleFilters{
									Valid:   true,
									Filters: []graph.Filter{},
								},
								Matches:          hr2.Spec.Rules[0].Matches,
								RouteBackendRefs: createRouteBackendRefs(hr2.Spec.Rules[0].BackendRefs),
							},
						},
					},
					Valid:      true,
					Attachable: true,
					Conditions: []conditions.Condition{
						conditions.NewRouteBackendRefRefBackendNotFound(
							"spec.rules[0].backendRefs[0].name: Not found: \"service\"",
						),
					},
				}

				expRouteGR1 = &graph.L7Route{
					Source:    gr1,
					RouteType: graph.RouteTypeGRPC,
					ParentRefs: []graph.ParentRef{
						{
							Kind:           kinds.Gateway,
							NamespacedName: client.ObjectKeyFromObject(gw1),
							GatewayNsName:  client.ObjectKeyFromObject(gw1),
							Attachment: &graph.ParentRefAttachmentStatus{
								Listeners: []graph.ListenerAttachmentStatus{{
									Key: graph.CreateParentRefListenerKey(
										client.ObjectKeyFromObject(gw1),
										httpListenerName,
									),
									AcceptedHostnames: []string{"foo.example.com"},
									Port:              80,
								}},
								Attached: true,
							},
							SectionName: gr1.Spec.ParentRefs[0].SectionName,
						},
						{
							Kind:           kinds.Gateway,
							NamespacedName: client.ObjectKeyFromObject(gw1),
							GatewayNsName:  client.ObjectKeyFromObject(gw1),
							Attachment: &graph.ParentRefAttachmentStatus{
								Listeners: []graph.ListenerAttachmentStatus{{
									Key: graph.CreateParentRefListenerKey(
										client.ObjectKeyFromObject(gw1),
										httpsListenerName,
									),
									AcceptedHostnames: []string{"foo.example.com"},
									Port:              443,
								}},
								Attached: true,
							},
							Idx:         1,
							SectionName: gr1.Spec.ParentRefs[1].SectionName,
						},
					},
					Spec: graph.L7RouteSpec{
						Hostnames: gr1.Spec.Hostnames,
						Rules: []graph.RouteRule{
							{
								BackendRefs: []graph.BackendRef{
									{
										SvcNsName:          refGRPCSvc,
										Weight:             1,
										InvalidForGateways: map[types.NamespacedName]conditions.Condition{},
									},
								},
								ValidMatches: true,
								Filters: graph.RouteRuleFilters{
									Filters: []graph.Filter{},
									Valid:   true,
								},
								Matches:          graph.ConvertGRPCMatches(gr1.Spec.Rules[0].Matches),
								RouteBackendRefs: createGRPCRouteBackendRefs(gr1.Spec.Rules[0].BackendRefs),
							},
						},
					},
					Valid:      true,
					Attachable: true,
					Conditions: []conditions.Condition{
						conditions.NewRouteBackendRefRefBackendNotFound(
							"spec.rules[0].backendRefs[0].name: Not found: \"grpc-service\"",
						),
					},
				}

				expRouteGR2 = &graph.L7Route{
					Source:    gr2,
					RouteType: graph.RouteTypeGRPC,
					ParentRefs: []graph.ParentRef{
						{
							Kind:           kinds.Gateway,
							NamespacedName: client.ObjectKeyFromObject(gw2),
							GatewayNsName:  client.ObjectKeyFromObject(gw2),
							Attachment: &graph.ParentRefAttachmentStatus{
								Listeners: []graph.ListenerAttachmentStatus{{
									Key: graph.CreateParentRefListenerKey(
										client.ObjectKeyFromObject(gw2),
										httpListenerName,
									),
									AcceptedHostnames: []string{"bar.example.com"},
									Port:              80,
								}},
								Attached: true,
							},
							SectionName: gr2.Spec.ParentRefs[0].SectionName,
						},
						{
							Kind:           kinds.Gateway,
							NamespacedName: client.ObjectKeyFromObject(gw2),
							GatewayNsName:  client.ObjectKeyFromObject(gw2),
							Attachment: &graph.ParentRefAttachmentStatus{
								Listeners: []graph.ListenerAttachmentStatus{{
									Key: graph.CreateParentRefListenerKey(
										client.ObjectKeyFromObject(gw2),
										httpsListenerName,
									),
									AcceptedHostnames: []string{"bar.example.com"},
									Port:              443,
								}},
								Attached: true,
							},
							Idx:         1,
							SectionName: gr2.Spec.ParentRefs[1].SectionName,
						},
					},
					Spec: graph.L7RouteSpec{
						Hostnames: gr2.Spec.Hostnames,
						Rules: []graph.RouteRule{
							{
								BackendRefs: []graph.BackendRef{
									{
										SvcNsName:          refGRPCSvc,
										Weight:             1,
										InvalidForGateways: map[types.NamespacedName]conditions.Condition{},
									},
								},
								ValidMatches: true,
								Filters: graph.RouteRuleFilters{
									Valid:   true,
									Filters: []graph.Filter{},
								},
								Matches:          graph.ConvertGRPCMatches(gr2.Spec.Rules[0].Matches),
								RouteBackendRefs: createGRPCRouteBackendRefs(gr2.Spec.Rules[0].BackendRefs),
							},
						},
					},
					Valid:      true,
					Attachable: true,
					Conditions: []conditions.Condition{
						conditions.NewRouteBackendRefRefBackendNotFound(
							"spec.rules[0].backendRefs[0].name: Not found: \"grpc-service\"",
						),
					},
				}

				expRouteTR1 = &graph.L4Route{
					Source:    tr1,
					RouteType: graph.RouteTypeTLS,
					ParentRefs: []graph.ParentRef{
						{
							Kind:           kinds.Gateway,
							NamespacedName: client.ObjectKeyFromObject(gw1),
							GatewayNsName:  client.ObjectKeyFromObject(gw1),
							Attachment: &graph.ParentRefAttachmentStatus{
								Listeners: []graph.ListenerAttachmentStatus{{
									Key: graph.CreateParentRefListenerKey(
										client.ObjectKeyFromObject(gw1),
										tlsListenerName,
									),
									AcceptedHostnames: []string{"foo.tls.com"},
									Port:              8443,
								}},
								Attached: true,
							},
							SectionName: tr1.Spec.ParentRefs[0].SectionName,
						},
					},
					Spec: graph.L4RouteSpec{
						Hostnames: tr1.Spec.Hostnames,
						BackendRefs: []graph.BackendRef{
							{
								SvcNsName:          refTLSSvc,
								Weight:             1,
								Valid:              false,
								InvalidForGateways: map[types.NamespacedName]conditions.Condition{},
							},
						},
					},
					Valid:      true,
					Attachable: true,
					Conditions: []conditions.Condition{
						conditions.NewRouteBackendRefRefBackendNotFound(
							"spec.rules[0].backendRefs[0].name: Not found: \"tls-service\"",
						),
					},
				}

				expRouteTR2 = &graph.L4Route{
					Source:    tr2,
					RouteType: graph.RouteTypeTLS,
					ParentRefs: []graph.ParentRef{
						{
							Kind:           kinds.Gateway,
							NamespacedName: client.ObjectKeyFromObject(gw2),
							GatewayNsName:  client.ObjectKeyFromObject(gw2),
							Attachment: &graph.ParentRefAttachmentStatus{
								Listeners: []graph.ListenerAttachmentStatus{{
									Key: graph.CreateParentRefListenerKey(
										client.ObjectKeyFromObject(gw2),
										tlsListenerName,
									),
									AcceptedHostnames: []string{"bar.tls.com"},
									Port:              8443,
								}},
								Attached: true,
							},
							SectionName: tr2.Spec.ParentRefs[0].SectionName,
						},
					},
					Spec: graph.L4RouteSpec{
						Hostnames: tr2.Spec.Hostnames,
						BackendRefs: []graph.BackendRef{
							{
								SvcNsName:          refTLSSvc,
								Weight:             1,
								Valid:              false,
								InvalidForGateways: map[types.NamespacedName]conditions.Condition{},
							},
						},
					},
					Valid:      true,
					Attachable: true,
					Conditions: []conditions.Condition{
						conditions.NewRouteBackendRefRefBackendNotFound(
							"spec.rules[0].backendRefs[0].name: Not found: \"tls-service\"",
						),
					},
				}

				// This is the base case expected graph. Tests will manipulate this to add or remove elements
				// to fit the expected output of the input under test.
				expGraph = &graph.Graph{
					GatewayClass: &graph.GatewayClass{
						Source: gc,
						Valid:  true,
					},
					Gateways: map[types.NamespacedName]*graph.Gateway{
						{Namespace: "test", Name: "gateway-1"}: {
							Source: gw1,
							AttachedListenerSets: map[types.NamespacedName]*graph.ListenerSet{
								{Namespace: ls1.Namespace, Name: ls1.Name}: {
									Source:  ls1,
									Gateway: gw1,
									Listeners: []*graph.Listener{
										{
											Name:            "listener-8080-1",
											GatewayName:     types.NamespacedName{Namespace: "test", Name: "gateway-1"},
											ListenerSetName: types.NamespacedName{Namespace: "test", Name: "listenerset-1"},
											Source: v1.Listener{
												Name:     "listener-8080-1",
												Port:     8080,
												Protocol: v1.HTTPProtocolType,
											},
											Valid:      true,
											Attachable: true,
											Routes:     map[graph.RouteKey]*graph.L7Route{},
											L4Routes:   map[graph.L4RouteKey]*graph.L4Route{},
											SupportedKinds: []v1.RouteGroupKind{
												{Kind: v1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
												{Kind: v1.Kind(kinds.GRPCRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
												{Kind: v1.Kind(kinds.MCPRoute), Group: helpers.GetPointer[v1.Group](ngfAPIv1alpha1.GroupName)},
											},
										},
									},
									Conditions: []conditions.Condition{conditions.NewListenerSetAccepted()},
									Valid:      true,
								},
							},
							Listeners: []*graph.Listener{
								{
									Name:        httpListenerName,
									GatewayName: client.ObjectKeyFromObject(gw1),
									Source:      gw1.Spec.Listeners[0],
									Valid:       true,
									Attachable:  true,
									Routes:      map[graph.RouteKey]*graph.L7Route{httpRouteKey1: expRouteHR1, grpcRouteKey1: expRouteGR1},
									L4Routes:    map[graph.L4RouteKey]*graph.L4Route{},
									SupportedKinds: []v1.RouteGroupKind{
										{Kind: v1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.GRPCRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.MCPRoute), Group: helpers.GetPointer[v1.Group](ngfAPIv1alpha1.GroupName)},
									},
								},
								{
									Name:            httpsListenerName,
									GatewayName:     client.ObjectKeyFromObject(gw1),
									Source:          gw1.Spec.Listeners[1],
									Valid:           true,
									Attachable:      true,
									Routes:          map[graph.RouteKey]*graph.L7Route{httpRouteKey1: expRouteHR1, grpcRouteKey1: expRouteGR1},
									L4Routes:        map[graph.L4RouteKey]*graph.L4Route{},
									ResolvedSecrets: []types.NamespacedName{client.ObjectKeyFromObject(diffNsTLSSecret)},
									SupportedKinds: []v1.RouteGroupKind{
										{Kind: v1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.GRPCRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.MCPRoute), Group: helpers.GetPointer[v1.Group](ngfAPIv1alpha1.GroupName)},
									},
								},
								{
									Name:        tlsListenerName,
									GatewayName: client.ObjectKeyFromObject(gw1),
									Source:      gw1.Spec.Listeners[2],
									Valid:       true,
									Attachable:  true,
									Routes:      map[graph.RouteKey]*graph.L7Route{},
									L4Routes:    map[graph.L4RouteKey]*graph.L4Route{trKey1: expRouteTR1},
									SupportedKinds: []v1.RouteGroupKind{
										{Kind: v1.Kind(kinds.TLSRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
									},
								},
								{
									Name:            "listener-8080-1",
									GatewayName:     types.NamespacedName{Namespace: "test", Name: "gateway-1"},
									ListenerSetName: types.NamespacedName{Namespace: "test", Name: "listenerset-1"},
									Source: v1.Listener{
										Name:     "listener-8080-1",
										Port:     8080,
										Protocol: v1.HTTPProtocolType,
									},
									Valid:      true,
									Attachable: true,
									Routes:     map[graph.RouteKey]*graph.L7Route{},
									L4Routes:   map[graph.L4RouteKey]*graph.L4Route{},
									SupportedKinds: []v1.RouteGroupKind{
										{Kind: v1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.GRPCRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.MCPRoute), Group: helpers.GetPointer[v1.Group](ngfAPIv1alpha1.GroupName)},
									},
								},
							},
							Valid: true,
							DeploymentName: types.NamespacedName{
								Namespace: "test",
								Name:      "gateway-1-test-class",
							},
							ListenerNamespaces: gw1.Spec.AllowedListeners.Namespaces,
						},
					},
					L4Routes:          map[graph.L4RouteKey]*graph.L4Route{trKey1: expRouteTR1},
					Routes:            map[graph.RouteKey]*graph.L7Route{httpRouteKey1: expRouteHR1, grpcRouteKey1: expRouteGR1},
					ReferencedSecrets: map[types.NamespacedName]*secrets.Secret{},
					ReferencedServices: map[types.NamespacedName]*graph.ReferencedService{
						refSvc: {
							GatewayNsNames: map[types.NamespacedName]struct{}{{Namespace: "test", Name: "gateway-1"}: {}},
						},
						refTLSSvc: {
							GatewayNsNames: map[types.NamespacedName]struct{}{{Namespace: "test", Name: "gateway-1"}: {}},
						},
						refGRPCSvc: {
							GatewayNsNames: map[types.NamespacedName]struct{}{{Namespace: "test", Name: "gateway-1"}: {}},
						},
					},
					ListenerSets: map[types.NamespacedName]*graph.ListenerSet{
						{Namespace: ls1.Namespace, Name: ls1.Name}: {
							Source:  ls1,
							Gateway: gw1,
							Listeners: []*graph.Listener{
								{
									Name:            "listener-8080-1",
									GatewayName:     types.NamespacedName{Namespace: "test", Name: "gateway-1"},
									ListenerSetName: types.NamespacedName{Namespace: "test", Name: "listenerset-1"},
									Source: v1.Listener{
										Name:     "listener-8080-1",
										Port:     8080,
										Protocol: v1.HTTPProtocolType,
									},
									Valid:      true,
									Attachable: true,
									Routes:     map[graph.RouteKey]*graph.L7Route{},
									L4Routes:   map[graph.L4RouteKey]*graph.L4Route{},
									SupportedKinds: []v1.RouteGroupKind{
										{Kind: v1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.GRPCRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.MCPRoute), Group: helpers.GetPointer[v1.Group](ngfAPIv1alpha1.GroupName)},
									},
								},
							},
							Conditions: []conditions.Condition{conditions.NewListenerSetAccepted()},
							Valid:      true,
						},
					},
				}

				expGraph2 = &graph.Graph{
					GatewayClass: &graph.GatewayClass{
						Source: gc,
						Valid:  true,
					},
					Gateways: map[types.NamespacedName]*graph.Gateway{
						{Namespace: "test", Name: "gateway-1"}: {
							Source: gw1,
							AttachedListenerSets: map[types.NamespacedName]*graph.ListenerSet{
								{Namespace: ls1.Namespace, Name: ls1.Name}: {
									Source:  ls1,
									Gateway: gw1,
									Listeners: []*graph.Listener{
										{
											Name:            "listener-8080-1",
											GatewayName:     types.NamespacedName{Namespace: "test", Name: "gateway-1"},
											ListenerSetName: types.NamespacedName{Namespace: "test", Name: "listenerset-1"},
											Source: v1.Listener{
												Name:     "listener-8080-1",
												Port:     8080,
												Protocol: v1.HTTPProtocolType,
											},
											Valid:      true,
											Attachable: true,
											Routes:     map[graph.RouteKey]*graph.L7Route{},
											L4Routes:   map[graph.L4RouteKey]*graph.L4Route{},
											SupportedKinds: []v1.RouteGroupKind{
												{Kind: v1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
												{Kind: v1.Kind(kinds.GRPCRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
												{Kind: v1.Kind(kinds.MCPRoute), Group: helpers.GetPointer[v1.Group](ngfAPIv1alpha1.GroupName)},
											},
										},
									},
									Conditions: []conditions.Condition{conditions.NewListenerSetAccepted()},
									Valid:      true,
								},
							},
							Listeners: []*graph.Listener{
								{
									Name:        httpListenerName,
									GatewayName: client.ObjectKeyFromObject(gw1),
									Source:      gw1.Spec.Listeners[0],
									Valid:       true,
									Attachable:  true,
									Routes:      map[graph.RouteKey]*graph.L7Route{httpRouteKey1: expRouteHR1, grpcRouteKey1: expRouteGR1},
									L4Routes:    map[graph.L4RouteKey]*graph.L4Route{},
									SupportedKinds: []v1.RouteGroupKind{
										{Kind: v1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.GRPCRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.MCPRoute), Group: helpers.GetPointer[v1.Group](ngfAPIv1alpha1.GroupName)},
									},
								},
								{
									Name:            httpsListenerName,
									GatewayName:     client.ObjectKeyFromObject(gw1),
									Source:          gw1.Spec.Listeners[1],
									Valid:           true,
									Attachable:      true,
									Routes:          map[graph.RouteKey]*graph.L7Route{httpRouteKey1: expRouteHR1, grpcRouteKey1: expRouteGR1},
									L4Routes:        map[graph.L4RouteKey]*graph.L4Route{},
									ResolvedSecrets: []types.NamespacedName{client.ObjectKeyFromObject(diffNsTLSSecret)},
									SupportedKinds: []v1.RouteGroupKind{
										{Kind: v1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.GRPCRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.MCPRoute), Group: helpers.GetPointer[v1.Group](ngfAPIv1alpha1.GroupName)},
									},
								},
								{
									Name:        tlsListenerName,
									GatewayName: client.ObjectKeyFromObject(gw1),
									Source:      gw1.Spec.Listeners[2],
									Valid:       true,
									Attachable:  true,
									Routes:      map[graph.RouteKey]*graph.L7Route{},
									L4Routes:    map[graph.L4RouteKey]*graph.L4Route{trKey1: expRouteTR1},
									SupportedKinds: []v1.RouteGroupKind{
										{Kind: v1.Kind(kinds.TLSRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
									},
								},
								{
									Name:            "listener-8080-1",
									GatewayName:     types.NamespacedName{Namespace: "test", Name: "gateway-1"},
									ListenerSetName: types.NamespacedName{Namespace: "test", Name: "listenerset-1"},
									Source: v1.Listener{
										Name:     "listener-8080-1",
										Port:     8080,
										Protocol: v1.HTTPProtocolType,
									},
									Valid:      true,
									Attachable: true,
									Routes:     map[graph.RouteKey]*graph.L7Route{},
									L4Routes:   map[graph.L4RouteKey]*graph.L4Route{},
									SupportedKinds: []v1.RouteGroupKind{
										{Kind: v1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.GRPCRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.MCPRoute), Group: helpers.GetPointer[v1.Group](ngfAPIv1alpha1.GroupName)},
									},
								},
							},
							Valid: true,
							DeploymentName: types.NamespacedName{
								Namespace: "test",
								Name:      "gateway-1-test-class",
							},
							ListenerNamespaces: gw1.Spec.AllowedListeners.Namespaces,
						},
						{Namespace: "test", Name: "gateway-2"}: {
							Source: gw2,
							Listeners: []*graph.Listener{
								{
									Name:        httpListenerName,
									GatewayName: client.ObjectKeyFromObject(gw2),
									Source:      gw2.Spec.Listeners[0],
									Valid:       true,
									Attachable:  true,
									Routes:      map[graph.RouteKey]*graph.L7Route{},
									L4Routes:    map[graph.L4RouteKey]*graph.L4Route{},
									SupportedKinds: []v1.RouteGroupKind{
										{Kind: v1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.GRPCRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.MCPRoute), Group: helpers.GetPointer[v1.Group](ngfAPIv1alpha1.GroupName)},
									},
								},
								{
									Name:            httpsListenerName,
									GatewayName:     client.ObjectKeyFromObject(gw2),
									Source:          gw2.Spec.Listeners[1],
									Valid:           true,
									Attachable:      true,
									Routes:          map[graph.RouteKey]*graph.L7Route{},
									L4Routes:        map[graph.L4RouteKey]*graph.L4Route{},
									ResolvedSecrets: []types.NamespacedName{client.ObjectKeyFromObject(sameNsTLSSecret)},
									SupportedKinds: []v1.RouteGroupKind{
										{Kind: v1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.GRPCRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.MCPRoute), Group: helpers.GetPointer[v1.Group](ngfAPIv1alpha1.GroupName)},
									},
								},
								{
									Name:        tlsListenerName,
									GatewayName: client.ObjectKeyFromObject(gw2),
									Source:      gw2.Spec.Listeners[2],
									Valid:       true,
									Attachable:  true,
									Routes:      map[graph.RouteKey]*graph.L7Route{},
									L4Routes:    map[graph.L4RouteKey]*graph.L4Route{},
									SupportedKinds: []v1.RouteGroupKind{
										{Kind: v1.Kind(kinds.TLSRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
									},
								},
							},
							Valid: true,
							DeploymentName: types.NamespacedName{
								Namespace: "test",
								Name:      "gateway-2-test-class",
							},
						},
					},
					L4Routes: map[graph.L4RouteKey]*graph.L4Route{trKey1: expRouteTR1},
					Routes:   map[graph.RouteKey]*graph.L7Route{httpRouteKey1: expRouteHR1, grpcRouteKey1: expRouteGR1},
					ReferencedSecrets: map[types.NamespacedName]*secrets.Secret{
						client.ObjectKeyFromObject(sameNsTLSSecret): {
							Source:     sameNsTLSSecret,
							CertBundle: sameNsTLSCert,
						},
						client.ObjectKeyFromObject(diffNsTLSSecret): {
							Source:     diffNsTLSSecret,
							CertBundle: diffNsTLSCert,
						},
					},
					ReferencedServices: map[types.NamespacedName]*graph.ReferencedService{
						refSvc: {
							GatewayNsNames: map[types.NamespacedName]struct{}{{Namespace: "test", Name: "gateway-1"}: {}},
						},
						refTLSSvc: {
							GatewayNsNames: map[types.NamespacedName]struct{}{{Namespace: "test", Name: "gateway-1"}: {}},
						},
						refGRPCSvc: {
							GatewayNsNames: map[types.NamespacedName]struct{}{{Namespace: "test", Name: "gateway-1"}: {}},
						},
					},
					ListenerSets: map[types.NamespacedName]*graph.ListenerSet{
						{Namespace: ls1.Namespace, Name: ls1.Name}: {
							Source:  ls1,
							Gateway: gw1,
							Listeners: []*graph.Listener{
								{
									Name:            "listener-8080-1",
									GatewayName:     types.NamespacedName{Namespace: "test", Name: "gateway-1"},
									ListenerSetName: types.NamespacedName{Namespace: "test", Name: "listenerset-1"},
									Source: v1.Listener{
										Name:     "listener-8080-1",
										Port:     8080,
										Protocol: v1.HTTPProtocolType,
									},
									Valid:      true,
									Attachable: true,
									Routes:     map[graph.RouteKey]*graph.L7Route{},
									L4Routes:   map[graph.L4RouteKey]*graph.L4Route{},
									SupportedKinds: []v1.RouteGroupKind{
										{Kind: v1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.GRPCRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.MCPRoute), Group: helpers.GetPointer[v1.Group](ngfAPIv1alpha1.GroupName)},
									},
								},
							},
							Conditions: []conditions.Condition{conditions.NewListenerSetAccepted()},
							Valid:      true,
						},
					},
				}
			})
			When("no upsert has occurred", func() {
				It("returns nil graph", func() {
					graphCfg := processor.Process(context.Background(), logr.Discard(), nil)
					Expect(graphCfg).To(BeNil())
					Expect(processor.GetLatestGraph()).To(BeNil())
				})
			})
			When("GatewayClass doesn't exist", func() {
				When("Gateway API CRD is added", func() {
					It("returns empty graph", func() {
						processAndValidateGraph(&graph.Graph{}, upsertEventBatch(gatewayAPICRD))
					})
				})
				When("Gateways don't exist", func() {
					When("the first HTTPRoute is upserted", func() {
						It("returns empty graph", func() {
							processAndValidateGraph(&graph.Graph{}, upsertEventBatch(hr1))
						})
					})
					When("the first GRPCRoute is upserted", func() {
						It("returns empty graph", func() {
							processAndValidateGraph(&graph.Graph{}, upsertEventBatch(gr1))
						})
					})
					When("the first TLSRoute is upserted", func() {
						It("returns empty graph", func() {
							processAndValidateGraph(&graph.Graph{}, upsertEventBatch(tr1))
						})
					})
					When("the first ListenerSet is upserted", func() {
						It("returns empty graph", func() {
							processAndValidateGraph(&graph.Graph{}, upsertEventBatch(ls1))
						})
					})
					When("the different namespace TLS Secret is upserted", func() {
						It("returns nil graph", func() {
							graphCfg := processor.Process(context.Background(), logr.Discard(), upsertEventBatch(diffNsTLSSecret))
							Expect(graphCfg).To(BeNil())
							Expect(helpers.Diff(&graph.Graph{}, processor.GetLatestGraph())).To(BeEmpty())
						})
					})
					When("the first Gateway is upserted", func() {
						It("returns populated graph", func() {
							expGraph.GatewayClass = nil

							gw := expGraph.Gateways[types.NamespacedName{Namespace: "test", Name: "gateway-1"}]
							gw.Conditions = conditions.NewGatewayInvalid("The GatewayClass doesn't exist")
							gw.Valid = false
							gw.Listeners = nil
							gw.AttachedListenerSets = nil
							// no ref grant exists yet for the routes
							expGraph.Routes[httpRouteKey1].Conditions = []conditions.Condition{
								conditions.NewRouteBackendRefRefNotPermitted(
									"spec.rules[0].backendRefs[0].namespace: Forbidden: " +
										"Backend ref to Service service-ns/service not permitted by any ReferenceGrant",
								),
							}

							expGraph.Routes[grpcRouteKey1].Conditions = []conditions.Condition{
								conditions.NewRouteBackendRefRefNotPermitted(
									"spec.rules[0].backendRefs[0].namespace: Forbidden: Backend ref to Service " +
										"grpc-service-ns/grpc-service not permitted by any ReferenceGrant",
								),
							}

							expGraph.L4Routes[trKey1].Conditions = []conditions.Condition{
								conditions.NewRouteBackendRefRefNotPermitted(
									"spec.rules[0].backendRefs[0].namespace: Forbidden: Backend ref to Service " +
										"tls-service-ns/tls-service not permitted by any ReferenceGrant",
								),
							}

							// gateway class does not exist so routes cannot attach
							expGraph.Routes[httpRouteKey1].ParentRefs[0].Attachment = &graph.ParentRefAttachmentStatus{
								Listeners:        []graph.ListenerAttachmentStatus{},
								FailedConditions: []conditions.Condition{conditions.NewRouteNoMatchingParent()},
							}
							expGraph.Routes[httpRouteKey1].ParentRefs[1].Attachment = &graph.ParentRefAttachmentStatus{
								Listeners:        []graph.ListenerAttachmentStatus{},
								FailedConditions: []conditions.Condition{conditions.NewRouteNoMatchingParent()},
							}
							expGraph.Routes[grpcRouteKey1].ParentRefs[0].Attachment = &graph.ParentRefAttachmentStatus{
								Listeners:        []graph.ListenerAttachmentStatus{},
								FailedConditions: []conditions.Condition{conditions.NewRouteNoMatchingParent()},
							}
							expGraph.Routes[grpcRouteKey1].ParentRefs[1].Attachment = &graph.ParentRefAttachmentStatus{
								Listeners:        []graph.ListenerAttachmentStatus{},
								FailedConditions: []conditions.Condition{conditions.NewRouteNoMatchingParent()},
							}
							expGraph.L4Routes[trKey1].ParentRefs[0].Attachment = &graph.ParentRefAttachmentStatus{
								Listeners:        []graph.ListenerAttachmentStatus{},
								FailedConditions: []conditions.Condition{conditions.NewRouteNoMatchingParent()},
							}

							expGraph.ReferencedSecrets = nil
							expGraph.ReferencedServices = nil

							expRouteHR1.Spec.Rules[0].BackendRefs[0].SvcNsName = types.NamespacedName{}
							expRouteGR1.Spec.Rules[0].BackendRefs[0].SvcNsName = types.NamespacedName{}
							expRouteTR1.Spec.BackendRefs[0].SvcNsName = types.NamespacedName{}
							expRouteTR1.Spec.BackendRefs[0].Weight = 0

							expGraph.ListenerSets = map[types.NamespacedName]*graph.ListenerSet{
								{Namespace: ls1.Namespace, Name: ls1.Name}: {
									Source:  ls1,
									Gateway: gw1,
									Conditions: []conditions.Condition{conditions.NewListenerSetParentNotAccepted("Parent Gateway test/gateway-1" +
										" is not accepted")},
									Valid: false,
								},
							}

							processAndValidateGraph(expGraph, upsertEventBatch(gw1))
						})
					})
				})
			})
			When("the GatewayClass is upserted", func() {
				It("returns updated graph", func() {
					// No ref grant exists yet for gw1
					// so the listener is not valid, but still attachable
					gw := expGraph.Gateways[types.NamespacedName{Namespace: "test", Name: "gateway-1"}]
					listener443 := getListenerByName(gw, httpsListenerName)
					listener443.Valid = false
					listener443.ResolvedSecrets = nil
					listener443.Conditions = conditions.NewListenerRefNotPermitted(
						"Certificate ref to secret cert-ns/different-ns-tls-secret not permitted by any ReferenceGrant",
					)
					expAttachment80 := &graph.ParentRefAttachmentStatus{
						Listeners: []graph.ListenerAttachmentStatus{{
							Key: graph.CreateParentRefListenerKey(
								client.ObjectKeyFromObject(gw1),
								httpListenerName,
							),
							AcceptedHostnames: []string{"foo.example.com"},
							Port:              80,
						}},
						Attached: true,
					}

					expAttachment443 := &graph.ParentRefAttachmentStatus{
						Listeners: []graph.ListenerAttachmentStatus{{
							Key: graph.CreateParentRefListenerKey(
								client.ObjectKeyFromObject(gw1),
								httpsListenerName,
							),
							AcceptedHostnames: []string{"foo.example.com"},
							Port:              443,
						}},
						Attached: true,
					}

					listener80 := getListenerByName(gw, httpListenerName)
					listener80.Routes[httpRouteKey1].ParentRefs[0].Attachment = expAttachment80
					listener443.Routes[httpRouteKey1].ParentRefs[1].Attachment = expAttachment443
					listener80.Routes[grpcRouteKey1].ParentRefs[0].Attachment = expAttachment80
					listener443.Routes[grpcRouteKey1].ParentRefs[1].Attachment = expAttachment443

					// no ref grant exists yet for hr1
					expGraph.Routes[httpRouteKey1].Conditions = []conditions.Condition{
						conditions.NewRouteBackendRefRefNotPermitted(
							"spec.rules[0].backendRefs[0].namespace: Forbidden: Backend ref to Service " +
								"service-ns/service not permitted by any ReferenceGrant",
						),
						conditions.NewRouteInvalidListener(),
					}
					expGraph.Routes[httpRouteKey1].ParentRefs[0].Attachment = expAttachment80
					expGraph.Routes[httpRouteKey1].ParentRefs[1].Attachment = expAttachment443

					// no ref grant exists yet for gr1
					expGraph.Routes[grpcRouteKey1].Conditions = []conditions.Condition{
						conditions.NewRouteBackendRefRefNotPermitted(
							"spec.rules[0].backendRefs[0].namespace: Forbidden: Backend ref to Service " +
								"grpc-service-ns/grpc-service not permitted by any ReferenceGrant",
						),
						conditions.NewRouteInvalidListener(),
					}
					expGraph.Routes[grpcRouteKey1].ParentRefs[0].Attachment = expAttachment80
					expGraph.Routes[grpcRouteKey1].ParentRefs[1].Attachment = expAttachment443

					// no ref grant exists yet for tr1
					expGraph.L4Routes[trKey1].Conditions = []conditions.Condition{
						conditions.NewRouteBackendRefRefNotPermitted(
							"spec.rules[0].backendRefs[0].namespace: Forbidden: Backend ref to Service " +
								"tls-service-ns/tls-service not permitted by any ReferenceGrant",
						),
					}

					expGraph.ReferencedSecrets = nil
					expGraph.ReferencedServices = nil

					expRouteHR1.Spec.Rules[0].BackendRefs[0].SvcNsName = types.NamespacedName{}
					expRouteGR1.Spec.Rules[0].BackendRefs[0].SvcNsName = types.NamespacedName{}
					expRouteTR1.Spec.BackendRefs[0].SvcNsName = types.NamespacedName{}
					expRouteTR1.Spec.BackendRefs[0].Weight = 0

					processAndValidateGraph(expGraph, upsertEventBatch(gc))
				})
			})
			When("the ReferenceGrant allowing the Gateway to reference its Secret is upserted", func() {
				It("returns updated graph", func() {
					// no ref grant exists yet for hr1
					expGraph.Routes[httpRouteKey1].Conditions = []conditions.Condition{
						conditions.NewRouteBackendRefRefNotPermitted(
							"spec.rules[0].backendRefs[0].namespace: Forbidden: Backend ref to Service " +
								"service-ns/service not permitted by any ReferenceGrant",
						),
					}

					// no ref grant exists yet for gr1
					expGraph.Routes[grpcRouteKey1].Conditions = []conditions.Condition{
						conditions.NewRouteBackendRefRefNotPermitted(
							"spec.rules[0].backendRefs[0].namespace: Forbidden: Backend ref to Service " +
								"grpc-service-ns/grpc-service not permitted by any ReferenceGrant",
						),
					}

					// no ref grant exists yet for tr1
					expGraph.L4Routes[trKey1].Conditions = []conditions.Condition{
						conditions.NewRouteBackendRefRefNotPermitted(
							"spec.rules[0].backendRefs[0].namespace: Forbidden: Backend ref to Service " +
								"tls-service-ns/tls-service not permitted by any ReferenceGrant",
						),
					}

					expGraph.ReferencedSecrets[client.ObjectKeyFromObject(diffNsTLSSecret)] = &secrets.Secret{
						Source: diffNsTLSSecret,
						CertBundle: secrets.NewCertificateBundle(
							types.NamespacedName{Namespace: diffNsTLSSecret.Namespace, Name: diffNsTLSSecret.Name},
							"Secret",
							&secrets.Certificate{
								TLSCert:       cert,
								TLSPrivateKey: key,
							},
						),
					}

					expGraph.ReferencedServices = nil
					expRouteHR1.Spec.Rules[0].BackendRefs[0].SvcNsName = types.NamespacedName{}
					expRouteGR1.Spec.Rules[0].BackendRefs[0].SvcNsName = types.NamespacedName{}
					expRouteTR1.Spec.BackendRefs[0].SvcNsName = types.NamespacedName{}
					expRouteTR1.Spec.BackendRefs[0].Weight = 0

					processAndValidateGraph(expGraph, upsertEventBatch(secretRefGrant))
				})
			})
			When("the ReferenceGrant allowing the hr1 to reference the Service in different ns is upserted", func() {
				It("returns updated graph", func() {
					// no ref grant exists yet for gr1
					expGraph.Routes[grpcRouteKey1].Conditions = []conditions.Condition{
						conditions.NewRouteBackendRefRefNotPermitted(
							"spec.rules[0].backendRefs[0].namespace: Forbidden: Backend ref to Service " +
								"grpc-service-ns/grpc-service not permitted by any ReferenceGrant",
						),
					}
					delete(expGraph.ReferencedServices, refGRPCSvc)
					expRouteGR1.Spec.Rules[0].BackendRefs[0].SvcNsName = types.NamespacedName{}

					// no ref grant exists yet for tr1
					expGraph.L4Routes[trKey1].Conditions = []conditions.Condition{
						conditions.NewRouteBackendRefRefNotPermitted(
							"spec.rules[0].backendRefs[0].namespace: Forbidden: Backend ref to Service " +
								"tls-service-ns/tls-service not permitted by any ReferenceGrant",
						),
					}
					delete(expGraph.ReferencedServices, refTLSSvc)
					expRouteTR1.Spec.BackendRefs[0].SvcNsName = types.NamespacedName{}
					expRouteTR1.Spec.BackendRefs[0].Weight = 0

					expGraph.ReferencedSecrets[client.ObjectKeyFromObject(diffNsTLSSecret)] = &secrets.Secret{
						Source: diffNsTLSSecret,
						CertBundle: secrets.NewCertificateBundle(
							types.NamespacedName{Namespace: diffNsTLSSecret.Namespace, Name: diffNsTLSSecret.Name},
							"Secret",
							&secrets.Certificate{
								TLSCert:       cert,
								TLSPrivateKey: key,
							},
						),
					}

					processAndValidateGraph(expGraph, upsertEventBatch(hrServiceRefGrant))
				})
			})
			When("the ReferenceGrant allowing the gr1 to reference the Service in different ns is upserted", func() {
				It("returns updated graph", func() {
					// no ref grant exists yet for tr1
					expGraph.L4Routes[trKey1].Conditions = []conditions.Condition{
						conditions.NewRouteBackendRefRefNotPermitted(
							"spec.rules[0].backendRefs[0].namespace: Forbidden: Backend ref to Service " +
								"tls-service-ns/tls-service not permitted by any ReferenceGrant",
						),
					}
					delete(expGraph.ReferencedServices, types.NamespacedName{Namespace: "tls-service-ns", Name: "tls-service"})
					expRouteTR1.Spec.BackendRefs[0].SvcNsName = types.NamespacedName{}
					expRouteTR1.Spec.BackendRefs[0].Weight = 0

					expGraph.ReferencedSecrets[client.ObjectKeyFromObject(diffNsTLSSecret)] = &secrets.Secret{
						Source: diffNsTLSSecret,
						CertBundle: secrets.NewCertificateBundle(
							types.NamespacedName{Namespace: diffNsTLSSecret.Namespace, Name: diffNsTLSSecret.Name},
							"Secret",
							&secrets.Certificate{
								TLSCert:       cert,
								TLSPrivateKey: key,
							},
						),
					}

					processAndValidateGraph(expGraph, upsertEventBatch(grServiceRefGrant))
				})
			})
			When("the ReferenceGrant allowing the tr1 to reference the Service in different ns is upserted", func() {
				It("returns updated graph", func() {
					expGraph.ReferencedSecrets[client.ObjectKeyFromObject(diffNsTLSSecret)] = &secrets.Secret{
						Source:     diffNsTLSSecret,
						CertBundle: diffNsTLSCert,
					}
					processAndValidateGraph(expGraph, upsertEventBatch(trServiceRefGrant))
				})
			})
			When("the Gateway API CRD with bundle version annotation change is processed", func() {
				It("returns updated graph", func() {
					expGraph.ReferencedSecrets[client.ObjectKeyFromObject(diffNsTLSSecret)] = &secrets.Secret{
						Source:     diffNsTLSSecret,
						CertBundle: diffNsTLSCert,
					}

					expGraph.GatewayClass.Conditions = conditions.NewGatewayClassSupportedVersionBestEffort(
						consts.BundleVersion,
					)
					expGraph.GatewayClass.BestEffort = true

					processAndValidateGraph(expGraph, upsertEventBatch(gatewayAPICRDUpdated))
				})
			})
			When("the Gateway API CRD without bundle version annotation change is processed", func() {
				It("returns nil graph", func() {
					gatewayAPICRDSameVersion := gatewayAPICRDUpdated.DeepCopy()

					expGraph.ReferencedSecrets[client.ObjectKeyFromObject(diffNsTLSSecret)] = &secrets.Secret{
						Source:     diffNsTLSSecret,
						CertBundle: diffNsTLSCert,
					}

					expGraph.GatewayClass.Conditions = conditions.NewGatewayClassSupportedVersionBestEffort(
						consts.BundleVersion,
					)
					expGraph.GatewayClass.BestEffort = true

					graphCfg := processor.Process(context.Background(), logr.Discard(), upsertEventBatch(gatewayAPICRDSameVersion))
					Expect(graphCfg).To(BeNil())
					Expect(helpers.Diff(expGraph, processor.GetLatestGraph())).To(BeEmpty())
				})
			})
			When("the Gateway API CRD with bundle version annotation change is processed", func() {
				It("returns updated graph", func() {
					// change back to supported version
					expGraph.ReferencedSecrets[client.ObjectKeyFromObject(diffNsTLSSecret)] = &secrets.Secret{
						Source:     diffNsTLSSecret,
						CertBundle: diffNsTLSCert,
					}

					// Reset conditions and BestEffort flag back to normal (supported version)
					expGraph.GatewayClass.Conditions = nil
					expGraph.GatewayClass.BestEffort = false

					processAndValidateGraph(expGraph, upsertEventBatch(gatewayAPICRD))
				})
			})
			When("the first HTTPRoute update with a generation changed is processed", func() {
				It("returns populated graph", func() {
					gw := expGraph.Gateways[types.NamespacedName{Namespace: "test", Name: "gateway-1"}]
					listener443 := getListenerByName(gw, httpsListenerName)
					listener443.Routes[httpRouteKey1].Source.SetGeneration(hr1Updated.Generation)

					listener80 := getListenerByName(gw, httpListenerName)
					listener80.Routes[httpRouteKey1].Source.SetGeneration(hr1Updated.Generation)
					expGraph.ReferencedSecrets[client.ObjectKeyFromObject(diffNsTLSSecret)] = &secrets.Secret{
						Source:     diffNsTLSSecret,
						CertBundle: diffNsTLSCert,
					}

					processAndValidateGraph(expGraph, upsertEventBatch(hr1Updated))
				},
				)
			})
			When("the first GRPCRoute update with a generation changed is processed", func() {
				It("returns populated graph", func() {
					gw := expGraph.Gateways[types.NamespacedName{Namespace: "test", Name: "gateway-1"}]
					listener443 := getListenerByName(gw, httpsListenerName)
					listener443.Routes[grpcRouteKey1].Source.SetGeneration(gr1Updated.Generation)

					listener80 := getListenerByName(gw, httpListenerName)
					listener80.Routes[grpcRouteKey1].Source.SetGeneration(gr1Updated.Generation)
					expGraph.ReferencedSecrets[client.ObjectKeyFromObject(diffNsTLSSecret)] = &secrets.Secret{
						Source:     diffNsTLSSecret,
						CertBundle: diffNsTLSCert,
					}

					processAndValidateGraph(expGraph, upsertEventBatch(gr1Updated))
				})
			})
			When("the first TLSRoute update with a generation changed is processed", func() {
				It("returns populated graph", func() {
					gw := expGraph.Gateways[types.NamespacedName{Namespace: "test", Name: "gateway-1"}]
					tlsListener := getListenerByName(gw, tlsListenerName)
					tlsListener.L4Routes[trKey1].Source.SetGeneration(tr1Updated.Generation)

					expGraph.ReferencedSecrets[client.ObjectKeyFromObject(diffNsTLSSecret)] = &secrets.Secret{
						Source:     diffNsTLSSecret,
						CertBundle: diffNsTLSCert,
					}

					processAndValidateGraph(expGraph, upsertEventBatch(tr1Updated))
				})
			})
			When("the first ListenerSet update with a generation changed is processed", func() {
				It("returns updated graph", func() {
					expGraph.ListenerSets[types.NamespacedName{
						Namespace: ls1.Namespace,
						Name:      ls1.Name,
					}].Source.SetGeneration(ls1Updated.Generation)

					expGraph.ReferencedSecrets[client.ObjectKeyFromObject(diffNsTLSSecret)] = &secrets.Secret{
						Source:     diffNsTLSSecret,
						CertBundle: diffNsTLSCert,
					}
					processAndValidateGraph(expGraph, upsertEventBatch(ls1Updated))
				})
			})
			When("the first Gateway update with a generation changed is processed", func() {
				It("returns populated graph", func() {
					gw := expGraph.Gateways[types.NamespacedName{Namespace: "test", Name: "gateway-1"}]
					gw.Source.Generation = gw1Updated.Generation
					expGraph.ReferencedSecrets[client.ObjectKeyFromObject(diffNsTLSSecret)] = &secrets.Secret{
						Source:     diffNsTLSSecret,
						CertBundle: diffNsTLSCert,
					}

					processAndValidateGraph(expGraph, upsertEventBatch(gw1Updated))
				})
			})
			When("the GatewayClass update with generation change is processed", func() {
				It("returns populated graph", func() {
					expGraph.GatewayClass.Source.Generation = gcUpdated.Generation
					expGraph.ReferencedSecrets[client.ObjectKeyFromObject(diffNsTLSSecret)] = &secrets.Secret{
						Source:     diffNsTLSSecret,
						CertBundle: diffNsTLSCert,
					}

					processAndValidateGraph(expGraph, upsertEventBatch(gcUpdated))
				})
			})
			When("the different namespace TLS secret is upserted again", func() {
				It("returns populated graph", func() {
					expGraph.ReferencedSecrets[client.ObjectKeyFromObject(diffNsTLSSecret)] = &secrets.Secret{
						Source:     diffNsTLSSecret,
						CertBundle: diffNsTLSCert,
					}

					processAndValidateGraph(expGraph, upsertEventBatch(diffNsTLSSecret))
				})
			})
			When("no changes are captured", func() {
				It("returns nil graph", func() {
					expGraph.ReferencedSecrets[client.ObjectKeyFromObject(diffNsTLSSecret)] = &secrets.Secret{
						Source:     diffNsTLSSecret,
						CertBundle: diffNsTLSCert,
					}

					graphCfg := processor.Process(context.Background(), logr.Discard(), nil)
					Expect(graphCfg).To(BeNil())
					Expect(helpers.Diff(expGraph, processor.GetLatestGraph())).To(BeEmpty())
				})
			})
			When("the same namespace TLS Secret is upserted", func() {
				It("returns nil graph", func() {
					expGraph.ReferencedSecrets[client.ObjectKeyFromObject(diffNsTLSSecret)] = &secrets.Secret{
						Source:     diffNsTLSSecret,
						CertBundle: diffNsTLSCert,
					}

					graphCfg := processor.Process(context.Background(), logr.Discard(), upsertEventBatch(sameNsTLSSecret))
					Expect(graphCfg).To(BeNil())
					Expect(helpers.Diff(expGraph, processor.GetLatestGraph())).To(BeEmpty())
				})
			})
			When("the second Gateway is upserted", func() {
				It("returns populated graph with second gateway", func() {
					processAndValidateGraph(expGraph2, upsertEventBatch(gw2))
				})
			})
			When("the second HTTPRoute is upserted", func() {
				It("returns populated graph", func() {
					expGraph2.ReferencedSecrets[client.ObjectKeyFromObject(diffNsTLSSecret)] = &secrets.Secret{
						Source:     diffNsTLSSecret,
						CertBundle: diffNsTLSCert,
					}

					gw2NSName := client.ObjectKeyFromObject(gw2)
					gw := expGraph2.Gateways[gw2NSName]

					listener80 := getListenerByName(gw, httpListenerName)
					listener80.Routes = map[graph.RouteKey]*graph.L7Route{
						httpRouteKey2: expRouteHR2,
					}

					listener443 := getListenerByName(gw, httpsListenerName)
					listener443.Routes = map[graph.RouteKey]*graph.L7Route{
						httpRouteKey2: expRouteHR2,
					}

					expGraph2.Routes = map[graph.RouteKey]*graph.L7Route{
						httpRouteKey2: expRouteHR2,
						httpRouteKey1: expRouteHR1,
						grpcRouteKey1: expRouteGR1,
					}

					expGraph2.ReferencedServices[refSvc].GatewayNsNames[gw2NSName] = struct{}{}

					processAndValidateGraph(expGraph2, upsertEventBatch(hr2))
				})
			})
			When("the second GRPCRoute is upserted", func() {
				It("returns populated graph", func() {
					gw2NSName := client.ObjectKeyFromObject(gw2)
					gw := expGraph2.Gateways[gw2NSName]

					listener80 := getListenerByName(gw, httpListenerName)
					listener80.Routes = map[graph.RouteKey]*graph.L7Route{
						httpRouteKey2: expRouteHR2,
						grpcRouteKey2: expRouteGR2,
					}

					listener443 := getListenerByName(gw, httpsListenerName)
					listener443.Routes = map[graph.RouteKey]*graph.L7Route{
						httpRouteKey2: expRouteHR2,
						grpcRouteKey2: expRouteGR2,
					}

					expGraph2.Routes = map[graph.RouteKey]*graph.L7Route{
						httpRouteKey2: expRouteHR2,
						httpRouteKey1: expRouteHR1,
						grpcRouteKey1: expRouteGR1,
						grpcRouteKey2: expRouteGR2,
					}

					expGraph2.ReferencedServices[refSvc].GatewayNsNames[gw2NSName] = struct{}{}
					expGraph2.ReferencedServices[refGRPCSvc].GatewayNsNames[gw2NSName] = struct{}{}

					processAndValidateGraph(expGraph2, upsertEventBatch(gr2))
				})
			})
			When("the second TLSRoute is upserted", func() {
				It("returns populated graph", func() {
					gw2NSName := client.ObjectKeyFromObject(gw2)
					gw := expGraph2.Gateways[gw2NSName]

					listener80 := getListenerByName(gw, httpListenerName)
					listener80.Routes = map[graph.RouteKey]*graph.L7Route{
						httpRouteKey2: expRouteHR2,
						grpcRouteKey2: expRouteGR2,
					}

					listener443 := getListenerByName(gw, httpsListenerName)
					listener443.Routes = map[graph.RouteKey]*graph.L7Route{
						httpRouteKey2: expRouteHR2,
						grpcRouteKey2: expRouteGR2,
					}

					tlsListener := getListenerByName(gw, tlsListenerName)
					tlsListener.L4Routes = map[graph.L4RouteKey]*graph.L4Route{
						trKey2: expRouteTR2,
					}

					expGraph2.Routes = map[graph.RouteKey]*graph.L7Route{
						httpRouteKey2: expRouteHR2,
						httpRouteKey1: expRouteHR1,
						grpcRouteKey1: expRouteGR1,
						grpcRouteKey2: expRouteGR2,
					}

					expGraph2.L4Routes = map[graph.L4RouteKey]*graph.L4Route{
						trKey1: expRouteTR1,
						trKey2: expRouteTR2,
					}

					expGraph2.ReferencedServices[refSvc].GatewayNsNames[gw2NSName] = struct{}{}
					expGraph2.ReferencedServices[refGRPCSvc].GatewayNsNames[gw2NSName] = struct{}{}
					expGraph2.ReferencedServices[refTLSSvc].GatewayNsNames[gw2NSName] = struct{}{}

					processAndValidateGraph(expGraph2, upsertEventBatch(tr2))
				})
			})
			When("the second ListenerSet is upserted", func() {
				It("triggers a change", func() {
					gw2NSName := client.ObjectKeyFromObject(gw2)
					gw := expGraph2.Gateways[gw2NSName]

					listener80 := getListenerByName(gw, httpListenerName)
					listener80.Routes = map[graph.RouteKey]*graph.L7Route{
						httpRouteKey2: expRouteHR2,
						grpcRouteKey2: expRouteGR2,
					}

					listener443 := getListenerByName(gw, httpsListenerName)
					listener443.Routes = map[graph.RouteKey]*graph.L7Route{
						httpRouteKey2: expRouteHR2,
						grpcRouteKey2: expRouteGR2,
					}

					tlsListener := getListenerByName(gw, tlsListenerName)
					tlsListener.L4Routes = map[graph.L4RouteKey]*graph.L4Route{
						trKey2: expRouteTR2,
					}

					expGraph2.Routes = map[graph.RouteKey]*graph.L7Route{
						httpRouteKey2: expRouteHR2,
						httpRouteKey1: expRouteHR1,
						grpcRouteKey1: expRouteGR1,
						grpcRouteKey2: expRouteGR2,
					}

					expGraph2.L4Routes = map[graph.L4RouteKey]*graph.L4Route{
						trKey1: expRouteTR1,
						trKey2: expRouteTR2,
					}

					expGraph2.ReferencedServices[refSvc].GatewayNsNames[gw2NSName] = struct{}{}
					expGraph2.ReferencedServices[refGRPCSvc].GatewayNsNames[gw2NSName] = struct{}{}
					expGraph2.ReferencedServices[refTLSSvc].GatewayNsNames[gw2NSName] = struct{}{}

					expGraph2.ListenerSets[types.NamespacedName{Namespace: ls2.Namespace, Name: ls2.Name}] = &graph.ListenerSet{
						Source:  ls2,
						Gateway: gw2,
						Conditions: []conditions.Condition{conditions.NewListenerSetNotAllowed("ListenerSet is not allowed by parent" +
							" Gateway test/gateway-2 AllowedListeners configuration")},
						Valid: false,
					}

					processAndValidateGraph(expGraph2, upsertEventBatch(ls2))
				})
			})
			When("the first Gateway is deleted", func() {
				It("returns updated graph", func() {
					// gateway 2 only remains;
					expGraph2.Gateways = map[types.NamespacedName]*graph.Gateway{
						{Namespace: "test", Name: "gateway-2"}: {
							Source: gw2,
							Listeners: []*graph.Listener{
								{
									Name:        httpListenerName,
									GatewayName: client.ObjectKeyFromObject(gw2),
									Source:      gw2.Spec.Listeners[0],
									Valid:       true,
									Attachable:  true,
									Routes:      map[graph.RouteKey]*graph.L7Route{},
									L4Routes:    map[graph.L4RouteKey]*graph.L4Route{},
									SupportedKinds: []v1.RouteGroupKind{
										{Kind: v1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.GRPCRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.MCPRoute), Group: helpers.GetPointer[v1.Group](ngfAPIv1alpha1.GroupName)},
									},
								},
								{
									Name:            httpsListenerName,
									GatewayName:     client.ObjectKeyFromObject(gw2),
									Source:          gw2.Spec.Listeners[1],
									Valid:           true,
									Attachable:      true,
									Routes:          map[graph.RouteKey]*graph.L7Route{},
									L4Routes:        map[graph.L4RouteKey]*graph.L4Route{},
									ResolvedSecrets: []types.NamespacedName{client.ObjectKeyFromObject(sameNsTLSSecret)},
									SupportedKinds: []v1.RouteGroupKind{
										{Kind: v1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.GRPCRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.MCPRoute), Group: helpers.GetPointer[v1.Group](ngfAPIv1alpha1.GroupName)},
									},
								},
								{
									Name:        tlsListenerName,
									GatewayName: client.ObjectKeyFromObject(gw2),
									Source:      gw2.Spec.Listeners[2],
									Valid:       true,
									Attachable:  true,
									Routes:      map[graph.RouteKey]*graph.L7Route{},
									L4Routes:    map[graph.L4RouteKey]*graph.L4Route{},
									SupportedKinds: []v1.RouteGroupKind{
										{Kind: v1.Kind(kinds.TLSRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
									},
								},
							},
							Valid: true,
							DeploymentName: types.NamespacedName{
								Namespace: "test",
								Name:      "gateway-2-test-class",
							},
						},
					}

					gw := expGraph2.Gateways[types.NamespacedName{Namespace: "test", Name: "gateway-2"}]

					listener80 := getListenerByName(gw, httpListenerName)
					listener80.Routes = map[graph.RouteKey]*graph.L7Route{
						httpRouteKey2: expRouteHR2,
						grpcRouteKey2: expRouteGR2,
					}

					listener443 := getListenerByName(gw, httpsListenerName)
					listener443.Routes = map[graph.RouteKey]*graph.L7Route{
						httpRouteKey2: expRouteHR2,
						grpcRouteKey2: expRouteGR2,
					}

					tlsListener := getListenerByName(gw, tlsListenerName)
					tlsListener.L4Routes = map[graph.L4RouteKey]*graph.L4Route{
						trKey2: expRouteTR2,
					}

					expGraph2.Routes = map[graph.RouteKey]*graph.L7Route{
						httpRouteKey2: expRouteHR2,
						grpcRouteKey2: expRouteGR2,
					}

					expGraph2.L4Routes = map[graph.L4RouteKey]*graph.L4Route{
						trKey2: expRouteTR2,
					}

					expGraph2.ReferencedServices = map[types.NamespacedName]*graph.ReferencedService{
						refSvc: {
							GatewayNsNames: map[types.NamespacedName]struct{}{
								{Namespace: "test", Name: "gateway-2"}: {},
							},
						},
						refTLSSvc: {
							GatewayNsNames: map[types.NamespacedName]struct{}{
								{Namespace: "test", Name: "gateway-2"}: {},
							},
						},
						refGRPCSvc: {
							GatewayNsNames: map[types.NamespacedName]struct{}{
								{Namespace: "test", Name: "gateway-2"}: {},
							},
						},
					}
					expGraph2.ReferencedSecrets = map[types.NamespacedName]*secrets.Secret{
						client.ObjectKeyFromObject(sameNsTLSSecret): {
							Source:     sameNsTLSSecret,
							CertBundle: sameNsTLSCert,
						},
					}
					expGraph2.ListenerSets = map[types.NamespacedName]*graph.ListenerSet{
						{Namespace: ls2.Namespace, Name: ls2.Name}: {
							Source:  ls2,
							Gateway: gw2,
							Conditions: []conditions.Condition{conditions.NewListenerSetNotAllowed("ListenerSet is not allowed by parent" +
								" Gateway test/gateway-2 AllowedListeners configuration")},
							Valid: false,
						},
					}

					processAndValidateGraph(expGraph2, deleteEventBatch(deleteBatchEntry{
						obj:    &v1.Gateway{},
						nsname: types.NamespacedName{Namespace: "test", Name: "gateway-1"},
					}))
				})
			})
			When("the second HTTPRoute is deleted", func() {
				It("returns updated graph", func() {
					// gateway 2 only remains;
					expGraph2.Gateways = map[types.NamespacedName]*graph.Gateway{
						{Namespace: "test", Name: "gateway-2"}: {
							Source: gw2,
							Listeners: []*graph.Listener{
								{
									Name:        httpListenerName,
									GatewayName: client.ObjectKeyFromObject(gw2),
									Source:      gw2.Spec.Listeners[0],
									Valid:       true,
									Attachable:  true,
									Routes:      map[graph.RouteKey]*graph.L7Route{},
									L4Routes:    map[graph.L4RouteKey]*graph.L4Route{},
									SupportedKinds: []v1.RouteGroupKind{
										{Kind: v1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.GRPCRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.MCPRoute), Group: helpers.GetPointer[v1.Group](ngfAPIv1alpha1.GroupName)},
									},
								},
								{
									Name:            httpsListenerName,
									GatewayName:     client.ObjectKeyFromObject(gw2),
									Source:          gw2.Spec.Listeners[1],
									Valid:           true,
									Attachable:      true,
									Routes:          map[graph.RouteKey]*graph.L7Route{},
									L4Routes:        map[graph.L4RouteKey]*graph.L4Route{},
									ResolvedSecrets: []types.NamespacedName{client.ObjectKeyFromObject(sameNsTLSSecret)},
									SupportedKinds: []v1.RouteGroupKind{
										{Kind: v1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.GRPCRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.MCPRoute), Group: helpers.GetPointer[v1.Group](ngfAPIv1alpha1.GroupName)},
									},
								},
								{
									Name:        tlsListenerName,
									GatewayName: client.ObjectKeyFromObject(gw2),
									Source:      gw2.Spec.Listeners[2],
									Valid:       true,
									Attachable:  true,
									Routes:      map[graph.RouteKey]*graph.L7Route{},
									L4Routes:    map[graph.L4RouteKey]*graph.L4Route{},
									SupportedKinds: []v1.RouteGroupKind{
										{Kind: v1.Kind(kinds.TLSRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
									},
								},
							},
							Valid: true,
							DeploymentName: types.NamespacedName{
								Namespace: "test",
								Name:      "gateway-2-test-class",
							},
						},
					}

					gw := expGraph2.Gateways[types.NamespacedName{Namespace: "test", Name: "gateway-2"}]

					listener80 := getListenerByName(gw, httpListenerName)
					listener80.Routes = map[graph.RouteKey]*graph.L7Route{
						grpcRouteKey2: expRouteGR2,
					}

					listener443 := getListenerByName(gw, httpsListenerName)
					listener443.Routes = map[graph.RouteKey]*graph.L7Route{
						grpcRouteKey2: expRouteGR2,
					}

					tlsListener := getListenerByName(gw, tlsListenerName)
					tlsListener.L4Routes = map[graph.L4RouteKey]*graph.L4Route{
						trKey2: expRouteTR2,
					}

					expGraph2.Routes = map[graph.RouteKey]*graph.L7Route{
						grpcRouteKey2: expRouteGR2,
					}

					expGraph2.L4Routes = map[graph.L4RouteKey]*graph.L4Route{
						trKey2: expRouteTR2,
					}

					expGraph2.ReferencedServices = map[types.NamespacedName]*graph.ReferencedService{
						refTLSSvc: {
							GatewayNsNames: map[types.NamespacedName]struct{}{
								{Namespace: "test", Name: "gateway-2"}: {},
							},
						},
						refGRPCSvc: {
							GatewayNsNames: map[types.NamespacedName]struct{}{
								{Namespace: "test", Name: "gateway-2"}: {},
							},
						},
					}
					expGraph2.ReferencedSecrets = map[types.NamespacedName]*secrets.Secret{
						client.ObjectKeyFromObject(sameNsTLSSecret): {
							Source:     sameNsTLSSecret,
							CertBundle: sameNsTLSCert,
						},
					}

					expGraph2.ListenerSets = map[types.NamespacedName]*graph.ListenerSet{
						{Namespace: ls2.Namespace, Name: ls2.Name}: {
							Source:  ls2,
							Gateway: gw2,
							Conditions: []conditions.Condition{conditions.NewListenerSetNotAllowed("ListenerSet is not allowed by parent" +
								" Gateway test/gateway-2 AllowedListeners configuration")},
							Valid: false,
						},
					}

					processAndValidateGraph(expGraph2, deleteEventBatch(deleteBatchEntry{
						obj:    &v1.HTTPRoute{},
						nsname: types.NamespacedName{Namespace: "test", Name: "hr-2"},
					}))
				})
			})
			When("the second GRPCRoute is deleted", func() {
				It("returns updated graph", func() {
					// gateway 2 only remains;
					expGraph2.Gateways = map[types.NamespacedName]*graph.Gateway{
						{Namespace: "test", Name: "gateway-2"}: {
							Source: gw2,
							Listeners: []*graph.Listener{
								{
									Name:        httpListenerName,
									GatewayName: client.ObjectKeyFromObject(gw2),
									Source:      gw2.Spec.Listeners[0],
									Valid:       true,
									Attachable:  true,
									Routes:      map[graph.RouteKey]*graph.L7Route{},
									L4Routes:    map[graph.L4RouteKey]*graph.L4Route{},
									SupportedKinds: []v1.RouteGroupKind{
										{Kind: v1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.GRPCRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.MCPRoute), Group: helpers.GetPointer[v1.Group](ngfAPIv1alpha1.GroupName)},
									},
								},
								{
									Name:            httpsListenerName,
									GatewayName:     client.ObjectKeyFromObject(gw2),
									Source:          gw2.Spec.Listeners[1],
									Valid:           true,
									Attachable:      true,
									Routes:          map[graph.RouteKey]*graph.L7Route{},
									L4Routes:        map[graph.L4RouteKey]*graph.L4Route{},
									ResolvedSecrets: []types.NamespacedName{client.ObjectKeyFromObject(sameNsTLSSecret)},
									SupportedKinds: []v1.RouteGroupKind{
										{Kind: v1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.GRPCRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.MCPRoute), Group: helpers.GetPointer[v1.Group](ngfAPIv1alpha1.GroupName)},
									},
								},
								{
									Name:        tlsListenerName,
									GatewayName: client.ObjectKeyFromObject(gw2),
									Source:      gw2.Spec.Listeners[2],
									Valid:       true,
									Attachable:  true,
									Routes:      map[graph.RouteKey]*graph.L7Route{},
									L4Routes:    map[graph.L4RouteKey]*graph.L4Route{},
									SupportedKinds: []v1.RouteGroupKind{
										{Kind: v1.Kind(kinds.TLSRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
									},
								},
							},
							Valid: true,
							DeploymentName: types.NamespacedName{
								Namespace: "test",
								Name:      "gateway-2-test-class",
							},
						},
					}

					gw := expGraph2.Gateways[types.NamespacedName{Namespace: "test", Name: "gateway-2"}]

					listener80 := getListenerByName(gw, httpListenerName)
					listener80.Routes = map[graph.RouteKey]*graph.L7Route{}

					listener443 := getListenerByName(gw, httpsListenerName)
					listener443.Routes = map[graph.RouteKey]*graph.L7Route{}

					tlsListener := getListenerByName(gw, tlsListenerName)
					tlsListener.L4Routes = map[graph.L4RouteKey]*graph.L4Route{
						trKey2: expRouteTR2,
					}

					expGraph2.Routes = map[graph.RouteKey]*graph.L7Route{}

					expGraph2.L4Routes = map[graph.L4RouteKey]*graph.L4Route{
						trKey2: expRouteTR2,
					}

					expGraph2.ReferencedServices = map[types.NamespacedName]*graph.ReferencedService{
						refTLSSvc: {
							GatewayNsNames: map[types.NamespacedName]struct{}{
								{Namespace: "test", Name: "gateway-2"}: {},
							},
						},
					}
					expGraph2.ReferencedSecrets = map[types.NamespacedName]*secrets.Secret{
						client.ObjectKeyFromObject(sameNsTLSSecret): {
							Source:     sameNsTLSSecret,
							CertBundle: sameNsTLSCert,
						},
					}

					expGraph2.ListenerSets = map[types.NamespacedName]*graph.ListenerSet{
						{Namespace: ls2.Namespace, Name: ls2.Name}: {
							Source:  ls2,
							Gateway: gw2,
							Conditions: []conditions.Condition{conditions.NewListenerSetNotAllowed("ListenerSet is not allowed by parent" +
								" Gateway test/gateway-2 AllowedListeners configuration")},
							Valid: false,
						},
					}

					processAndValidateGraph(expGraph2, deleteEventBatch(deleteBatchEntry{
						obj:    &v1.GRPCRoute{},
						nsname: types.NamespacedName{Namespace: "test", Name: "gr-2"},
					}))
				})
			})
			When("the second TLSRoute is deleted", func() {
				It("returns updated graph", func() {
					// gateway 2 only remains;
					expGraph2.Gateways = map[types.NamespacedName]*graph.Gateway{
						{Namespace: "test", Name: "gateway-2"}: {
							Source: gw2,
							Listeners: []*graph.Listener{
								{
									Name:        httpListenerName,
									GatewayName: client.ObjectKeyFromObject(gw2),
									Source:      gw2.Spec.Listeners[0],
									Valid:       true,
									Attachable:  true,
									Routes:      map[graph.RouteKey]*graph.L7Route{},
									L4Routes:    map[graph.L4RouteKey]*graph.L4Route{},
									SupportedKinds: []v1.RouteGroupKind{
										{Kind: v1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.GRPCRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.MCPRoute), Group: helpers.GetPointer[v1.Group](ngfAPIv1alpha1.GroupName)},
									},
								},
								{
									Name:            httpsListenerName,
									GatewayName:     client.ObjectKeyFromObject(gw2),
									Source:          gw2.Spec.Listeners[1],
									Valid:           true,
									Attachable:      true,
									Routes:          map[graph.RouteKey]*graph.L7Route{},
									L4Routes:        map[graph.L4RouteKey]*graph.L4Route{},
									ResolvedSecrets: []types.NamespacedName{client.ObjectKeyFromObject(sameNsTLSSecret)},
									SupportedKinds: []v1.RouteGroupKind{
										{Kind: v1.Kind(kinds.HTTPRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.GRPCRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
										{Kind: v1.Kind(kinds.MCPRoute), Group: helpers.GetPointer[v1.Group](ngfAPIv1alpha1.GroupName)},
									},
								},
								{
									Name:        tlsListenerName,
									GatewayName: client.ObjectKeyFromObject(gw2),
									Source:      gw2.Spec.Listeners[2],
									Valid:       true,
									Attachable:  true,
									Routes:      map[graph.RouteKey]*graph.L7Route{},
									L4Routes:    map[graph.L4RouteKey]*graph.L4Route{},
									SupportedKinds: []v1.RouteGroupKind{
										{Kind: v1.Kind(kinds.TLSRoute), Group: helpers.GetPointer[v1.Group](v1.GroupName)},
									},
								},
							},
							Valid: true,
							DeploymentName: types.NamespacedName{
								Namespace: "test",
								Name:      "gateway-2-test-class",
							},
						},
					}

					gw := expGraph2.Gateways[types.NamespacedName{Namespace: "test", Name: "gateway-2"}]

					listener80 := getListenerByName(gw, httpListenerName)
					listener80.Routes = map[graph.RouteKey]*graph.L7Route{}

					listener443 := getListenerByName(gw, httpsListenerName)
					listener443.Routes = map[graph.RouteKey]*graph.L7Route{}

					tlsListener := getListenerByName(gw, tlsListenerName)
					tlsListener.L4Routes = map[graph.L4RouteKey]*graph.L4Route{}

					expGraph2.Routes = map[graph.RouteKey]*graph.L7Route{}
					expGraph2.L4Routes = map[graph.L4RouteKey]*graph.L4Route{}

					expGraph2.ReferencedServices = nil
					expGraph2.ReferencedSecrets = map[types.NamespacedName]*secrets.Secret{
						client.ObjectKeyFromObject(sameNsTLSSecret): {
							Source:     sameNsTLSSecret,
							CertBundle: sameNsTLSCert,
						},
					}

					expGraph2.ListenerSets = map[types.NamespacedName]*graph.ListenerSet{
						{Namespace: ls2.Namespace, Name: ls2.Name}: {
							Source:  ls2,
							Gateway: gw2,
							Conditions: []conditions.Condition{conditions.NewListenerSetNotAllowed("ListenerSet is not allowed by parent" +
								" Gateway test/gateway-2 AllowedListeners configuration")},
							Valid: false,
						},
					}

					processAndValidateGraph(expGraph2, deleteEventBatch(deleteBatchEntry{
						obj:    &v1.TLSRoute{},
						nsname: types.NamespacedName{Namespace: "test", Name: "tr-2"},
					}))
				})
			})
			When("the GatewayClass is deleted", func() {
				It("returns updated graph", func() {
					expGraph2.GatewayClass = nil
					expGraph2.Gateways = map[types.NamespacedName]*graph.Gateway{
						{Namespace: "test", Name: "gateway-2"}: {
							Source: &v1.Gateway{
								ObjectMeta: metav1.ObjectMeta{
									Namespace:  "test",
									Name:       "gateway-2",
									Generation: 1,
								},
								Spec: v1.GatewaySpec{
									GatewayClassName: "test-class",
									Listeners: []v1.Listener{
										createHTTPListener(),
										createHTTPSListener(sameNsTLSSecret),
										createTLSListener(tlsListenerName),
									},
									AllowedListeners: gw2.Spec.AllowedListeners,
								},
							},
							Conditions: conditions.NewGatewayInvalid("The GatewayClass doesn't exist"),
							DeploymentName: types.NamespacedName{
								Namespace: "test",
								Name:      "gateway-2-test-class",
							},
						},
					}
					expGraph2.Routes = map[graph.RouteKey]*graph.L7Route{}
					expGraph2.L4Routes = map[graph.L4RouteKey]*graph.L4Route{}
					expGraph2.ReferencedSecrets = nil

					expRouteHR1.Spec.Rules[0].BackendRefs[0].SvcNsName = types.NamespacedName{}
					expRouteGR1.Spec.Rules[0].BackendRefs[0].SvcNsName = types.NamespacedName{}
					expGraph2.ReferencedServices = nil

					expGraph2.ListenerSets = map[types.NamespacedName]*graph.ListenerSet{
						{Namespace: ls2.Namespace, Name: ls2.Name}: {
							Source:  ls2,
							Gateway: gw2,
							Conditions: []conditions.Condition{conditions.NewListenerSetParentNotAccepted("Parent Gateway test/gateway-2" +
								" is not accepted")},
							Valid: false,
						},
					}

					processAndValidateGraph(expGraph2, deleteEventBatch(deleteBatchEntry{
						obj:    &v1.GatewayClass{},
						nsname: types.NamespacedName{Name: gcName},
					}))
				})
			})
			When("the second Gateway is deleted", func() {
				It("returns empty graph", func() {
					expRouteHR1.Spec.Rules[0].BackendRefs[0].SvcNsName = types.NamespacedName{}
					expRouteGR1.Spec.Rules[0].BackendRefs[0].SvcNsName = types.NamespacedName{}
					expGraph.ReferencedServices = nil

					processAndValidateGraph(&graph.Graph{}, deleteEventBatch(deleteBatchEntry{
						obj:    &v1.Gateway{},
						nsname: types.NamespacedName{Namespace: "test", Name: "gateway-2"},
					}))
				})
			})
			When("the first HTTPRoute is deleted", func() {
				It("returns empty graph", func() {
					expRouteHR1.Spec.Rules[0].BackendRefs[0].SvcNsName = types.NamespacedName{}
					expGraph.ReferencedServices = nil

					processAndValidateGraph(&graph.Graph{}, deleteEventBatch(deleteBatchEntry{
						obj:    &v1.HTTPRoute{},
						nsname: types.NamespacedName{Namespace: "test", Name: "hr-1"},
					}))
				})
			})
			When("the first GRPCRoute is deleted", func() {
				It("returns empty graph", func() {
					expRouteGR1.Spec.Rules[0].BackendRefs[0].SvcNsName = types.NamespacedName{}
					expGraph.ReferencedServices = nil

					processAndValidateGraph(&graph.Graph{}, deleteEventBatch(deleteBatchEntry{
						obj:    &v1.GRPCRoute{},
						nsname: types.NamespacedName{Namespace: "test", Name: "gr-1"},
					}))
				})
			})
			When("the first TLSRoute is deleted", func() {
				It("returns empty graph", func() {
					expGraph.ReferencedServices = nil

					processAndValidateGraph(&graph.Graph{}, deleteEventBatch(deleteBatchEntry{
						obj:    &v1.TLSRoute{},
						nsname: types.NamespacedName{Namespace: "test", Name: "tr-1"},
					}))
				})
			})
			When("the first ListenerSet is deleted", func() {
				It("triggers a change", func() {
					processAndValidateGraph(&graph.Graph{}, deleteEventBatch(deleteBatchEntry{
						obj:    &v1.ListenerSet{},
						nsname: types.NamespacedName{Namespace: "test", Name: "listenerset-1"},
					}))
				})
			})
			When("the second ListenerSet is deleted", func() {
				It("triggers a change", func() {
					processAndValidateGraph(&graph.Graph{}, deleteEventBatch(deleteBatchEntry{
						obj:    &v1.ListenerSet{},
						nsname: types.NamespacedName{Namespace: "test", Name: "listenerset-2"},
					}))
				})
			})
		})

		Describe("Process services and endpoints", Ordered, func() {
			var (
				hr1, hr2, hr3, hrInvalidBackendRef, hrMultipleRules                 *v1.HTTPRoute
				hr1svc, sharedSvc, bazSvc1, bazSvc2, bazSvc3, invalidSvc, notRefSvc *apiv1.Service
				hr1slice1, hr1slice2, noRefSlice, missingSvcNameSlice               *discoveryV1.EndpointSlice
				gw                                                                  *v1.Gateway
				btls                                                                *v1.BackendTLSPolicy
			)

			createSvc := func(name string) *apiv1.Service {
				return &apiv1.Service{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "test",
						Name:      name,
					},
				}
			}

			createEndpointSlice := func(name string, svcName string) *discoveryV1.EndpointSlice {
				return &discoveryV1.EndpointSlice{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "test",
						Name:      name,
						Labels:    map[string]string{index.KubernetesServiceNameLabel: svcName},
					},
				}
			}

			createBackendTLSPolicy := func(name string, svcName string) *v1.BackendTLSPolicy {
				return &v1.BackendTLSPolicy{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "test",
						Name:      name,
					},
					Spec: v1.BackendTLSPolicySpec{
						TargetRefs: []v1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: v1.LocalPolicyTargetReference{
									Kind: v1.Kind("Service"),
									Name: v1.ObjectName(svcName),
								},
							},
						},
					},
				}
			}

			BeforeAll(func() {
				testNamespace := v1.Namespace("test")
				kindService := v1.Kind("Service")
				kindInvalid := v1.Kind("Invalid")

				// backend Refs
				fooRef := createHTTPBackendRef(&kindService, "foo-svc", &testNamespace)
				baz1NilNamespace := createHTTPBackendRef(&kindService, "baz-svc-v1", &testNamespace)
				barRef := createHTTPBackendRef(&kindService, "bar-svc", nil)
				baz2Ref := createHTTPBackendRef(&kindService, "baz-svc-v2", &testNamespace)
				baz3Ref := createHTTPBackendRef(&kindService, "baz-svc-v3", &testNamespace)
				invalidKindRef := createHTTPBackendRef(&kindInvalid, "bar-svc", &testNamespace)

				// httproutes
				hr1 = createHTTPRoute("hr1", "gw", "foo.example.com", fooRef)
				hr2 = createHTTPRoute("hr2", "gw", "bar.example.com", barRef)
				// hr3 shares the same backendRef as hr2
				hr3 = createHTTPRoute("hr3", "gw", "bar.2.example.com", barRef)
				hrInvalidBackendRef = createHTTPRoute("hr-invalid", "gw", "invalid.com", invalidKindRef)
				hrMultipleRules = createRouteWithMultipleRules(
					"hr-multiple-rules",
					"gw",
					"mutli.example.com",
					[]v1.HTTPRouteRule{
						createHTTPRule("/baz-v1", baz1NilNamespace),
						createHTTPRule("/baz-v2", baz2Ref),
						createHTTPRule("/baz-v3", baz3Ref),
					},
				)

				// services
				hr1svc = createSvc("foo-svc")
				sharedSvc = createSvc("bar-svc")  // shared between hr2 and hr3
				invalidSvc = createSvc("invalid") // nsname matches invalid BackendRef
				notRefSvc = createSvc("not-ref")
				bazSvc1 = createSvc("baz-svc-v1")
				bazSvc2 = createSvc("baz-svc-v2")
				bazSvc3 = createSvc("baz-svc-v3")

				// endpoint slices
				hr1slice1 = createEndpointSlice("hr1-1", "foo-svc")
				hr1slice2 = createEndpointSlice("hr1-2", "foo-svc")
				noRefSlice = createEndpointSlice("no-ref", "no-ref")
				missingSvcNameSlice = createEndpointSlice("missing-svc-name", "")

				// backendTLSPolicy
				btls = createBackendTLSPolicy("btls", "foo-svc")

				gw = createGateway("gw", v1.AllowedListeners{}, createHTTPListener())
				gr := processor.Process(context.Background(), logr.Discard(), upsertEventBatch(gc, gw))
				Expect(gr).ToNot(BeNil())
			})

			When("hr1 is added", func() {
				It("should trigger a change", func() {
					testUpsertTriggersChange(hr1)
				})
			})
			When("a hr1 service is added", func() {
				It("should trigger a change", func() {
					testUpsertTriggersChange(hr1svc)
				})
			})
			When("a backendTLSPolicy is added for referenced service", func() {
				It("should trigger a change", func() {
					testUpsertTriggersChange(btls)
				})
			})
			When("an hr1 endpoint slice is added", func() {
				It("should trigger a change", func() {
					testUpsertTriggersChange(hr1slice1)
				})
			})
			When("an hr1 service is updated", func() {
				It("should trigger a change", func() {
					testUpsertTriggersChange(hr1svc)
				})
			})
			When("another hr1 endpoint slice is added", func() {
				It("should trigger a change", func() {
					testUpsertTriggersChange(hr1slice2)
				})
			})
			When("an endpoint slice with a missing svc name label is added", func() {
				It("should not trigger a change", func() {
					testUpsertDoesNotTriggerChange(missingSvcNameSlice)
				})
			})
			When("an hr1 endpoint slice is deleted", func() {
				It("should trigger a change", func() {
					testDeleteTriggersChange(
						hr1slice1,
						types.NamespacedName{Namespace: hr1slice1.Namespace, Name: hr1slice1.Name},
					)
				})
			})
			When("the second hr1 endpoint slice is deleted", func() {
				It("should trigger a change", func() {
					testDeleteTriggersChange(
						hr1slice2,
						types.NamespacedName{Namespace: hr1slice2.Namespace, Name: hr1slice2.Name},
					)
				})
			})
			When("the second hr1 endpoint slice is recreated", func() {
				It("should trigger a change", func() {
					testUpsertTriggersChange(hr1slice2)
				})
			})
			When("hr1 is deleted", func() {
				It("should trigger a change", func() {
					testDeleteTriggersChange(
						hr1,
						types.NamespacedName{Namespace: hr1.Namespace, Name: hr1.Name},
					)
				})
			})
			When("hr1 service is deleted", func() {
				It("should not trigger a change", func() {
					testDeleteDoesNotTriggerChange(
						hr1svc,
						types.NamespacedName{Namespace: hr1svc.Namespace, Name: hr1svc.Name},
					)
				})
			})
			When("the second hr1 endpoint slice is deleted", func() {
				It("should not trigger a change", func() {
					testDeleteDoesNotTriggerChange(
						hr1slice2,
						types.NamespacedName{Namespace: hr1slice2.Namespace, Name: hr1slice2.Name},
					)
				})
			})
			When("hr2 is added", func() {
				It("should trigger a change", func() {
					testUpsertTriggersChange(hr2)
				})
			})
			When("a hr3, that shares a backend service with hr2, is added", func() {
				It("should trigger a change", func() {
					testUpsertTriggersChange(hr3)
				})
			})
			When("sharedSvc, a service referenced by both hr2 and hr3, is added", func() {
				It("should trigger a change", func() {
					testUpsertTriggersChange(sharedSvc)
				})
			})
			When("hr2 is deleted", func() {
				It("should trigger a change", func() {
					testDeleteTriggersChange(
						hr2,
						types.NamespacedName{Namespace: hr2.Namespace, Name: hr2.Name},
					)
				})
			})
			When("sharedSvc is deleted", func() {
				It("should trigger a change", func() {
					testDeleteTriggersChange(
						sharedSvc,
						types.NamespacedName{Namespace: sharedSvc.Namespace, Name: sharedSvc.Name},
					)
				})
			})
			When("sharedSvc is recreated", func() {
				It("should trigger a change", func() {
					testUpsertTriggersChange(sharedSvc)
				})
			})
			When("hr3 is deleted", func() {
				It("should trigger a change", func() {
					testDeleteTriggersChange(
						hr3,
						types.NamespacedName{Namespace: hr3.Namespace, Name: hr3.Name},
					)
				})
			})
			When("sharedSvc is deleted", func() {
				It("should not trigger a change", func() {
					testDeleteDoesNotTriggerChange(
						sharedSvc,
						types.NamespacedName{Namespace: sharedSvc.Namespace, Name: sharedSvc.Name},
					)
				})
			})
			When("a service that is not referenced by any route is added", func() {
				It("should not trigger a change", func() {
					testUpsertDoesNotTriggerChange(notRefSvc)
				})
			})
			When("a route with an invalid backend ref type is added", func() {
				It("should trigger a change", func() {
					testUpsertTriggersChange(hrInvalidBackendRef)
				})
			})
			When("a service with a namespace name that matches invalid backend ref is added", func() {
				It("should not trigger a change", func() {
					testUpsertDoesNotTriggerChange(invalidSvc)
				})
			})
			When("an endpoint slice that is not owned by a referenced service is added", func() {
				It("should not trigger a change", func() {
					testUpsertDoesNotTriggerChange(noRefSlice)
				})
			})
			When("an endpoint slice that is not owned by a referenced service is deleted", func() {
				It("should not trigger a change", func() {
					testDeleteDoesNotTriggerChange(
						noRefSlice,
						types.NamespacedName{Namespace: noRefSlice.Namespace, Name: noRefSlice.Name},
					)
				})
			})
			Context("processing a route with multiple rules and three unique backend services", func() {
				When("route is added", func() {
					It("should trigger a change", func() {
						testUpsertTriggersChange(hrMultipleRules)
					})
				})
				When("first referenced service is added", func() {
					It("should trigger a change", func() {
						testUpsertTriggersChange(bazSvc1)
					})
				})
				When("second referenced service is added", func() {
					It("should trigger a change", func() {
						testUpsertTriggersChange(bazSvc2)
					})
				})
				When("first referenced service is deleted", func() {
					It("should trigger a change", func() {
						testDeleteTriggersChange(
							bazSvc1,
							types.NamespacedName{Namespace: bazSvc1.Namespace, Name: bazSvc1.Name},
						)
					})
				})
				When("first referenced service is recreated", func() {
					It("should trigger a change", func() {
						testUpsertTriggersChange(bazSvc1)
					})
				})
				When("third referenced service is added", func() {
					It("should trigger a change", func() {
						testUpsertTriggersChange(bazSvc3)
					})
				})
				When("third referenced service is updated", func() {
					It("should trigger a change", func() {
						testUpsertTriggersChange(bazSvc3)
					})
				})
				When("route is deleted", func() {
					It("should trigger a change", func() {
						testDeleteTriggersChange(
							hrMultipleRules,
							types.NamespacedName{
								Namespace: hrMultipleRules.Namespace,
								Name:      hrMultipleRules.Name,
							},
						)
					})
				})
				When("first referenced service is deleted", func() {
					It("should not trigger a change", func() {
						testDeleteDoesNotTriggerChange(
							bazSvc1,
							types.NamespacedName{Namespace: bazSvc1.Namespace, Name: bazSvc1.Name},
						)
					})
				})
				When("second referenced service is deleted", func() {
					It("should not trigger a change", func() {
						testDeleteDoesNotTriggerChange(
							bazSvc2,
							types.NamespacedName{Namespace: bazSvc2.Namespace, Name: bazSvc2.Name},
						)
					})
				})
				When("final referenced service is deleted", func() {
					It("should not trigger a change", func() {
						testDeleteDoesNotTriggerChange(
							bazSvc3,
							types.NamespacedName{Namespace: bazSvc3.Namespace, Name: bazSvc3.Name},
						)
					})
				})
			})
			Context("processing a PayloadProcessor whose backend Service is not referenced by any route", func() {
				// ppBackendSvc is referenced only by the PayloadProcessor's ExtProcess backend, not by
				// any route. It must still be tracked as a referenced Service so that its create, update,
				// and delete trigger a rebuild; otherwise the policy's resolved configuration would go
				// stale or never recover when the Service changes.
				ppBackendSvcNsName := types.NamespacedName{Namespace: "test", Name: "pp-backend-svc"}
				pp := &ngfAPIv1alpha1.PayloadProcessor{
					TypeMeta: metav1.TypeMeta{
						Kind:       kinds.PayloadProcessor,
						APIVersion: ngfAPIv1alpha1.GroupName + "/v1alpha1",
					},
					ObjectMeta: metav1.ObjectMeta{
						Name:      "pp-svc-ref",
						Namespace: "test",
					},
					Spec: ngfAPIv1alpha1.PayloadProcessorSpec{
						TargetRef: v1.LocalPolicyTargetReference{
							Group: v1.GroupName,
							Kind:  kinds.Gateway,
							Name:  "gw",
						},
						Processors: []ngfAPIv1alpha1.PayloadProcessorEntry{
							{
								Type: ngfAPIv1alpha1.ProcessorTypeExtProcess,
								ExtProcess: &ngfAPIv1alpha1.ExtProcessConfig{
									BackendRef: v1.BackendObjectReference{
										Name: "pp-backend-svc",
										Port: helpers.GetPointer[v1.PortNumber](9000),
									},
								},
							},
						},
					},
				}
				ppBackendSvc := &apiv1.Service{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "test",
						Name:      "pp-backend-svc",
					},
					Spec: apiv1.ServiceSpec{
						Type:  apiv1.ServiceTypeClusterIP,
						Ports: []apiv1.ServicePort{{Port: 9000}},
					},
				}

				When("the PayloadProcessor is added", func() {
					It("should trigger a change and track its backend Service", func() {
						gr := processor.Process(context.Background(), logr.Discard(), upsertEventBatch(pp))
						Expect(gr).ToNot(BeNil())
						// The backend Service must be tracked as referenced even though no route
						// references it (and even though it does not exist yet).
						Expect(gr.ReferencedPayloadProcessorServices).To(HaveKey(ppBackendSvcNsName))
					})
				})
				When("its backend Service (referenced by no route) is added", func() {
					It("should trigger a change", func() {
						testUpsertTriggersChange(ppBackendSvc)
					})
				})
				When("its backend Service is deleted", func() {
					It("should trigger a change", func() {
						testDeleteTriggersChange(ppBackendSvc, ppBackendSvcNsName)
					})
				})
				When("the PayloadProcessor is deleted", func() {
					It("should trigger a change", func() {
						testDeleteTriggersChange(
							&ngfAPIv1alpha1.PayloadProcessor{},
							types.NamespacedName{Namespace: pp.Namespace, Name: pp.Name},
						)
					})
				})
			})
		})

		Describe("namespace changes", Ordered, func() {
			var (
				ns, nsDifferentLabels, nsNoLabels *apiv1.Namespace
				gw                                *v1.Gateway
			)

			BeforeAll(func() {
				ns = &apiv1.Namespace{
					ObjectMeta: metav1.ObjectMeta{
						Name: "ns",
						Labels: map[string]string{
							"app": "allowed",
						},
					},
				}
				nsDifferentLabels = &apiv1.Namespace{
					ObjectMeta: metav1.ObjectMeta{
						Name: "ns-different-labels",
						Labels: map[string]string{
							"oranges": "bananas",
						},
					},
				}
				nsNoLabels = &apiv1.Namespace{
					ObjectMeta: metav1.ObjectMeta{
						Name: "no-labels",
					},
				}
				gw = &v1.Gateway{
					ObjectMeta: metav1.ObjectMeta{
						Name: "gw",
					},
					Spec: v1.GatewaySpec{
						GatewayClassName: gcName,
						Listeners: []v1.Listener{
							{
								Port:     80,
								Protocol: v1.HTTPProtocolType,
								AllowedRoutes: &v1.AllowedRoutes{
									Namespaces: &v1.RouteNamespaces{
										From: helpers.GetPointer(v1.NamespacesFromSelector),
										Selector: &metav1.LabelSelector{
											MatchLabels: map[string]string{
												"app": "allowed",
											},
										},
									},
								},
							},
						},
					},
				}
				processor = NewChangeProcessorImpl(ChangeProcessorConfig{
					GatewayCtlrName:  controllerName,
					GatewayClassName: gcName,
					Validators:       createAlwaysValidValidators(),
					MustExtractGVK:   kinds.NewMustExtractGKV(createScheme()),
				})
				processor.Process(context.Background(), logr.Discard(), upsertEventBatch(gc, gw))
			})

			When("a namespace is created that is not linked to a listener", func() {
				It("does not trigger an update", func() {
					testUpsertDoesNotTriggerChange(nsNoLabels)
				})
			})
			When("a namespace is created that is linked to a listener", func() {
				It("triggers an update", func() {
					testUpsertTriggersChange(ns)
				})
			})
			When("a namespace is deleted that is not linked to a listener", func() {
				It("does not trigger an update", func() {
					testDeleteDoesNotTriggerChange(nsNoLabels, types.NamespacedName{Name: "no-labels"})
				})
			})
			When("a namespace is deleted that is linked to a listener", func() {
				It("triggers an update", func() {
					testDeleteTriggersChange(ns, types.NamespacedName{Name: "ns"})
				})
			})
			When("a namespace that is not linked to a listener has its labels changed to match a listener", func() {
				It("triggers an update", func() {
					testUpsertDoesNotTriggerChange(nsDifferentLabels)
					nsDifferentLabels.Labels = map[string]string{
						"app": "allowed",
					}
					testUpsertTriggersChange(nsDifferentLabels)
				})
			})
			When(
				"a namespace that is linked to a listener has its labels changed to no longer match a listener",
				func() {
					It("triggers an update", func() {
						nsDifferentLabels.Labels = map[string]string{
							"oranges": "bananas",
						}
						testUpsertTriggersChange(nsDifferentLabels)
					})
				},
			)
			When("a gateway changes its listener's labels", func() {
				It("triggers an update when a namespace that matches the new labels is created", func() {
					gwChangedLabel := gw.DeepCopy()
					gwChangedLabel.Spec.Listeners[0].AllowedRoutes.Namespaces.Selector.MatchLabels = map[string]string{
						"oranges": "bananas",
					}
					gwChangedLabel.Generation++
					testUpsertTriggersChange(gwChangedLabel)

					// After changing the gateway's labels and generation, the processor should be marked to update
					// the nginx configuration and build a new graph. When processor.Process(context.Background(), logr.Discard())
					// gets called, the nginx configuration gets updated and a new graph is built with an updated
					// referencedNamespaces. Thus, when the namespace "ns" is upserted with labels that no longer match
					// the new labels on the gateway, it would not trigger a change as the namespace would no longer
					// be in the updated referencedNamespaces and the labels no longer match the new labels on the
					// gateway.
					testUpsertDoesNotTriggerChange(ns)
					testUpsertTriggersChange(nsDifferentLabels)
				})
			})
			When("a namespace that is not linked to a listener has its labels removed", func() {
				It("does not trigger an update", func() {
					ns.Labels = nil
					testUpsertDoesNotTriggerChange(ns)
				})
			})
			When("a namespace that is linked to a listener has its labels removed", func() {
				It("triggers an update when labels are removed", func() {
					nsDifferentLabels.Labels = nil
					testUpsertTriggersChange(nsDifferentLabels)
				})
			})
		})

		Describe("NginxProxy resource changes", Ordered, func() {
			Context("referenced by a GatewayClass", func() {
				paramGC := gc.DeepCopy()
				paramGC.Spec.ParametersRef = &v1.ParametersReference{
					Group:     ngfAPIv1alpha1.GroupName,
					Kind:      kinds.NginxProxy,
					Name:      "np",
					Namespace: helpers.GetPointer[v1.Namespace]("test"),
				}

				np := &ngfAPIv1alpha2.NginxProxy{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "np",
						Namespace: "test",
					},
				}

				npUpdated := &ngfAPIv1alpha2.NginxProxy{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "np",
						Namespace: "test",
					},
					Spec: ngfAPIv1alpha2.NginxProxySpec{
						Telemetry: &ngfAPIv1alpha2.Telemetry{
							Exporter: &ngfAPIv1alpha2.TelemetryExporter{
								Endpoint:   helpers.GetPointer("my-svc:123"),
								BatchSize:  helpers.GetPointer(int32(512)),
								BatchCount: helpers.GetPointer(int32(4)),
								Interval:   helpers.GetPointer(ngfAPIv1alpha1.Duration("5s")),
							},
						},
					},
				}
				It("handles upserts for an NginxProxy", func() {
					graph := processor.Process(context.Background(), logr.Discard(), upsertEventBatch(np, paramGC))
					Expect(graph).ToNot(BeNil())
					Expect(graph.GatewayClass.NginxProxy.Source).To(Equal(np))
				})
				It("captures changes for an NginxProxy", func() {
					graph := processor.Process(context.Background(), logr.Discard(), upsertEventBatch(npUpdated, paramGC))
					Expect(graph).ToNot(BeNil())
					Expect(graph.GatewayClass.NginxProxy.Source).To(Equal(npUpdated))
				})
				It("handles deletes for an NginxProxy", func() {
					graph := processor.Process(context.Background(), logr.Discard(), deleteEventBatch(deleteBatchEntry{
						obj:    np,
						nsname: client.ObjectKeyFromObject(np),
					}))
					Expect(graph).ToNot(BeNil())
					Expect(graph.GatewayClass.NginxProxy).To(BeNil())
				})
			})
			Context("referenced by a Gateway", func() {
				paramGW := &v1.Gateway{
					ObjectMeta: metav1.ObjectMeta{
						Namespace:  "test",
						Name:       "param-gw",
						Generation: 1,
					},
					Spec: v1.GatewaySpec{
						GatewayClassName: gcName,
						Listeners: []v1.Listener{
							{
								Name:     httpListenerName,
								Hostname: nil,
								Port:     80,
								Protocol: v1.HTTPProtocolType,
							},
						},
						Infrastructure: &v1.GatewayInfrastructure{
							ParametersRef: &v1.LocalParametersReference{
								Group: ngfAPIv1alpha1.GroupName,
								Kind:  kinds.NginxProxy,
								Name:  "np-gw",
							},
						},
					},
				}

				np := &ngfAPIv1alpha2.NginxProxy{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "np-gw",
						Namespace: "test",
					},
				}

				npUpdated := &ngfAPIv1alpha2.NginxProxy{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "np-gw",
						Namespace: "test",
					},
					Spec: ngfAPIv1alpha2.NginxProxySpec{
						Telemetry: &ngfAPIv1alpha2.Telemetry{
							Exporter: &ngfAPIv1alpha2.TelemetryExporter{
								Endpoint:   helpers.GetPointer("my-svc:123"),
								BatchSize:  helpers.GetPointer(int32(512)),
								BatchCount: helpers.GetPointer(int32(4)),
								Interval:   helpers.GetPointer(ngfAPIv1alpha1.Duration("5s")),
							},
						},
					},
				}
				It("handles upserts for an NginxProxy", func() {
					graph := processor.Process(context.Background(), logr.Discard(), upsertEventBatch(np, paramGW))
					Expect(graph).ToNot(BeNil())
					gw := graph.Gateways[types.NamespacedName{Namespace: "test", Name: "param-gw"}]
					Expect(gw.NginxProxy.Source).To(Equal(np))
				})
				It("captures changes for an NginxProxy", func() {
					graph := processor.Process(context.Background(), logr.Discard(), upsertEventBatch(npUpdated, paramGW))
					Expect(graph).ToNot(BeNil())
					gw := graph.Gateways[types.NamespacedName{Namespace: "test", Name: "param-gw"}]
					Expect(gw.NginxProxy.Source).To(Equal(npUpdated))
				})
				It("handles deletes for an NginxProxy", func() {
					graph := processor.Process(context.Background(), logr.Discard(), deleteEventBatch(deleteBatchEntry{
						obj:    np,
						nsname: client.ObjectKeyFromObject(np),
					}))
					Expect(graph).ToNot(BeNil())
					gw := graph.Gateways[types.NamespacedName{Namespace: "test", Name: "param-gw"}]
					Expect(gw.NginxProxy).To(BeNil())
				})
			})
		})

		Describe("NGF Policy resource changes", Ordered, func() {
			var (
				gw                                                      *v1.Gateway
				route                                                   *v1.HTTPRoute
				svc                                                     *apiv1.Service
				csp, cspUpdated                                         *ngfAPIv1alpha1.ClientSettingsPolicy
				obs, obsUpdated                                         *ngfAPIv1alpha2.ObservabilityPolicy
				usp, uspUpdated                                         *ngfAPIv1alpha1.UpstreamSettingsPolicy
				snip, snipUpdated                                       *ngfAPIv1alpha1.SnippetsPolicy
				psp, pspUpdated                                         *ngfAPIv1alpha1.ProxySettingsPolicy
				rlp, rlpUpdated                                         *ngfAPIv1alpha1.RateLimitPolicy
				waf, wafUpdated                                         *ngfAPIv1alpha1.WAFPolicy
				pp, ppUpdated                                           *ngfAPIv1alpha1.PayloadProcessor
				cspKey, obsKey, uspKey, snipKey, pspKey, rlpKey, wafKey graph.PolicyKey
				ppKey                                                   graph.PolicyKey
			)

			BeforeAll(func() {
				newGraph := processor.Process(context.Background(), logr.Discard(), upsertEventBatch(gc))
				Expect(newGraph).ToNot(BeNil())
				Expect(newGraph.GatewayClass.Source).To(Equal(gc))
				Expect(newGraph.NGFPolicies).To(BeEmpty())

				gw = createGateway("gw", v1.AllowedListeners{}, createHTTPListener())
				route = createHTTPRoute(
					"hr-1",
					"gw",
					"foo.example.com",
					v1.HTTPBackendRef{
						BackendRef: v1.BackendRef{
							BackendObjectReference: v1.BackendObjectReference{
								Group: helpers.GetPointer[v1.Group](""),
								Kind:  helpers.GetPointer[v1.Kind](kinds.Service),
								Name:  "svc",
								Port:  helpers.GetPointer[v1.PortNumber](80),
							},
						},
					},
				)

				svc = &apiv1.Service{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "svc",
						Namespace: "test",
					},
				}

				csp = &ngfAPIv1alpha1.ClientSettingsPolicy{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "csp",
						Namespace: "test",
					},
					Spec: ngfAPIv1alpha1.ClientSettingsPolicySpec{
						TargetRef: v1.LocalPolicyTargetReference{
							Group: v1.GroupName,
							Kind:  kinds.Gateway,
							Name:  "gw",
						},
						Body: &ngfAPIv1alpha1.ClientBody{
							MaxSize: helpers.GetPointer[ngfAPIv1alpha1.Size]("10m"),
						},
					},
				}

				cspUpdated = csp.DeepCopy()
				cspUpdated.Spec.Body.MaxSize = helpers.GetPointer[ngfAPIv1alpha1.Size]("20m")

				cspKey = graph.PolicyKey{
					NsName: types.NamespacedName{Name: "csp", Namespace: "test"},
					GVK: schema.GroupVersionKind{
						Group:   ngfAPIv1alpha1.GroupName,
						Kind:    kinds.ClientSettingsPolicy,
						Version: "v1alpha1",
					},
				}

				obs = &ngfAPIv1alpha2.ObservabilityPolicy{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "obs",
						Namespace: "test",
					},
					Spec: ngfAPIv1alpha2.ObservabilityPolicySpec{
						TargetRefs: []v1.LocalPolicyTargetReference{
							{
								Group: v1.GroupName,
								Kind:  kinds.HTTPRoute,
								Name:  "hr-1",
							},
						},
						Tracing: &ngfAPIv1alpha2.Tracing{
							Strategy: ngfAPIv1alpha2.TraceStrategyRatio,
						},
					},
				}

				obsUpdated = obs.DeepCopy()
				obsUpdated.Spec.Tracing.Strategy = ngfAPIv1alpha2.TraceStrategyParent

				obsKey = graph.PolicyKey{
					NsName: types.NamespacedName{Name: "obs", Namespace: "test"},
					GVK: schema.GroupVersionKind{
						Group:   ngfAPIv1alpha1.GroupName,
						Kind:    kinds.ObservabilityPolicy,
						Version: "v1alpha2",
					},
				}

				usp = &ngfAPIv1alpha1.UpstreamSettingsPolicy{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "usp",
						Namespace: "test",
					},
					Spec: ngfAPIv1alpha1.UpstreamSettingsPolicySpec{
						ZoneSize: helpers.GetPointer[ngfAPIv1alpha1.ZoneSize]("10m"),
						TargetRefs: []v1.LocalPolicyTargetReference{
							{
								Group: "core",
								Kind:  kinds.Service,
								Name:  "svc",
							},
						},
					},
				}

				uspUpdated = usp.DeepCopy()
				uspUpdated.Spec.ZoneSize = helpers.GetPointer[ngfAPIv1alpha1.ZoneSize]("20m")

				uspKey = graph.PolicyKey{
					NsName: types.NamespacedName{Name: "usp", Namespace: "test"},
					GVK: schema.GroupVersionKind{
						Group:   ngfAPIv1alpha1.GroupName,
						Kind:    kinds.UpstreamSettingsPolicy,
						Version: "v1alpha1",
					},
				}

				snip = &ngfAPIv1alpha1.SnippetsPolicy{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "snip",
						Namespace: "test",
					},
					Spec: ngfAPIv1alpha1.SnippetsPolicySpec{
						TargetRefs: []v1.LocalPolicyTargetReference{
							{
								Group: v1.GroupName,
								Kind:  kinds.Gateway,
								Name:  "gw",
							},
						},
						Snippets: []ngfAPIv1alpha1.Snippet{
							{
								Context: ngfAPIv1alpha1.NginxContextMain,
								Value:   "worker_processes 1;",
							},
						},
					},
				}

				rlp = &ngfAPIv1alpha1.RateLimitPolicy{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "rlp",
						Namespace: "test",
					},
					Spec: ngfAPIv1alpha1.RateLimitPolicySpec{
						TargetRefs: []v1.LocalPolicyTargetReference{
							{
								Group: v1.GroupName,
								Kind:  kinds.Gateway,
								Name:  "gw",
							},
						},
						RateLimit: &ngfAPIv1alpha1.RateLimit{
							Local: &ngfAPIv1alpha1.LocalRateLimit{
								Rules: []ngfAPIv1alpha1.RateLimitRule{
									{
										Rate: ngfAPIv1alpha1.Rate("10r/s"),
										Key:  "$binary_remote_addr",
									},
								},
							},
						},
					},
				}

				psp = &ngfAPIv1alpha1.ProxySettingsPolicy{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "psp",
						Namespace: "test",
					},
					Spec: ngfAPIv1alpha1.ProxySettingsPolicySpec{
						TargetRefs: []v1.LocalPolicyTargetReference{
							{
								Group: v1.GroupName,
								Kind:  kinds.Gateway,
								Name:  "gw",
							},
						},
						Buffering: &ngfAPIv1alpha1.ProxyBuffering{
							BufferSize: helpers.GetPointer[ngfAPIv1alpha1.Size]("8k"),
						},
					},
				}

				snipUpdated = snip.DeepCopy()
				snipUpdated.Spec.Snippets = append(snipUpdated.Spec.Snippets, ngfAPIv1alpha1.Snippet{
					Context: ngfAPIv1alpha1.NginxContextHTTP,
					Value:   "keepalive_timeout 65s;",
				})

				snipKey = graph.PolicyKey{
					NsName: types.NamespacedName{Name: "snip", Namespace: "test"},
					GVK: schema.GroupVersionKind{
						Group:   ngfAPIv1alpha1.GroupName,
						Kind:    kinds.SnippetsPolicy,
						Version: "v1alpha1",
					},
				}

				pspUpdated = psp.DeepCopy()
				pspUpdated.Spec.Buffering.BufferSize = helpers.GetPointer[ngfAPIv1alpha1.Size]("16k")
				pspKey = graph.PolicyKey{
					NsName: types.NamespacedName{Name: "psp", Namespace: "test"},
					GVK: schema.GroupVersionKind{
						Group:   ngfAPIv1alpha1.GroupName,
						Kind:    kinds.ProxySettingsPolicy,
						Version: "v1alpha1",
					},
				}

				rlpUpdated = rlp.DeepCopy()
				rlpUpdated.Spec.RateLimit.Local.Rules[0].Rate = ngfAPIv1alpha1.Rate("20r/s")
				rlpKey = graph.PolicyKey{
					NsName: types.NamespacedName{Name: "rlp", Namespace: "test"},
					GVK: schema.GroupVersionKind{
						Group:   ngfAPIv1alpha1.GroupName,
						Kind:    kinds.RateLimitPolicy,
						Version: "v1alpha1",
					},
				}

				waf = &ngfAPIv1alpha1.WAFPolicy{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "waf",
						Namespace: "test",
					},
					Spec: ngfAPIv1alpha1.WAFPolicySpec{
						TargetRefs: []v1.LocalPolicyTargetReference{
							{
								Group: v1.GroupName,
								Kind:  kinds.Gateway,
								Name:  "gw",
							},
						},
					},
				}

				wafUpdated = waf.DeepCopy()

				wafKey = graph.PolicyKey{
					NsName: types.NamespacedName{Name: "waf", Namespace: "test"},
					GVK: schema.GroupVersionKind{
						Group:   ngfAPIv1alpha1.GroupName,
						Kind:    kinds.WAFPolicy,
						Version: "v1alpha1",
					},
				}

				pp = &ngfAPIv1alpha1.PayloadProcessor{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "pp",
						Namespace: "test",
					},
					Spec: ngfAPIv1alpha1.PayloadProcessorSpec{
						TargetRef: v1.LocalPolicyTargetReference{
							Group: v1.GroupName,
							Kind:  kinds.Gateway,
							Name:  "gw",
						},
						Processors: []ngfAPIv1alpha1.PayloadProcessorEntry{
							{
								Type: ngfAPIv1alpha1.ProcessorTypeExtProcess,
								ExtProcess: &ngfAPIv1alpha1.ExtProcessConfig{
									BackendRef: v1.BackendObjectReference{
										Name: "ext-svc",
										Port: helpers.GetPointer[v1.PortNumber](9000),
									},
								},
							},
						},
					},
				}

				ppUpdated = pp.DeepCopy()
				ppUpdated.Spec.Processors[0].ExtProcess.BackendRef.Port = helpers.GetPointer[v1.PortNumber](9001)

				ppKey = graph.PolicyKey{
					NsName: types.NamespacedName{Name: "pp", Namespace: "test"},
					GVK: schema.GroupVersionKind{
						Group:   ngfAPIv1alpha1.GroupName,
						Kind:    kinds.PayloadProcessor,
						Version: "v1alpha1",
					},
				}
			})

			/*
				NOTE: When adding a new NGF policy to the change processor,
				update the following tests to make sure that the change processor can track changes for multiple NGF
				policies.
			*/

			When("a policy is created that references a resource that is not in the last graph", func() {
				It("reports no changes", func() {
					Expect(processor.Process(context.Background(), logr.Discard(), upsertEventBatch(
						csp, waf, obs, usp, snip, psp, rlp, pp,
					))).To(BeNil())
				})
			})
			When("the resource the policy references is created", func() {
				It("populates the graph with the policy", func() {
					graph := processor.Process(context.Background(), logr.Discard(), upsertEventBatch(gw))
					Expect(graph).ToNot(BeNil())
					Expect(graph.NGFPolicies).To(HaveKey(cspKey))
					Expect(graph.NGFPolicies[cspKey].Source).To(Equal(csp))
					Expect(graph.NGFPolicies).To(HaveKey(pspKey))
					Expect(graph.NGFPolicies[pspKey].Source).To(Equal(psp))
					Expect(graph.NGFPolicies).To(HaveKey(rlpKey))
					Expect(graph.NGFPolicies[rlpKey].Source).To(Equal(rlp))
					Expect(graph.NGFPolicies).To(HaveKey(wafKey))
					Expect(graph.NGFPolicies[wafKey].Source).To(Equal(waf))
					Expect(graph.NGFPolicies).To(HaveKey(ppKey))
					Expect(graph.NGFPolicies[ppKey].Source).To(Equal(pp))
					Expect(graph.NGFPolicies).ToNot(HaveKey(obsKey))

					graph = processor.Process(context.Background(), logr.Discard(), upsertEventBatch(route))
					Expect(graph).ToNot(BeNil())
					Expect(graph.NGFPolicies).To(HaveKey(obsKey))
					Expect(graph.NGFPolicies[obsKey].Source).To(Equal(obs))

					graph = processor.Process(context.Background(), logr.Discard(), upsertEventBatch(svc))
					Expect(graph).ToNot(BeNil())
					Expect(graph.NGFPolicies).To(HaveKey(uspKey))
					Expect(graph.NGFPolicies[uspKey].Source).To(Equal(usp))

					graph = processor.Process(context.Background(), logr.Discard(), upsertEventBatch(snip))
					Expect(graph).ToNot(BeNil())
					Expect(graph.NGFPolicies).To(HaveKey(snipKey))
					Expect(graph.NGFPolicies[snipKey].Source).To(Equal(snip))
				})
			})
			When("the policy is updated", func() {
				It("captures changes for a policy", func() {
					snipUpdated := snip.DeepCopy()
					snipUpdated.Spec.Snippets = append(snipUpdated.Spec.Snippets, ngfAPIv1alpha1.Snippet{
						Context: ngfAPIv1alpha1.NginxContextHTTP,
						Value:   "keepalive_timeout 65s;",
					})

					graph := processor.Process(context.Background(), logr.Discard(), upsertEventBatch(
						cspUpdated, obsUpdated, uspUpdated, pspUpdated, snipUpdated, rlpUpdated, wafUpdated, ppUpdated,
					))
					Expect(graph).ToNot(BeNil())
					Expect(graph.NGFPolicies).To(HaveKey(cspKey))
					Expect(graph.NGFPolicies[cspKey].Source).To(Equal(cspUpdated))
					Expect(graph.NGFPolicies).To(HaveKey(obsKey))
					Expect(graph.NGFPolicies[obsKey].Source).To(Equal(obsUpdated))
					Expect(graph.NGFPolicies).To(HaveKey(uspKey))
					Expect(graph.NGFPolicies[uspKey].Source).To(Equal(uspUpdated))
					Expect(graph.NGFPolicies).To(HaveKey(snipKey))
					Expect(graph.NGFPolicies[snipKey].Source).To(Equal(snipUpdated))
					Expect(graph.NGFPolicies).To(HaveKey(pspKey))
					Expect(graph.NGFPolicies[pspKey].Source).To(Equal(pspUpdated))
					Expect(graph.NGFPolicies).To(HaveKey(rlpKey))
					Expect(graph.NGFPolicies[rlpKey].Source).To(Equal(rlpUpdated))
					Expect(graph.NGFPolicies).To(HaveKey(wafKey))
					Expect(graph.NGFPolicies[wafKey].Source).To(Equal(wafUpdated))
					Expect(graph.NGFPolicies).To(HaveKey(ppKey))
					Expect(graph.NGFPolicies[ppKey].Source).To(Equal(ppUpdated))
				})
			})
			When("the policy is deleted", func() {
				It("removes the policy from the graph", func() {
					graph := processor.Process(context.Background(), logr.Discard(), deleteEventBatch(
						deleteBatchEntry{obj: &ngfAPIv1alpha1.ClientSettingsPolicy{}, nsname: client.ObjectKeyFromObject(csp)},
						deleteBatchEntry{obj: &ngfAPIv1alpha2.ObservabilityPolicy{}, nsname: client.ObjectKeyFromObject(obs)},
						deleteBatchEntry{obj: &ngfAPIv1alpha1.UpstreamSettingsPolicy{}, nsname: client.ObjectKeyFromObject(usp)},
						deleteBatchEntry{obj: &ngfAPIv1alpha1.SnippetsPolicy{}, nsname: client.ObjectKeyFromObject(snip)},
						deleteBatchEntry{obj: &ngfAPIv1alpha1.ProxySettingsPolicy{}, nsname: client.ObjectKeyFromObject(psp)},
						deleteBatchEntry{obj: &ngfAPIv1alpha1.RateLimitPolicy{}, nsname: client.ObjectKeyFromObject(rlp)},
						deleteBatchEntry{obj: &ngfAPIv1alpha1.WAFPolicy{}, nsname: client.ObjectKeyFromObject(waf)},
						deleteBatchEntry{obj: &ngfAPIv1alpha1.PayloadProcessor{}, nsname: client.ObjectKeyFromObject(pp)},
					))
					Expect(graph).ToNot(BeNil())
					Expect(graph.NGFPolicies).To(BeEmpty())
				})
			})
		})

		Describe("SnippetsFilter resource changed", Ordered, func() {
			sfNsName := types.NamespacedName{
				Name:      "sf",
				Namespace: "test",
			}

			sf := &ngfAPIv1alpha1.SnippetsFilter{
				ObjectMeta: metav1.ObjectMeta{
					Name:      sfNsName.Name,
					Namespace: sfNsName.Namespace,
				},
				Spec: ngfAPIv1alpha1.SnippetsFilterSpec{
					Snippets: []ngfAPIv1alpha1.FilterSnippet{
						{
							Context: ngfAPIv1alpha1.SnippetsFilterContextMain,
							Value:   "main snippet",
						},
					},
				},
			}

			sfUpdated := &ngfAPIv1alpha1.SnippetsFilter{
				ObjectMeta: metav1.ObjectMeta{
					Name:      sfNsName.Name,
					Namespace: sfNsName.Namespace,
				},
				Spec: ngfAPIv1alpha1.SnippetsFilterSpec{
					Snippets: []ngfAPIv1alpha1.FilterSnippet{
						{
							Context: ngfAPIv1alpha1.SnippetsFilterContextMain,
							Value:   "main snippet",
						},
						{
							Context: ngfAPIv1alpha1.SnippetsFilterContextHTTP,
							Value:   "http snippet",
						},
					},
				},
			}
			It("handles upserts for a SnippetsFilter", func() {
				graph := processor.Process(context.Background(), logr.Discard(), upsertEventBatch(sf))
				Expect(graph).ToNot(BeNil())

				processedSf, exists := graph.SnippetsFilters[sfNsName]
				Expect(exists).To(BeTrue())
				Expect(processedSf.Source).To(Equal(sf))
				Expect(processedSf.Valid).To(BeTrue())
			})
			It("captures changes for a SnippetsFilter", func() {
				graph := processor.Process(context.Background(), logr.Discard(), upsertEventBatch(sfUpdated))
				Expect(graph).ToNot(BeNil())

				processedSf, exists := graph.SnippetsFilters[sfNsName]
				Expect(exists).To(BeTrue())
				Expect(processedSf.Source).To(Equal(sfUpdated))
				Expect(processedSf.Valid).To(BeTrue())
			})
			It("handles deletes for a SnippetsFilter", func() {
				graph := processor.Process(
					context.Background(),
					logr.Discard(),
					deleteEventBatch(deleteBatchEntry{obj: sfUpdated, nsname: sfNsName}))
				Expect(graph).ToNot(BeNil())
				Expect(graph.SnippetsFilters).To(BeEmpty())
			})
		})
	})
	Describe("MCPRoute resource changes", Ordered, func() {
		var processor ChangeProcessor

		gc := &v1.GatewayClass{
			ObjectMeta: metav1.ObjectMeta{Name: gcName, Generation: 1},
			Spec:       v1.GatewayClassSpec{ControllerName: controllerName},
		}
		gw := createGateway(
			"gateway-1",
			v1.AllowedListeners{},
			v1.Listener{Name: httpListenerName, Port: 80, Protocol: v1.HTTPProtocolType},
		)
		mcpRoute := &ngfAPIv1alpha1.MCPRoute{
			ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "mcp-route", Generation: 1},
			Spec: ngfAPIv1alpha1.MCPRouteSpec{
				ParentRefs: []v1.ParentReference{{
					Name:        "gateway-1",
					SectionName: helpers.GetPointer[v1.SectionName](httpListenerName),
				}},
				Rules: []ngfAPIv1alpha1.MCPRouteRule{{
					Name: "default",
					Matches: []ngfAPIv1alpha1.MCPRouteMatch{{
						Path: &v1.HTTPPathMatch{
							Type:  helpers.GetPointer(v1.PathMatchExact),
							Value: helpers.GetPointer("/mcp"),
						},
					}},
					BackendRefs: []ngfAPIv1alpha1.MCPRouteBackendRef{{
						BackendObjectReference: v1.BackendObjectReference{
							Name: "mcp-a",
							Port: helpers.GetPointer[v1.PortNumber](80),
						},
					}},
				}},
			},
		}
		mcpRouteKey := graph.CreateRouteKey(mcpRoute)

		BeforeAll(func() {
			processor = NewChangeProcessorImpl(ChangeProcessorConfig{
				GatewayCtlrName:  controllerName,
				GatewayClassName: gcName,
				Validators:       createAlwaysValidValidators(),
				MustExtractGVK:   kinds.NewMustExtractGKV(createScheme()),
			})
		})

		It("keeps an MCPRoute that has no parent Gateway out of the graph", func() {
			Expect(processor.Process(context.Background(), logr.Discard(), upsertEventBatch(gc, mcpRoute))).ToNot(BeNil())
			Expect(processor.GetLatestGraph().Routes).ToNot(HaveKey(mcpRouteKey))
		})
		It("adds the MCPRoute to the graph, attached to the Gateway", func() {
			g := processor.Process(context.Background(), logr.Discard(), upsertEventBatch(gw))
			Expect(g).ToNot(BeNil())
			Expect(g.Routes).To(HaveKey(mcpRouteKey))
			Expect(g.Routes[mcpRouteKey].RouteType).To(Equal(graph.RouteTypeMCP))
			Expect(g.Routes[mcpRouteKey].Valid).To(BeTrue())
		})
		It("rebuilds the graph when the MCPRoute changes", func() {
			updated := mcpRoute.DeepCopy()
			updated.Generation++
			updated.Spec.Hostnames = []v1.Hostname{"a.example.com"}

			g := processor.Process(context.Background(), logr.Discard(), upsertEventBatch(updated))
			Expect(g).ToNot(BeNil())
			Expect(g.Routes[mcpRouteKey].Spec.Hostnames).To(Equal([]v1.Hostname{"a.example.com"}))
		})
		It("rebuilds the graph when the MCPRoute is deleted", func() {
			g := processor.Process(
				context.Background(),
				logr.Discard(),
				deleteEventBatch(deleteBatchEntry{obj: mcpRoute, nsname: client.ObjectKeyFromObject(mcpRoute)}),
			)
			Expect(g).ToNot(BeNil())
			Expect(g.Routes).ToNot(HaveKey(mcpRouteKey))
		})
	})
	Describe("Ensuring non-changing changes don't override previously changing changes", func() {
		// Note: in these tests, we deliberately don't fully inspect the returned configuration and statuses
		// -- this is done in 'Normal cases of processing changes'

		var (
			processor                                                                         *ChangeProcessorImpl
			gcNsName, gwNsName, hrNsName, hr2NsName, grNsName, gr2NsName, rgNsName, svcNsName types.NamespacedName
			sliceNsName, secretNsName, cmNsName, btlsNsName, npNsName, lsNsName               types.NamespacedName
			gc, gcUpdated                                                                     *v1.GatewayClass
			gw1, gw1Updated, gw2                                                              *v1.Gateway
			hr1, hr1Updated, hr2                                                              *v1.HTTPRoute
			gr1, gr1Updated, gr2                                                              *v1.GRPCRoute
			ls1, ls1Updated, ls2                                                              *v1.ListenerSet
			rg1, rg1Updated, rg2                                                              *v1.ReferenceGrant
			svc, barSvc, unrelatedSvc                                                         *apiv1.Service
			slice, barSlice, unrelatedSlice                                                   *discoveryV1.EndpointSlice
			ns, unrelatedNS, testNs, barNs                                                    *apiv1.Namespace
			secret, secretUpdated, unrelatedSecret, barSecret, barSecretUpdated               *apiv1.Secret
			cm, cmUpdated, unrelatedCM                                                        *apiv1.ConfigMap
			btls, btlsUpdated                                                                 *v1.BackendTLSPolicy
			np, npUpdated                                                                     *ngfAPIv1alpha2.NginxProxy
		)

		BeforeEach(OncePerOrdered, func() {
			processor = NewChangeProcessorImpl(ChangeProcessorConfig{
				GatewayCtlrName:  "test.controller",
				GatewayClassName: "test-class",
				Validators:       createAlwaysValidValidators(),
				MustExtractGVK:   kinds.NewMustExtractGKV(createScheme()),
			})

			secretNsName = types.NamespacedName{Namespace: "test", Name: "tls-secret"}
			secret = &apiv1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:       secretNsName.Name,
					Namespace:  secretNsName.Namespace,
					Generation: 1,
				},
				Type: apiv1.SecretTypeTLS,
				Data: map[string][]byte{
					apiv1.TLSCertKey:       cert,
					apiv1.TLSPrivateKeyKey: key,
				},
			}
			secretUpdated = secret.DeepCopy()
			secretUpdated.Generation++
			barSecret = &apiv1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:       "bar-secret",
					Namespace:  "test",
					Generation: 1,
				},
				Type: apiv1.SecretTypeTLS,
				Data: map[string][]byte{
					apiv1.TLSCertKey:       cert,
					apiv1.TLSPrivateKeyKey: key,
				},
			}
			barSecretUpdated = barSecret.DeepCopy()
			barSecretUpdated.Generation++
			unrelatedSecret = &apiv1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:       "unrelated-tls-secret",
					Namespace:  "unrelated-ns",
					Generation: 1,
				},
				Type: apiv1.SecretTypeTLS,
				Data: map[string][]byte{
					apiv1.TLSCertKey:       cert,
					apiv1.TLSPrivateKeyKey: key,
				},
			}

			gcNsName = types.NamespacedName{Name: "test-class"}

			gc = &v1.GatewayClass{
				ObjectMeta: metav1.ObjectMeta{
					Name: gcNsName.Name,
				},
				Spec: v1.GatewayClassSpec{
					ControllerName: "test.controller",
				},
			}

			gcUpdated = gc.DeepCopy()
			gcUpdated.Generation++

			gwNsName = types.NamespacedName{Namespace: "test", Name: "gw-1"}

			gw1 = &v1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Name:       "gw-1",
					Namespace:  "test",
					Generation: 1,
				},
				Spec: v1.GatewaySpec{
					GatewayClassName: gcName,
					Listeners: []v1.Listener{
						{
							Name:     httpListenerName,
							Hostname: nil,
							Port:     80,
							Protocol: v1.HTTPProtocolType,
							AllowedRoutes: &v1.AllowedRoutes{
								Namespaces: &v1.RouteNamespaces{
									From: helpers.GetPointer(v1.NamespacesFromSelector),
									Selector: &metav1.LabelSelector{
										MatchLabels: map[string]string{
											"test": "namespace",
										},
									},
								},
							},
						},
						{
							Name:     httpsListenerName,
							Hostname: nil,
							Port:     443,
							Protocol: v1.HTTPSProtocolType,
							TLS: &v1.ListenerTLSConfig{
								Mode: helpers.GetPointer(v1.TLSModeTerminate),
								CertificateRefs: []v1.SecretObjectReference{
									{
										Kind:      (*v1.Kind)(helpers.GetPointer("Secret")),
										Name:      v1.ObjectName(secret.Name),
										Namespace: (*v1.Namespace)(&secret.Namespace),
									},
								},
							},
						},
						{
							Name:     "listener-500-1",
							Hostname: nil,
							Port:     500,
							Protocol: v1.HTTPSProtocolType,
							TLS: &v1.ListenerTLSConfig{
								Mode: helpers.GetPointer(v1.TLSModeTerminate),
								CertificateRefs: []v1.SecretObjectReference{
									{
										Kind:      (*v1.Kind)(helpers.GetPointer("Secret")),
										Name:      v1.ObjectName(barSecret.Name),
										Namespace: (*v1.Namespace)(&barSecret.Namespace),
									},
								},
							},
						},
					},
				},
			}

			gw1Updated = gw1.DeepCopy()
			gw1Updated.Generation++

			gw2 = gw1.DeepCopy()
			gw2.Name = "gw-2"

			testNamespace := v1.Namespace("test")
			kindService := v1.Kind("Service")
			fooRef := createHTTPBackendRef(&kindService, "foo-svc", &testNamespace)
			barRef := createHTTPBackendRef(&kindService, "bar-svc", &testNamespace)

			hrNsName = types.NamespacedName{Namespace: "test", Name: "hr-1"}
			hr1 = createHTTPRoute("hr-1", "gw-1", "foo.example.com", fooRef, barRef)
			hr1Updated = hr1.DeepCopy()
			hr1Updated.Generation++
			hr2NsName = types.NamespacedName{Namespace: "test", Name: "hr-2"}
			hr2 = hr1.DeepCopy()
			hr2.Name = hr2NsName.Name

			grNsName = types.NamespacedName{Namespace: "test", Name: "gr-1"}
			gr1 = createGRPCRoute("gr-1", "gw-1", "foo.grpc.com")
			gr1Updated = gr1.DeepCopy()
			gr1Updated.Generation++
			gr2NsName = types.NamespacedName{Namespace: "test", Name: "hr-2"}
			gr2 = gr1.DeepCopy()
			gr2.Name = gr2NsName.Name

			lsNsName = types.NamespacedName{Namespace: "test", Name: "ls"}
			ls1 = createListenerSet("ls", "gw", createHTTPListenerEntry())
			ls1Updated = ls1.DeepCopy()
			ls1Updated.Generation++
			ls2 = ls1.DeepCopy()
			ls2.Name = "ls2"

			svcNsName = types.NamespacedName{Namespace: "test", Name: "foo-svc"}
			svc = &apiv1.Service{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: svcNsName.Namespace,
					Name:      svcNsName.Name,
				},
			}
			barSvc = &apiv1.Service{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "test",
					Name:      "bar-svc",
				},
			}
			unrelatedSvc = &apiv1.Service{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "test",
					Name:      "unrelated-svc",
				},
			}

			sliceNsName = types.NamespacedName{Namespace: "test", Name: "slice"}
			slice = &discoveryV1.EndpointSlice{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: sliceNsName.Namespace,
					Name:      sliceNsName.Name,
					Labels:    map[string]string{index.KubernetesServiceNameLabel: svc.Name},
				},
			}
			barSlice = &discoveryV1.EndpointSlice{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "test",
					Name:      "bar-slice",
					Labels:    map[string]string{index.KubernetesServiceNameLabel: "bar-svc"},
				},
			}
			unrelatedSlice = &discoveryV1.EndpointSlice{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "test",
					Name:      "unrelated-slice",
					Labels:    map[string]string{index.KubernetesServiceNameLabel: "unrelated-svc"},
				},
			}

			testNs = &apiv1.Namespace{
				ObjectMeta: metav1.ObjectMeta{
					Name: "test",
					Labels: map[string]string{
						"test": "namespace",
					},
				},
			}
			ns = &apiv1.Namespace{
				ObjectMeta: metav1.ObjectMeta{
					Name: "ns",
					Labels: map[string]string{
						"test": "namespace",
					},
				},
			}
			barNs = &apiv1.Namespace{
				ObjectMeta: metav1.ObjectMeta{
					Name: "bar-ns",
					Labels: map[string]string{
						"test": "namespace",
					},
				},
			}
			unrelatedNS = &apiv1.Namespace{
				ObjectMeta: metav1.ObjectMeta{
					Name: "unrelated-ns",
					Labels: map[string]string{
						"oranges": "bananas",
					},
				},
			}

			rgNsName = types.NamespacedName{Namespace: "test", Name: "rg-1"}

			rg1 = &v1.ReferenceGrant{
				ObjectMeta: metav1.ObjectMeta{
					Name:      rgNsName.Name,
					Namespace: rgNsName.Namespace,
				},
			}

			rg1Updated = rg1.DeepCopy()
			rg1Updated.Generation++

			rg2 = rg1.DeepCopy()
			rg2.Name = "rg-2"

			cmNsName = types.NamespacedName{Namespace: "test", Name: "cm-1"}
			cm = &apiv1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      cmNsName.Name,
					Namespace: cmNsName.Namespace,
				},
				Data: map[string]string{
					secrets.CAKey: "value",
				},
			}
			cmUpdated = cm.DeepCopy()
			cmUpdated.Data[secrets.CAKey] = "updated-value"
			unrelatedCM = &apiv1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "unrelated-cm",
					Namespace: "unrelated-ns",
				},
				Data: map[string]string{
					secrets.CAKey: "value",
				},
			}

			btlsNsName = types.NamespacedName{Namespace: "test", Name: "btls-1"}
			btls = &v1.BackendTLSPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Name:       btlsNsName.Name,
					Namespace:  btlsNsName.Namespace,
					Generation: 1,
				},
				Spec: v1.BackendTLSPolicySpec{
					TargetRefs: []v1.LocalPolicyTargetReferenceWithSectionName{
						{
							LocalPolicyTargetReference: v1.LocalPolicyTargetReference{
								Kind: "Service",
								Name: v1.ObjectName(svc.Name),
							},
						},
					},
					Validation: v1.BackendTLSPolicyValidation{
						CACertificateRefs: []v1.LocalObjectReference{
							{
								Name: v1.ObjectName(cm.Name),
							},
						},
					},
				},
			}
			btlsUpdated = btls.DeepCopy()

			npNsName = types.NamespacedName{Name: "np-1"}
			np = &ngfAPIv1alpha2.NginxProxy{
				ObjectMeta: metav1.ObjectMeta{
					Name: npNsName.Name,
				},
				Spec: ngfAPIv1alpha2.NginxProxySpec{
					Telemetry: &ngfAPIv1alpha2.Telemetry{
						ServiceName: helpers.GetPointer("my-svc"),
					},
				},
			}
			npUpdated = np.DeepCopy()
		})
		// Changing change - a change that makes processor.Process(context.Background(), logr.Discard()) return a built graph
		// Non-changing change - a change that doesn't do that
		// Related resource - a K8s resource that is related to a configured Gateway API resource
		// Unrelated resource - a K8s resource that is not related to a configured Gateway API resource

		// Note: in these tests, we deliberately don't fully inspect the returned configuration and statuses
		// -- this is done in 'Normal cases of processing changes'
		Describe("Multiple Gateway API resource changes", Ordered, func() {
			It("should build graph after multiple Upserts", func() {
				Expect(processor.Process(context.Background(), logr.Discard(), upsertEventBatch(
					gc, gw1, testNs, hr1, gr1, ls1, rg1, btls, cm, np,
				))).ToNot(BeNil())
			})
			When("a upsert of updated resources is followed by an upsert of the same generation", func() {
				It("should build graph", func() {
					Expect(processor.Process(context.Background(), logr.Discard(), upsertEventBatch(
						gcUpdated, gw1Updated, hr1Updated, gr1Updated, ls1Updated, rg1Updated, btlsUpdated, cmUpdated, npUpdated,
						gcUpdated, gw1Updated, hr1Updated, gr1Updated, rg1Updated, btlsUpdated, cmUpdated, npUpdated,
					))).ToNot(BeNil())
				})
			})
			It("should build graph after upserting new resources", func() {
				Expect(processor.Process(context.Background(), logr.Discard(), upsertEventBatch(
					gw2, hr2, gr2, ls2, rg2,
				))).ToNot(BeNil())
			})
			When("resources are deleted followed by upserts with the same generations", func() {
				It("should build graph", func() {
					batch := append(
						deleteEventBatch(
							deleteBatchEntry{obj: &v1.GatewayClass{}, nsname: gcNsName},
							deleteBatchEntry{obj: &v1.Gateway{}, nsname: gwNsName},
							deleteBatchEntry{obj: &v1.HTTPRoute{}, nsname: hrNsName},
							deleteBatchEntry{obj: &v1.GRPCRoute{}, nsname: grNsName},
							deleteBatchEntry{obj: &v1.ListenerSet{}, nsname: lsNsName},
							deleteBatchEntry{obj: &v1.ReferenceGrant{}, nsname: rgNsName},
							deleteBatchEntry{obj: &v1.BackendTLSPolicy{}, nsname: btlsNsName},
							deleteBatchEntry{obj: &apiv1.ConfigMap{}, nsname: cmNsName},
							deleteBatchEntry{obj: &ngfAPIv1alpha2.NginxProxy{}, nsname: npNsName},
						),
						upsertEventBatch(gw2, hr2, gr2, rg2)...,
					)

					Expect(processor.Process(context.Background(), logr.Discard(), batch)).ToNot(BeNil())
				})
			})
			It("should build graph after deleting resources", func() {
				Expect(processor.Process(context.Background(), logr.Discard(), deleteEventBatch(
					deleteBatchEntry{obj: &v1.HTTPRoute{}, nsname: hr2NsName},
					deleteBatchEntry{obj: &v1.HTTPRoute{}, nsname: gr2NsName},
				))).ToNot(BeNil())
			})
		})
		Describe("Deleting non-existing Gateway API resource", func() {
			It("should not build graph after deleting non-existing", func() {
				Expect(processor.Process(context.Background(), logr.Discard(), deleteEventBatch(
					deleteBatchEntry{obj: &v1.GatewayClass{}, nsname: gcNsName},
					deleteBatchEntry{obj: &v1.Gateway{}, nsname: gwNsName},
					deleteBatchEntry{obj: &v1.HTTPRoute{}, nsname: hrNsName},
					deleteBatchEntry{obj: &v1.HTTPRoute{}, nsname: hr2NsName},
					deleteBatchEntry{obj: &v1.HTTPRoute{}, nsname: grNsName},
					deleteBatchEntry{obj: &v1.HTTPRoute{}, nsname: gr2NsName},
					deleteBatchEntry{obj: &v1.ReferenceGrant{}, nsname: rgNsName},
				))).To(BeNil())
			})
		})
		Describe("Multiple Kubernetes API resource changes", Ordered, func() {
			BeforeAll(func() {
				// Set up graph
				Expect(processor.Process(context.Background(), logr.Discard(), upsertEventBatch(
					gc, gw1, testNs, hr1, gr1, secret, barSecret, cm,
				))).ToNot(BeNil())
			})

			It("should build graph after multiple Upserts of related resources", func() {
				Expect(processor.Process(context.Background(), logr.Discard(), upsertEventBatch(
					svc, slice, ns, secretUpdated, cmUpdated,
				))).ToNot(BeNil())
			})
			It("should not build graph after multiple Upserts of unrelated resources", func() {
				Expect(processor.Process(context.Background(), logr.Discard(), upsertEventBatch(
					unrelatedSvc, unrelatedSlice, unrelatedNS, unrelatedSecret, unrelatedCM,
				))).To(BeNil())
			})
			When("upserts of related resources are followed by upserts of unrelated resources", func() {
				It("should build graph", func() {
					Expect(processor.Process(context.Background(), logr.Discard(), upsertEventBatch(
						barSvc, barSlice, barNs, barSecretUpdated, cmUpdated,
						unrelatedSvc, unrelatedSlice, unrelatedNS, unrelatedSecret, unrelatedCM,
					))).ToNot(BeNil())
				})
			})
			When("deletes of related resources are followed by upserts of unrelated resources", func() {
				It("should build graph", func() {
					batch := append(
						deleteEventBatch(
							deleteBatchEntry{obj: &apiv1.Service{}, nsname: svcNsName},
							deleteBatchEntry{obj: &discoveryV1.EndpointSlice{}, nsname: sliceNsName},
							deleteBatchEntry{obj: &apiv1.Namespace{}, nsname: types.NamespacedName{Name: "ns"}},
							deleteBatchEntry{obj: &apiv1.Secret{}, nsname: secretNsName},
							deleteBatchEntry{obj: &apiv1.ConfigMap{}, nsname: cmNsName},
						),
						upsertEventBatch(unrelatedSvc, unrelatedSlice, unrelatedNS, unrelatedSecret, unrelatedCM)...,
					)

					Expect(processor.Process(context.Background(), logr.Discard(), batch)).ToNot(BeNil())
				})
			})
		})
		Describe("Multiple Kubernetes API and Gateway API resource changes", Ordered, func() {
			It("should build graph after multiple Upserts of new and related resources", func() {
				Expect(processor.Process(context.Background(), logr.Discard(), upsertEventBatch(
					gc, gw1, testNs, hr1, gr1, rg1, btls,
					svc, slice, ns, secret, cm,
				))).ToNot(BeNil())
			})
			It("should not build graph after multiple Upserts of unrelated resources", func() {
				Expect(processor.Process(context.Background(), logr.Discard(), upsertEventBatch(
					unrelatedSvc, unrelatedSlice, unrelatedNS, unrelatedSecret, unrelatedCM,
				))).To(BeNil())
			})
			It("should build graph after upserting changed resources followed by upserting unrelated resources",
				func() {
					Expect(processor.Process(context.Background(), logr.Discard(), upsertEventBatch(
						gcUpdated, gw1Updated, hr1Updated, gr1Updated, ls1Updated, rg1Updated, btlsUpdated,
						unrelatedSvc, unrelatedSlice, unrelatedNS, unrelatedSecret, unrelatedCM,
					))).ToNot(BeNil())
				},
			)
		})
	})
	Describe("Edge cases with panic", func() {
		var processor ChangeProcessor

		BeforeEach(func() {
			processor = NewChangeProcessorImpl(ChangeProcessorConfig{
				GatewayCtlrName:  "test.controller",
				GatewayClassName: "my-class",
				Validators:       createAlwaysValidValidators(),
				MustExtractGVK:   kinds.NewMustExtractGKV(createScheme()),
			})
		})

		DescribeTable("Process must panic for unsupported upsert events",
			func(obj client.Object) {
				process := func() {
					processor.Process(context.Background(), logr.Discard(), upsertEventBatch(obj))
				}
				Expect(process).Should(Panic())
			},
			Entry(
				"an unsupported resource",
				&apiv1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "pod"}},
			),
			Entry(
				"nil resource",
				nil,
			),
		)

		DescribeTable(
			"Process must panic for unsupported delete events",
			func(resourceType ngftypes.ObjectType, nsname types.NamespacedName) {
				process := func() {
					processor.Process(context.Background(), logr.Discard(), events.EventBatch{
						&events.DeleteEvent{Type: resourceType, NamespacedName: nsname},
					})
				}
				Expect(process).Should(Panic())
			},
			Entry(
				"an unsupported resource",
				&apiv1.Pod{},
				types.NamespacedName{Namespace: "test", Name: "pod"},
			),
			Entry(
				"nil resource type",
				nil,
				types.NamespacedName{Namespace: "test", Name: "resource"},
			),
		)
	})
})

// caBlockCTB is a valid CA certificate PEM block used for ClusterTrustBundle reconciliation tests.
const caBlockCTB = `-----BEGIN CERTIFICATE-----
MIIDSDCCAjACCQDKWvrpwiIyCDANBgkqhkiG9w0BAQsFADBmMQswCQYDVQQGEwJV
UzELMAkGA1UECAwCQ0ExFjAUBgNVBAcMDVNhbiBGcmFuc2lzY28xDjAMBgNVBAoM
BU5HSU5YMQwwCgYDVQQLDANLSUMxFDASBgNVBAMMC2V4YW1wbGUuY29tMB4XDTIw
MTExMjIxMjg0MloXDTMwMTExMDIxMjg0MlowZjELMAkGA1UEBhMCVVMxCzAJBgNV
BAgMAkNBMRYwFAYDVQQHDA1TYW4gRnJhbnNpc2NvMQ4wDAYDVQQKDAVOR0lOWDEM
MAoGA1UECwwDS0lDMRQwEgYDVQQDDAtleGFtcGxlLmNvbTCCASIwDQYJKoZIhvcN
AQEBBQADggEPADCCAQoCggEBAMrlKMqrHfMR4mgaL2zZG2DYYfKCFVmINjlYuOeC
FDTcRgQKtu2YcCxZYBADwHZxEf6NIKtVsMWLhSNS/Nc0BmtiQM/IExhlCiDC6Sl8
ONrI3w7qJzN6IUERB6tVlQt07rgM0V26UTYu0Ikv1Y8trfLYPZckzBkorQjpcium
qoP2BJf4yyc9LqpxtlWKxelkunVL5ijMEzpj9gEE26TEHbsdEbhoR8g0OeHZqH7e
mXCnSIBR0A/o/s6noGNX+F19lY7Tgw77jOuQQ5Ysi+7nhN2lKvcC819RX7oMpgvt
V5B3nI0mF6BaznjeTs4yQcr1Sm3UTVBwX9ZuvL7RbIXkUm8CAwEAATANBgkqhkiG
9w0BAQsFAAOCAQEAgm04w6OIWGj6tka9ccccnblF0oZzeEAIywjvR5sDcPdvLIeM
eesJy6rFH4DBmMygpcIxJGrSOzZlF3LMvw7zK4stqNtm1HiprF8bzxfTffVYncg6
hVKErHtZ2FZRj/2TMJ01aRDZSuVbL6UJiokpU6xxT7yy0dFZkKrjUR349gKxRqJw
Am2as0bhi51EqK1GEx3m4c0un2vNh5qP2hv6e/Qze6P96vefNaSk9QMFfuB1kSAk
fGpkiL7bjmjnhKwAmf8jDWDZltB6S56Qy2QjPR8JoOusbYxar4c6EcIwVHv6mdgP
yZxWqQsgtSfFx+Pwon9IPKuq0jQYgeZPSxRMLA==
-----END CERTIFICATE-----
`

// caBlockCTBRotated is a second, distinct valid CA certificate PEM block used to verify that
// rotating spec.trustBundle on an existing ClusterTrustBundle propagates the replacement CA.
const caBlockCTBRotated = `-----BEGIN CERTIFICATE-----
MIIDnDCCAoSgAwIBAgIUI4Rl5pgzU5SMtl7tbsdeHvTzjKMwDQYJKoZIhvcNAQEL
BQAwbjELMAkGA1UEBhMCVVMxCzAJBgNVBAgMAkNBMRYwFAYDVQQHDA1TYW4gRnJh
bmNpc2NvMQ4wDAYDVQQKDAVOR0lOWDEMMAoGA1UECwwDS0lDMRwwGgYDVQQDDBNy
b3RhdGVkLmV4YW1wbGUuY29tMB4XDTI2MTExNzE4MzMyNloXDTM2MTExNDE4MzMy
NlowbjELMAkGA1UEBhMCVVMxCzAJBgNVBAgMAkNBMRYwFAYDVQQHDA1TYW4gRnJh
bmNpc2NvMQ4wDAYDVQQKDAVOR0lOWDEMMAoGA1UECwwDS0lDMRwwGgYDVQQDDBNy
b3RhdGVkLmV4YW1wbGUuY29tMIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKC
AQEA4Th0oFfW7QgZWVpiGsjxDERdxdv5eY6vQ1Eot1eeNuGIk3IXs/fGgC0MpS+3
D2ZS7my4XlScdCdqpTRV1LNTU9zxyoyBxITPeNIWcOqbNBSWltHYFQjkg7jUV/9U
jW8fH8vSkayvRyHoiWfLRri0v5o3saQQzvt67h1pSxN68fzXmTgcwOV7KvOp3KB+
GFOxqjyHbTqdN1O/G7DEQD45UQZCFo19mVf37KhnfRhV2eRf3Ak094YG9wDm4L9o
hvQK3NkjIQM/jef4qsPm5iuNW9+lqtZVJpB++Eu4dxbasZSYPmyrCq9joVbYYtdN
OX3XJfQuE5rx0HPxdmS9vPUinwIDAQABozIwMDAdBgNVHQ4EFgQUiYyaKz2wv8AA
35TZPqFNoccdkI0wDwYDVR0TAQH/BAUwAwEB/zANBgkqhkiG9w0BAQsFAAOCAQEA
Ztrm75lxIxO+G0oj+EzxD65E2xvjqTJBi/Y8HTPvr2ZQhi9gOGlwBWW05j8QVg1p
qnlNaCeQB15VncRf/9t7YP8TnFZ/9RmsLTjOye+S4z+vuBotJzypVn2qnyDB7Dhp
fCf/YynvjMEURr/B7RYax6oBlDs/zQ/ZyTSa8TDAYs5VDUzRWDU7tpY4wINxoO/O
CqYEtO3+1bGd9M7tU4QvAjVRcfE0JfzKRodo3Y0xJubC3l/TsB3n3C5vI4xODSnY
dtEaBpomKbDfn5eBp2j0WO28TGacY1EEBO9/dLfHmla7gL3Fxv0AJTiscH/R2y3P
Y8rbdbKwSRBo42UF5dRgDw==
-----END CERTIFICATE-----
`

var _ = Describe("ChangeProcessor ClusterTrustBundle reconciliation", Ordered, func() {
	// One reason for keeping this suite separate from the other ChangeProcessor tests is
	// that the ClusterTrustBundle is gated by the ClusterTrustBundleAPI and Experimental
	// feature flags on the ChangeProcessor which are unneeded in the other tests.

	const (
		ctbName       = "corp-root"
		svcName       = "ctb-svc"
		gwName        = "ctb-gw"
		btlsName      = "ctb-btls"
		httpRouteName = "ctb-hr"
	)

	var (
		processor ChangeProcessor
		gc        *v1.GatewayClass
		gw        *v1.Gateway
		svc       *apiv1.Service
		hr        *v1.HTTPRoute
		btls      *v1.BackendTLSPolicy
		ctb       *certificatesv1.ClusterTrustBundle
		tlsSecret *apiv1.Secret

		gwNsName   types.NamespacedName
		btlsNsName types.NamespacedName
		ctbNsName  types.NamespacedName
	)

	// conditionStatusByType returns the status of the first condition of the given type.
	conditionStatusByType := func(conds []conditions.Condition, condType string) (metav1.ConditionStatus, bool) {
		for _, c := range conds {
			if c.Type == condType {
				return c.Status, true
			}
		}
		return "", false
	}

	// backendTLSPolicyResolved reports whether the BackendTLSPolicy in the graph is valid with a
	// ResolvedRefs=True condition.
	backendTLSPolicyResolved := func(g *graph.Graph) bool {
		policy, ok := g.BackendTLSPolicies[btlsNsName]
		if !ok || policy == nil || !policy.Valid {
			return false
		}
		status, found := conditionStatusByType(policy.Conditions, string(conditions.GatewayResolvedRefs))
		return found && status == metav1.ConditionTrue
	}

	// listenerResolved reports whether the HTTPS listener with frontend TLS validation resolved its
	// ClusterTrustBundle reference. A valid listener carries no ResolvedRefs=False condition; an
	// unresolved CA reference marks the listener invalid with a ResolvedRefs=False condition.
	listenerResolved := func(g *graph.Graph) bool {
		gateway, ok := g.Gateways[gwNsName]
		if !ok || gateway == nil {
			return false
		}
		for _, l := range gateway.Listeners {
			if l.Name != httpsListenerName {
				continue
			}
			if !l.Valid {
				return false
			}
			// A failed CA reference adds a ResolvedRefs=False condition; its absence (or True)
			// means the reference resolved.
			status, found := conditionStatusByType(l.Conditions, string(v1.ListenerConditionResolvedRefs))
			return !found || status == metav1.ConditionTrue
		}
		return false
	}

	// ctbResolved reports whether the ClusterTrustBundle is referenced with a resolved cert bundle.
	ctbResolved := func(g *graph.Graph) bool {
		bundle, ok := g.ReferencedClusterTrustBundles[ctbNsName]
		return ok && bundle != nil && bundle.CertBundle != nil
	}

	// ctbCACert returns the resolved CA bytes for the referenced ClusterTrustBundle, or nil if the
	// bundle is absent or unresolved.
	ctbCACert := func(g *graph.Graph) []byte {
		bundle, ok := g.ReferencedClusterTrustBundles[ctbNsName]
		if !ok || bundle == nil || bundle.CertBundle == nil || bundle.CertBundle.Cert == nil {
			return nil
		}
		return bundle.CertBundle.Cert.CACert
	}

	// listenerHasResolvedRefsFalse asserts the HTTPS listener exists, is invalid, and carries a
	// ResolvedRefs=False condition. Used to guard against false positives where the listener is
	// simply absent.
	listenerHasResolvedRefsFalse := func(g *graph.Graph) bool {
		gateway, ok := g.Gateways[gwNsName]
		if !ok || gateway == nil {
			return false
		}
		for _, l := range gateway.Listeners {
			if l.Name != httpsListenerName {
				continue
			}
			if l.Valid {
				return false
			}
			status, found := conditionStatusByType(l.Conditions, string(v1.ListenerConditionResolvedRefs))
			return found && status == metav1.ConditionFalse
		}
		return false
	}

	BeforeAll(func() {
		gwNsName = types.NamespacedName{Namespace: "test", Name: gwName}
		btlsNsName = types.NamespacedName{Namespace: "test", Name: btlsName}
		// ClusterTrustBundle is cluster-scoped, so its key has an empty namespace.
		ctbNsName = types.NamespacedName{Name: ctbName}

		gc = &v1.GatewayClass{
			ObjectMeta: metav1.ObjectMeta{Name: gcName, Generation: 1},
			Spec:       v1.GatewayClassSpec{ControllerName: controllerName},
		}

		// A valid TLS secret so the Terminate-mode HTTPS listener is otherwise valid; this isolates
		// the test to the ClusterTrustBundle frontend validation reference.
		tlsSecret = &apiv1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "tls-secret", Namespace: "test"},
			Type:       apiv1.SecretTypeTLS,
			Data: map[string][]byte{
				apiv1.TLSCertKey:       cert,
				apiv1.TLSPrivateKeyKey: key,
			},
		}

		httpsListener := createHTTPSListener(tlsSecret)

		gw = createGateway(
			gwName,
			v1.AllowedListeners{Namespaces: &v1.ListenerNamespaces{From: helpers.GetPointer(v1.NamespacesFromAll)}},
			createHTTPListener(),
			httpsListener,
		)
		gw.Spec.TLS = &v1.GatewayTLSConfig{
			Frontend: &v1.FrontendTLSConfig{
				Default: v1.TLSConfig{
					Validation: &v1.FrontendTLSValidation{
						Mode: v1.AllowValidOnly,
						CACertificateRefs: []v1.ObjectReference{
							{
								Group: certificatesv1.GroupName,
								Kind:  v1.Kind(kinds.ClusterTrustBundle),
								Name:  v1.ObjectName(ctbName),
							},
						},
					},
				},
			},
		}

		svc = &apiv1.Service{
			ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: svcName},
		}

		kindService := v1.Kind("Service")
		testNamespace := v1.Namespace("test")
		hr = createHTTPRoute(
			httpRouteName,
			gwName,
			"ctb.example.com",
			createHTTPBackendRef(&kindService, v1.ObjectName(svcName), &testNamespace),
		)

		btls = &v1.BackendTLSPolicy{
			ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: btlsName},
			Spec: v1.BackendTLSPolicySpec{
				TargetRefs: []v1.LocalPolicyTargetReferenceWithSectionName{
					{
						LocalPolicyTargetReference: v1.LocalPolicyTargetReference{
							Kind: kindService,
							Name: v1.ObjectName(svcName),
						},
					},
				},
				Validation: v1.BackendTLSPolicyValidation{
					CACertificateRefs: []v1.LocalObjectReference{
						{
							Group: certificatesv1.GroupName,
							Kind:  kinds.ClusterTrustBundle,
							Name:  v1.ObjectName(ctbName),
						},
					},
					Hostname: "ctb.example.com",
				},
			},
		}

		ctb = &certificatesv1.ClusterTrustBundle{
			ObjectMeta: metav1.ObjectMeta{Name: ctbName},
			Spec:       certificatesv1.ClusterTrustBundleSpec{TrustBundle: caBlockCTB},
		}

		processor = NewChangeProcessorImpl(ChangeProcessorConfig{
			GatewayCtlrName:  controllerName,
			GatewayClassName: gcName,
			Validators:       createAlwaysValidValidators(),
			MustExtractGVK:   kinds.NewMustExtractGKV(createScheme()),
			FeatureFlags: graph.FeatureFlags{
				ClusterTrustBundleAPI: true,
				Experimental:          true,
			},
		})
	})

	When("the policy and listener reference a ClusterTrustBundle that does not exist yet", func() {
		It("marks both the BackendTLSPolicy and the frontend TLS listener as not resolved", func() {
			g := processor.Process(
				context.Background(),
				logr.Discard(),
				upsertEventBatch(gc, gw, svc, hr, btls, tlsSecret),
			)
			Expect(g).ToNot(BeNil())

			Expect(backendTLSPolicyResolved(g)).To(BeFalse())
			Expect(listenerResolved(g)).To(BeFalse())
			// Guard against false positives where the policy/listener are simply missing.
			policy := g.BackendTLSPolicies[btlsNsName]
			Expect(policy).ToNot(BeNil())
			Expect(policy.Valid).To(BeFalse())
			Expect(listenerHasResolvedRefsFalse(g)).To(BeTrue())
			Expect(ctbResolved(g)).To(BeFalse())
		})
	})

	When("the referenced ClusterTrustBundle is created", func() {
		It("reconciles both references to resolved without re-upserting the policy or listener", func() {
			g := processor.Process(context.Background(), logr.Discard(), upsertEventBatch(ctb))
			Expect(g).ToNot(BeNil())

			Expect(ctbResolved(g)).To(BeTrue())
			Expect(backendTLSPolicyResolved(g)).To(BeTrue())
			Expect(listenerResolved(g)).To(BeTrue())
			// Establish the baseline bytes so the rotation case below proves a real replacement.
			Expect(ctbCACert(g)).To(Equal([]byte(caBlockCTB)))
		})
	})

	When("the referenced ClusterTrustBundle's spec.trustBundle is rotated", func() {
		It("propagates the replacement CA to both the backend and frontend bundles", func() {
			rotated := ctb.DeepCopy()
			rotated.Spec.TrustBundle = caBlockCTBRotated
			rotated.ResourceVersion = "2"

			g := processor.Process(context.Background(), logr.Discard(), upsertEventBatch(rotated))
			Expect(g).ToNot(BeNil())

			// Both references remain resolved after the rotation.
			Expect(ctbResolved(g)).To(BeTrue())
			Expect(backendTLSPolicyResolved(g)).To(BeTrue())
			Expect(listenerResolved(g)).To(BeTrue())

			// The shared resolved bundle (consumed by both the backend and frontend data-plane paths)
			// now holds the replacement CA rather than the original bytes.
			Expect(ctbCACert(g)).To(Equal([]byte(caBlockCTBRotated)))
			Expect(ctbCACert(g)).ToNot(Equal([]byte(caBlockCTB)))
		})
	})

	When("the referenced ClusterTrustBundle is deleted", func() {
		It("reverts both references back to not resolved", func() {
			g := processor.Process(
				context.Background(),
				logr.Discard(),
				deleteEventBatch(deleteBatchEntry{obj: ctb, nsname: ctbNsName}),
			)
			Expect(g).ToNot(BeNil())

			Expect(ctbResolved(g)).To(BeFalse())
			Expect(backendTLSPolicyResolved(g)).To(BeFalse())
			Expect(listenerResolved(g)).To(BeFalse())
			Expect(listenerHasResolvedRefsFalse(g)).To(BeTrue())
		})
	})
})

func TestEndpointSliceDeleteTriggersRebuild(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	endpointSliceOwnership := resolver.NewEndpointSliceOwnership()

	processor := NewChangeProcessorImpl(ChangeProcessorConfig{
		GatewayCtlrName:        controllerName,
		GatewayClassName:       gcName,
		Validators:             createAlwaysValidValidators(),
		MustExtractGVK:         kinds.NewMustExtractGKV(createScheme()),
		EndpointSliceOwnership: endpointSliceOwnership,
	})

	gc := &v1.GatewayClass{
		ObjectMeta: metav1.ObjectMeta{Name: gcName},
		Spec:       v1.GatewayClassSpec{ControllerName: controllerName},
	}
	gw := createGateway("gw", v1.AllowedListeners{}, createHTTPListener())

	kindService := v1.Kind("Service")
	testNamespace := v1.Namespace("test")
	backendRef := createHTTPBackendRef(&kindService, "backend", &testNamespace)
	hr := createHTTPRoute("hr", "gw", "example.com", backendRef)

	svcNsName := types.NamespacedName{Namespace: "test", Name: "backend"}
	svc := &apiv1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: svcNsName.Namespace, Name: svcNsName.Name},
	}

	sliceNsName := types.NamespacedName{Namespace: "test", Name: "backend-abc"}
	slice := &discoveryV1.EndpointSlice{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: sliceNsName.Namespace,
			Name:      sliceNsName.Name,
			Labels:    map[string]string{index.KubernetesServiceNameLabel: svcNsName.Name},
		},
	}

	gr := processor.Process(context.Background(), logr.Discard(), upsertEventBatch(gc, gw, hr, svc))
	g.Expect(gr).ToNot(BeNil())
	g.Expect(gr.ReferencedServices).To(HaveKey(svcNsName))

	gr = processor.Process(context.Background(), logr.Discard(), upsertEventBatch(slice))
	g.Expect(gr).ToNot(BeNil(), "CONTROL: upsert should trigger a rebuild")

	endpointSliceOwnership.Replace(svcNsName, []discoveryV1.EndpointSlice{*slice})

	gr = processor.Process(context.Background(), logr.Discard(), events.EventBatch{
		&events.DeleteEvent{Type: &discoveryV1.EndpointSlice{}, NamespacedName: sliceNsName},
	})
	g.Expect(gr).ToNot(BeNil(), "EndpointSlice deletion should trigger a rebuild")
}

func TestMergedWAFBundles(t *testing.T) {
	t.Parallel()

	bundleKeyA := graph.WAFBundleKey("default_policy-a")
	bundleKeyB := graph.WAFBundleKey("default_policy-b")

	graphBundle := &graph.WAFBundleData{Data: []byte("graph data"), Checksum: "graph-checksum"}
	polledBundle := &graph.WAFBundleData{Data: []byte("polled data"), Checksum: "polled-checksum"}

	tests := []struct {
		name            string
		graphBundles    map[graph.WAFBundleKey]*graph.WAFBundleData
		polledBundles   map[graph.WAFBundleKey]*graph.WAFBundleData
		polledFunc      func() map[graph.WAFBundleKey]*graph.WAFBundleData
		expectedKeys    []graph.WAFBundleKey
		expectNil       bool
		expectPolledWin bool // for overlapping key, polled data should win
	}{
		{
			name:         "both nil returns nil",
			graphBundles: nil,
			polledFunc:   nil,
			expectNil:    true,
		},
		{
			name:         "nil PolledWAFBundles func returns graph bundles only",
			graphBundles: map[graph.WAFBundleKey]*graph.WAFBundleData{bundleKeyA: graphBundle},
			polledFunc:   nil,
			expectedKeys: []graph.WAFBundleKey{bundleKeyA},
		},
		{
			name:         "nil graph bundles returns polled bundles only",
			graphBundles: nil,
			polledFunc: func() map[graph.WAFBundleKey]*graph.WAFBundleData {
				return map[graph.WAFBundleKey]*graph.WAFBundleData{bundleKeyA: polledBundle}
			},
			expectedKeys: []graph.WAFBundleKey{bundleKeyA},
		},
		{
			name:         "polled bundles override graph bundles for same key",
			graphBundles: map[graph.WAFBundleKey]*graph.WAFBundleData{bundleKeyA: graphBundle},
			polledFunc: func() map[graph.WAFBundleKey]*graph.WAFBundleData {
				return map[graph.WAFBundleKey]*graph.WAFBundleData{bundleKeyA: polledBundle}
			},
			expectedKeys:    []graph.WAFBundleKey{bundleKeyA},
			expectPolledWin: true,
		},
		{
			name:         "disjoint keys are merged",
			graphBundles: map[graph.WAFBundleKey]*graph.WAFBundleData{bundleKeyA: graphBundle},
			polledFunc: func() map[graph.WAFBundleKey]*graph.WAFBundleData {
				return map[graph.WAFBundleKey]*graph.WAFBundleData{bundleKeyB: polledBundle}
			},
			expectedKeys: []graph.WAFBundleKey{bundleKeyA, bundleKeyB},
		},
		{
			name:         "PolledWAFBundles returning nil treated as empty",
			graphBundles: map[graph.WAFBundleKey]*graph.WAFBundleData{bundleKeyA: graphBundle},
			polledFunc: func() map[graph.WAFBundleKey]*graph.WAFBundleData {
				return nil
			},
			expectedKeys: []graph.WAFBundleKey{bundleKeyA},
		},
		{
			name:         "both empty returns nil",
			graphBundles: map[graph.WAFBundleKey]*graph.WAFBundleData{},
			polledFunc: func() map[graph.WAFBundleKey]*graph.WAFBundleData {
				return map[graph.WAFBundleKey]*graph.WAFBundleData{}
			},
			expectNil: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			processor := &ChangeProcessorImpl{
				cfg: ChangeProcessorConfig{
					PolledWAFBundles: tt.polledFunc,
				},
			}

			if tt.graphBundles != nil {
				processor.latestGraph = &graph.Graph{
					ReferencedWAFBundles: tt.graphBundles,
				}
			}

			result := processor.mergedWAFBundles()

			if tt.expectNil {
				g.Expect(result).To(BeNil())
				return
			}

			g.Expect(result).To(HaveLen(len(tt.expectedKeys)))
			for _, key := range tt.expectedKeys {
				g.Expect(result).To(HaveKey(key))
			}

			if tt.expectPolledWin {
				g.Expect(result[bundleKeyA]).To(Equal(polledBundle))
			}
		})
	}
}

func TestProcessIgnoresRetryAndReconcileEvents(t *testing.T) {
	t.Parallel()

	nsName := types.NamespacedName{Namespace: "default", Name: "test"}

	tests := []struct {
		event any
		name  string
	}{
		{name: "ConfigRetryEvent", event: events.ConfigRetryEvent{Deployment: nsName}},
		{name: "WAFBundleReconcileEvent", event: events.WAFBundleReconcileEvent{PolicyNsName: nsName}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			processor := NewChangeProcessorImpl(ChangeProcessorConfig{
				GatewayCtlrName:  controllerName,
				GatewayClassName: gcName,
				Validators:       createAlwaysValidValidators(),
				MustExtractGVK:   kinds.NewMustExtractGKV(createScheme()),
			})

			process := func() {
				g.Expect(processor.Process(context.Background(), logr.Discard(), events.EventBatch{test.event})).
					To(BeNil())
			}
			g.Expect(process).ToNot(Panic())

			// The handler forces a rebuild for these events; Process itself must accept them.
			processor.ForceRebuild()
			g.Expect(func() {
				g.Expect(processor.Process(context.Background(), logr.Discard(), events.EventBatch{test.event})).
					ToNot(BeNil())
			}).ToNot(Panic())
		})
	}
}

func TestGetLatestGraphReturnsSnapshot(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	gatewayNsName := types.NamespacedName{Namespace: "default", Name: "gw"}
	policyKey := graph.PolicyKey{NsName: types.NamespacedName{Namespace: "default", Name: "pol"}}
	processor := &ChangeProcessorImpl{
		latestGraph: &graph.Graph{
			Gateways: map[types.NamespacedName]*graph.Gateway{
				gatewayNsName: {
					Source: &v1.Gateway{ObjectMeta: metav1.ObjectMeta{Name: "gw", Namespace: "default"}},
					Listeners: []*graph.Listener{{
						Conditions: []conditions.Condition{{Type: string(v1.ListenerConditionAccepted)}},
					}},
				},
			},
			NGFPolicies: map[graph.PolicyKey]*graph.Policy{
				policyKey: {
					Conditions: []conditions.Condition{{Type: string(v1.RouteConditionAccepted)}},
				},
			},
		},
	}

	snapshot := processor.GetLatestGraph()
	snapshot.Gateways[gatewayNsName].Listeners[0].Conditions[0].Type = "Changed"
	snapshot.NGFPolicies[policyKey].Conditions[0].Type = "Changed"

	latest := processor.GetLatestGraph()
	g.Expect(latest.Gateways[gatewayNsName].Listeners[0].Conditions[0].Type).
		To(Equal(string(v1.ListenerConditionAccepted)))
	g.Expect(latest.NGFPolicies[policyKey].Conditions[0].Type).To(Equal(string(v1.RouteConditionAccepted)))
}
