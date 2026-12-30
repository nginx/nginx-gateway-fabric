package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	ngfAPIv1alpha1 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha1"
	ngfAPIv1alpha2 "github.com/nginx/nginx-gateway-fabric/v2/apis/v1alpha2"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/conditions"
	"github.com/nginx/nginx-gateway-fabric/v2/internal/framework/helpers"
	"github.com/nginx/nginx-gateway-fabric/v2/tests/framework"
)

// This test can be flaky when waiting to see traces show up in the collector logs.
// Sometimes they get there right away, sometimes it takes 30 seconds. Retries were
// added to attempt to mitigate the issue, but it didn't fix it 100%.
var _ = Describe("Tracing", FlakeAttempts(2), Ordered, Label("functional", "tracing"), func() {
	// To run the tracing test, you must build NGF with the following values:
	// TELEMETRY_ENDPOINT=otel-collector-opentelemetry-collector.collector.svc.cluster.local:4317
	// TELEMETRY_ENDPOINT_INSECURE = true

	var (
		files = []string{
			"hello-world/apps.yaml",
			"hello-world/gateway.yaml",
			"hello-world/routes.yaml",
		}
		policySingleFile   = "tracing/policy-single.yaml"
		policyMultipleFile = "tracing/policy-multiple.yaml"
		mcpRouteFile       = "tracing/mcp-route.yaml"
		policyMCPFile      = "tracing/policy-mcp.yaml"

		namespace string

		collectorPodName, helloURL, worldURL, helloworldURL string
	)

	updateNginxProxyTelemetrySpec := func(telemetry ngfAPIv1alpha2.Telemetry) {
		ctx, cancel := context.WithTimeout(context.Background(), timeoutConfig.UpdateTimeout)
		defer cancel()

		key := types.NamespacedName{Name: fmt.Sprintf("%s-proxy-config", releaseName), Namespace: ngfNamespace}
		var nginxProxy ngfAPIv1alpha2.NginxProxy
		Expect(resourceManager.Get(ctx, key, &nginxProxy)).To(Succeed())

		nginxProxy.Spec.Telemetry = &telemetry

		Expect(resourceManager.Update(ctx, &nginxProxy, nil)).To(Succeed())
	}

	BeforeAll(func() {
		telemetry := ngfAPIv1alpha2.Telemetry{
			Exporter: &ngfAPIv1alpha2.TelemetryExporter{
				Endpoint: helpers.GetPointer("otel-collector-opentelemetry-collector.collector.svc:4317"),
			},
			ServiceName: helpers.GetPointer("my-test-svc"),
			SpanAttributes: []ngfAPIv1alpha1.SpanAttribute{{
				Key:   "testkey1",
				Value: "testval1",
			}},
		}

		updateNginxProxyTelemetrySpec(telemetry)
	})

	// BeforeEach is needed because FlakeAttempts do not re-run BeforeAll/AfterAll nodes
	BeforeEach(func() {
		namespace = fmt.Sprintf("helloworld-%d", GinkgoParallelProcess())

		ns := &core.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name: namespace,
			},
		}

		output, err := framework.InstallCollector()
		Expect(err).ToNot(HaveOccurred(), string(output))

		collectorPodName, err = framework.GetCollectorPodName(resourceManager)
		Expect(err).ToNot(HaveOccurred())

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

		port := helpers.BuildPortFwdPort(80, portFwdPort)
		baseURL := helpers.BuildPortFwdURL("foo.example.com", port)
		helloURL = baseURL + "/hello"
		worldURL = baseURL + "/world"
		helloworldURL = baseURL + "/helloworld"
	})

	AfterEach(func() {
		framework.AddNginxLogsAndEventsToReport(resourceManager, namespace)
		output, err := framework.UninstallCollector(resourceManager)
		Expect(err).ToNot(HaveOccurred(), string(output))

		cleanUpPortForward()

		Expect(resourceManager.DeleteFromFiles(files, namespace)).To(Succeed())
		Expect(resourceManager.DeleteFromFiles(
			[]string{policySingleFile, policyMultipleFile, policyMCPFile, mcpRouteFile}, namespace)).To(Succeed())
		Expect(resourceManager.DeleteNamespace(namespace)).To(Succeed())
	})

	AfterAll(func() {
		updateNginxProxyTelemetrySpec(ngfAPIv1alpha2.Telemetry{})
	})

	sendRequests := func(url string, count int) {
		GinkgoWriter.Printf("Sending %d requests to %s\n", count, url)
		for range count {
			Eventually(
				func(g Gomega) {
					request := framework.Request{
						URL:     url,
						Address: address,
						Timeout: timeoutConfig.RequestTimeout,
					}
					resp, err := framework.Get(request, framework.WithLoggingDisabled())
					g.Expect(err).ToNot(HaveOccurred())
					g.Expect(resp.StatusCode).To(Equal(http.StatusOK))
				}).
				WithTimeout(timeoutConfig.RequestTimeout).
				WithPolling(500 * time.Millisecond).
				Should(Succeed())
		}
	}

	// Send traffic and verify that traces exist for hello app. We send every time this is called because
	// sometimes it takes awhile to see the traces show up.
	findTraces := func() bool {
		sendRequests(helloURL, 25)
		sendRequests(worldURL, 25)
		sendRequests(helloworldURL, 25)

		logs, err := resourceManager.GetPodLogs(framework.CollectorNamespace, collectorPodName, &core.PodLogOptions{})
		Expect(err).ToNot(HaveOccurred())
		return strings.Contains(logs, fmt.Sprintf("service.name: Str(ngf:%s:gateway:my-test-svc)", namespace))
	}

	checkStatusAndTraces := func() {
		Eventually(
			verifyGatewayClassResolvedRefs).
			WithTimeout(timeoutConfig.GetStatusTimeout).
			WithPolling(500 * time.Millisecond).
			Should(Succeed())

		Expect(resourceManager.WaitForPolicyStatus(
			types.NamespacedName{Name: "test-observability-policy", Namespace: namespace},
			&ngfAPIv1alpha2.ObservabilityPolicy{},
			framework.PolicyAccepted,
			framework.AncestorsMatchTargetRefs,
		)).To(Succeed())

		// wait for expected first line to show up
		Eventually(findTraces, "5m", "5s").Should(BeTrue())
	}

	It("sends tracing spans for one policy attached to one route", func() {
		sendRequests(helloURL, 5)

		// verify that no traces exist yet
		logs, err := resourceManager.GetPodLogs(framework.CollectorNamespace, collectorPodName, &core.PodLogOptions{})
		Expect(err).ToNot(HaveOccurred())
		Expect(logs).ToNot(ContainSubstring(fmt.Sprintf("service.name: Str(ngf:%s:gateway:my-test-svc)", namespace)))

		// install tracing configuration
		traceFiles := []string{
			policySingleFile,
		}
		Expect(resourceManager.ApplyFromFiles(traceFiles, namespace)).To(Succeed())

		checkStatusAndTraces()

		logs, err = resourceManager.GetPodLogs(framework.CollectorNamespace, collectorPodName, &core.PodLogOptions{})
		Expect(err).ToNot(HaveOccurred())

		Expect(logs).To(ContainSubstring("http.method: Str(GET)"))
		Expect(logs).To(ContainSubstring("http.target: Str(/hello)"))
		Expect(logs).To(ContainSubstring("testkey1: Str(testval1)"))
		Expect(logs).To(ContainSubstring("testkey2: Str(testval2)"))

		// verify traces don't exist for other apps
		Expect(logs).ToNot(ContainSubstring("http.target: Str(/world)"))
		Expect(logs).ToNot(ContainSubstring("http.target: Str(/helloworld)"))
	})

	It("sends tracing spans for one policy attached to multiple routes", func() {
		// install tracing configuration
		traceFiles := []string{
			policyMultipleFile,
		}
		Expect(resourceManager.ApplyFromFiles(traceFiles, namespace)).To(Succeed())

		checkStatusAndTraces()

		logs, err := resourceManager.GetPodLogs(framework.CollectorNamespace, collectorPodName, &core.PodLogOptions{})
		Expect(err).ToNot(HaveOccurred())

		Expect(logs).To(ContainSubstring("http.method: Str(GET)"))
		Expect(logs).To(ContainSubstring("http.target: Str(/hello)"))
		Expect(logs).To(ContainSubstring("http.target: Str(/world)"))
		Expect(logs).To(ContainSubstring("testkey1: Str(testval1)"))
		Expect(logs).To(ContainSubstring("testkey2: Str(testval2)"))

		// verify traces don't exist for helloworld apps
		Expect(logs).ToNot(ContainSubstring("http.target: Str(/helloworld)"))
	})

	It("sends tracing spans for a policy attached to an MCPRoute", Label("mcp-route"), func() {
		Expect(resourceManager.ApplyFromFiles([]string{mcpRouteFile}, namespace)).To(Succeed())
		Expect(resourceManager.WaitForAppsToBeReady(namespace)).To(Succeed())

		mcp := mcpClient{port: helpers.BuildPortFwdPort(80, portFwdPort)}
		mcp.expectServedBy("foo.example.com", "/mcp", "mcp-server", nil)

		Expect(resourceManager.ApplyFromFiles([]string{policyMCPFile}, namespace)).To(Succeed())

		Eventually(
			verifyGatewayClassResolvedRefs).
			WithTimeout(timeoutConfig.GetStatusTimeout).
			WithPolling(500 * time.Millisecond).
			Should(Succeed())

		Expect(resourceManager.WaitForPolicyStatus(
			types.NamespacedName{Name: "test-observability-policy", Namespace: namespace},
			&ngfAPIv1alpha2.ObservabilityPolicy{},
			framework.PolicyAccepted,
			framework.AncestorsMatchTargetRefs,
		)).To(Succeed())

		// Send MCP traffic and traffic to the untraced hello route, until the MCP spans show up.
		findMCPTraces := func() bool {
			for range 25 {
				mcp.expectServedBy("foo.example.com", "/mcp", "mcp-server", nil)
			}
			sendRequests(helloURL, 5)

			logs, err := resourceManager.GetPodLogs(framework.CollectorNamespace, collectorPodName, &core.PodLogOptions{})
			Expect(err).ToNot(HaveOccurred())
			return strings.Contains(logs, fmt.Sprintf("service.name: Str(ngf:%s:gateway:my-test-svc)", namespace)) &&
				strings.Contains(logs, "http.target: Str(/mcp)")
		}
		Eventually(findMCPTraces, "5m", "5s").Should(BeTrue())

		logs, err := resourceManager.GetPodLogs(framework.CollectorNamespace, collectorPodName, &core.PodLogOptions{})
		Expect(err).ToNot(HaveOccurred())

		Expect(logs).To(ContainSubstring("http.method: Str(POST)"))
		Expect(logs).To(ContainSubstring("testkey1: Str(testval1)"))
		Expect(logs).To(ContainSubstring("testkey2: Str(testval2)"))

		// verify traces don't exist for the hello route, which has no policy
		Expect(logs).ToNot(ContainSubstring("http.target: Str(/hello)"))
	})
})

func verifyGatewayClassResolvedRefs() error {
	GinkgoWriter.Println("Verifying GatewayClass ResolvedRefs condition is True")
	ctx, cancel := context.WithTimeout(context.Background(), timeoutConfig.GetTimeout)
	defer cancel()

	var gc gatewayv1.GatewayClass
	if err := resourceManager.Get(ctx, types.NamespacedName{Name: gatewayClassName}, &gc); err != nil {
		return err
	}

	for _, cond := range gc.Status.Conditions {
		GinkgoWriter.Printf(
			"GatewayClass condition: Type=%s, Status=%s. Expected condition: Type=%s, Status=%s\n",
			cond.Type,
			cond.Status,
			string(conditions.GatewayClassResolvedRefs),
			metav1.ConditionTrue,
		)
		if cond.Type == string(conditions.GatewayClassResolvedRefs) && cond.Status == metav1.ConditionTrue {
			GinkgoWriter.Println("Success: GatewayClass ResolvedRefs condition is True")
			return nil
		}
	}
	statusErr := errors.New("ResolvedRefs status not set to true on GatewayClass")
	GinkgoWriter.Printf("ERROR: %v\n", statusErr)

	return statusErr
}
