package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
	"github.com/nginx/nginx-gateway-fabric/v2/tests/framework"
)

var _ = Describe("Backend", Ordered, Label("functional", "backend"), func() {
	var (
		baseFiles = []string{
			"backend/apps.yaml",
			"backend/gateway.yaml",
			"backend/routes.yaml",
		}
		secureAppFiles = []string{
			"backend/secure-app.yaml",
		}
		secureAppMtlsFiles = []string{
			"backend/secure-app-mtls.yaml",
		}
		namespace    string
		nginxPodName string

		// FQDNs for the HTTPS backend services. Set in BeforeAll after namespace is known.
		secureCoffeeFQDN     string
		secureCoffeeMtlsFQDN string
	)

	BeforeAll(func() {
		namespace = fmt.Sprintf("backend-%d", GinkgoParallelProcess())
		resourceManager.AddTextReplacement("backend.svc", namespace+".svc")
		secureCoffeeFQDN = fmt.Sprintf("secure-coffee.%s.svc.cluster.local", namespace)
		secureCoffeeMtlsFQDN = fmt.Sprintf("secure-coffee-mtls.%s.svc.cluster.local", namespace)

		ns := &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace}}
		Expect(resourceManager.Apply([]client.Object{ns})).To(Succeed())

		// Generate CA, server cert (signed by the CA), and a client cert (self-signed CA) for mTLS.
		ca, err := framework.GenerateSelfSignedCACert("backend-test-ca")
		Expect(err).ToNot(HaveOccurred())

		// Server cert with SANs for both the ServerOnly and mTLS backend service FQDNs.
		serverCert, err := framework.GenerateSignedServerCert(
			ca, secureCoffeeFQDN,
			[]string{secureCoffeeFQDN, secureCoffeeMtlsFQDN},
		)
		Expect(err).ToNot(HaveOccurred())

		clientCA, err := framework.GenerateSelfSignedCACert("backend-client-ca")
		Expect(err).ToNot(HaveOccurred())

		clientCert, err := framework.GenerateSignedClientCert(clientCA, "backend-client")
		Expect(err).ToNot(HaveOccurred())

		Expect(resourceManager.Apply([]client.Object{
			// CA cert in a ConfigMap (referenced by backend-tls-server-only-configmap backend).
			&core.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{Name: "backend-ca-configmap", Namespace: namespace},
				Data:       map[string]string{"ca.crt": string(ca.CertPEM)},
			},
			// CA cert in a Secret (referenced by backend-tls-server-only-secret and mTLS backends).
			&core.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "backend-tls-ca-secret", Namespace: namespace},
				Type:       core.SecretTypeOpaque,
				Data:       map[string][]byte{"ca.crt": ca.CertPEM},
			},
			// TLS Secret for the HTTPS backend deployments (server cert + key).
			&core.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "secure-coffee-tls", Namespace: namespace},
				Type:       core.SecretTypeTLS,
				Data: map[string][]byte{
					core.TLSCertKey:       serverCert.CertPEM,
					core.TLSPrivateKeyKey: serverCert.KeyPEM,
				},
			},
			// Client cert Secret (referenced by ClientAndServer backends).
			&core.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "client-cert-secret", Namespace: namespace},
				Type:       core.SecretTypeTLS,
				Data: map[string][]byte{
					core.TLSCertKey:       clientCert.CertPEM,
					core.TLSPrivateKeyKey: clientCert.KeyPEM,
				},
			},
			// ConfigMap with the client CA for the mTLS backend to verify NGINX's client cert.
			&core.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{Name: "client-cert-ca", Namespace: namespace},
				Data:       map[string]string{"ca.crt": string(clientCA.CertPEM)},
			},
		})).To(Succeed())

		// Deploy the plain HTTP backend, HTTPS backend, and mTLS backend.
		Expect(resourceManager.ApplyFromFiles(baseFiles, namespace)).To(Succeed())
		Expect(resourceManager.ApplyFromFiles(secureAppFiles, namespace)).To(Succeed())
		Expect(resourceManager.ApplyFromFiles(secureAppMtlsFiles, namespace)).To(Succeed())
		Expect(resourceManager.WaitForAppsToBeReady(namespace)).To(Succeed())

		pods, err := resourceManager.GetReadyNginxPodNames(namespace, timeoutConfig.GetStatusTimeout)
		Expect(err).ToNot(HaveOccurred())
		Expect(pods).To(HaveLen(1))
		nginxPodName = pods[0]

		setUpPortForward(nginxPodName, namespace)
	})

	AfterAll(func() {
		resourceManager.RemoveTextReplacement("backend.svc")
		framework.AddNginxLogsAndEventsToReport(resourceManager, namespace)
		cleanUpPortForward()
		Expect(resourceManager.DeleteNamespace(namespace)).To(Succeed())
	})

	Context("Valid backend TLS configurations", func() {
		When("TLS mode is None", func() {
			xbFiles := []string{"backend/backend-tls-none.yaml"}
			BeforeAll(func() { Expect(resourceManager.ApplyFromFiles(xbFiles, namespace)).To(Succeed()) })
			AfterAll(func() { Expect(resourceManager.DeleteFromFiles(xbFiles, namespace)).To(Succeed()) })

			It("is accepted and traffic flows over plain HTTP", func() {
				Expect(waitForBackendAccepted(
					types.NamespacedName{Name: "backend-tls-none", Namespace: namespace},
				)).To(Succeed())
				port := helpers.BuildPortFwdPort(80, portFwdPort)
				coffeeURL := helpers.BuildPortFwdURL("cafe.example.com/coffee", port)
				Eventually(func() error {
					return framework.ExpectRequestToSucceed(
						timeoutConfig.RequestTimeout, coffeeURL, address, "URI: /coffee")
				}).WithTimeout(timeoutConfig.RequestTimeout).WithPolling(500 * time.Millisecond).Should(Succeed())
			})
		})

		When("TLS mode is ServerOnly with CA cert from ConfigMap", func() {
			xbFiles := []string{"backend/backend-tls-server-only-configmap.yaml"}
			BeforeAll(func() { Expect(resourceManager.ApplyFromFiles(xbFiles, namespace)).To(Succeed()) })
			AfterAll(func() { Expect(resourceManager.DeleteFromFiles(xbFiles, namespace)).To(Succeed()) })

			It("is accepted", func() {
				Expect(waitForBackendAccepted(
					types.NamespacedName{Name: "backend-tls-server-only-configmap", Namespace: namespace},
				)).To(Succeed())
			})
			It("proxies traffic to the HTTPS backend", func() {
				port := helpers.BuildPortFwdPort(80, portFwdPort)
				url := helpers.BuildPortFwdURL("cafe.example.com/coffee-configmap", port)
				Eventually(func() error {
					return framework.ExpectRequestToSucceed(
						timeoutConfig.RequestTimeout, url, address, "URI: /coffee-configmap")
				}).WithTimeout(timeoutConfig.RequestTimeout).WithPolling(500 * time.Millisecond).Should(Succeed())
			})
			It("emits proxy_ssl directives for server verification", func() {
				conf := framework.MustGetNginxConfig(&resourceManager, nginxPodName, namespace)
				for _, f := range []framework.ExpectedNginxField{
					{Directive: "proxy_ssl_verify", Value: "on", File: "http.conf", Server: "cafe.example.com", Location: "/coffee-configmap"},
					{Directive: "proxy_ssl_name", Value: secureCoffeeFQDN, File: "http.conf", Server: "cafe.example.com", Location: "/coffee-configmap"},
					{Directive: "proxy_ssl_trusted_certificate", Value: fmt.Sprintf("/etc/nginx/secrets/cert_bundle_%s_backend-ca-configmap.crt", namespace), File: "http.conf", Server: "cafe.example.com", Location: "/coffee-configmap"},
				} {
					Expect(framework.ValidateNginxFieldExists(conf, f)).To(Succeed())
				}
			})
		})

		When("TLS mode is ServerOnly with CA cert from Secret", func() {
			xbFiles := []string{"backend/backend-tls-server-only-secret.yaml"}
			BeforeAll(func() { Expect(resourceManager.ApplyFromFiles(xbFiles, namespace)).To(Succeed()) })
			AfterAll(func() { Expect(resourceManager.DeleteFromFiles(xbFiles, namespace)).To(Succeed()) })

			It("is accepted", func() {
				Expect(waitForBackendAccepted(
					types.NamespacedName{Name: "backend-tls-server-only-secret", Namespace: namespace},
				)).To(Succeed())
			})
			It("proxies traffic to the HTTPS backend", func() {
				port := helpers.BuildPortFwdPort(80, portFwdPort)
				url := helpers.BuildPortFwdURL("cafe.example.com/coffee-secret", port)
				Eventually(func() error {
					return framework.ExpectRequestToSucceed(
						timeoutConfig.RequestTimeout, url, address, "URI: /coffee-secret")
				}).WithTimeout(timeoutConfig.RequestTimeout).WithPolling(500 * time.Millisecond).Should(Succeed())
			})
			It("emits proxy_ssl directives for server verification", func() {
				conf := framework.MustGetNginxConfig(&resourceManager, nginxPodName, namespace)
				for _, f := range []framework.ExpectedNginxField{
					{Directive: "proxy_ssl_verify", Value: "on", File: "http.conf", Server: "cafe.example.com", Location: "/coffee-secret"},
					{Directive: "proxy_ssl_name", Value: secureCoffeeFQDN, File: "http.conf", Server: "cafe.example.com", Location: "/coffee-secret"},
					{Directive: "proxy_ssl_trusted_certificate", Value: fmt.Sprintf("/etc/nginx/secrets/cert_bundle_%s_backend-tls-ca-secret.crt", namespace), File: "http.conf", Server: "cafe.example.com", Location: "/coffee-secret"},
				} {
					Expect(framework.ValidateNginxFieldExists(conf, f)).To(Succeed())
				}
			})
		})
		When("TLS mode is ServerOnly with system trust store", func() {
			xbFiles := []string{"backend/backend-tls-server-only-system.yaml"}
			BeforeAll(func() { Expect(resourceManager.ApplyFromFiles(xbFiles, namespace)).To(Succeed()) })
			AfterAll(func() { Expect(resourceManager.DeleteFromFiles(xbFiles, namespace)).To(Succeed()) })

			It("is accepted", func() {
				Expect(waitForBackendAccepted(
					types.NamespacedName{Name: "backend-tls-server-only-system", Namespace: namespace},
				)).To(Succeed())
			})
			// Traffic cannot be tested (self-signed cert is not in system trust store).
			It("emits proxy_ssl directives using the system trust store", func() {
				conf := framework.MustGetNginxConfig(&resourceManager, nginxPodName, namespace)
				for _, f := range []framework.ExpectedNginxField{
					{Directive: "proxy_ssl_verify", Value: "on", File: "http.conf", Server: "cafe.example.com", Location: "/coffee-system"},
					{Directive: "proxy_ssl_name", Value: "api.example.com", File: "http.conf", Server: "cafe.example.com", Location: "/coffee-system"},
				} {
					Expect(framework.ValidateNginxFieldExists(conf, f)).To(Succeed())
				}
			})
		})

		When("TLS mode is ClientAndServer (mTLS)", func() {
			xbFiles := []string{"backend/backend-tls-mtls.yaml"}
			BeforeAll(func() { Expect(resourceManager.ApplyFromFiles(xbFiles, namespace)).To(Succeed()) })
			AfterAll(func() { Expect(resourceManager.DeleteFromFiles(xbFiles, namespace)).To(Succeed()) })

			It("is accepted", func() {
				Expect(waitForBackendAccepted(
					types.NamespacedName{Name: "backend-tls-mtls", Namespace: namespace},
				)).To(Succeed())
			})
			It("proxies traffic to the mTLS backend", func() {
				port := helpers.BuildPortFwdPort(80, portFwdPort)
				url := helpers.BuildPortFwdURL("cafe.example.com/coffee-mtls", port)
				Eventually(func() error {
					return framework.ExpectRequestToSucceed(
						timeoutConfig.RequestTimeout, url, address, "URI: /coffee-mtls")
				}).WithTimeout(timeoutConfig.RequestTimeout).WithPolling(500 * time.Millisecond).Should(Succeed())
			})
			It("emits proxy_ssl directives including client certificate", func() {
				conf := framework.MustGetNginxConfig(&resourceManager, nginxPodName, namespace)
				for _, f := range []framework.ExpectedNginxField{
					{Directive: "proxy_ssl_verify", Value: "on", File: "http.conf", Server: "cafe.example.com", Location: "/coffee-mtls"},
					{Directive: "proxy_ssl_name", Value: secureCoffeeMtlsFQDN, File: "http.conf", Server: "cafe.example.com", Location: "/coffee-mtls"},
					{Directive: "proxy_ssl_trusted_certificate", Value: fmt.Sprintf("/etc/nginx/secrets/cert_bundle_%s_backend-tls-ca-secret.crt", namespace), File: "http.conf", Server: "cafe.example.com", Location: "/coffee-mtls"},
					{Directive: "proxy_ssl_certificate", Value: fmt.Sprintf("/etc/nginx/secrets/ssl_keypair_%s_client-cert-secret.pem", namespace), File: "http.conf", Server: "cafe.example.com", Location: "/coffee-mtls"},
					{Directive: "proxy_ssl_certificate_key", Value: fmt.Sprintf("/etc/nginx/secrets/ssl_keypair_%s_client-cert-secret.pem", namespace), File: "http.conf", Server: "cafe.example.com", Location: "/coffee-mtls"},
				} {
					Expect(framework.ValidateNginxFieldExists(conf, f)).To(Succeed())
				}
			})
		})

		When("TLS mode is ClientAndServer with system trust store", func() {
			xbFiles := []string{"backend/backend-tls-mtls-system.yaml"}
			BeforeAll(func() { Expect(resourceManager.ApplyFromFiles(xbFiles, namespace)).To(Succeed()) })
			AfterAll(func() { Expect(resourceManager.DeleteFromFiles(xbFiles, namespace)).To(Succeed()) })

			It("is accepted", func() {
				Expect(waitForBackendAccepted(
					types.NamespacedName{Name: "backend-tls-mtls-system", Namespace: namespace},
				)).To(Succeed())
			})
			// Traffic cannot be tested (self-signed cert is not in system trust store).
			It("emits proxy_ssl directives for mTLS with system trust store", func() {
				conf := framework.MustGetNginxConfig(&resourceManager, nginxPodName, namespace)
				for _, f := range []framework.ExpectedNginxField{
					{Directive: "proxy_ssl_verify", Value: "on", File: "http.conf", Server: "cafe.example.com", Location: "/coffee-mtls-system"},
					{Directive: "proxy_ssl_name", Value: fmt.Sprintf("mtls-app.%s.svc.cluster.local", namespace), File: "http.conf", Server: "cafe.example.com", Location: "/coffee-mtls-system"},
					{Directive: "proxy_ssl_certificate", Value: fmt.Sprintf("/etc/nginx/secrets/ssl_keypair_%s_client-cert-secret.pem", namespace), File: "http.conf", Server: "cafe.example.com", Location: "/coffee-mtls-system"},
					{Directive: "proxy_ssl_certificate_key", Value: fmt.Sprintf("/etc/nginx/secrets/ssl_keypair_%s_client-cert-secret.pem", namespace), File: "http.conf", Server: "cafe.example.com", Location: "/coffee-mtls-system"},
				} {
					Expect(framework.ValidateNginxFieldExists(conf, f)).To(Succeed())
				}
			})
		})
	})

	Context("Invalid backend TLS configurations are rejected", func() {
		When("ServerOnly has too many caCertificateRefs", func() {
			xbFiles := []string{"backend/invalid-too-many-ca-refs.yaml"}
			BeforeAll(func() { Expect(resourceManager.ApplyFromFiles(xbFiles, namespace)).To(Succeed()) })
			AfterAll(func() { Expect(resourceManager.DeleteFromFiles(xbFiles, namespace)).To(Succeed()) })
			It("reports Accepted=False", func() {
				Expect(waitForBackendNotAcceptedWithMessage(
					types.NamespacedName{Name: "backend-tls-too-many-ca-refs", Namespace: namespace},
					"Too many: 2: must have at most 1 item",
				)).To(Succeed())
			})
		})
		When("ServerOnly has unsupported caCertificateRef kind", func() {
			xbFiles := []string{"backend/invalid-bad-ca-kind.yaml"}
			BeforeAll(func() { Expect(resourceManager.ApplyFromFiles(xbFiles, namespace)).To(Succeed()) })
			AfterAll(func() { Expect(resourceManager.DeleteFromFiles(xbFiles, namespace)).To(Succeed()) })
			It("reports Accepted=False", func() {
				Expect(waitForBackendNotAcceptedWithMessage(
					types.NamespacedName{Name: "backend-tls-bad-ca-kind", Namespace: namespace},
					`Unsupported value: "Deployment"`,
				)).To(Succeed())
			})
		})
		When("ServerOnly has unsupported caCertificateRef group", func() {
			xbFiles := []string{"backend/invalid-bad-ca-group.yaml"}
			BeforeAll(func() { Expect(resourceManager.ApplyFromFiles(xbFiles, namespace)).To(Succeed()) })
			AfterAll(func() { Expect(resourceManager.DeleteFromFiles(xbFiles, namespace)).To(Succeed()) })
			It("reports Accepted=False", func() {
				Expect(waitForBackendNotAcceptedWithMessage(
					types.NamespacedName{Name: "backend-tls-bad-ca-group", Namespace: namespace},
					`Unsupported value: "apps"`,
				)).To(Succeed())
			})
		})
		When("ClientAndServer has wrong clientCertificateRef kind", func() {
			xbFiles := []string{"backend/invalid-bad-client-kind.yaml"}
			BeforeAll(func() { Expect(resourceManager.ApplyFromFiles(xbFiles, namespace)).To(Succeed()) })
			AfterAll(func() { Expect(resourceManager.DeleteFromFiles(xbFiles, namespace)).To(Succeed()) })
			It("reports Accepted=False", func() {
				Expect(waitForBackendNotAcceptedWithMessage(
					types.NamespacedName{Name: "backend-tls-bad-client-kind", Namespace: namespace},
					`Unsupported value: "ConfigMap"`,
				)).To(Succeed())
			})
		})
		When("ServerOnly references a CA Secret that does not exist", func() {
			xbFiles := []string{"backend/invalid-missing-ca-secret.yaml"}
			BeforeAll(func() { Expect(resourceManager.ApplyFromFiles(xbFiles, namespace)).To(Succeed()) })
			AfterAll(func() { Expect(resourceManager.DeleteFromFiles(xbFiles, namespace)).To(Succeed()) })
			It("reports Accepted=False about missing Secret", func() {
				Expect(waitForBackendNotAcceptedWithMessage(
					types.NamespacedName{Name: "backend-tls-missing-ca-secret", Namespace: namespace},
					"does not exist",
				)).To(Succeed())
			})
		})
		When("ClientAndServer references a client cert Secret that does not exist", func() {
			xbFiles := []string{"backend/invalid-missing-client-secret.yaml"}
			BeforeAll(func() { Expect(resourceManager.ApplyFromFiles(xbFiles, namespace)).To(Succeed()) })
			AfterAll(func() { Expect(resourceManager.DeleteFromFiles(xbFiles, namespace)).To(Succeed()) })
			It("reports Accepted=False about missing Secret", func() {
				Expect(waitForBackendNotAcceptedWithMessage(
					types.NamespacedName{Name: "backend-tls-missing-client-secret", Namespace: namespace},
					"does not exist",
				)).To(Succeed())
			})
		})
	})
})

// waitForBackendAccepted polls until the backend has at least one ancestor
// with Accepted=True. backend is read as unstructured because the apisx types
// are not registered in the test suite's client scheme.
func waitForBackendAccepted(nsName types.NamespacedName) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeoutConfig.GetStatusTimeout)
	defer cancel()

	GinkgoWriter.Printf("Waiting for backend %q to be Accepted\n", nsName)

	return wait.PollUntilContextCancel(ctx, 500*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		condType, condStatus, _, _, err := getBackendFirstCondition(ctx, nsName)
		if err != nil {
			return false, nil //nolint:nilerr // retry on transient errors
		}
		if condType == "Accepted" && condStatus == "True" {
			return true, nil
		}
		GinkgoWriter.Printf("backend %q: type=%s status=%s\n", nsName, condType, condStatus)
		return false, nil
	})
}

// waitForBackendNotAcceptedWithMessage polls until the backend has
// Accepted=False/UnsupportedValue with a message containing messageSubstr.
func waitForBackendNotAcceptedWithMessage(nsName types.NamespacedName, messageSubstr string) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeoutConfig.GetStatusTimeout)
	defer cancel()

	GinkgoWriter.Printf("Waiting for backend %q not accepted with %q\n", nsName, messageSubstr)

	return wait.PollUntilContextCancel(ctx, 500*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		condType, condStatus, _, message, err := getBackendFirstCondition(ctx, nsName)
		if err != nil {
			return false, nil //nolint:nilerr // retry
		}
		if condType != "Accepted" || condStatus != "False" {
			return false, nil
		}
		if !strings.Contains(message, messageSubstr) {
			GinkgoWriter.Printf("backend %q: message %q does not yet contain %q\n", nsName, message, messageSubstr)
			return false, nil
		}
		return true, nil
	})
}

// getBackendFirstCondition reads the backend via unstructured and returns
// the first condition on the first ancestor in the status.
func getBackendFirstCondition(
	ctx context.Context,
	nsName types.NamespacedName,
) (condType, condStatus, reason, message string, err error) {
	obj := &unstructured.Unstructured{}
	obj.SetGroupVersionKind(schema.GroupVersionKind{
		Group: "gateway.networking.x-k8s.io", Version: "v1alpha1", Kind: "xbackend",
	})
	if err = resourceManager.Get(ctx, nsName, obj); err != nil {
		return
	}
	ancestors, found, _ := unstructured.NestedSlice(obj.Object, "status", "ancestors")
	if !found || len(ancestors) == 0 {
		err = fmt.Errorf("no parents in status")
		return
	}
	parent, _ := ancestors[0].(map[string]any)
	conds, found, _ := unstructured.NestedSlice(parent, "conditions")
	if !found || len(conds) == 0 {
		err = fmt.Errorf("no conditions")
		return
	}
	cond, _ := conds[0].(map[string]any)
	condType, _, _ = unstructured.NestedString(cond, "type")
	condStatus, _, _ = unstructured.NestedString(cond, "status")
	reason, _, _ = unstructured.NestedString(cond, "reason")
	message, _, _ = unstructured.NestedString(cond, "message")
	return
}
