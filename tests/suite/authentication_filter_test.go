package main

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	ngfAPI "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	ngfAPIv1alpha2 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha2"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
	"github.com/nginx/nginx-gateway-fabric/v2/tests/framework"
)

var _ = Describe("AuthenticationFilter", Ordered, Label("functional", "auth-filter"), func() {
	var (
		files = []string{
			"authentication-filter/cafe.yaml",
			"authentication-filter/gateway.yaml",
			"authentication-filter/grpc-backend.yaml",
		}

		namespace string

		port         int
		nginxPodName string
	)

	BeforeAll(func() {
		namespace = fmt.Sprintf("authentication-filter-%d", GinkgoParallelProcess())
		// Manifests hardcode the Keycloak service DNS.
		resourceManager.AddTextReplacement("authentication-filter.svc", namespace+".svc")

		ns := &core.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name: namespace,
			},
		}

		Expect(resourceManager.Apply([]client.Object{ns})).To(Succeed())

		// Generate self-signed TLS certificate for the Gateway's HTTPS listener
		cafeCert, err := framework.GenerateSelfSignedCACert("cafe.example.com")
		Expect(err).ToNot(HaveOccurred())

		cafeTLSSecret := &core.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "cafe-tls-secret",
				Namespace: namespace,
			},
			Type: core.SecretTypeTLS,
			Data: map[string][]byte{
				core.TLSCertKey:       cafeCert.CertPEM,
				core.TLSPrivateKeyKey: cafeCert.KeyPEM,
			},
		}

		Expect(resourceManager.Apply([]client.Object{cafeTLSSecret})).To(Succeed())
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
		port = helpers.BuildPortFwdPort(80, portFwdPort)
	})

	AfterAll(func() {
		resourceManager.RemoveTextReplacement("authentication-filter.svc")
		cleanUpPortForward()

		Expect(resourceManager.DeleteNamespace(namespace)).To(Succeed())
	})

	Context("Basic Auth AuthenticationFilter", func() {
		When("valid Basic AuthenticationFilters are applied to the resources", func() {
			authenticationFilters := []string{
				"authentication-filter/basic-valid-auth.yaml",
			}

			BeforeAll(func() {
				Expect(resourceManager.ApplyFromFiles(authenticationFilters, namespace)).To(Succeed())
				Expect(resourceManager.WaitForAppsToBeReady(namespace)).To(Succeed())
			})

			AfterAll(func() {
				framework.AddNginxLogsAndEventsToReport(resourceManager, namespace)
				Expect(resourceManager.DeleteFromFiles(authenticationFilters, namespace)).To(Succeed())
			})

			Specify("authenticationFilters are accepted", func() {
				authenticationFilterNames := []string{
					"basic-auth1",
					"basic-auth2",
					"basic-auth-grpc",
				}

				for _, name := range authenticationFilterNames {
					nsname := types.NamespacedName{Name: name, Namespace: namespace}

					Eventually(checkForAuthenticationFilterToBeAccepted).
						WithArguments(nsname).
						WithTimeout(timeoutConfig.GetStatusTimeout).
						WithPolling(500*time.Millisecond).
						Should(Succeed(), fmt.Sprintf("%s was not accepted", name))
				}
			})

			Context("verify traffic with valid Basic AuthenticationFilter configurations for HTTPRoutes", func() {
				type test struct {
					desc         string
					url          string // since port is not available at this point, we build full URL in the test
					path         string
					headers      map[string]string
					expected     string
					responseCode int
				}

				DescribeTable("Authenticated and unauthenticated requests",
					func(tests []test) {
						for _, test := range tests {
							GinkgoWriter.Printf("Test case: %s, expected response code: %d\n", test.desc, test.responseCode)
							if test.responseCode == 200 {
								Eventually(
									func() error {
										return framework.ExpectRequestToSucceed(
											timeoutConfig.RequestTimeout,
											fmt.Sprintf("%s%d%s", test.url, port, test.path),
											address,
											test.expected,
											framework.WithRequestHeaders(test.headers))
									}).
									WithTimeout(timeoutConfig.RequestTimeout).
									WithPolling(500 * time.Millisecond).
									Should(Succeed())
							} else {
								Eventually(
									func() error {
										return framework.Expect401Response(
											timeoutConfig.RequestTimeout,
											fmt.Sprintf("%s%d%s", test.url, port, test.path),
											address,
											framework.WithRequestHeaders(test.headers))
									}).
									WithTimeout(timeoutConfig.RequestTimeout).
									WithPolling(500 * time.Millisecond).
									Should(Succeed())
							}
						}
					},
					Entry("Requests configurations", []test{
						// Expect 200 response code
						{
							desc: "Send https /coffee1 traffic with basic-auth1",
							url:  "http://cafe.example.com:",
							path: "/coffee1",
							headers: map[string]string{
								"Authorization": "Basic dXNlcjE6cGFzc3dvcmQx",
							},
							expected:     "URI: /coffee1",
							responseCode: 200,
						},
						{
							desc: "Send https /coffee2 traffic with basic-auth1",
							url:  "http://cafe.example.com:",
							path: "/coffee2",
							headers: map[string]string{
								"Authorization": "Basic dXNlcjE6cGFzc3dvcmQx",
							},
							expected:     "URI: /coffee2",
							responseCode: 200,
						},
						{
							desc: "Send https /tea traffic with basic-auth2",
							url:  "http://cafe.example.com:",
							path: "/tea",
							headers: map[string]string{
								"Authorization": "Basic dXNlcjI6cGFzc3dvcmQy",
							},
							expected:     "URI: /tea",
							responseCode: 200,
						},
						{
							desc:         "Send https /latte traffic without authentication",
							url:          "http://cafe.example.com:",
							path:         "/latte",
							headers:      nil,
							expected:     "URI: /latte",
							responseCode: 200,
						},
						// Expect 401 response code
						{
							desc: "Send https /coffee1 traffic with wrong authentication",
							url:  "http://cafe.example.com:",
							path: "/coffee1",
							headers: map[string]string{
								"Authorization": "Basic 0000",
							},
							responseCode: 401,
						},
						{
							desc:         "Send https /coffee1 traffic without authentication",
							url:          "http://cafe.example.com:",
							path:         "/coffee1",
							responseCode: 401,
						},
						{
							desc: "Send https /tea traffic with wrong authentication",
							url:  "http://cafe.example.com:",
							path: "/tea",
							headers: map[string]string{
								"Authorization": "Basic 0000",
							},
							responseCode: 401,
						},
						{
							desc:         "Send https /tea traffic without authentication",
							url:          "http://cafe.example.com:",
							path:         "/tea",
							responseCode: 401,
						},
					}),
				)
			})

			Context("verify traffic with valid Basic AuthenticationFilter configurations for GRPCRoutes", func() {
				type test struct {
					headers      map[string]string
					desc         string
					responseCode int
				}

				DescribeTable("Authenticated and unauthenticated requests",
					func(tests []test) {
						for _, test := range tests {
							GinkgoWriter.Printf("Test case: %s, expected response code: %d\n", test.desc, test.responseCode)
							if test.responseCode == 200 {
								Eventually(
									func() error {
										return framework.ExpectGRPCRequestToSucceed(
											timeoutConfig.RequestTimeout,
											fmt.Sprintf("%s:%d", address, port),
											framework.WithRequestHeaders(test.headers),
										)
									}).
									WithTimeout(timeoutConfig.RequestTimeout).
									WithPolling(500 * time.Millisecond).
									Should(Succeed())
							} else {
								Eventually(
									func() error {
										return framework.ExpectUnauthenticatedGRPCRequest(
											timeoutConfig.RequestTimeout,
											fmt.Sprintf("%s:%d", address, port),
											framework.WithRequestHeaders(test.headers),
										)
									}).
									WithTimeout(timeoutConfig.RequestTimeout).
									WithPolling(500 * time.Millisecond).
									Should(Succeed())
							}
						}
					},
					Entry("Requests with valid authentication", []test{
						// Expect 200 response code
						{
							desc: "Send gRPC request with basic-auth2",
							headers: map[string]string{
								"Authorization": "Basic dXNlcjI6cGFzc3dvcmQy",
							},
							responseCode: 200,
						},
						// Expect Unauthenticated response code
						{
							desc: "Send gRPC request with invalid authentication",
							headers: map[string]string{
								"Authorization": "Basic 00000",
							},
							responseCode: 204,
						},
						{
							desc:         "Send gRPC request without authentication",
							responseCode: 204,
						},
					}),
				)
			})

			Context("nginx directives", func() {
				var (
					conf       *framework.Payload
					filePrefix string
				)
				const (
					auth1Suffix = "basic-auth1"
					auth2Suffix = "basic-auth2"
					grpcSuffix  = "basic-auth-grpc"
				)

				BeforeAll(func() {
					filePrefix = fmt.Sprintf("/etc/nginx/secrets/basic_auth_%s", namespace)
					conf = framework.MustGetNginxConfig(&resourceManager, nginxPodName, namespace)
				})

				DescribeTable("are set properly for",
					func(getExpCfgs func() []framework.ExpectedNginxField) {
						for _, expCfg := range getExpCfgs() {
							Expect(framework.ValidateNginxFieldExists(conf, expCfg)).To(Succeed())
						}
					},
					Entry("HTTP authentication", func() []framework.ExpectedNginxField {
						return []framework.ExpectedNginxField{
							{
								Directive: "auth_basic_user_file",
								Value:     fmt.Sprintf("%s_%s", filePrefix, auth1Suffix),
								File:      "http.conf",
								Server:    "*.example.com",
								Location:  "/coffee1",
							},
							{
								Directive: "auth_basic",
								Value:     fmt.Sprintf("Restricted %s", auth1Suffix),
								File:      "http.conf",
								Server:    "*.example.com",
								Location:  "/coffee1",
							},
							{
								Directive: "auth_basic_user_file",
								Value:     fmt.Sprintf("%s_%s", filePrefix, auth1Suffix),
								File:      "http.conf",
								Server:    "*.example.com",
								Location:  "/coffee2",
							},
							{
								Directive: "auth_basic",
								Value:     fmt.Sprintf("Restricted %s", auth1Suffix),
								File:      "http.conf",
								Server:    "*.example.com",
								Location:  "/coffee2",
							},
							{
								Directive: "auth_basic_user_file",
								Value:     fmt.Sprintf("%s_%s", filePrefix, auth2Suffix),
								File:      "http.conf",
								Server:    "*.example.com",
								Location:  "/tea",
							},
							{
								Directive: "auth_basic",
								Value:     fmt.Sprintf("Restricted %s", auth2Suffix),
								File:      "http.conf",
								Server:    "*.example.com",
								Location:  "/tea",
							},
						}
					}),
					Entry("GRPC authentication", func() []framework.ExpectedNginxField {
						return []framework.ExpectedNginxField{
							{
								Directive: "auth_basic_user_file",
								Value:     fmt.Sprintf("%s_%s", filePrefix, grpcSuffix),
								File:      "http.conf",
								Server:    "*.example.com",
								Location:  "/helloworld.Greeter/SayHello",
							},
							{
								Directive: "auth_basic",
								Value:     fmt.Sprintf("Restricted %s", grpcSuffix),
								File:      "http.conf",
								Server:    "*.example.com",
								Location:  "/helloworld.Greeter/SayHello",
							},
						}
					}),
				)
			})
		})

		When("invalid Basic AuthenticationFilters are applied to the resources", func() {
			var (
				invalidAuthenticationFilters = []string{
					"authentication-filter/basic-invalid-auth.yaml",
				}
				wrongWorkspaceAuthenticationFilter = []string{
					"authentication-filter/basic-valid-auth3.yaml",
				}
				wrongNamespace = "wrong-namespace"
			)

			BeforeAll(func() {
				wns := &core.Namespace{
					ObjectMeta: metav1.ObjectMeta{
						Name: wrongNamespace,
					},
				}
				Expect(resourceManager.Apply([]client.Object{wns})).To(Succeed())
				Expect(resourceManager.ApplyFromFiles(wrongWorkspaceAuthenticationFilter, wrongNamespace)).To(Succeed())
				Expect(resourceManager.ApplyFromFiles(invalidAuthenticationFilters, namespace)).To(Succeed())
				Expect(resourceManager.WaitForAppsToBeReady(namespace)).To(Succeed())
			})

			AfterAll(func() {
				framework.AddNginxLogsAndEventsToReport(resourceManager, namespace)
				Expect(resourceManager.DeleteFromFiles(invalidAuthenticationFilters, namespace)).To(Succeed())
				Expect(resourceManager.DeleteFromFiles(wrongWorkspaceAuthenticationFilter, wrongNamespace)).To(Succeed())
				Expect(resourceManager.DeleteNamespace(wrongNamespace)).To(Succeed())
			})

			Specify("authenticationFilters are accepted", func() {
				validAuthenticationFilters := []string{
					"basic-auth1",
					"basic-auth2",
				}
				invalidNamespaceAuthenticationFilterNames := "basic-auth3"

				// Check that valid AuthenticationFilters are accepted regardless of invalid ones
				for _, name := range validAuthenticationFilters {
					nsname := types.NamespacedName{Name: name, Namespace: namespace}
					Eventually(checkForAuthenticationFilterToBeAccepted).
						WithArguments(nsname).
						WithTimeout(timeoutConfig.GetStatusTimeout).
						WithPolling(500*time.Millisecond).
						Should(Succeed(), fmt.Sprintf("%s was not accepted", name))
				}

				// Each invalid AuthenticationFilter must be rejected for its own reason.
				rejectionMessages := map[string]string{
					"basic-auth-wrong-key": fmt.Sprintf(
						"spec.basic.secretRef: Invalid value: \"secret %[1]s/basic-auth-wrong-key is invalid\": "+
							"opaque secret %[1]s/basic-auth-wrong-key does not contain the expected key \"auth\"",
						namespace,
					),
					"basic-auth-unsupported-type": fmt.Sprintf(
						"spec.basic.secretRef: Invalid value: \"secret %s/basic-auth-unsupported-type is invalid\": "+
							"unsupported secret type \"nginx.org/htpasswd\"",
						namespace,
					),
				}
				for name, expectedMessage := range rejectionMessages {
					expectAuthenticationFilterRejected(
						types.NamespacedName{Name: name, Namespace: namespace},
						expectedMessage,
					)
				}

				// Check that valid AuthenticationFilter in wrong namespace is accepted
				Eventually(checkForAuthenticationFilterToBeAccepted).
					WithArguments(
						types.NamespacedName{Name: invalidNamespaceAuthenticationFilterNames, Namespace: wrongNamespace},
					).
					WithTimeout(timeoutConfig.GetStatusTimeout).
					WithPolling(500*time.Millisecond).
					Should(Succeed(), fmt.Sprintf("%s was not accepted", invalidNamespaceAuthenticationFilterNames))
			})

			Context("verify traffic for HTTPRoutes configured with valid and invalid Basic AuthenticationFilters", func() {
				type test struct {
					desc         string
					url          string // since port is not available at this point, we build full URL in the test
					path         string
					headers      map[string]string
					expected     string
					responseCode int
				}

				DescribeTable("Verification for setup with valid and invalid filters configuration",
					func(tests []test) {
						for _, test := range tests {
							GinkgoWriter.Printf("Test case: %s, expected response: %d\n", test.desc, test.responseCode)
							if test.responseCode == 200 {
								Eventually(
									func() error {
										return framework.ExpectRequestToSucceed(
											timeoutConfig.RequestTimeout,
											fmt.Sprintf("%s%d%s", test.url, port, test.path),
											address,
											test.expected,
											framework.WithRequestHeaders(test.headers))
									}).
									WithTimeout(timeoutConfig.RequestTimeout).
									WithPolling(500 * time.Millisecond).
									Should(Succeed())
							} else {
								Eventually(
									func() error {
										return framework.Expect500Response(
											timeoutConfig.RequestTimeout,
											fmt.Sprintf("%s%d%s", test.url, port, test.path),
											address,
											framework.WithRequestHeaders(test.headers))
									}).
									WithTimeout(timeoutConfig.RequestTimeout).
									WithPolling(500 * time.Millisecond).
									Should(Succeed())
							}
						}
					},
					Entry("Requests configurations", []test{
						// Expect 200 response code
						{
							desc: "Send https /tea traffic with valid basic-auth2",
							url:  "http://cafe.example.com:",
							path: "/tea",
							headers: map[string]string{
								"Authorization": "Basic dXNlcjI6cGFzc3dvcmQy",
							},
							expected:     "URI: /tea",
							responseCode: 200,
						},
						{
							desc:         "Send https /latte traffic without authentication",
							url:          "http://cafe.example.com:",
							path:         "/latte",
							headers:      nil,
							expected:     "URI: /latte",
							responseCode: 200,
						},
						// Expect 500 response code
						{
							desc: "Send https /soda traffic with basic-auth3 in different namespace",
							url:  "http://cafe.example.com:",
							path: "/soda",
							headers: map[string]string{
								"Authorization": "Basic dXNlcjM6cGFzc3dvcmQz",
							},
							responseCode: 500,
						},
						{
							desc: "Send https /matcha traffic with not existing AuthenticationFilter",
							url:  "http://cafe.example.com:",
							path: "/matcha",
							headers: map[string]string{
								"Authorization": "Basic dXNlcjI6cGFzc3dvcmQy",
							},
							responseCode: 500,
						},
						{
							desc: "Send https /chocolate traffic with invalid key",
							url:  "http://cafe.example.com:",
							path: "/chocolate",
							headers: map[string]string{
								"Authorization": "Basic dXNlcjI6cGFzc3dvcmQy",
							},
							responseCode: 500,
						},
						{
							desc: "Send https /frappe traffic with twice configured AuthenticationFilters: auth1",
							url:  "http://cafe.example.com:",
							path: "/frappe",
							headers: map[string]string{
								"Authorization": "Basic dXNlcjE6cGFzc3dvcmQx",
							},
							responseCode: 500,
						},
						{
							desc: "Send https /frappe traffic with twice configured AuthenticationFilters: auth2",
							url:  "http://cafe.example.com:",
							path: "/frappe",
							headers: map[string]string{
								"Authorization": "Basic dXNlcjI6cGFzc3dvcmQy",
							},
							responseCode: 500,
						},
					}),
				)
			})

			Context("verify 500 response for invalid filter configured on GRPCRoutes", func() {
				Specify("authenticationFilters are accepted", func() {
					GinkgoWriter.Printf("Test case: Send gRPC request with invalid key AuthFilter\n")
					Eventually(framework.Expect500GRPCResponse).
						WithArguments(
							timeoutConfig.RequestTimeout,
							fmt.Sprintf("%s:%d", address, port),
							framework.WithRequestHeaders(map[string]string{
								"Authorization": "Basic dXNlcjI6cGFzc3dvcmQy",
							}),
						).
						WithTimeout(timeoutConfig.RequestTimeout).
						WithPolling(500 * time.Millisecond).
						Should(Succeed())
				})
			})
		})
	})

	Context("API Key Auth AuthenticationFilter", func() {
		When("valid API Key AuthenticationFilters are applied to the resources", func() {
			apiKeyFiles := []string{
				"authentication-filter/apikey-valid-auth.yaml",
			}

			BeforeAll(func() {
				Expect(resourceManager.ApplyFromFiles(apiKeyFiles, namespace)).To(Succeed())
				Expect(resourceManager.WaitForAppsToBeReady(namespace)).To(Succeed())
			})

			AfterAll(func() {
				framework.AddNginxLogsAndEventsToReport(resourceManager, namespace)
				Expect(resourceManager.DeleteFromFiles(apiKeyFiles, namespace)).To(Succeed())
			})

			Specify("authenticationFilters are accepted", func() {
				authenticationFilterNames := []string{
					"apikey-auth1",
					"apikey-auth2",
				}

				for _, name := range authenticationFilterNames {
					nsname := types.NamespacedName{Name: name, Namespace: namespace}

					Eventually(checkForAuthenticationFilterToBeAccepted).
						WithArguments(nsname).
						WithTimeout(timeoutConfig.GetStatusTimeout).
						WithPolling(500*time.Millisecond).
						Should(Succeed(), fmt.Sprintf("%s was not accepted", name))
				}
			})

			Context("verify traffic with valid API Key AuthenticationFilter", func() {
				type apiKeyTest struct {
					desc         string
					url          string
					path         string
					headers      map[string]string
					queryParams  string
					expected     string
					responseCode int
				}

				DescribeTable("Authenticated and unauthenticated requests",
					func(tests []apiKeyTest) {
						for _, test := range tests {
							GinkgoWriter.Printf(
								"Test case: %s, expected response code: %d\n",
								test.desc, test.responseCode,
							)

							fullURL := fmt.Sprintf("%s%d%s", test.url, port, test.path)
							if test.queryParams != "" {
								fullURL += "?" + test.queryParams
							}

							switch test.responseCode {
							case 200:
								Eventually(
									func() error {
										return framework.ExpectRequestToSucceed(
											timeoutConfig.RequestTimeout,
											fullURL,
											address,
											test.expected,
											framework.WithRequestHeaders(test.headers))
									}).
									WithTimeout(timeoutConfig.RequestTimeout).
									WithPolling(500 * time.Millisecond).
									Should(Succeed())
							case 401:
								Eventually(
									func() error {
										return framework.Expect401Response(
											timeoutConfig.RequestTimeout,
											fullURL,
											address,
											framework.WithRequestHeaders(test.headers))
									}).
									WithTimeout(timeoutConfig.RequestTimeout).
									WithPolling(500 * time.Millisecond).
									Should(Succeed())
							case 403:
								Eventually(
									func() error {
										return framework.ExpectForbiddenResponse(
											timeoutConfig.RequestTimeout,
											fullURL,
											address,
											framework.WithRequestHeaders(test.headers))
									}).
									WithTimeout(timeoutConfig.RequestTimeout).
									WithPolling(500 * time.Millisecond).
									Should(Succeed())
							}
						}
					},
					Entry("API Key via header and query param", []apiKeyTest{
						{
							desc: "Valid API key in header returns 200",
							url:  "http://cafe.example.com:",
							path: "/apikey-coffee",
							headers: map[string]string{
								"X-API-Key": "client1-key-abc123",
							},
							expected:     "URI: /apikey-coffee",
							responseCode: 200,
						},
						{
							desc: "Valid second API key in header returns 200",
							url:  "http://cafe.example.com:",
							path: "/apikey-coffee",
							headers: map[string]string{
								"X-API-Key": "client2-key-def456",
							},
							expected:     "URI: /apikey-coffee",
							responseCode: 200,
						},
						{
							desc:         "Valid API key in query param returns 200",
							url:          "http://cafe.example.com:",
							path:         "/apikey-coffee",
							queryParams:  "api_key=client1-key-abc123",
							expected:     "URI: /apikey-coffee",
							responseCode: 200,
						},
						{
							desc:         "Missing API key returns 401",
							url:          "http://cafe.example.com:",
							path:         "/apikey-coffee",
							responseCode: 401,
						},
						{
							desc: "Invalid API key returns 403",
							url:  "http://cafe.example.com:",
							path: "/apikey-coffee",
							headers: map[string]string{
								"X-API-Key": "wrong-key",
							},
							responseCode: 403,
						},
						{
							desc:         "Invalid API key in query param returns 403",
							url:          "http://cafe.example.com:",
							path:         "/apikey-coffee",
							queryParams:  "api_key=wrong-key",
							responseCode: 403,
						},
						{
							desc: "Valid key for second filter (header-only source)",
							url:  "http://cafe.example.com:",
							path: "/apikey-tea",
							headers: map[string]string{
								"X-API-Key": "team-key-ghi789",
							},
							expected:     "URI: /apikey-tea",
							responseCode: 200,
						},
						{
							desc:         "Missing key for second filter returns 401",
							url:          "http://cafe.example.com:",
							path:         "/apikey-tea",
							responseCode: 401,
						},
						{
							desc:         "Unauthenticated route (no filter) returns 200",
							url:          "http://cafe.example.com:",
							path:         "/apikey-latte",
							expected:     "URI: /apikey-latte",
							responseCode: 200,
						},
						{
							desc: "CORS+APIKey: GET with valid key returns 200",
							url:  "http://cafe.example.com:",
							path: "/apikey-cors",
							headers: map[string]string{
								"X-API-Key": "client1-key-abc123",
							},
							expected:     "URI: /apikey-cors",
							responseCode: 200,
						},
						{
							desc:         "CORS+APIKey: GET without key returns 401",
							url:          "http://cafe.example.com:",
							path:         "/apikey-cors",
							responseCode: 401,
						},
					}),
				)
			})

			Context("verify CORS preflight bypasses API key auth", func() {
				It("OPTIONS preflight without API key returns 200", func() {
					fullURL := fmt.Sprintf("http://cafe.example.com:%d/apikey-cors", port)
					Eventually(
						func() error {
							return expectOptionsResponseCode(
								timeoutConfig.RequestTimeout,
								fullURL,
								address,
								http.StatusOK,
								map[string]string{
									"Origin":                         "https://www.example.com",
									"Access-Control-Request-Method":  "GET",
									"Access-Control-Request-Headers": "X-API-Key",
								},
							)
						}).
						WithTimeout(timeoutConfig.RequestTimeout).
						WithPolling(500 * time.Millisecond).
						Should(Succeed())
				})
			})
		})
	})

	Context("NGINX Plus", func() {
		keycloakFiles := []string{
			"authentication-filter/keycloak.yaml",
		}

		var ca framework.KeyPair

		BeforeAll(func() {
			if !*plusEnabled {
				Skip("Skipping NGINX Plus AuthFilter tests on NGINX OSS")
			}

			// Generate self-signed CA and server TLS certificate for Keycloak
			keycloakDNS := fmt.Sprintf("keycloak.%s.svc.cluster.local", namespace)

			var err error
			ca, err = framework.GenerateSelfSignedCACert("Keycloak Test CA")
			Expect(err).ToNot(HaveOccurred())

			serverCert, err := framework.GenerateSignedServerCert(ca, keycloakDNS, []string{keycloakDNS, "localhost"})
			Expect(err).ToNot(HaveOccurred())

			// Create the TLS secret for Keycloak to serve HTTPS
			keycloakTLSSecret := &core.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "keycloak-tls-cert",
					Namespace: namespace,
				},
				Type: core.SecretTypeTLS,
				Data: map[string][]byte{
					core.TLSCertKey:       serverCert.CertPEM,
					core.TLSPrivateKeyKey: serverCert.KeyPEM,
				},
			}

			// Create the CA secret for the AuthenticationFilter's caCertificateRefs
			keycloakCASecret := &core.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "keycloak-ca-secret",
					Namespace: namespace,
				},
				Type: core.SecretTypeOpaque,
				Data: map[string][]byte{
					"ca.crt": ca.CertPEM,
				},
			}

			Expect(resourceManager.Apply([]client.Object{keycloakTLSSecret, keycloakCASecret})).To(Succeed())

			// Deploy Keycloak (ConfigMap, Deployment, Service)
			Expect(resourceManager.ApplyFromFiles(keycloakFiles, namespace)).To(Succeed())

			// Wait for the Keycloak pod to exist and pass its readiness probe.
			var keycloakPods []core.Pod
			Eventually(func() error {
				var getErr error
				keycloakPods, getErr = resourceManager.GetPods(namespace, client.MatchingLabels{"app": "keycloak"})
				if getErr != nil {
					return getErr
				}
				if len(keycloakPods) != 1 {
					return fmt.Errorf("expected exactly one Keycloak pod, found %d", len(keycloakPods))
				}
				for _, cond := range keycloakPods[0].Status.Conditions {
					if cond.Type == core.PodReady && cond.Status == core.ConditionTrue {
						return nil
					}
				}

				return errors.New("Keycloak pod is not ready")
			}).WithTimeout(3 * time.Minute).
				WithPolling(5 * time.Second).
				Should(Succeed())

			// The readiness probe only checks the HTTP port. The OIDC issuer is served over
			// HTTPS (:8443) and the nginx-gateway realm must finish importing before NGINX can
			// fetch the JWKS. Port-forward to Keycloak and poll the HTTPS endpoint from the
			// test process — the Keycloak image does not include curl or wget.
			keycloakProbePort := ngfHTTPSForwardedPort + portCounter
			portCounter++
			keycloakProbeStopCh := make(chan struct{})
			keycloakProbeDoneCh, err := framework.PortForward(
				resourceManager.K8sConfig,
				namespace,
				keycloakPods[0].Name,
				[]string{fmt.Sprintf("%d:8443", keycloakProbePort)},
				keycloakProbeStopCh,
			)
			Expect(err).ToNot(HaveOccurred())
			defer func() {
				close(keycloakProbeStopCh)
				<-keycloakProbeDoneCh
			}()

			httpClient, err := createSecureHTTPClient(ca.CertPEM)
			Expect(err).ToNot(HaveOccurred())

			Eventually(func() error {
				realmURL := fmt.Sprintf("https://localhost:%d/realms/nginx-gateway", keycloakProbePort)
				req, reqErr := http.NewRequestWithContext(context.Background(), http.MethodGet, realmURL, nil)
				if reqErr != nil {
					return reqErr
				}
				resp, doErr := httpClient.Do(req)
				if doErr != nil {
					return fmt.Errorf("Keycloak HTTPS realm not ready: %w", doErr)
				}
				resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					return fmt.Errorf("Keycloak realm returned status %d", resp.StatusCode)
				}
				return nil
			}).WithTimeout(3*time.Minute).
				WithPolling(5*time.Second).
				Should(Succeed(), "Keycloak nginx-gateway realm must be available over HTTPS before applying OIDC filters")
		})

		AfterAll(func() {
			if !*plusEnabled {
				Skip("Skipping NGINX Plus AuthFilter tests on NGINX OSS")
			}

			Expect(resourceManager.DeleteFromFiles(keycloakFiles, namespace)).To(Succeed())
			Expect(resourceManager.DeleteResources([]client.Object{
				&core.Secret{ObjectMeta: metav1.ObjectMeta{Name: "keycloak-tls-cert", Namespace: namespace}},
				&core.Secret{ObjectMeta: metav1.ObjectMeta{Name: "keycloak-ca-secret", Namespace: namespace}},
				&core.Secret{ObjectMeta: metav1.ObjectMeta{Name: "jwks-client-cert", Namespace: namespace}},
			})).To(Succeed())
		})

		Context("OIDC AuthenticationFilter", func() {
			When("valid OIDC AuthenticationFilter is applied", Ordered, func() {
				var (
					oidcFiles = []string{
						"authentication-filter/oidc-valid-auth.yaml",
					}
					clientPodFiles = []string{
						"authentication-filter/oidc-client-pod.yaml",
					}

					savedDNSResolver *ngfAPIv1alpha2.DNSResolver
					// nginxServiceIP is the ClusterIP of the NGINX Gateway service, looked up in BeforeAll.
					// Used by curl --resolve to map cafe.example.com to the NGINX service.
					nginxServiceIP string

					// clientPodName is the name of the in-cluster curl pod used to perform the OIDC flow.
					clientPodName = "oidc-test-client"
				)

				BeforeAll(func() {
					// Look up the kube-dns service ClusterIP for NGINX resolver configuration.
					// The OIDC issuer uses an in-cluster DNS name, so NGINX needs an explicit resolver directive.
					ctx, cancel := context.WithTimeout(context.Background(), timeoutConfig.UpdateTimeout)
					defer cancel()

					var kubeDNSSvc core.Service
					kubeDNSKey := types.NamespacedName{Name: "kube-dns", Namespace: "kube-system"}
					Expect(resourceManager.Get(ctx, kubeDNSKey, &kubeDNSSvc)).To(Succeed())
					kubeDNSIP := kubeDNSSvc.Spec.ClusterIP
					Expect(kubeDNSIP).ToNot(BeEmpty(), "kube-dns ClusterIP should not be empty")

					// Patch NginxProxy with DNS resolver pointing to kube-dns
					nginxProxyNsName := types.NamespacedName{
						Name:      fmt.Sprintf("%s-proxy-config", releaseName),
						Namespace: ngfNamespace,
					}
					var nginxProxy ngfAPIv1alpha2.NginxProxy
					Expect(resourceManager.Get(ctx, nginxProxyNsName, &nginxProxy)).To(Succeed())

					savedDNSResolver = nginxProxy.Spec.DNSResolver

					nginxProxy.Spec.DNSResolver = &ngfAPIv1alpha2.DNSResolver{
						Addresses: []ngfAPIv1alpha2.DNSResolverAddress{
							{
								Type:  ngfAPIv1alpha2.DNSResolverIPAddressType,
								Value: kubeDNSIP,
							},
						},
					}
					Expect(resourceManager.Update(ctx, &nginxProxy, nil)).To(Succeed())

					// Deploy OIDC manifests (Gateway, HTTPRoute, AuthenticationFilter, Secrets)
					Expect(resourceManager.ApplyFromFiles(oidcFiles, namespace)).To(Succeed())
					Expect(resourceManager.WaitForAppsToBeReady(namespace)).To(Succeed())

					// Look up the NGINX service ClusterIP for use with curl --resolve.
					// The service name is {gateway-name}-{gatewayClassName} (e.g. auth-gateway-nginx-1),
					// matching the naming convention used by NGF's provisioner.
					// Use Eventually because NGF creates the service asynchronously after the Gateway is applied.
					var nginxSvc core.Service
					nginxSvcKey := types.NamespacedName{Name: fmt.Sprintf("auth-gateway-%s", gatewayClassName), Namespace: namespace}
					Eventually(func() error {
						svcCtx, svcCancel := context.WithTimeout(context.Background(), timeoutConfig.GetTimeout)
						defer svcCancel()
						return resourceManager.Get(svcCtx, nginxSvcKey, &nginxSvc)
					}).WithTimeout(timeoutConfig.GetStatusTimeout).
						WithPolling(500 * time.Millisecond).
						Should(Succeed())

					nginxServiceIP = nginxSvc.Spec.ClusterIP
					Expect(nginxServiceIP).ToNot(BeEmpty(), "NGINX service ClusterIP should not be empty")
					GinkgoWriter.Printf("NGINX service ClusterIP: %s\n", nginxServiceIP)

					// Deploy the in-cluster curl client pod for performing the OIDC flow
					Expect(resourceManager.ApplyFromFiles(clientPodFiles, namespace)).To(Succeed())

					clientCtx, clientCancel := context.WithTimeout(context.Background(), timeoutConfig.CreateTimeout)
					defer clientCancel()

					Expect(resourceManager.WaitForPodsToBeReady(clientCtx, namespace)).To(Succeed())
				})

				AfterAll(func() {
					framework.AddNginxLogsAndEventsToReport(resourceManager, namespace)

					// Restore original DNS resolver on NginxProxy
					ctx, cancel := context.WithTimeout(context.Background(), timeoutConfig.UpdateTimeout)
					defer cancel()

					nginxProxyNsName := types.NamespacedName{
						Name:      fmt.Sprintf("%s-proxy-config", releaseName),
						Namespace: ngfNamespace,
					}

					var nginxProxy ngfAPIv1alpha2.NginxProxy
					Expect(resourceManager.Get(ctx, nginxProxyNsName, &nginxProxy)).To(Succeed())

					nginxProxy.Spec.DNSResolver = savedDNSResolver

					Expect(resourceManager.Update(ctx, &nginxProxy, nil)).To(Succeed())

					Expect(resourceManager.DeleteFromFiles(clientPodFiles, namespace)).To(Succeed())
					Expect(resourceManager.DeleteFromFiles(oidcFiles, namespace)).To(Succeed())
				})

				Specify("OIDC authenticationFilters are accepted", func() {
					filterNames := []string{
						"oidc-auth-coffee",
						"oidc-auth-tea",
						"oidc-authz-claims-any",
						"oidc-authz-claims-all",
						"oidc-authz-regex",
						"oidc-authz-header",
						"oidc-authz-require-all",
						"oidc-authz-nested-claim",
					}

					for _, name := range filterNames {
						nsname := types.NamespacedName{Name: name, Namespace: namespace}

						Eventually(checkForAuthenticationFilterToBeAccepted).
							WithArguments(nsname).
							WithTimeout(timeoutConfig.GetStatusTimeout).
							WithPolling(500*time.Millisecond).
							Should(Succeed(), fmt.Sprintf("%s was not accepted", name))
					}
				})

				DescribeTable("should successfully authenticate and log out via OIDC",
					func(path, logoutPath, expectedBody string) {
						// Login
						Eventually(func() error {
							ctx, cancel := context.WithTimeout(context.Background(), timeoutConfig.RequestTimeout)
							defer cancel()

							statusCode, body, err := framework.PerformOIDCLoginInCluster(
								ctx,
								resourceManager.ClientGoClient,
								resourceManager.K8sConfig,
								namespace, clientPodName,
								nginxServiceIP, "cafe.example.com", path,
								"testuser", "testpassword",
							)
							if err != nil {
								return fmt.Errorf("OIDC login failed: %w", err)
							}
							if statusCode != 200 {
								return fmt.Errorf("expected status 200, got %d, body: %s", statusCode, body)
							}
							if !strings.Contains(body, expectedBody) {
								return fmt.Errorf("expected response body to contain %q, got: %s", expectedBody, body)
							}
							return nil
						}).
							WithTimeout(timeoutConfig.RequestTimeout).
							WithPolling(5 * time.Second).
							Should(Succeed())

						// Logout
						Eventually(func() error {
							ctx, cancel := context.WithTimeout(context.Background(), timeoutConfig.RequestTimeout)
							defer cancel()

							statusCode, body, err := framework.PerformOIDCLogoutInCluster(
								ctx,
								resourceManager.ClientGoClient,
								resourceManager.K8sConfig,
								namespace, clientPodName,
								nginxServiceIP, "cafe.example.com",
								logoutPath, path,
							)
							if err != nil {
								return fmt.Errorf("OIDC logout failed: %w", err)
							}
							if statusCode != 200 {
								return fmt.Errorf("expected logout status 200, got %d, body: %s", statusCode, body)
							}
							if !strings.Contains(body, "You are logged out") {
								return fmt.Errorf(
									"expected response to contain %q, got: %s",
									"You are logged out", body,
								)
							}
							return nil
						}).
							WithTimeout(timeoutConfig.RequestTimeout).
							WithPolling(5 * time.Second).
							Should(Succeed())
					},
					Entry("coffee path with nginx-gateway-coffee client", "/coffee", "/logout-coffee", "URI: /coffee"),
					Entry("tea path with nginx-gateway-tea client", "/tea", "/logout-tea", "URI: /tea"),
					Entry("OIDC authz Any with email_verified claim",
						"/oidc-authz-claims-any", "/logout-authz-any", "URI: /oidc-authz-claims-any"),
					Entry("OIDC authz All with email_verified and preferred_username claims",
						"/oidc-authz-claims-all", "/logout-authz-all", "URI: /oidc-authz-claims-all"),
					Entry("OIDC authz Regex with email claim matching pattern",
						"/oidc-authz-regex", "/logout-authz-regex", "URI: /oidc-authz-regex"),
					Entry("OIDC authz with proxySetHeader for claims",
						"/oidc-authz-header", "/logout-authz-header", "URI: /oidc-authz-header"),
					Entry("OIDC authz with require All at top level",
						"/oidc-authz-require-all", "/logout-authz-require-all", "URI: /oidc-authz-require-all"),
					Entry("OIDC authz with nested claim (realm_access/roles)",
						"/oidc-authz-nested", "/logout-authz-nested", "URI: /oidc-authz-nested"),
				)

				Context("nginx directives", func() {
					var (
						conf           *framework.Payload
						coffeeProvider string
						teaProvider    string
						coffeeCallback string
						teaCallback    string
						issuer         string
					)

					BeforeAll(func() {
						coffeeProvider = fmt.Sprintf("%s_oidc-auth-coffee", namespace)
						teaProvider = fmt.Sprintf("%s_oidc-auth-tea", namespace)
						coffeeCallback = fmt.Sprintf("/oidc_callback_%s_oidc-auth-coffee", namespace)
						teaCallback = fmt.Sprintf("/oidc_callback_%s_oidc-auth-tea", namespace)
						issuer = fmt.Sprintf("https://keycloak.%s.svc.cluster.local:8443/realms/nginx-gateway", namespace)
						conf = framework.MustGetNginxConfig(&resourceManager, nginxPodName, namespace)
					})

					DescribeTable("are set properly for",
						func(getExpCfgs func() []framework.ExpectedNginxField) {
							for _, expCfg := range getExpCfgs() {
								Expect(framework.ValidateNginxFieldExists(conf, expCfg)).To(Succeed())
							}
						},
						Entry("coffee OIDC provider fields", func() []framework.ExpectedNginxField {
							return []framework.ExpectedNginxField{
								{
									Directive:  "issuer",
									Value:      issuer,
									File:       "http.conf",
									Block:      "oidc_provider",
									BlockValue: coffeeProvider,
								},
								{
									Directive:  "client_id",
									Value:      "nginx-gateway-coffee",
									File:       "http.conf",
									Block:      "oidc_provider",
									BlockValue: coffeeProvider,
								},
								{
									Directive:             "client_secret",
									Value:                 "oidc-coffee-client-secret",
									File:                  "http.conf",
									Block:                 "oidc_provider",
									BlockValue:            coffeeProvider,
									ValueSubstringAllowed: true,
								},
								{
									Directive:  "redirect_uri",
									Value:      coffeeCallback,
									File:       "http.conf",
									Block:      "oidc_provider",
									BlockValue: coffeeProvider,
								},
								{
									Directive:             "ssl_trusted_certificate",
									Value:                 "keycloak-ca-secret",
									File:                  "http.conf",
									Block:                 "oidc_provider",
									BlockValue:            coffeeProvider,
									ValueSubstringAllowed: true,
								},
								{
									Directive:  "logout_uri",
									Value:      "/logout-coffee",
									File:       "http.conf",
									Block:      "oidc_provider",
									BlockValue: coffeeProvider,
								},
							}
						}),
						Entry("tea OIDC provider fields", func() []framework.ExpectedNginxField {
							return []framework.ExpectedNginxField{
								{
									Directive:  "issuer",
									Value:      issuer,
									File:       "http.conf",
									Block:      "oidc_provider",
									BlockValue: teaProvider,
								},
								{
									Directive:  "client_id",
									Value:      "nginx-gateway-tea",
									File:       "http.conf",
									Block:      "oidc_provider",
									BlockValue: teaProvider,
								},
								{
									Directive:             "client_secret",
									Value:                 "oidc-tea-client-secret",
									File:                  "http.conf",
									Block:                 "oidc_provider",
									BlockValue:            teaProvider,
									ValueSubstringAllowed: true,
								},
								{
									Directive:  "redirect_uri",
									Value:      teaCallback,
									File:       "http.conf",
									Block:      "oidc_provider",
									BlockValue: teaProvider,
								},
								{
									Directive:             "ssl_trusted_certificate",
									Value:                 "keycloak-ca-secret",
									File:                  "http.conf",
									Block:                 "oidc_provider",
									BlockValue:            teaProvider,
									ValueSubstringAllowed: true,
								},
								{
									Directive:  "logout_uri",
									Value:      "/logout-tea",
									File:       "http.conf",
									Block:      "oidc_provider",
									BlockValue: teaProvider,
								},
							}
						}),
						Entry("OIDC auth directives in protected locations", func() []framework.ExpectedNginxField {
							return []framework.ExpectedNginxField{
								{
									Directive: "auth_oidc",
									Value:     coffeeProvider,
									File:      "http.conf",
									Server:    "cafe.example.com",
									Location:  "/coffee",
								},
								{
									Directive: "auth_oidc",
									Value:     teaProvider,
									File:      "http.conf",
									Server:    "cafe.example.com",
									Location:  "/tea",
								},
							}
						}),
						Entry("OIDC callback locations", func() []framework.ExpectedNginxField {
							return []framework.ExpectedNginxField{
								{
									Directive: "auth_oidc",
									Value:     coffeeProvider,
									File:      "http.conf",
									Server:    "cafe.example.com",
									Location:  coffeeCallback,
								},
								{
									Directive: "auth_oidc",
									Value:     teaProvider,
									File:      "http.conf",
									Server:    "cafe.example.com",
									Location:  teaCallback,
								},
							}
						}),
						Entry("OIDC auth_oidc directive in authz-protected location", func() []framework.ExpectedNginxField {
							return []framework.ExpectedNginxField{
								{
									Directive: "auth_oidc",
									Value:     fmt.Sprintf("%s_oidc-authz-claims-any", namespace),
									File:      "http.conf",
									Server:    "cafe.example.com",
									Location:  "/oidc-authz-claims-any",
								},
							}
						}),
						Entry("OIDC auth_jwt with token=$oidc_id_token for claim validation", func() []framework.ExpectedNginxField {
							return []framework.ExpectedNginxField{
								{
									Directive:             "auth_jwt",
									Value:                 "token=$oidc_id_token",
									File:                  "http.conf",
									Server:                "cafe.example.com",
									Location:              "/oidc-authz-claims-any",
									ValueSubstringAllowed: true,
								},
							}
						}),
						Entry("OIDC auth_jwt_require directive for authorization", func() []framework.ExpectedNginxField {
							return []framework.ExpectedNginxField{
								{
									Directive:             "auth_jwt_require",
									Value:                 "oidc_authz_claims_any",
									File:                  "http.conf",
									Server:                "cafe.example.com",
									Location:              "/oidc-authz-claims-any",
									ValueSubstringAllowed: true,
								},
							}
						}),
						Entry("OIDC proxy_set_header for claim forwarding", func() []framework.ExpectedNginxField {
							return []framework.ExpectedNginxField{
								{
									Directive:             "proxy_set_header",
									Value:                 "X-OIDC-User",
									File:                  "http.conf",
									Server:                "cafe.example.com",
									Location:              "/oidc-authz-header",
									ValueSubstringAllowed: true,
								},
								{
									Directive:             "proxy_set_header",
									Value:                 "X-OIDC-Email",
									File:                  "http.conf",
									Server:                "cafe.example.com",
									Location:              "/oidc-authz-header",
									ValueSubstringAllowed: true,
								},
							}
						}),
						Entry("OIDC auth_jwt_require directive for require All at top level", func() []framework.ExpectedNginxField {
							return []framework.ExpectedNginxField{
								{
									Directive:             "auth_jwt_require",
									Value:                 "oidc_authz_require_all",
									File:                  "http.conf",
									Server:                "cafe.example.com",
									Location:              "/oidc-authz-require-all",
									ValueSubstringAllowed: true,
								},
							}
						}),
						Entry("OIDC auth_jwt_claim_set directive for nested claim", func() []framework.ExpectedNginxField {
							return []framework.ExpectedNginxField{
								{
									Directive:             "auth_jwt_claim_set",
									Value:                 "realm_access roles",
									File:                  "http.conf",
									ValueSubstringAllowed: true,
								},
							}
						}),
						Entry("OIDC proxy_set_header for nested claim forwarding", func() []framework.ExpectedNginxField {
							return []framework.ExpectedNginxField{
								{
									Directive:             "proxy_set_header",
									Value:                 "X-ROLES-RealmAccess",
									File:                  "http.conf",
									Server:                "cafe.example.com",
									Location:              "/oidc-authz-nested",
									ValueSubstringAllowed: true,
								},
								{
									Directive:             "proxy_set_header",
									Value:                 "X-OIDC-Email",
									File:                  "http.conf",
									Server:                "cafe.example.com",
									Location:              "/oidc-authz-nested",
									ValueSubstringAllowed: true,
								},
							}
						}),
					)
				})
			})
		})
		When("valid JWT AuthenticationFilter is applied to the resources", func() {
			var (
				jwtHelper        *JWTTestHelper
				jwtSecret        *core.Secret
				jwtManifestFiles = []string{"authentication-filter/jwt-valid-auth.yaml"}
			)

			BeforeAll(func() {
				var err error
				// Generate JWT keys, JWKS, and token
				jwtHelper, err = NewJWTTestHelper("test-key-id")
				Expect(err).ToNot(HaveOccurred())

				// Create Secret with JWKS
				jwtSecret = &core.Secret{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "jwks-secret",
						Namespace: namespace,
					},
					Type: core.SecretTypeOpaque,
					StringData: map[string]string{
						"auth": jwtHelper.JWKS,
					},
				}

				// Apply secret and manifest resources
				Expect(resourceManager.Apply([]client.Object{jwtSecret})).To(Succeed())
				Expect(resourceManager.ApplyFromFiles(jwtManifestFiles, namespace)).To(Succeed())
			})

			AfterAll(func() {
				framework.AddNginxLogsAndEventsToReport(resourceManager, namespace)

				// Delete resources
				Expect(resourceManager.DeleteFromFiles(jwtManifestFiles, namespace)).To(Succeed())

				ctx, cancel := context.WithTimeout(context.Background(), timeoutConfig.DeleteTimeout)
				defer cancel()

				Expect(resourceManager.Delete(ctx, jwtSecret, nil)).To(Succeed())

				// Cleanup JWT helper (zero out sensitive data)
				if jwtHelper != nil {
					jwtHelper.Cleanup()
				}
			})

			Specify("JWT authenticationFilter is accepted", func() {
				nsname := types.NamespacedName{Name: "jwt-auth-file", Namespace: namespace}

				Eventually(checkForAuthenticationFilterToBeAccepted).
					WithArguments(nsname).
					WithTimeout(timeoutConfig.GetStatusTimeout).
					WithPolling(500*time.Millisecond).
					Should(Succeed(), "jwt-auth-file was not accepted")
			})

			Context("verify traffic with valid JWT AuthenticationFilter configuration for HTTPRoutes", func() {
				It("should successfully authenticate with valid JWT token", func() {
					Eventually(
						func() error {
							return framework.ExpectRequestToSucceed(
								timeoutConfig.RequestTimeout,
								helpers.BuildPortFwdURL("cafe.example.com/jwt-coffee", port),
								address,
								"URI: /jwt-coffee",
								framework.WithRequestHeaders(map[string]string{
									"Authorization": fmt.Sprintf("Bearer %s", jwtHelper.Token),
								}))
						}).
						WithTimeout(timeoutConfig.RequestTimeout).
						WithPolling(500 * time.Millisecond).
						Should(Succeed())
				})

				It("should return 401 for invalid JWT token", func() {
					Eventually(
						func() error {
							return framework.Expect401Response(
								timeoutConfig.RequestTimeout,
								helpers.BuildPortFwdURL("cafe.example.com/jwt-coffee", port),
								address,
								framework.WithRequestHeaders(map[string]string{
									"Authorization": "Bearer invalid.jwt.token",
								}))
						}).
						WithTimeout(timeoutConfig.RequestTimeout).
						WithPolling(500 * time.Millisecond).
						Should(Succeed())
				})
			})

			Context("nginx directives", func() {
				var (
					conf *framework.Payload
					// The JWT key file path follows the pattern: /etc/nginx/secrets/jwt_auth_{namespace}_{secret_name}
					jwtKeyFilePath string
				)

				BeforeAll(func() {
					jwtKeyFilePath = fmt.Sprintf("/etc/nginx/secrets/jwt_auth_%s_jwks-secret", namespace)
					conf = framework.MustGetNginxConfig(&resourceManager, nginxPodName, namespace)
				})

				DescribeTable("are set properly for",
					func(getExpCfgs func() []framework.ExpectedNginxField) {
						for _, expCfg := range getExpCfgs() {
							Expect(framework.ValidateNginxFieldExists(conf, expCfg)).To(Succeed())
						}
					},
					Entry("JWT authentication", func() []framework.ExpectedNginxField {
						return []framework.ExpectedNginxField{
							{
								Directive: "auth_jwt",
								Value:     "JWT Authentication",
								File:      "http.conf",
								Server:    "*.example.com",
								Location:  "/jwt-coffee",
							},
							{
								Directive: "auth_jwt_key_file",
								Value:     jwtKeyFilePath,
								File:      "http.conf",
								Server:    "*.example.com",
								Location:  "/jwt-coffee",
							},
							{
								Directive: "auth_jwt_key_cache",
								Value:     "10m",
								File:      "http.conf",
								Server:    "*.example.com",
								Location:  "/jwt-coffee",
							},
						}
					}),
				)
			})
		})

		When("JWT AuthenticationFilter with incorrect secretRef is applied", func() {
			invalidSecretManifestFiles := []string{"authentication-filter/jwt-invalid-secret.yaml"}

			BeforeAll(func() {
				// Apply manifest resources
				Expect(resourceManager.ApplyFromFiles(invalidSecretManifestFiles, namespace)).To(Succeed())
				Expect(resourceManager.WaitForAppsToBeReady(namespace)).To(Succeed())
			})

			AfterAll(func() {
				framework.AddNginxLogsAndEventsToReport(resourceManager, namespace)

				// Delete resources
				Expect(resourceManager.DeleteFromFiles(invalidSecretManifestFiles, namespace)).To(Succeed())
			})

			Context("verify traffic returns 500 for misconfigured JWT filter", func() {
				It("should return 500 when JWT filter references non-existent secret", func() {
					Eventually(
						func() error {
							return framework.Expect500Response(
								timeoutConfig.RequestTimeout,
								helpers.BuildPortFwdURL("cafe.example.com/jwt-invalid-secret", port),
								address,
								framework.WithRequestHeaders(map[string]string{
									"Authorization": "Bearer some.jwt.token",
								}))
						}).
						WithTimeout(timeoutConfig.RequestTimeout).
						WithPolling(500 * time.Millisecond).
						Should(Succeed())
				})
			})
		})

		When("JWT AuthenticationFilter with invalid secret value is applied", func() {
			invalidJWKSManifestFiles := []string{"authentication-filter/jwt-invalid-jwks.yaml"}

			BeforeAll(func() {
				// Apply manifest resources
				Expect(resourceManager.ApplyFromFiles(invalidJWKSManifestFiles, namespace)).To(Succeed())
				Expect(resourceManager.WaitForAppsToBeReady(namespace)).To(Succeed())
			})

			AfterAll(func() {
				framework.AddNginxLogsAndEventsToReport(resourceManager, namespace)

				// Delete resources
				Expect(resourceManager.DeleteFromFiles(invalidJWKSManifestFiles, namespace)).To(Succeed())
			})

			Context("verify traffic returns 401 for JWT filter with invalid JWKS", func() {
				It("should return 401 when JWT filter uses secret with invalid JWKS data", func() {
					Eventually(
						func() error {
							return framework.Expect401Response(
								timeoutConfig.RequestTimeout,
								helpers.BuildPortFwdURL("cafe.example.com/jwt-invalid-jwks", port),
								address,
								framework.WithRequestHeaders(map[string]string{
									"Authorization": "Bearer some.jwt.token",
								}))
						}).
						WithTimeout(timeoutConfig.RequestTimeout).
						WithPolling(500 * time.Millisecond).
						Should(Succeed())
				})
			})
		})

		When("valid JWT AuthenticationFilter with Remote source (Keycloak) is applied", func() {
			var (
				keycloakToken             string
				keycloakPortForwardStopCh chan struct{}
				keycloakPortForwardDoneCh chan struct{}
				keycloakLocalPort         int
				jwtRemoteManifestFiles    = []string{
					"authentication-filter/jwt-remote-auth.yaml",
				}
			)

			BeforeAll(func() {
				// Port forward to Keycloak for configuration
				GinkgoWriter.Println("Setting up port-forward to Keycloak...")
				pods, err := resourceManager.GetPods(namespace, client.MatchingLabels{
					"app": "keycloak",
				})
				Expect(err).ToNot(HaveOccurred())
				Expect(pods).ToNot(BeEmpty())
				keycloakPodName := pods[0].Name

				// Set up port forwarding using framework for token retrieval.
				// Use the proc-allocated port range to avoid collisions when running in parallel.
				keycloakLocalPort = ngfHTTPSForwardedPort + portCounter
				portCounter++
				keycloakPortForwardStopCh = make(chan struct{})
				ports := []string{fmt.Sprintf("%d:8443", keycloakLocalPort)}
				keycloakPortForwardDoneCh, err = framework.PortForward(
					resourceManager.K8sConfig,
					namespace,
					keycloakPodName,
					ports,
					keycloakPortForwardStopCh,
				)
				Expect(err).ToNot(HaveOccurred())

				// Get JWT token for test user (realm is imported via ConfigMap)
				GinkgoWriter.Println("Obtaining JWT token from Keycloak...")
				Eventually(func() error {
					var err error
					keycloakToken, err = getKeycloakUserToken(ca.CertPEM, keycloakLocalPort)
					if err != nil {
						GinkgoWriter.Printf("Token retrieval attempt failed: %v\n", err)
						return err
					}
					if keycloakToken == "" {
						return fmt.Errorf("received empty token")
					}
					return nil
				}).
					WithTimeout(30*time.Second).
					WithPolling(2*time.Second).
					Should(Succeed(), "Should obtain JWT token from Keycloak")

				GinkgoWriter.Printf("Successfully obtained token\n")

				// Apply JWT Remote AuthenticationFilter and HTTPRoute
				Expect(resourceManager.ApplyFromFiles(jwtRemoteManifestFiles, namespace)).To(Succeed())
				Expect(resourceManager.WaitForAppsToBeReady(namespace)).To(Succeed())
			})

			AfterAll(func() {
				framework.AddNginxLogsAndEventsToReport(resourceManager, namespace)

				// Clean up port forward
				if keycloakPortForwardStopCh != nil {
					GinkgoWriter.Println("Cleaning up Keycloak port-forward...")
					close(keycloakPortForwardStopCh)
					<-keycloakPortForwardDoneCh
				}

				// Delete resources
				Expect(resourceManager.DeleteFromFiles(jwtRemoteManifestFiles, namespace)).To(Succeed())
			})

			Specify("JWT remote authenticationFilters are accepted", func() {
				remoteFilterNames := []string{"jwt-remote-auth", "jwt-remote-authz"}

				for _, name := range remoteFilterNames {
					nsname := types.NamespacedName{Name: name, Namespace: namespace}
					Eventually(checkForAuthenticationFilterToBeAccepted).
						WithArguments(nsname).
						WithTimeout(timeoutConfig.GetStatusTimeout).
						WithPolling(500*time.Millisecond).
						Should(Succeed(), fmt.Sprintf("%s was not accepted", name))
				}
			})

			Context("verify traffic with valid JWT Remote AuthenticationFilter configuration for HTTPRoutes", func() {
				It("should successfully authenticate with valid JWT token from Keycloak", func() {
					Eventually(
						func() error {
							return framework.ExpectRequestToSucceed(
								timeoutConfig.RequestTimeout,
								helpers.BuildPortFwdURL("cafe.example.com/jwt-remote-coffee", port),
								address,
								"URI: /jwt-remote-coffee",
								framework.WithRequestHeaders(map[string]string{
									"Authorization": fmt.Sprintf("Bearer %s", keycloakToken),
								}))
						}).
						WithTimeout(timeoutConfig.RequestTimeout).
						WithPolling(500 * time.Millisecond).
						Should(Succeed())
				})

				It("should return 401 for invalid JWT token", func() {
					Eventually(
						func() error {
							return framework.Expect401Response(
								timeoutConfig.RequestTimeout,
								helpers.BuildPortFwdURL("cafe.example.com/jwt-remote-coffee", port),
								address,
								framework.WithRequestHeaders(map[string]string{
									"Authorization": "Bearer invalid.jwt.token",
								}))
						}).
						WithTimeout(timeoutConfig.RequestTimeout).
						WithPolling(500 * time.Millisecond).
						Should(Succeed())
				})

				It("should return 401 when no token is provided", func() {
					Eventually(
						func() error {
							return framework.Expect401Response(
								timeoutConfig.RequestTimeout,
								helpers.BuildPortFwdURL("cafe.example.com/jwt-remote-coffee", port),
								address,
							)
						}).
						WithTimeout(timeoutConfig.RequestTimeout).
						WithPolling(500 * time.Millisecond).
						Should(Succeed())
				})

				It("should allow access to unprotected endpoint without authentication", func() {
					Eventually(
						func() error {
							return framework.ExpectRequestToSucceed(
								timeoutConfig.RequestTimeout,
								helpers.BuildPortFwdURL("cafe.example.com/jwt-remote-tea", port),
								address,
								"URI: /jwt-remote-tea",
							)
						}).
						WithTimeout(timeoutConfig.RequestTimeout).
						WithPolling(500 * time.Millisecond).
						Should(Succeed())
				})
			})

			Context("verify JWT Remote AuthenticationFilter with authorization", func() {
				It("should return 200 when Keycloak token has matching claim", func() {
					// The Keycloak test user has preferred_username=testuser,
					// which matches the jwt-remote-authz filter's authorization rule.
					Eventually(
						func() error {
							return framework.ExpectRequestToSucceed(
								timeoutConfig.RequestTimeout,
								helpers.BuildPortFwdURL("cafe.example.com/jwt-remote-authz", port),
								address,
								"URI: /jwt-remote-authz",
								framework.WithRequestHeaders(map[string]string{
									"Authorization": fmt.Sprintf("Bearer %s", keycloakToken),
								}))
						}).
						WithTimeout(timeoutConfig.RequestTimeout).
						WithPolling(500 * time.Millisecond).
						Should(Succeed())
				})

				It("should return 401 for invalid JWT token on authz-protected remote endpoint", func() {
					Eventually(
						func() error {
							return framework.Expect401Response(
								timeoutConfig.RequestTimeout,
								helpers.BuildPortFwdURL("cafe.example.com/jwt-remote-authz", port),
								address,
								framework.WithRequestHeaders(map[string]string{
									"Authorization": "Bearer invalid.jwt.token",
								}))
						}).
						WithTimeout(timeoutConfig.RequestTimeout).
						WithPolling(500 * time.Millisecond).
						Should(Succeed())
				})

				It("should return 401 when no token is provided on authz-protected remote endpoint", func() {
					Eventually(
						func() error {
							return framework.Expect401Response(
								timeoutConfig.RequestTimeout,
								helpers.BuildPortFwdURL("cafe.example.com/jwt-remote-authz", port),
								address,
							)
						}).
						WithTimeout(timeoutConfig.RequestTimeout).
						WithPolling(500 * time.Millisecond).
						Should(Succeed())
				})
			})

			Context("nginx directives", func() {
				var conf *framework.Payload

				var (
					internalLocation string
					keycloakURL      string
					caCertPath       string
				)

				BeforeAll(func() {
					conf = framework.MustGetNginxConfig(&resourceManager, nginxPodName, namespace)
					internalLocation = fmt.Sprintf("/_ngf-internal-%s_jwt-remote-auth_jwks_uri", namespace)
					keycloakURL = fmt.Sprintf(
						"https://keycloak.%s.svc.cluster.local:8443/realms/nginx-gateway/protocol/openid-connect/certs",
						namespace,
					)
					caCertPath = fmt.Sprintf("/etc/nginx/secrets/jwt_remote_tls_ca_%s_keycloak-ca-secret.crt", namespace)
				})

				DescribeTable("are set properly for",
					func(getExpCfgs func() []framework.ExpectedNginxField) {
						for _, expCfg := range getExpCfgs() {
							Expect(framework.ValidateNginxFieldExists(conf, expCfg)).To(Succeed())
						}
					},
					Entry("JWT remote authentication", func() []framework.ExpectedNginxField {
						return []framework.ExpectedNginxField{
							{
								Directive: "auth_jwt",
								Value:     "JWT Remote Authentication",
								File:      "http.conf",
								Server:    "*.example.com",
								Location:  "/jwt-remote-coffee",
							},
							{
								Directive: "auth_jwt_key_request",
								Value:     fmt.Sprintf("/_ngf-internal-%s_jwt-remote-auth_jwks_uri", namespace),
								File:      "http.conf",
								Server:    "*.example.com",
								Location:  "/jwt-remote-coffee",
							},
							{
								Directive: "auth_jwt_key_cache",
								Value:     "10m",
								File:      "http.conf",
								Server:    "*.example.com",
								Location:  "/jwt-remote-coffee",
							},
						}
					}),
					Entry("JWKS location block", func() []framework.ExpectedNginxField {
						return []framework.ExpectedNginxField{
							{
								Directive: "proxy_pass",
								Value:     keycloakURL,
								File:      "http.conf",
								Server:    "*.example.com",
								Location:  internalLocation,
							},
							{
								Directive: "proxy_ssl_trusted_certificate",
								Value:     caCertPath,
								File:      "http.conf",
								Server:    "*.example.com",
								Location:  internalLocation,
							},
							{
								Directive: "proxy_ssl_verify",
								Value:     "on",
								File:      "http.conf",
								Server:    "*.example.com",
								Location:  internalLocation,
							},
							{
								Directive: "proxy_ssl_verify_depth",
								Value:     "4",
								File:      "http.conf",
								Server:    "*.example.com",
								Location:  internalLocation,
							},
							{
								Directive: "proxy_ssl_server_name",
								Value:     "on",
								File:      "http.conf",
								Server:    "*.example.com",
								Location:  internalLocation,
							},
						}
					}),
				)
			})
		})

		When("valid JWT AuthenticationFilter with authorization is applied", func() {
			var (
				jwtHelper     *JWTTestHelper
				jwtSecret     *core.Secret
				jwtAuthzFiles = []string{"authentication-filter/jwt-authz-auth.yaml"}
			)

			BeforeAll(func() {
				var err error
				jwtHelper, err = NewJWTTestHelper("test-key-id")
				Expect(err).ToNot(HaveOccurred())

				jwtSecret = &core.Secret{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "jwks-secret",
						Namespace: namespace,
					},
					Type: core.SecretTypeOpaque,
					StringData: map[string]string{
						"auth": jwtHelper.JWKS,
					},
				}

				Expect(resourceManager.Apply([]client.Object{jwtSecret})).To(Succeed())
				Expect(resourceManager.ApplyFromFiles(jwtAuthzFiles, namespace)).To(Succeed())
				Expect(resourceManager.WaitForAppsToBeReady(namespace)).To(Succeed())
			})

			AfterAll(func() {
				framework.AddNginxLogsAndEventsToReport(resourceManager, namespace)
				Expect(resourceManager.DeleteFromFiles(jwtAuthzFiles, namespace)).To(Succeed())

				ctx, cancel := context.WithTimeout(context.Background(), timeoutConfig.DeleteTimeout)
				defer cancel()
				Expect(resourceManager.Delete(ctx, jwtSecret, nil)).To(Succeed())

				if jwtHelper != nil {
					jwtHelper.Cleanup()
				}
			})

			Specify("JWT authorization authenticationFilters are accepted", func() {
				filterNames := []string{
					"jwt-authz-any-exact",
					"jwt-authz-all-claims",
					"jwt-authz-regex",
					"jwt-authz-multi-rules",
					"jwt-authz-multi-rules-all",
					"jwt-authz-proxy-header",
				}

				for _, name := range filterNames {
					nsname := types.NamespacedName{Name: name, Namespace: namespace}
					Eventually(checkForAuthenticationFilterToBeAccepted).
						WithArguments(nsname).
						WithTimeout(timeoutConfig.GetStatusTimeout).
						WithPolling(500*time.Millisecond).
						Should(Succeed(), fmt.Sprintf("%s was not accepted", name))
				}
			})

			Context("JWT authorization with Require Any, single rule, Exact match", func() {
				It("should return 200 when token has matching claim value", func() {
					token, err := jwtHelper.generateToken(map[string]interface{}{
						"sub":  "test-user",
						"role": "admin",
						"iat":  time.Now().Unix(),
						"exp":  9999999999,
					})
					Expect(err).ToNot(HaveOccurred())

					Eventually(
						func() error {
							return framework.ExpectRequestToSucceed(
								timeoutConfig.RequestTimeout,
								helpers.BuildPortFwdURL("cafe.example.com/jwt-authz-any", port),
								address,
								"URI: /jwt-authz-any",
								framework.WithRequestHeaders(map[string]string{
									"Authorization": fmt.Sprintf("Bearer %s", token),
								}))
						}).
						WithTimeout(timeoutConfig.RequestTimeout).
						WithPolling(500 * time.Millisecond).
						Should(Succeed())
				})

				It("should return 200 when token has alternative matching claim value", func() {
					token, err := jwtHelper.generateToken(map[string]interface{}{
						"sub":  "test-user",
						"role": "editor",
						"iat":  time.Now().Unix(),
						"exp":  9999999999,
					})
					Expect(err).ToNot(HaveOccurred())

					Eventually(
						func() error {
							return framework.ExpectRequestToSucceed(
								timeoutConfig.RequestTimeout,
								helpers.BuildPortFwdURL("cafe.example.com/jwt-authz-any", port),
								address,
								"URI: /jwt-authz-any",
								framework.WithRequestHeaders(map[string]string{
									"Authorization": fmt.Sprintf("Bearer %s", token),
								}))
						}).
						WithTimeout(timeoutConfig.RequestTimeout).
						WithPolling(500 * time.Millisecond).
						Should(Succeed())
				})

				It("should return 401 when token has non-matching claim value", func() {
					token, err := jwtHelper.generateToken(map[string]interface{}{
						"sub":  "test-user",
						"role": "viewer",
						"iat":  time.Now().Unix(),
						"exp":  9999999999,
					})
					Expect(err).ToNot(HaveOccurred())

					Eventually(
						func() error {
							return framework.Expect401Response(
								timeoutConfig.RequestTimeout,
								helpers.BuildPortFwdURL("cafe.example.com/jwt-authz-any", port),
								address,
								framework.WithRequestHeaders(map[string]string{
									"Authorization": fmt.Sprintf("Bearer %s", token),
								}))
						}).
						WithTimeout(timeoutConfig.RequestTimeout).
						WithPolling(500 * time.Millisecond).
						Should(Succeed())
				})

				It("should return 401 when token is missing the required claim", func() {
					token, err := jwtHelper.generateToken(map[string]interface{}{
						"sub": "test-user",
						"iat": time.Now().Unix(),
						"exp": 9999999999,
					})
					Expect(err).ToNot(HaveOccurred())

					Eventually(
						func() error {
							return framework.Expect401Response(
								timeoutConfig.RequestTimeout,
								helpers.BuildPortFwdURL("cafe.example.com/jwt-authz-any", port),
								address,
								framework.WithRequestHeaders(map[string]string{
									"Authorization": fmt.Sprintf("Bearer %s", token),
								}))
						}).
						WithTimeout(timeoutConfig.RequestTimeout).
						WithPolling(500 * time.Millisecond).
						Should(Succeed())
				})
			})

			Context("JWT authorization with Require All, multiple claims", func() {
				It("should return 200 when token satisfies ALL required claims", func() {
					token, err := jwtHelper.generateToken(map[string]interface{}{
						"sub":        "test-user",
						"role":       "admin",
						"department": "engineering",
						"iat":        time.Now().Unix(),
						"exp":        9999999999,
					})
					Expect(err).ToNot(HaveOccurred())

					Eventually(
						func() error {
							return framework.ExpectRequestToSucceed(
								timeoutConfig.RequestTimeout,
								helpers.BuildPortFwdURL("cafe.example.com/jwt-authz-all", port),
								address,
								"URI: /jwt-authz-all",
								framework.WithRequestHeaders(map[string]string{
									"Authorization": fmt.Sprintf("Bearer %s", token),
								}))
						}).
						WithTimeout(timeoutConfig.RequestTimeout).
						WithPolling(500 * time.Millisecond).
						Should(Succeed())
				})

				It("should return 401 when token is missing one required claim", func() {
					token, err := jwtHelper.generateToken(map[string]interface{}{
						"sub":  "test-user",
						"role": "admin",
						"iat":  time.Now().Unix(),
						"exp":  9999999999,
					})
					Expect(err).ToNot(HaveOccurred())

					Eventually(
						func() error {
							return framework.Expect401Response(
								timeoutConfig.RequestTimeout,
								helpers.BuildPortFwdURL("cafe.example.com/jwt-authz-all", port),
								address,
								framework.WithRequestHeaders(map[string]string{
									"Authorization": fmt.Sprintf("Bearer %s", token),
								}))
						}).
						WithTimeout(timeoutConfig.RequestTimeout).
						WithPolling(500 * time.Millisecond).
						Should(Succeed())
				})

				It("should return 401 when token has wrong value for one claim", func() {
					token, err := jwtHelper.generateToken(map[string]interface{}{
						"sub":        "test-user",
						"role":       "admin",
						"department": "marketing",
						"iat":        time.Now().Unix(),
						"exp":        9999999999,
					})
					Expect(err).ToNot(HaveOccurred())

					Eventually(
						func() error {
							return framework.Expect401Response(
								timeoutConfig.RequestTimeout,
								helpers.BuildPortFwdURL("cafe.example.com/jwt-authz-all", port),
								address,
								framework.WithRequestHeaders(map[string]string{
									"Authorization": fmt.Sprintf("Bearer %s", token),
								}))
						}).
						WithTimeout(timeoutConfig.RequestTimeout).
						WithPolling(500 * time.Millisecond).
						Should(Succeed())
				})
			})

			Context("JWT authorization with Regex claim matching", func() {
				It("should return 200 when claim value matches regex", func() {
					token, err := jwtHelper.generateToken(map[string]interface{}{
						"sub":   "test-user",
						"email": "user@example.com",
						"iat":   time.Now().Unix(),
						"exp":   9999999999,
					})
					Expect(err).ToNot(HaveOccurred())

					Eventually(
						func() error {
							return framework.ExpectRequestToSucceed(
								timeoutConfig.RequestTimeout,
								helpers.BuildPortFwdURL("cafe.example.com/jwt-authz-regex", port),
								address,
								"URI: /jwt-authz-regex",
								framework.WithRequestHeaders(map[string]string{
									"Authorization": fmt.Sprintf("Bearer %s", token),
								}))
						}).
						WithTimeout(timeoutConfig.RequestTimeout).
						WithPolling(500 * time.Millisecond).
						Should(Succeed())
				})

				It("should return 401 when claim value does not match regex", func() {
					token, err := jwtHelper.generateToken(map[string]interface{}{
						"sub":   "test-user",
						"email": "user@otherdomain.com",
						"iat":   time.Now().Unix(),
						"exp":   9999999999,
					})
					Expect(err).ToNot(HaveOccurred())

					Eventually(
						func() error {
							return framework.Expect401Response(
								timeoutConfig.RequestTimeout,
								helpers.BuildPortFwdURL("cafe.example.com/jwt-authz-regex", port),
								address,
								framework.WithRequestHeaders(map[string]string{
									"Authorization": fmt.Sprintf("Bearer %s", token),
								}))
						}).
						WithTimeout(timeoutConfig.RequestTimeout).
						WithPolling(500 * time.Millisecond).
						Should(Succeed())
				})
			})

			Context("JWT authorization with multiple rules (Any across rules)", func() {
				It("should return 200 when token matches first rule", func() {
					token, err := jwtHelper.generateToken(map[string]interface{}{
						"sub":  "test-user",
						"role": "superadmin",
						"iat":  time.Now().Unix(),
						"exp":  9999999999,
					})
					Expect(err).ToNot(HaveOccurred())

					Eventually(
						func() error {
							return framework.ExpectRequestToSucceed(
								timeoutConfig.RequestTimeout,
								helpers.BuildPortFwdURL("cafe.example.com/jwt-authz-multi", port),
								address,
								"URI: /jwt-authz-multi",
								framework.WithRequestHeaders(map[string]string{
									"Authorization": fmt.Sprintf("Bearer %s", token),
								}))
						}).
						WithTimeout(timeoutConfig.RequestTimeout).
						WithPolling(500 * time.Millisecond).
						Should(Succeed())
				})

				It("should return 200 when token matches second rule", func() {
					token, err := jwtHelper.generateToken(map[string]interface{}{
						"sub":        "test-user",
						"department": "engineering",
						"iat":        time.Now().Unix(),
						"exp":        9999999999,
					})
					Expect(err).ToNot(HaveOccurred())

					Eventually(
						func() error {
							return framework.ExpectRequestToSucceed(
								timeoutConfig.RequestTimeout,
								helpers.BuildPortFwdURL("cafe.example.com/jwt-authz-multi", port),
								address,
								"URI: /jwt-authz-multi",
								framework.WithRequestHeaders(map[string]string{
									"Authorization": fmt.Sprintf("Bearer %s", token),
								}))
						}).
						WithTimeout(timeoutConfig.RequestTimeout).
						WithPolling(500 * time.Millisecond).
						Should(Succeed())
				})

				It("should return 401 when token matches neither rule", func() {
					token, err := jwtHelper.generateToken(map[string]interface{}{
						"sub":        "test-user",
						"role":       "viewer",
						"department": "marketing",
						"iat":        time.Now().Unix(),
						"exp":        9999999999,
					})
					Expect(err).ToNot(HaveOccurred())

					Eventually(
						func() error {
							return framework.Expect401Response(
								timeoutConfig.RequestTimeout,
								helpers.BuildPortFwdURL("cafe.example.com/jwt-authz-multi", port),
								address,
								framework.WithRequestHeaders(map[string]string{
									"Authorization": fmt.Sprintf("Bearer %s", token),
								}))
						}).
						WithTimeout(timeoutConfig.RequestTimeout).
						WithPolling(500 * time.Millisecond).
						Should(Succeed())
				})
			})

			Context("JWT authorization with multiple rules (All across rules)", func() {
				It("should return 200 when token satisfies all rules", func() {
					token, err := jwtHelper.generateToken(map[string]interface{}{
						"sub":        "test-user",
						"role":       "superadmin",
						"department": "engineering",
						"iat":        time.Now().Unix(),
						"exp":        9999999999,
					})
					Expect(err).ToNot(HaveOccurred())

					Eventually(
						func() error {
							return framework.ExpectRequestToSucceed(
								timeoutConfig.RequestTimeout,
								helpers.BuildPortFwdURL("cafe.example.com/jwt-authz-multi-all", port),
								address,
								"URI: /jwt-authz-multi-all",
								framework.WithRequestHeaders(map[string]string{
									"Authorization": fmt.Sprintf("Bearer %s", token),
								}))
						}).
						WithTimeout(timeoutConfig.RequestTimeout).
						WithPolling(500 * time.Millisecond).
						Should(Succeed())
				})

				It("should return 401 when token matches only the first rule", func() {
					token, err := jwtHelper.generateToken(map[string]interface{}{
						"sub":  "test-user",
						"role": "superadmin",
						"iat":  time.Now().Unix(),
						"exp":  9999999999,
					})
					Expect(err).ToNot(HaveOccurred())

					Eventually(
						func() error {
							return framework.Expect401Response(
								timeoutConfig.RequestTimeout,
								helpers.BuildPortFwdURL("cafe.example.com/jwt-authz-multi-all", port),
								address,
								framework.WithRequestHeaders(map[string]string{
									"Authorization": fmt.Sprintf("Bearer %s", token),
								}))
						}).
						WithTimeout(timeoutConfig.RequestTimeout).
						WithPolling(500 * time.Millisecond).
						Should(Succeed())
				})

				It("should return 401 when token matches only the second rule", func() {
					token, err := jwtHelper.generateToken(map[string]interface{}{
						"sub":        "test-user",
						"department": "engineering",
						"iat":        time.Now().Unix(),
						"exp":        9999999999,
					})
					Expect(err).ToNot(HaveOccurred())

					Eventually(
						func() error {
							return framework.Expect401Response(
								timeoutConfig.RequestTimeout,
								helpers.BuildPortFwdURL("cafe.example.com/jwt-authz-multi-all", port),
								address,
								framework.WithRequestHeaders(map[string]string{
									"Authorization": fmt.Sprintf("Bearer %s", token),
								}))
						}).
						WithTimeout(timeoutConfig.RequestTimeout).
						WithPolling(500 * time.Millisecond).
						Should(Succeed())
				})

				It("should return 401 when token matches neither rule", func() {
					token, err := jwtHelper.generateToken(map[string]interface{}{
						"sub":        "test-user",
						"role":       "viewer",
						"department": "marketing",
						"iat":        time.Now().Unix(),
						"exp":        9999999999,
					})
					Expect(err).ToNot(HaveOccurred())

					Eventually(
						func() error {
							return framework.Expect401Response(
								timeoutConfig.RequestTimeout,
								helpers.BuildPortFwdURL("cafe.example.com/jwt-authz-multi-all", port),
								address,
								framework.WithRequestHeaders(map[string]string{
									"Authorization": fmt.Sprintf("Bearer %s", token),
								}))
						}).
						WithTimeout(timeoutConfig.RequestTimeout).
						WithPolling(500 * time.Millisecond).
						Should(Succeed())
				})
			})

			Context("JWT authorization with proxySetHeader", func() {
				It("should return 200 and forward claim values as headers to backend", func() {
					token, err := jwtHelper.generateToken(map[string]interface{}{
						"sub":  "test-user",
						"role": "admin",
						"iat":  time.Now().Unix(),
						"exp":  9999999999,
					})
					Expect(err).ToNot(HaveOccurred())

					Eventually(
						func() error {
							return framework.ExpectRequestToSucceed(
								timeoutConfig.RequestTimeout,
								helpers.BuildPortFwdURL("cafe.example.com/jwt-authz-header", port),
								address,
								"URI: /jwt-authz-header",
								framework.WithRequestHeaders(map[string]string{
									"Authorization": fmt.Sprintf("Bearer %s", token),
								}))
						}).
						WithTimeout(timeoutConfig.RequestTimeout).
						WithPolling(500 * time.Millisecond).
						Should(Succeed())
				})
			})

			Context("JWT authorization nginx directives", func() {
				var conf *framework.Payload

				BeforeAll(func() {
					conf = framework.MustGetNginxConfig(&resourceManager, nginxPodName, namespace)
				})

				DescribeTable("are set properly for",
					func(getExpCfgs func() []framework.ExpectedNginxField) {
						for _, expCfg := range getExpCfgs() {
							Expect(framework.ValidateNginxFieldExists(conf, expCfg)).To(Succeed())
						}
					},
					Entry("JWT authorization with auth_jwt_require directive", func() []framework.ExpectedNginxField {
						return []framework.ExpectedNginxField{
							{
								Directive:             "auth_jwt_require",
								Value:                 "jwt_authz_any_exact",
								File:                  "http.conf",
								Server:                "*.example.com",
								Location:              "/jwt-authz-any",
								ValueSubstringAllowed: true,
							},
						}
					}),
					Entry("JWT authorization with auth_jwt directive", func() []framework.ExpectedNginxField {
						return []framework.ExpectedNginxField{
							{
								Directive: "auth_jwt",
								Value:     "JWT AuthZ Any Exact",
								File:      "http.conf",
								Server:    "*.example.com",
								Location:  "/jwt-authz-any",
							},
						}
					}),
					Entry("JWT authorization with proxy_set_header for claims", func() []framework.ExpectedNginxField {
						return []framework.ExpectedNginxField{
							{
								Directive:             "proxy_set_header",
								Value:                 "X-JWT-Sub",
								File:                  "http.conf",
								Server:                "*.example.com",
								Location:              "/jwt-authz-header",
								ValueSubstringAllowed: true,
							},
							{
								Directive:             "proxy_set_header",
								Value:                 "X-JWT-Role",
								File:                  "http.conf",
								Server:                "*.example.com",
								Location:              "/jwt-authz-header",
								ValueSubstringAllowed: true,
							},
						}
					}),
				)
			})
		})
	})

	// The app developer references a JWKS Secret that does not exist yet.
	// The filter must be rejected until the secret is created, then resolve.
	Context("JWT AuthenticationFilter with missing Secret reference", Ordered, func() {
		missingSecretFiles := []string{"authentication-filter/jwt-missing-secret.yaml"}

		var (
			// filterNsName is set in BeforeAll because namespace is only known at run time.
			filterNsName  types.NamespacedName
			missingSecret *core.Secret
			// secretCreated tracks whether the second It applied the secret, so AfterAll
			// only attempts to delete it when it was actually created.
			secretCreated bool
		)

		BeforeAll(func() {
			// JWT is Plus-only; on OSS the filter is rejected for that reason instead of the missing Secret.
			if !*plusEnabled {
				Skip("Skipping NGINX Plus JWT AuthFilter tests on NGINX OSS")
			}

			filterNsName = types.NamespacedName{Name: "jwt-missing-secret", Namespace: namespace}
			missingSecret = &core.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "jwks-missing-secret",
					Namespace: namespace,
				},
				Type: core.SecretTypeOpaque,
				// StringData is intentionally absent here; the secret is applied in the
				// second It to test the rejection-then-resolve path.
			}

			Expect(resourceManager.ApplyFromFiles(missingSecretFiles, namespace)).To(Succeed())
		})

		AfterAll(func() {
			if !*plusEnabled {
				return
			}
			framework.AddNginxLogsAndEventsToReport(resourceManager, namespace)

			if secretCreated {
				ctx, cancel := context.WithTimeout(context.Background(), timeoutConfig.DeleteTimeout)
				defer cancel()
				Expect(resourceManager.Delete(ctx, missingSecret, nil)).To(Succeed())
			}

			Expect(resourceManager.DeleteFromFiles(missingSecretFiles, namespace)).To(Succeed())
		})

		It("reports Accepted=False/Invalid because the referenced Secret does not exist", func() {
			expectAuthenticationFilterRejected(
				filterNsName,
				fmt.Sprintf(
					"spec.jwt.file.secretRef: Invalid value: \"secret %[1]s/jwks-missing-secret is invalid\": "+
						"Secret %[1]s/jwks-missing-secret does not exist",
					namespace,
				),
			)
		})

		It("resolves to Accepted=True once the referenced Secret is created", func() {
			jwtHelper, err := NewJWTTestHelper("missing-secret-key")
			Expect(err).ToNot(HaveOccurred())
			defer jwtHelper.Cleanup()

			missingSecret.StringData = map[string]string{"auth": jwtHelper.JWKS}
			Expect(resourceManager.Apply([]client.Object{missingSecret})).To(Succeed())
			secretCreated = true

			Eventually(checkForAuthenticationFilterToBeAccepted).
				WithArguments(filterNsName).
				WithTimeout(timeoutConfig.GetStatusTimeout).
				WithPolling(500*time.Millisecond).
				Should(Succeed(), "filter should be accepted after secret is created")
		})
	})
})

// expectAuthenticationFilterRejected waits until the AuthenticationFilter reports
// Accepted=False/Invalid with exactly the expected message.
func expectAuthenticationFilterRejected(nsName types.NamespacedName, expectedMessage string) {
	GinkgoHelper()
	Eventually(func(g Gomega) {
		var af ngfAPI.AuthenticationFilter
		g.Expect(resourceManager.Get(context.Background(), nsName, &af)).To(Succeed())
		g.Expect(af.Status.Controllers).To(HaveLen(1))
		g.Expect(af.Status.Controllers[0].ControllerName).To(
			Equal(gatewayv1.GatewayController(framework.NgfControllerName)),
		)

		cond := meta.FindStatusCondition(
			af.Status.Controllers[0].Conditions,
			string(ngfAPI.AuthenticationFilterConditionTypeAccepted),
		)
		g.Expect(cond).ToNot(BeNil(), "no Accepted condition yet")
		g.Expect(cond.Status).To(Equal(metav1.ConditionFalse))
		g.Expect(cond.Reason).To(Equal(string(ngfAPI.AuthenticationFilterConditionReasonInvalid)))
		g.Expect(cond.Message).To(Equal(expectedMessage))
	}).
		WithTimeout(timeoutConfig.GetStatusTimeout).
		WithPolling(500*time.Millisecond).
		Should(Succeed(), fmt.Sprintf("%s was not rejected as expected", nsName))
}

func checkForAuthenticationFilterToBeAccepted(authenticationFilterNsNames types.NamespacedName) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeoutConfig.GetTimeout)
	defer cancel()

	GinkgoWriter.Printf(
		"Checking for AuthenticationFilter %q to have the condition Accepted/True/Accepted\n",
		authenticationFilterNsNames,
	)

	var af ngfAPI.AuthenticationFilter
	var err error

	if err = resourceManager.Get(ctx, authenticationFilterNsNames, &af); err != nil {
		return err
	}

	return framework.CheckFilterAccepted(
		af,
		framework.AuthenticationFilterControllers,
		string(ngfAPI.AuthenticationFilterConditionTypeAccepted),
		string(ngfAPI.AuthenticationFilterConditionReasonAccepted),
	)
}

// JWTTestHelper manages JWT authentication test resources.
type JWTTestHelper struct {
	PrivateKey *rsa.PrivateKey
	PublicKey  *rsa.PublicKey
	JWKS       string
	Token      string
	KID        string
}

// NewJWTTestHelper creates a new JWT test helper with generated keys.
func NewJWTTestHelper(kid string) (*JWTTestHelper, error) {
	// Generate RSA key pair
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, fmt.Errorf("failed to generate private key: %w", err)
	}

	helper := &JWTTestHelper{
		PrivateKey: privateKey,
		PublicKey:  &privateKey.PublicKey,
		KID:        kid,
	}

	// Generate JWKS
	jwks, err := helper.generateJWKS()
	if err != nil {
		return nil, fmt.Errorf("failed to generate JWKS: %w", err)
	}
	helper.JWKS = jwks

	// Generate JWT token with far future expiration
	token, err := helper.generateToken(map[string]interface{}{
		"sub":  "test-user",
		"name": "Test User",
		"iat":  time.Now().Unix(),
		"exp":  9999999999,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to generate JWT token: %w", err)
	}
	helper.Token = token

	return helper, nil
}

// generateJWKS creates a JWKS JSON string from the public key.
func (h *JWTTestHelper) generateJWKS() (string, error) {
	// Convert the modulus (n) to base64url
	n := h.PublicKey.N.Bytes()
	nBase64 := base64.RawURLEncoding.EncodeToString(n)

	// Convert the exponent (e) to base64url
	e := big.NewInt(int64(h.PublicKey.E))
	eBytes := e.Bytes()
	eBase64 := base64.RawURLEncoding.EncodeToString(eBytes)

	// Create JWKS structure
	jwks := map[string]interface{}{
		"keys": []map[string]string{
			{
				"kty": "RSA",
				"kid": h.KID,
				"use": "sig",
				"alg": "RS256",
				"n":   nBase64,
				"e":   eBase64,
			},
		},
	}

	jwksBytes, err := json.Marshal(jwks)
	if err != nil {
		return "", fmt.Errorf("failed to marshal JWKS: %w", err)
	}

	return string(jwksBytes), nil
}

// generateToken creates a JWT token with the given claims.
func (h *JWTTestHelper) generateToken(claims map[string]interface{}) (string, error) {
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims(claims))
	token.Header["kid"] = h.KID

	tokenString, err := token.SignedString(h.PrivateKey)
	if err != nil {
		return "", fmt.Errorf("failed to sign token: %w", err)
	}

	return tokenString, nil
}

// Cleanup removes any resources (currently no-op, but included for completeness).
func (h *JWTTestHelper) Cleanup() {
	// Zero out sensitive data
	if h.PrivateKey != nil {
		h.PrivateKey = nil
	}
	h.Token = ""
}

// Keycloak helper functions for JWT remote authentication testing

// getKeycloakUserToken obtains a JWT token for the test user.
func getKeycloakUserToken(caCert []byte, localPort int) (string, error) {
	url := fmt.Sprintf("https://localhost:%d/realms/nginx-gateway/protocol/openid-connect/token", localPort)

	data := "client_id=cafe-app&username=testuser&password=testpassword&grant_type=password"

	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, url, strings.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	httpClient, err := createSecureHTTPClient(caCert)
	if err != nil {
		return "", fmt.Errorf("failed to create HTTP client: %w", err)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("failed to get user token: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("failed to read response body: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("failed to get user token: status code %d, body: %s", resp.StatusCode, string(body))
	}

	var result map[string]interface{}
	if err := json.Unmarshal(body, &result); err != nil {
		return "", fmt.Errorf("failed to parse token response: %w", err)
	}

	token, ok := result["access_token"].(string)
	if !ok {
		return "", fmt.Errorf("access_token not found in response")
	}

	return token, nil
}

// createSecureHTTPClient creates an HTTP client that properly validates TLS certificates
// using the provided CA certificate. This ensures secure communication with Keycloak.
func createSecureHTTPClient(caCert []byte) (*http.Client, error) {
	// Create a certificate pool and add the CA certificate
	caCertPool := x509.NewCertPool()
	if !caCertPool.AppendCertsFromPEM(caCert) {
		return nil, fmt.Errorf("failed to add CA certificate to pool")
	}

	// Create TLS config with proper certificate verification
	tlsConfig := &tls.Config{
		RootCAs:    caCertPool,
		MinVersion: tls.VersionTLS12,
	}

	return &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: tlsConfig,
		},
	}, nil
}

func expectOptionsResponseCode(
	timeout time.Duration,
	appURL, address string,
	expectedCode int,
	headers map[string]string,
) error {
	request := framework.Request{
		Headers: headers,
		URL:     appURL,
		Address: address,
		Timeout: timeout,
	}
	resp, err := framework.OptionsRequest(request)
	if err != nil {
		return fmt.Errorf("error sending OPTIONS request: %w", err)
	}
	if resp.StatusCode != expectedCode {
		return fmt.Errorf("OPTIONS: expected http status %d, got %d", expectedCode, resp.StatusCode)
	}
	return nil
}
