package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	ngfAPI "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/conditions"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
	"github.com/nginx/nginx-gateway-fabric/v2/tests/framework"
)

var _ = Describe("ProxySettingsPolicy", Ordered, Label("functional", "proxy-settings"), func() {
	var (
		files = []string{
			"proxy-settings-policy/app.yaml",
			"proxy-settings-policy/gateway.yaml",
			"proxy-settings-policy/routes.yaml",
			"proxy-settings-policy/grpc-backend.yaml",
		}

		namespace string

		nginxPodName string
	)

	BeforeAll(func() {
		namespace = fmt.Sprintf("proxy-settings-%d", GinkgoParallelProcess())

		ns := &core.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name: namespace,
			},
		}
		Expect(resourceManager.Apply([]client.Object{ns})).To(Succeed())
		Expect(resourceManager.ApplyFromFiles(files, namespace)).To(Succeed())
		Expect(resourceManager.WaitForAppsToBeReady(namespace)).To(Succeed())

		nginxPodNames, err := resourceManager.GetReadyNginxPodNames(
			namespace,
			timeoutConfig.GetStatusTimeout,
		)
		Expect(err).ToNot(HaveOccurred())
		Expect(nginxPodNames).To(HaveLen(1))

		nginxPodName = nginxPodNames[0]
		setUpPortForward(nginxPodName, namespace)
	})

	AfterAll(func() {
		framework.AddNginxLogsAndEventsToReport(resourceManager, namespace)
		cleanUpPortForward()

		Expect(resourceManager.DeleteNamespace(namespace)).To(Succeed())
	})

	When("valid ProxySettingsPolicies are created for both: Gateway and HTTPRoute", func() {
		var (
			policies = []string{
				"proxy-settings-policy/gateway-proxy-settings.yaml",
				"proxy-settings-policy/coffee-http-proxy-settings.yaml",
			}

			baseURL string
		)

		BeforeAll(func() {
			Expect(resourceManager.ApplyFromFiles(policies, namespace)).To(Succeed())
			port := helpers.BuildPortFwdPort(80, portFwdPort)
			baseURL = helpers.BuildPortFwdURL("cafe.example.com", port)
		})

		AfterAll(func() {
			Expect(resourceManager.DeleteFromFiles(policies, namespace)).To(Succeed())
		})

		Specify("policies are Accepted", func() {
			policyExpectations := []policyStatusExpectation{
				createPolicyExpectation(
					"gateway-proxy-settings",
					namespace,
					metav1.ConditionTrue,
					gatewayv1.PolicyReasonAccepted,
				),
				createPolicyExpectation(
					"coffee-http-proxy-settings",
					namespace,
					metav1.ConditionTrue,
					gatewayv1.PolicyReasonAccepted,
				),
			}
			waitForPoliciesVerification(policyExpectations)

			condType := string(conditions.ProxySettingsPolicyAffected)
			Expect(resourceManager.WaitForGatewayPolicyAffected(
				types.NamespacedName{Name: "gateway", Namespace: namespace}, condType, timeoutConfig.GetStatusTimeout,
			)).To(Succeed())

			Expect(resourceManager.WaitForHTTPRoutePolicyAffected(
				types.NamespacedName{Name: "coffee", Namespace: namespace}, condType, timeoutConfig.GetStatusTimeout,
			)).To(Succeed())
		})

		Context("verify working traffic", func() {
			It("should return a 200 response for HTTPRoutes", func() {
				framework.VerifyRequest(
					timeoutConfig,
					baseURL+"/coffee",
					address,
					framework.RequestSucceedsWith("Coffee chunk"),
					framework.WithContextDisabled(),
				)
				framework.VerifyRequest(timeoutConfig, baseURL+"/tea", address, framework.RequestSucceedsWith("URI: /tea"))
			})
		})

		Context("nginx config", func() {
			var (
				conf       *framework.Payload
				filePrefix string
			)

			BeforeAll(func() {
				filePrefix = fmt.Sprintf("/etc/nginx/includes/ProxySettingsPolicy_%s", namespace)
				conf = framework.MustGetNginxConfig(&resourceManager, nginxPodName, namespace)
			})

			DescribeTable("is set properly for",
				func(getExpCfgs func() []framework.ExpectedNginxField) {
					for _, expCfg := range getExpCfgs() {
						Expect(framework.ValidateNginxFieldExists(conf, expCfg)).To(Succeed())
					}
				},
				Entry("gateway policy", func() []framework.ExpectedNginxField {
					return []framework.ExpectedNginxField{
						{
							Directive: "include",
							Value:     fmt.Sprintf("%s_gateway-proxy-settings.conf", filePrefix),
							File:      "http.conf",
						},
						{
							Directive: "proxy_buffer_size",
							Value:     "4k",
							File:      fmt.Sprintf("%s_gateway-proxy-settings.conf", filePrefix),
						},
						{
							Directive: "proxy_buffers",
							Value:     "8 4k",
							File:      fmt.Sprintf("%s_gateway-proxy-settings.conf", filePrefix),
						},
						{
							Directive: "proxy_busy_buffers_size",
							Value:     "16k",
							File:      fmt.Sprintf("%s_gateway-proxy-settings.conf", filePrefix),
						},
					}
				}),
				Entry("coffee route policy", func() []framework.ExpectedNginxField {
					return []framework.ExpectedNginxField{
						{
							Directive: "include",
							Value:     fmt.Sprintf("%s_coffee-http-proxy-settings.conf", filePrefix),
							File:      "http.conf",
							Server:    "cafe.example.com",
							Location:  "/coffee",
						},
						{
							Directive: "proxy_buffer_size",
							Value:     "16k",
							File:      fmt.Sprintf("%s_coffee-http-proxy-settings.conf", filePrefix),
						},
						{
							Directive: "proxy_buffers",
							Value:     "16 64k",
							File:      fmt.Sprintf("%s_coffee-http-proxy-settings.conf", filePrefix),
						},
						{
							Directive: "proxy_busy_buffers_size",
							Value:     "128k",
							File:      fmt.Sprintf("%s_coffee-http-proxy-settings.conf", filePrefix),
						},
					}
				}),
			)
		})
	})

	When("valid ProxySettingsPolicies are created for both: Gateway and GRPCRoute", func() {
		policies := []string{
			"proxy-settings-policy/gateway-and-coffee-enabled-grpc-proxy-settings.yaml",
		}

		BeforeAll(func() {
			Expect(resourceManager.ApplyFromFiles(policies, namespace)).To(Succeed())
		})

		AfterAll(func() {
			Expect(resourceManager.DeleteFromFiles(policies, namespace)).To(Succeed())
		})

		Specify("policies are Accepted", func() {
			policyExpectations := []policyStatusExpectation{
				createPolicyExpectation(
					"gateway-proxy-settings",
					namespace,
					metav1.ConditionTrue,
					gatewayv1.PolicyReasonAccepted,
				),
				createPolicyExpectation(
					"coffee-grpc-proxy-settings",
					namespace,
					metav1.ConditionTrue,
					gatewayv1.PolicyReasonAccepted,
				),
			}
			waitForPoliciesVerification(policyExpectations)

			condType := string(conditions.ProxySettingsPolicyAffected)
			Expect(resourceManager.WaitForGatewayPolicyAffected(
				types.NamespacedName{Name: "gateway", Namespace: namespace}, condType, timeoutConfig.GetStatusTimeout,
			)).To(Succeed())

			Expect(resourceManager.WaitForGRPCRoutePolicyAffected(
				types.NamespacedName{Name: "grpc-route", Namespace: namespace}, condType, timeoutConfig.GetStatusTimeout,
			)).To(Succeed())
		})

		Context("nginx config", func() {
			var (
				conf       *framework.Payload
				filePrefix string
			)

			BeforeAll(func() {
				filePrefix = fmt.Sprintf("/etc/nginx/includes/ProxySettingsPolicy_%s", namespace)
				conf = framework.MustGetNginxConfig(&resourceManager, nginxPodName, namespace)
			})

			DescribeTable("is set properly for",
				func(getExpCfgs func() []framework.ExpectedNginxField) {
					for _, expCfg := range getExpCfgs() {
						Expect(framework.ValidateNginxFieldExists(conf, expCfg)).To(Succeed())
					}
				},
				Entry("gateway policy", func() []framework.ExpectedNginxField {
					return []framework.ExpectedNginxField{
						{
							Directive: "include",
							Value:     fmt.Sprintf("%s_gateway-proxy-settings.conf", filePrefix),
							File:      "http.conf",
						},
						{
							Directive: "proxy_buffering",
							Value:     "on",
							File:      fmt.Sprintf("%s_gateway-proxy-settings.conf", filePrefix),
						},
						{
							Directive: "proxy_buffer_size",
							Value:     "16k",
							File:      fmt.Sprintf("%s_gateway-proxy-settings.conf", filePrefix),
						},
						{
							Directive: "proxy_buffers",
							Value:     "16 64k",
							File:      fmt.Sprintf("%s_gateway-proxy-settings.conf", filePrefix),
						},
						{
							Directive: "proxy_busy_buffers_size",
							Value:     "128k",
							File:      fmt.Sprintf("%s_gateway-proxy-settings.conf", filePrefix),
						},
					}
				}),
				Entry("grpc route policy", func() []framework.ExpectedNginxField {
					return []framework.ExpectedNginxField{
						{
							Directive: "include",
							Value:     fmt.Sprintf("%s_coffee-grpc-proxy-settings.conf", filePrefix),
							File:      "http.conf",
							Server:    "*.example.com",
							Location:  "/helloworld.Greeter/SayHello",
						},
						{
							Directive: "proxy_buffering",
							Value:     "on",
							File:      fmt.Sprintf("%s_coffee-grpc-proxy-settings.conf", filePrefix),
						},
						{
							Directive: "proxy_buffer_size",
							Value:     "4k",
							File:      fmt.Sprintf("%s_coffee-grpc-proxy-settings.conf", filePrefix),
						},
						{
							Directive: "proxy_buffers",
							Value:     "8 4k",
							File:      fmt.Sprintf("%s_coffee-grpc-proxy-settings.conf", filePrefix),
						},
						{
							Directive: "proxy_busy_buffers_size",
							Value:     "16k",
							File:      fmt.Sprintf("%s_coffee-grpc-proxy-settings.conf", filePrefix),
						},
					}
				}),
			)
		})
	})

	When("valid ProxySettingsPolicies are created for HTTPRoute only", func() {
		var (
			policies = []string{
				"proxy-settings-policy/coffee-http-proxy-settings.yaml",
			}

			baseURL string
		)

		BeforeAll(func() {
			Expect(resourceManager.ApplyFromFiles(policies, namespace)).To(Succeed())

			port := helpers.BuildPortFwdPort(80, portFwdPort)
			baseURL = helpers.BuildPortFwdURL("cafe.example.com", port)
		})

		AfterAll(func() {
			Expect(resourceManager.DeleteFromFiles(policies, namespace)).To(Succeed())
		})

		Specify("policy is Accepted", func() {
			waitForPoliciesVerification([]policyStatusExpectation{
				createPolicyExpectation(
					"coffee-http-proxy-settings",
					namespace,
					metav1.ConditionTrue,
					gatewayv1.PolicyReasonAccepted,
				),
			})

			Expect(resourceManager.WaitForHTTPRoutePolicyAffected(
				types.NamespacedName{Name: "coffee", Namespace: namespace},
				string(conditions.ProxySettingsPolicyAffected),
				timeoutConfig.GetStatusTimeout,
			)).To(Succeed())
		})

		Context("verify working traffic", func() {
			It("should return a 200 response for HTTPRoutes", func() {
				framework.VerifyRequest(
					timeoutConfig,
					baseURL+"/coffee",
					address,
					framework.RequestSucceedsWith("Coffee chunk"),
					framework.WithContextDisabled(),
				)
				framework.VerifyRequest(timeoutConfig, baseURL+"/tea", address, framework.RequestSucceedsWith("URI: /tea"))
			})
		})

		Context("nginx config", func() {
			var (
				conf       *framework.Payload
				filePrefix string
			)

			BeforeAll(func() {
				filePrefix = fmt.Sprintf("/etc/nginx/includes/ProxySettingsPolicy_%s", namespace)
				conf = framework.MustGetNginxConfig(&resourceManager, nginxPodName, namespace)
			})

			DescribeTable("is set properly for",
				func(getExpCfgs func() []framework.ExpectedNginxField) {
					for _, expCfg := range getExpCfgs() {
						Expect(framework.ValidateNginxFieldExists(conf, expCfg)).To(Succeed())
					}
				},
				Entry("coffee route policy", func() []framework.ExpectedNginxField {
					return []framework.ExpectedNginxField{
						{
							Directive: "include",
							Value:     fmt.Sprintf("%s_coffee-http-proxy-settings.conf", filePrefix),
							File:      "http.conf",
							Server:    "cafe.example.com",
							Location:  "/coffee",
						},
						{
							Directive: "proxy_buffer_size",
							Value:     "16k",
							File:      fmt.Sprintf("%s_coffee-http-proxy-settings.conf", filePrefix),
						},
						{
							Directive: "proxy_buffers",
							Value:     "16 64k",
							File:      fmt.Sprintf("%s_coffee-http-proxy-settings.conf", filePrefix),
						},
						{
							Directive: "proxy_busy_buffers_size",
							Value:     "128k",
							File:      fmt.Sprintf("%s_coffee-http-proxy-settings.conf", filePrefix),
						},
					}
				}),
			)
		})
	})

	When("valid ProxySettingsPolicies are created for Gateway only", func() {
		var (
			policies = []string{
				"proxy-settings-policy/gateway-proxy-settings.yaml",
			}

			baseURL string
		)

		BeforeAll(func() {
			Expect(resourceManager.ApplyFromFiles(policies, namespace)).To(Succeed())

			port := helpers.BuildPortFwdPort(80, portFwdPort)
			baseURL = helpers.BuildPortFwdURL("cafe.example.com", port)
		})

		AfterAll(func() {
			Expect(resourceManager.DeleteFromFiles(policies, namespace)).To(Succeed())
		})

		Specify("policy is Accepted", func() {
			waitForPoliciesVerification([]policyStatusExpectation{
				createPolicyExpectation(
					"gateway-proxy-settings",
					namespace,
					metav1.ConditionTrue,
					gatewayv1.PolicyReasonAccepted,
				),
			})

			Expect(resourceManager.WaitForGatewayPolicyAffected(
				types.NamespacedName{Name: "gateway", Namespace: namespace},
				string(conditions.ProxySettingsPolicyAffected),
				timeoutConfig.GetStatusTimeout,
			)).To(Succeed())
		})

		Context("verify working traffic", func() {
			It("should return a 200 response only for HTTPRoute tea, and fail for coffee", func() {
				framework.VerifyRequest(
					timeoutConfig,
					baseURL+"/coffee",
					address,
					framework.RequestFails(),
					framework.WithContextDisabled(),
				)
				framework.VerifyRequest(timeoutConfig, baseURL+"/tea", address, framework.RequestSucceedsWith("URI: /tea"))
			})
		})

		Context("nginx config", func() {
			var (
				conf       *framework.Payload
				filePrefix string
			)

			BeforeAll(func() {
				filePrefix = fmt.Sprintf("/etc/nginx/includes/ProxySettingsPolicy_%s", namespace)
				conf = framework.MustGetNginxConfig(&resourceManager, nginxPodName, namespace)
			})

			DescribeTable("is set properly for",
				func(getExpCfgs func() []framework.ExpectedNginxField) {
					for _, expCfg := range getExpCfgs() {
						Expect(framework.ValidateNginxFieldExists(conf, expCfg)).To(Succeed())
					}
				},
				Entry("gateway policy", func() []framework.ExpectedNginxField {
					return []framework.ExpectedNginxField{
						{
							Directive: "include",
							Value:     fmt.Sprintf("%s_gateway-proxy-settings.conf", filePrefix),
							File:      "http.conf",
						},
						{
							Directive: "proxy_buffer_size",
							Value:     "4k",
							File:      fmt.Sprintf("%s_gateway-proxy-settings.conf", filePrefix),
						},
						{
							Directive: "proxy_buffers",
							Value:     "8 4k",
							File:      fmt.Sprintf("%s_gateway-proxy-settings.conf", filePrefix),
						},
						{
							Directive: "proxy_busy_buffers_size",
							Value:     "16k",
							File:      fmt.Sprintf("%s_gateway-proxy-settings.conf", filePrefix),
						},
					}
				}),
			)
		})
	})

	When("valid HTTPRoute ProxySettingsPolicies with more than one TargetRef", func() {
		policies := []string{
			"proxy-settings-policy/two-targetrefs-http-proxy-settings.yaml",
		}

		BeforeAll(func() {
			Expect(resourceManager.ApplyFromFiles(policies, namespace)).To(Succeed())
		})

		AfterAll(func() {
			Expect(resourceManager.DeleteFromFiles(policies, namespace)).To(Succeed())
		})

		Specify("policy is Accepted", func() {
			waitForPoliciesVerification([]policyStatusExpectation{
				createPolicyExpectation(
					"coffee-http-proxy-settings",
					namespace,
					metav1.ConditionTrue,
					gatewayv1.PolicyReasonAccepted,
				),
			})

			condType := string(conditions.ProxySettingsPolicyAffected)
			Expect(resourceManager.WaitForHTTPRoutePolicyAffected(
				types.NamespacedName{Name: "coffee", Namespace: namespace}, condType, timeoutConfig.GetStatusTimeout,
			)).To(Succeed())

			Expect(resourceManager.WaitForHTTPRoutePolicyAffected(
				types.NamespacedName{Name: "tea", Namespace: namespace}, condType, timeoutConfig.GetStatusTimeout,
			)).To(Succeed())
		})
	})

	When("invalid conflicting HTTPRoute ProxySettingsPolicies", func() {
		policies := []string{
			"proxy-settings-policy/conflicting-http-proxy-settings.yaml",
		}

		BeforeAll(func() {
			Expect(resourceManager.ApplyFromFiles(policies, namespace)).To(Succeed())
		})

		AfterAll(func() {
			Expect(resourceManager.DeleteFromFiles(policies, namespace)).To(Succeed())
		})

		Context("verify that conflicting HTTPRoute ProxySettingsPolicies are not accepted", func() {
			Specify("policies have correct status", func() {
				policyExpectations := []policyStatusExpectation{
					createPolicyExpectation(
						"http-proxy-settings-1",
						namespace,
						metav1.ConditionTrue,
						gatewayv1.PolicyReasonAccepted,
					),
					createPolicyExpectation(
						"http-proxy-settings-2",
						namespace,
						metav1.ConditionFalse,
						gatewayv1.PolicyReasonConflicted,
					),
					createPolicyExpectation(
						"http-proxy-settings-3",
						namespace,
						metav1.ConditionFalse,
						gatewayv1.PolicyReasonConflicted,
					),
				}
				waitForPoliciesVerification(policyExpectations)
			})
		})
	})

	When("valid ProxySettingsPolicies with timeout fields are created for Gateway", func() {
		var (
			policies = []string{
				"proxy-settings-policy/gateway-timeout-proxy-settings.yaml",
			}

			baseURL string
		)

		BeforeAll(func() {
			Expect(resourceManager.ApplyFromFiles(policies, namespace)).To(Succeed())

			port := helpers.BuildPortFwdPort(80, portFwdPort)
			baseURL = helpers.BuildPortFwdURL("cafe.example.com", port)
		})

		AfterAll(func() {
			Expect(resourceManager.DeleteFromFiles(policies, namespace)).To(Succeed())
		})

		Specify("policy is Accepted", func() {
			waitForPoliciesVerification([]policyStatusExpectation{
				createPolicyExpectation(
					"gateway-timeout-proxy-settings",
					namespace,
					metav1.ConditionTrue,
					gatewayv1.PolicyReasonAccepted,
				),
			})

			Expect(resourceManager.WaitForGatewayPolicyAffected(
				types.NamespacedName{Name: "gateway", Namespace: namespace},
				string(conditions.ProxySettingsPolicyAffected),
				timeoutConfig.GetStatusTimeout,
			)).To(Succeed())
		})

		Context("verify working traffic", func() {
			It("should return a 200 response for HTTPRoutes", func() {
				framework.VerifyRequest(timeoutConfig, baseURL+"/tea", address, framework.RequestSucceedsWith("URI: /tea"))
			})
		})

		Context("nginx config", func() {
			var (
				conf       *framework.Payload
				filePrefix string
			)

			BeforeAll(func() {
				filePrefix = fmt.Sprintf("/etc/nginx/includes/ProxySettingsPolicy_%s", namespace)
				conf = framework.MustGetNginxConfig(&resourceManager, nginxPodName, namespace)
			})

			DescribeTable("is set properly for",
				func(getExpCfgs func() []framework.ExpectedNginxField) {
					for _, expCfg := range getExpCfgs() {
						Expect(framework.ValidateNginxFieldExists(conf, expCfg)).To(Succeed())
					}
				},
				Entry("gateway timeout policy", func() []framework.ExpectedNginxField {
					return []framework.ExpectedNginxField{
						{
							Directive: "include",
							Value:     fmt.Sprintf("%s_gateway-timeout-proxy-settings.conf", filePrefix),
							File:      "http.conf",
						},
						{
							Directive: "proxy_connect_timeout",
							Value:     "5s",
							File:      fmt.Sprintf("%s_gateway-timeout-proxy-settings.conf", filePrefix),
						},
						{
							Directive: "proxy_read_timeout",
							Value:     "60s",
							File:      fmt.Sprintf("%s_gateway-timeout-proxy-settings.conf", filePrefix),
						},
						{
							Directive: "proxy_send_timeout",
							Value:     "30s",
							File:      fmt.Sprintf("%s_gateway-timeout-proxy-settings.conf", filePrefix),
						},
					}
				}),
			)
		})
	})

	When("invalid buffering Gateway and HTTPRoute ProxySettingsPolicies", func() {
		policies := []string{
			"proxy-settings-policy/gateway-and-coffee-invalid-buffers-proxy-settings.yaml",
		}

		BeforeAll(func() {
			Expect(resourceManager.ApplyFromFiles(policies, namespace)).To(Succeed())
		})

		AfterAll(func() {
			Expect(resourceManager.DeleteFromFiles(policies, namespace)).To(Succeed())
		})

		Specify("policies are Invalid", func() {
			policyExpectations := []policyStatusExpectation{
				createPolicyExpectation(
					"coffee-http-proxy-settings",
					namespace,
					metav1.ConditionFalse,
					gatewayv1.PolicyReasonInvalid,
				),
				createPolicyExpectation(
					"gateway-proxy-settings",
					namespace,
					metav1.ConditionFalse,
					gatewayv1.PolicyReasonInvalid,
				),
			}
			waitForPoliciesVerification(policyExpectations)
		})
	})

	When("valid ProxySettingsPolicies with caching fields are created for Gateway", func() {
		policies := []string{
			"proxy-settings-policy/caching-settings-oss.yaml",
		}
		proxySettings := []string{
			"proxy-settings-policy/caching-proxy-settings.yaml",
		}

		BeforeAll(func() {
			Expect(resourceManager.ApplyFromFiles(proxySettings, namespace)).To(Succeed())
			Expect(resourceManager.ApplyFromFiles(policies, namespace)).To(Succeed())
		})

		AfterAll(func() {
			Expect(resourceManager.DeleteFromFiles(policies, namespace)).To(Succeed())
		})

		Specify("policy is Accepted", func() {
			waitForPoliciesVerification([]policyStatusExpectation{
				createPolicyExpectation(
					"caching-proxy-settings",
					namespace,
					metav1.ConditionTrue,
					gatewayv1.PolicyReasonAccepted,
				),
			})
		})

		Context("nginx config", func() {
			var (
				conf       *framework.Payload
				filePrefix string
			)

			BeforeAll(func() {
				filePrefix = fmt.Sprintf("/etc/nginx/includes/ProxySettingsPolicy_%s", namespace)
				conf = framework.MustGetNginxConfig(&resourceManager, nginxPodName, namespace)
			})

			DescribeTable("is set properly for",
				func(getExpCfgs func() []framework.ExpectedNginxField) {
					for _, expCfg := range getExpCfgs() {
						Expect(framework.ValidateNginxFieldExists(conf, expCfg)).To(Succeed())
					}
				},
				Entry("caching policy", func() []framework.ExpectedNginxField {
					return []framework.ExpectedNginxField{
						{
							Directive:             "proxy_cache_path",
							Value:                 "keys_zone=nginx_gateway_cache_1_2:15m",
							File:                  "http.conf",
							ValueSubstringAllowed: true,
						},
						{
							Directive: "include",
							Value:     fmt.Sprintf("%s_caching-proxy-settings.conf", filePrefix),
							File:      "http.conf",
						},
						{
							Directive: "proxy_cache",
							Value:     "nginx_gateway_cache_1_2",
							File:      fmt.Sprintf("%s_caching-proxy-settings.conf", filePrefix),
						},
						{
							Directive: "proxy_cache_valid",
							Value:     "any 10m",
							File:      fmt.Sprintf("%s_caching-proxy-settings.conf", filePrefix),
						},
						{
							Directive: "proxy_cache_valid",
							Value:     "404 20m",
							File:      fmt.Sprintf("%s_caching-proxy-settings.conf", filePrefix),
						},
						{
							Directive: "proxy_cache_key",
							Value:     "$scheme$host$request_uri$request_method",
							File:      fmt.Sprintf("%s_caching-proxy-settings.conf", filePrefix),
						},
						{
							Directive: "proxy_cache_use_stale",
							Value:     "error timeout updating http_500",
							File:      fmt.Sprintf("%s_caching-proxy-settings.conf", filePrefix),
						},
						{
							Directive: "proxy_cache_revalidate",
							Value:     "on",
							File:      fmt.Sprintf("%s_caching-proxy-settings.conf", filePrefix),
						},
						{
							Directive: "proxy_cache_background_update",
							Value:     "on",
							File:      fmt.Sprintf("%s_caching-proxy-settings.conf", filePrefix),
						},
						{
							Directive: "proxy_cache_min_uses",
							Value:     "3",
							File:      fmt.Sprintf("%s_caching-proxy-settings.conf", filePrefix),
						},
						{
							Directive: "proxy_cache_methods",
							Value:     "GET HEAD POST",
							File:      fmt.Sprintf("%s_caching-proxy-settings.conf", filePrefix),
						},
						{
							Directive: "proxy_cache_lock",
							Value:     "on",
							File:      fmt.Sprintf("%s_caching-proxy-settings.conf", filePrefix),
						},
						{
							Directive: "proxy_cache_lock_timeout",
							Value:     "5s",
							File:      fmt.Sprintf("%s_caching-proxy-settings.conf", filePrefix),
						},
						{
							Directive: "proxy_cache_lock_age",
							Value:     "30s",
							File:      fmt.Sprintf("%s_caching-proxy-settings.conf", filePrefix),
						},
						{
							Directive: "proxy_no_cache",
							Value:     "$cookie_nocache $arg_nocache",
							File:      fmt.Sprintf("%s_caching-proxy-settings.conf", filePrefix),
						},
						{
							Directive: "proxy_cache_bypass",
							Value:     "$http_authorization",
							File:      fmt.Sprintf("%s_caching-proxy-settings.conf", filePrefix),
						},
						{
							Directive: "proxy_ignore_headers",
							Value:     "X-Accel-Expires Set-Cookie",
							File:      fmt.Sprintf("%s_caching-proxy-settings.conf", filePrefix),
						},
					}
				}),
			)
		})
	})

	When("a valid cache purge ProxySettingsPolicy is created for Gateway on NGINX Plus", func() {
		policies := []string{
			"proxy-settings-policy/caching-settings-plus.yaml",
		}

		BeforeAll(func() {
			if !*plusEnabled {
				Skip("Skipping NGINX Plus cache purge test on NGINX OSS")
			}

			Expect(resourceManager.ApplyFromFiles(policies, namespace)).To(Succeed())
		})

		AfterAll(func() {
			Expect(resourceManager.DeleteFromFiles(policies, namespace)).To(Succeed())
		})

		Specify("policy is Accepted", func() {
			waitForPoliciesVerification([]policyStatusExpectation{
				createPolicyExpectation(
					"caching-proxy-settings",
					namespace,
					metav1.ConditionTrue,
					gatewayv1.PolicyReasonAccepted,
				),
			})
		})

		It("sets the cache purge directive and geo allowlist properly", func() {
			filePrefix := fmt.Sprintf("/etc/nginx/includes/ProxySettingsPolicy_%s", namespace)
			conf := framework.MustGetNginxConfig(&resourceManager, nginxPodName, namespace)

			Expect(framework.ValidateNginxFieldExists(conf, framework.ExpectedNginxField{
				Directive:             "proxy_cache_purge",
				Value:                 "$nginx_gateway_cache_purge_",
				ValueSubstringAllowed: true,
				File:                  fmt.Sprintf("%s_caching-proxy-settings.conf", filePrefix),
			})).To(Succeed())

			Expect(framework.ValidateNginxFieldExists(conf, framework.ExpectedNginxField{
				Directive:             "geo",
				Value:                 "$nginx_gateway_cache_allow_",
				ValueSubstringAllowed: true,
				File:                  fmt.Sprintf("%s_caching-proxy-settings_cache_purge_geo.conf", filePrefix),
			})).To(Succeed())

			Expect(framework.ValidateNginxFieldExists(conf, framework.ExpectedNginxField{
				Directive:             "map",
				Value:                 "$request_method $nginx_gateway_cache_purge_",
				ValueSubstringAllowed: true,
				File:                  fmt.Sprintf("%s_caching-proxy-settings_cache_purge_geo.conf", filePrefix),
			})).To(Succeed())
		})
	})

	Context("MCPRoute: ProxySettingsPolicies target MCPRoutes", Label("mcp-route"), func() {
		files := []string{
			"proxy-settings-policy/mcp-route.yaml",
			"proxy-settings-policy/mcp-proxy-settings.yaml",
		}
		var mcp mcpClient

		BeforeAll(func() {
			Expect(resourceManager.ApplyFromFiles(files, namespace)).To(Succeed())
			Expect(resourceManager.WaitForAppsToBeReady(namespace)).To(Succeed())
			mcp = mcpClient{port: helpers.BuildPortFwdPort(80, portFwdPort)}
		})

		AfterAll(func() {
			Expect(resourceManager.DeleteFromFiles(files, namespace)).To(Succeed())
		})

		nsName := func(name string) types.NamespacedName {
			return types.NamespacedName{Name: name, Namespace: namespace}
		}

		It("are Accepted with the MCPRoute as ancestor, and each MCPRoute reports ProxySettingsPolicyAffected", func() {
			expectMCPPolicyAffected(&ngfAPI.ProxySettingsPolicy{}, nsName("mcp-timeout"), nsName("mcp-timeout"),
				"ProxySettingsPolicyAffected")
			expectMCPPolicyAffected(&ngfAPI.ProxySettingsPolicy{}, nsName("mcp-caching"), nsName("mcp-caching"),
				"ProxySettingsPolicyAffected")
			expectMCPPolicyAffected(&ngfAPI.ProxySettingsPolicy{}, nsName("mcp-members"), nsName("mcp-members"),
				"ProxySettingsPolicyAffected")
		})

		It("applies to the member call locations of a rule with multiple members, while the member list "+
			"locations keep their fixed timeouts", func() {
			const host = "mcp-members.example.com"

			By("checking tools/list merges the tools of both members")
			Eventually(func(g Gomega) {
				resp := mcp.send(host, "/mcp", "tools/list", newJSONRPCBody("tools/list"), nil)
				g.Expect(resp.err).ToNot(HaveOccurred())
				g.Expect(resp.status).To(Equal(http.StatusOK))
				g.Expect(string(resp.body)).To(ContainSubstring(`"name":"a__mcp-server_echo"`))
				g.Expect(string(resp.body)).To(ContainSubstring(`"name":"b__mcp-server-b_echo"`))
			}).WithTimeout(timeoutConfig.RequestTimeout).WithPolling(time.Second).Should(Succeed())

			By("checking each member call location has the policy's values, each once, and no caching, and each " +
				"member list location keeps buffering off and the 10s list timeouts")
			// The route can be served before the policy is in the config, so poll until it is.
			Eventually(func(g Gomega) {
				conf, err := resourceManager.GetNginxConfig(nginxPodName, namespace, "")
				g.Expect(err).ToNot(HaveOccurred())

				for _, member := range []string{"-member0-call", "-member1-call"} {
					directives := mcpMemberLocationDirectives(g, conf, host, member)
					g.Expect(directiveValues(directives, "proxy_buffering")).To(Equal([]string{"on"}), member)
					g.Expect(directiveValues(directives, "proxy_connect_timeout")).To(Equal([]string{"3s"}), member)
					g.Expect(directiveValues(directives, "proxy_read_timeout")).To(Equal([]string{"30s"}), member)
					g.Expect(directiveValues(directives, "proxy_send_timeout")).To(Equal([]string{"4s"}), member)
					g.Expect(directiveValues(directives, "proxy_cache")).To(Equal([]string{"off"}), member)
				}

				for _, member := range []string{"-member0-list", "-member1-list"} {
					directives := mcpMemberLocationDirectives(g, conf, host, member)
					g.Expect(directiveValues(directives, "proxy_buffering")).To(Equal([]string{"off"}), member)
					g.Expect(directiveValues(directives, "proxy_connect_timeout")).To(Equal([]string{"10s"}), member)
					g.Expect(directiveValues(directives, "proxy_read_timeout")).To(Equal([]string{"10s"}), member)
					g.Expect(directiveValues(directives, "proxy_send_timeout")).To(Equal([]string{"10s"}), member)
				}
			}).WithTimeout(timeoutConfig.GetStatusTimeout).WithPolling(time.Second).Should(Succeed())
		})

		It("replaces the MCP buffering and read timeout defaults, each directive once, and closes an idle "+
			"subscriptions/listen stream after the policy's read timeout", func() {
			const host = "mcp-timeout.example.com"
			mcp.expectServedBy(host, "/mcp", "mcp-server", nil)

			By("checking the location has proxy_buffering off and proxy_read_timeout 5s, each once")
			Eventually(func(g Gomega) {
				conf, err := resourceManager.GetNginxConfig(nginxPodName, namespace, "")
				g.Expect(err).ToNot(HaveOccurred())
				directives := mcpLocationDirectives(g, conf, host)
				g.Expect(directiveValues(directives, "proxy_buffering")).To(Equal([]string{"off"}))
				g.Expect(directiveValues(directives, "proxy_read_timeout")).To(Equal([]string{"5s"}))
			}).WithTimeout(timeoutConfig.GetStatusTimeout).WithPolling(time.Second).Should(Succeed())

			By("opening an idle subscriptions/listen stream")
			ctx, cancel := context.WithTimeout(context.Background(), timeoutConfig.RequestTimeout+30*time.Second)
			defer cancel()
			resp := mcp.openStream(ctx, host, "/mcp", "subscriptions/listen")
			defer resp.Body.Close()

			By("checking NGINX closes the stream after the 5s read timeout, well before the 1h MCP default")
			start := time.Now()
			closed := make(chan struct{})
			go func() {
				_, _ = io.Copy(io.Discard, resp.Body)
				close(closed)
			}()
			Eventually(closed).WithTimeout(20 * time.Second).Should(BeClosed())
			Expect(time.Since(start)).To(BeNumerically(">=", 4*time.Second))
		})

		It("ignores caching on an MCPRoute: the policy is PartiallyProgrammed, no cache is configured "+
			"and the MCP defaults stay", func() {
			const host = "mcp-caching.example.com"

			By("checking the policy reports Programmed=True with reason PartiallyProgrammed")
			Eventually(func(g Gomega) {
				var psp ngfAPI.ProxySettingsPolicy
				g.Expect(resourceManager.Get(context.Background(), nsName("mcp-caching"), &psp)).To(Succeed())
				g.Expect(psp.Status.Ancestors).To(HaveLen(1))
				cond := meta.FindStatusCondition(psp.Status.Ancestors[0].Conditions,
					string(conditions.PolicyConditionProgrammed))
				g.Expect(cond).ToNot(BeNil())
				g.Expect(cond.Status).To(Equal(metav1.ConditionTrue))
				g.Expect(cond.Reason).To(Equal(string(conditions.PolicyReasonPartiallyProgrammed)))
				g.Expect(cond.Message).To(Equal(conditions.PolicyMessageMCPRouteCachingIgnored))
			}).WithTimeout(timeoutConfig.GetStatusTimeout).WithPolling(500 * time.Millisecond).Should(Succeed())

			mcp.expectServedBy(host, "/mcp", "mcp-server", nil)

			By("checking the location has proxy_cache off only, and the MCP buffering and read timeout defaults")
			Eventually(func(g Gomega) {
				conf, err := resourceManager.GetNginxConfig(nginxPodName, namespace, "")
				g.Expect(err).ToNot(HaveOccurred())
				directives := mcpLocationDirectives(g, conf, host)
				g.Expect(directiveValues(directives, "proxy_cache")).To(Equal([]string{"off"}))
				g.Expect(directiveValues(directives, "proxy_cache_valid")).To(BeEmpty())
				g.Expect(directiveValues(directives, "proxy_buffering")).To(Equal([]string{"off"}))
				g.Expect(directiveValues(directives, "proxy_read_timeout")).To(Equal([]string{mcpReadTimeout}))
			}).WithTimeout(timeoutConfig.GetStatusTimeout).WithPolling(time.Second).Should(Succeed())
		})
	})
})

type policyStatusExpectation struct {
	nsname   types.NamespacedName
	expected framework.PolicyCondition
}

// createPolicyExpectation creates a single policy status expectation.
func createPolicyExpectation(
	name, ns string,
	status metav1.ConditionStatus,
	reason gatewayv1.PolicyConditionReason,
) policyStatusExpectation {
	return policyStatusExpectation{
		nsname:   types.NamespacedName{Name: name, Namespace: ns},
		expected: framework.PolicyCondition{Status: status, Reason: reason},
	}
}

// waitForPoliciesVerification waits for multiple ProxySettingsPolicies to reach
// the expected condition status.
func waitForPoliciesVerification(policyExpectations []policyStatusExpectation) {
	GinkgoHelper()
	for _, expectation := range policyExpectations {
		Expect(resourceManager.WaitForPolicyStatus(
			expectation.nsname,
			&ngfAPI.ProxySettingsPolicy{},
			expectation.expected,
			framework.AncestorsMatchTargetRefs,
		)).To(Succeed())
	}
}
