package main

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
	"github.com/nginx/nginx-gateway-fabric/v2/tests/framework"
)

var _ = Describe("AdvancedRouting", Ordered, Label("functional", "routing"), func() {
	var (
		files = []string{
			"advanced-routing/cafe.yaml",
			"advanced-routing/gateway.yaml",
			"advanced-routing/grpc-backends.yaml",
			"advanced-routing/routes.yaml",
		}

		namespace string
	)

	BeforeAll(func() {
		namespace = fmt.Sprintf("routing-%d", GinkgoParallelProcess())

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

		setUpPortForward(nginxPodNames[0], namespace)
	})

	AfterAll(func() {
		framework.AddNginxLogsAndEventsToReport(resourceManager, namespace)
		cleanUpPortForward()

		Expect(resourceManager.DeleteFromFiles(files, namespace)).To(Succeed())
		Expect(resourceManager.DeleteNamespace(namespace)).To(Succeed())
	})

	When("valid advanced routing settings are configured for Routes", func() {
		var baseURL string
		BeforeAll(func() {
			port := helpers.BuildPortFwdPort(80, portFwdPort)
			baseURL = helpers.BuildPortFwdURL("cafe.example.com", port)
		})

		DescribeTable("verify working traffic for HTTPRoute",
			func(method, uri, serverName string, headers, queryParams map[string]string) {
				url := baseURL + uri
				Eventually(func(g Gomega) {
					expectRequestToRespondFromExpectedServer(g, method, url, address, serverName, headers, queryParams)
				}).
					WithTimeout(timeoutConfig.GetTimeout).
					WithPolling(500 * time.Millisecond).
					Should(Succeed())
			},
			Entry("request with no headers or params", http.MethodGet, "/coffee", "coffee-v1", nil, nil),
			Entry(
				"request with Exact match header",
				http.MethodGet,
				"/coffee",
				"coffee-v2",
				map[string]string{"version": "v2"},
				nil,
			),
			Entry(
				"request with Exact match query param",
				http.MethodGet,
				"/coffee",
				"coffee-v2",
				nil,
				map[string]string{"TEST": "v2"},
			),
			Entry(
				"request with RegularExpression match header",
				http.MethodGet,
				"/coffee",
				"coffee-v3",
				map[string]string{"headerRegex": "header-regex"},
				nil,
			),
			Entry(
				"request with RegularExpression match query param",
				http.MethodGet,
				"/coffee",
				"coffee-v3",
				nil,
				map[string]string{"queryRegex": "query-regex"},
			),
			Entry(
				"request with non-matching regex header",
				http.MethodGet,
				"/coffee",
				"coffee-v1",
				map[string]string{"headerRegex": "headerInvalid"},
				nil,
			),
			Entry(
				"request with non-matching regex query param",
				http.MethodGet,
				"/coffee",
				"coffee-v1",
				nil,
				map[string]string{"queryRegex": "queryInvalid"},
			),
			Entry(
				"request with matching method and header",
				http.MethodPost,
				"/coffee",
				"coffee-v3",
				map[string]string{"x-method-test": "on"},
				nil,
			),
			Entry(
				"request with the method header but the wrong method",
				http.MethodGet,
				"/coffee",
				"coffee-v1",
				map[string]string{"x-method-test": "on"},
				nil,
			),
			Entry(
				"request with the right method but no header",
				http.MethodPost,
				"/coffee",
				"coffee-v1",
				nil,
				nil,
			),
			Entry(
				"request with AND: matching header and query param",
				http.MethodGet,
				"/tea",
				"coffee-v2",
				map[string]string{"version": "v2"},
				map[string]string{"TEST": "v2"},
			),
			Entry(
				"request with AND: only the header matches",
				http.MethodGet,
				"/tea",
				"coffee-v1",
				map[string]string{"version": "v2"},
				nil,
			),
			Entry(
				"request with AND: only the query param matches",
				http.MethodGet,
				"/tea",
				"coffee-v1",
				nil,
				map[string]string{"TEST": "v2"},
			),
			// The query value is percent-encoded in the raw URI (v%32 decodes to v2) rather than via
			// queryParams, so it is sent on the wire exactly as written instead of being re-escaped.
			Entry("request with percent-encoded query value", http.MethodGet, "/coffee?TEST=v%32", "coffee-v2", nil, nil),
			Entry(
				"request with a comma-separated header value",
				http.MethodGet,
				"/coffee",
				"coffee-v2",
				map[string]string{"version": "v1, v2"},
				nil,
			),
			Entry(
				"request with Exact path and header match",
				http.MethodGet,
				"/latte",
				"coffee-v3",
				map[string]string{"x-latte-test": "on"},
				nil,
			),
			Entry(
				"request matching a RegularExpression path",
				http.MethodGet,
				"/coffee/a.jpg",
				"coffee-v3",
				nil,
				nil,
			),
			Entry(
				"request matching a RegularExpression path takes precedence over a header-matched prefix",
				http.MethodGet,
				"/coffee/a.jpg",
				"coffee-v3",
				map[string]string{"version": "v2"},
				nil,
			),
			// ExternalAuth on a matched rule is covered by the config generation unit tests.
		)

		DescribeTable("returns 404 for requests that don't satisfy an Exact path match",
			func(uri string, headers map[string]string) {
				url := baseURL + uri
				Eventually(func(g Gomega) {
					resp, err := framework.Get(framework.Request{
						URL:     url,
						Address: address,
						Headers: headers,
						Timeout: timeoutConfig.RequestTimeout,
					})
					g.Expect(err).ToNot(HaveOccurred())
					g.Expect(resp.StatusCode).To(Equal(http.StatusNotFound))
				}).
					WithTimeout(timeoutConfig.GetTimeout).
					WithPolling(500 * time.Millisecond).
					Should(Succeed())
			},
			Entry("Exact path match missing its required header", "/latte", nil),
			// /latte/x and /lattes are not matched by the Exact /latte rule or by any other rule in the suite manifests.
			Entry(
				"longer path with the header still misses the Exact match",
				"/latte/x",
				map[string]string{"x-latte-test": "on"},
			),
			Entry(
				"similar but distinct path with the header still misses the Exact match",
				"/lattes",
				map[string]string{"x-latte-test": "on"},
			),
		)
	})

	When("an HTTPRoute references a sectionName that does not exist on the Gateway", func() {
		badSectionFiles := []string{"advanced-routing/bad-section-route.yaml"}

		BeforeAll(func() {
			Expect(resourceManager.ApplyFromFiles(badSectionFiles, namespace)).To(Succeed())
		})

		AfterAll(func() {
			Expect(resourceManager.DeleteFromFiles(badSectionFiles, namespace)).To(Succeed())
		})

		It("reports NoMatchingParent on the parent status", func() {
			expectHTTPRouteCondition(
				types.NamespacedName{Name: "bad-section", Namespace: namespace},
				namespace,
				string(gatewayv1.RouteConditionAccepted),
				metav1.ConditionFalse,
				string(gatewayv1.RouteReasonNoMatchingParent),
			)
		})
	})
})

func expectRequestToRespondFromExpectedServer(
	g Gomega,
	method, appURL, address, expServerName string,
	headers, queryParams map[string]string,
) {
	GinkgoWriter.Printf("Expecting request to respond from the server %q\n", expServerName)

	request := framework.Request{
		URL:         appURL,
		Address:     address,
		Timeout:     timeoutConfig.RequestTimeout,
		Headers:     headers,
		QueryParams: queryParams,
	}

	resp, err := framework.Do(method, request)
	g.Expect(err).ToNot(HaveOccurred())
	g.Expect(resp.StatusCode).To(Equal(http.StatusOK))

	actualServerName, err := extractServerName(resp.Body)
	g.Expect(err).ToNot(HaveOccurred())
	g.Expect(actualServerName).To(ContainSubstring(expServerName))
}

func extractServerName(responseBody string) (string, error) {
	re := regexp.MustCompile(`Server name:\s*(\S+)`)
	matches := re.FindStringSubmatch(responseBody)
	if len(matches) < 2 {
		return "", errors.New("server name not found")
	}
	return matches[1], nil
}
