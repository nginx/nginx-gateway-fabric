package framework

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"

	dto "github.com/prometheus/client_model/go"
	"github.com/prometheus/common/expfmt"
	"github.com/prometheus/common/model"
)

// CollectorMetricsPort is the port of the collector's prometheus exporter, as set in
// manifests/telemetry/collector-values-mcp.yaml.
const CollectorMetricsPort = 8889

// CollectorMetricsScraper reads the metrics served by the collector's prometheus exporter through a port-forward.
type CollectorMetricsScraper struct {
	stopCh    chan struct{}
	doneCh    chan struct{}
	localPort int
}

// NewCollectorMetricsScraper starts a port-forward from localPort to the collector Pod's metrics port.
// Call Stop when done.
func NewCollectorMetricsScraper(
	rm ResourceManager,
	collectorPodName string,
	localPort int,
) (*CollectorMetricsScraper, error) {
	stopCh := make(chan struct{})
	ports := []string{fmt.Sprintf("%d:%d", localPort, CollectorMetricsPort)}

	doneCh, err := PortForward(rm.K8sConfig, CollectorNamespace, collectorPodName, ports, stopCh)
	if err != nil {
		close(stopCh)
		if doneCh != nil {
			<-doneCh
		}

		return nil, fmt.Errorf("failed to port-forward to collector metrics: %w", err)
	}

	return &CollectorMetricsScraper{stopCh: stopCh, doneCh: doneCh, localPort: localPort}, nil
}

// Stop stops the port-forward and waits for it to release the local port.
func (s *CollectorMetricsScraper) Stop() {
	close(s.stopCh)
	<-s.doneCh
}

// Scrape returns the metric families currently served by the collector, by metric name.
func (s *CollectorMetricsScraper) Scrape(timeout time.Duration) (map[string]*dto.MetricFamily, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	url := fmt.Sprintf("http://127.0.0.1:%d/metrics", s.localPort)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to scrape collector metrics: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("collector metrics returned status %d: %s", resp.StatusCode, string(body))
	}

	parser := expfmt.NewTextParser(model.UTF8Validation)
	families, err := parser.TextToMetricFamilies(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to parse collector metrics: %w", err)
	}

	return families, nil
}

// MetricsWithLabels returns the metrics of the family that have every given label value.
func MetricsWithLabels(family *dto.MetricFamily, labels map[string]string) []*dto.Metric {
	if family == nil {
		return nil
	}

	var matched []*dto.Metric
	for _, m := range family.GetMetric() {
		if metricHasLabels(m, labels) {
			matched = append(matched, m)
		}
	}

	return matched
}

func metricHasLabels(m *dto.Metric, labels map[string]string) bool {
	values := make(map[string]string, len(m.GetLabel()))
	for _, l := range m.GetLabel() {
		values[l.GetName()] = l.GetValue()
	}

	for name, value := range labels {
		if values[name] != value {
			return false
		}
	}

	return true
}
