package collectors

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/metrics"
)

// ControllerCollector collects metrics for the NGF controller.
// Implements the prometheus.Collector interface.
type ControllerCollector struct {
	// Metrics
	eventBatchProcessDuration prometheus.Histogram
	agentConfigAckDuration    prometheus.Histogram
	agentConfigPushTimeouts   *prometheus.CounterVec
	agentSlowConfigAcks       *prometheus.CounterVec
}

// NewControllerCollector creates a new ControllerCollector.
func NewControllerCollector(constLabels map[string]string) *ControllerCollector {
	nc := &ControllerCollector{
		eventBatchProcessDuration: prometheus.NewHistogram(
			prometheus.HistogramOpts{
				Name:        "event_batch_processing_milliseconds",
				Namespace:   metrics.Namespace,
				Help:        "Duration in milliseconds of event batch processing",
				ConstLabels: constLabels,
				Buckets:     []float64{500, 1000, 5000, 10000, 30000},
			},
		),
		agentConfigAckDuration: prometheus.NewHistogram(
			prometheus.HistogramOpts{
				Name:        "agent_config_ack_duration_milliseconds",
				Namespace:   metrics.Namespace,
				Help:        "Duration in milliseconds waiting for NGINX agent configuration acknowledgment",
				ConstLabels: constLabels,
				Buckets:     []float64{100, 500, 1000, 5000, 10000, 30000},
			},
		),
		agentConfigPushTimeouts: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name:        "agent_config_push_timeouts_total",
				Namespace:   metrics.Namespace,
				Help:        "Total number of NGINX agent config pushes that timed out waiting for acknowledgment",
				ConstLabels: constLabels,
			},
			[]string{"phase"},
		),
		agentSlowConfigAcks: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name:        "agent_slow_config_acks_total",
				Namespace:   metrics.Namespace,
				Help:        "Total number of NGINX agent config acknowledgments that exceeded the slow threshold",
				ConstLabels: constLabels,
			},
			[]string{"phase"},
		),
	}
	return nc
}

// ObserveLastEventBatchProcessTime adds the last event batch processing time to the histogram.
func (c *ControllerCollector) ObserveLastEventBatchProcessTime(duration time.Duration) {
	c.eventBatchProcessDuration.Observe(float64(duration / time.Millisecond))
}

// ObserveConfigAckDuration records how long the control plane waited for an agent config acknowledgment.
func (c *ControllerCollector) ObserveConfigAckDuration(duration time.Duration) {
	c.agentConfigAckDuration.Observe(float64(duration) / float64(time.Millisecond))
}

// IncConfigPushTimeout increments the counter of timed-out agent configuration pushes for the given phase.
func (c *ControllerCollector) IncConfigPushTimeout(phase string) {
	c.agentConfigPushTimeouts.WithLabelValues(phase).Inc()
}

// IncSlowConfigAck increments the counter of slow agent configuration acknowledgments for the given phase.
func (c *ControllerCollector) IncSlowConfigAck(phase string) {
	c.agentSlowConfigAcks.WithLabelValues(phase).Inc()
}

// Describe implements prometheus.Collector interface Describe method.
func (c *ControllerCollector) Describe(ch chan<- *prometheus.Desc) {
	c.eventBatchProcessDuration.Describe(ch)
	c.agentConfigAckDuration.Describe(ch)
	c.agentConfigPushTimeouts.Describe(ch)
	c.agentSlowConfigAcks.Describe(ch)
}

// Collect implements the prometheus.Collector interface Collect method.
func (c *ControllerCollector) Collect(ch chan<- prometheus.Metric) {
	c.eventBatchProcessDuration.Collect(ch)
	c.agentConfigAckDuration.Collect(ch)
	c.agentConfigPushTimeouts.Collect(ch)
	c.agentSlowConfigAcks.Collect(ch)
}

// ControllerNoopCollector used to initialize the ControllerCollector when metrics are disabled to avoid nil pointer
// errors.
type ControllerNoopCollector struct{}

// NewControllerNoopCollector returns an instance of the ControllerNoopCollector.
func NewControllerNoopCollector() *ControllerNoopCollector {
	return &ControllerNoopCollector{}
}

func (c *ControllerNoopCollector) ObserveLastEventBatchProcessTime(_ time.Duration) {}

func (c *ControllerNoopCollector) ObserveConfigAckDuration(_ time.Duration) {}

func (c *ControllerNoopCollector) IncConfigPushTimeout(_ string) {}

func (c *ControllerNoopCollector) IncSlowConfigAck(_ string) {}
