package collectors_test

import (
	"testing"
	"time"

	. "github.com/onsi/gomega"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/metrics/collectors"
)

func TestControllerCollector_ConfigAckMetrics(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	reg := prometheus.NewRegistry()
	c := collectors.NewControllerCollector(map[string]string{"class": "nginx"})
	g.Expect(reg.Register(c)).To(Succeed())

	c.ObserveLastEventBatchProcessTime(15 * time.Millisecond)
	c.ObserveConfigAckDuration("broadcast", 500*time.Microsecond)
	c.ObserveConfigAckDuration("initial", 15*time.Second)
	c.IncConfigPushTimeout("initial")
	c.IncConfigPushTimeout("broadcast")

	families, err := reg.Gather()
	g.Expect(err).ToNot(HaveOccurred())

	byName := make(map[string]*dto.MetricFamily, len(families))
	for _, mf := range families {
		byName[mf.GetName()] = mf
	}

	g.Expect(byName).To(HaveKey("nginx_gateway_fabric_agent_config_ack_duration_milliseconds"))
	ackMetrics := byName["nginx_gateway_fabric_agent_config_ack_duration_milliseconds"].GetMetric()
	g.Expect(ackMetrics).To(HaveLen(2))
	ackByPhase := make(map[string]*dto.Histogram, len(ackMetrics))
	for _, metric := range ackMetrics {
		for _, lbl := range metric.GetLabel() {
			if lbl.GetName() == "phase" {
				ackByPhase[lbl.GetValue()] = metric.GetHistogram()
			}
		}
	}
	g.Expect(ackByPhase).To(HaveKey("broadcast"))
	g.Expect(ackByPhase["broadcast"].GetSampleCount()).To(Equal(uint64(1)))
	g.Expect(ackByPhase["broadcast"].GetSampleSum()).To(BeNumerically("~", 0.5, 1e-6))
	g.Expect(ackByPhase).To(HaveKey("initial"))
	g.Expect(ackByPhase["initial"].GetSampleCount()).To(Equal(uint64(1)))
	g.Expect(ackByPhase["initial"].GetSampleSum()).To(Equal(15000.0))

	g.Expect(byName).To(HaveKey("nginx_gateway_fabric_agent_config_push_timeouts_total"))
	timeoutMetrics := byName["nginx_gateway_fabric_agent_config_push_timeouts_total"].GetMetric()
	g.Expect(timeoutMetrics).To(HaveLen(2))
	timeoutPhases := make([]string, 0, len(timeoutMetrics))
	for _, m := range timeoutMetrics {
		g.Expect(m.GetCounter().GetValue()).To(Equal(1.0))
		for _, lbl := range m.GetLabel() {
			if lbl.GetName() == "phase" {
				timeoutPhases = append(timeoutPhases, lbl.GetValue())
			}
		}
	}
	g.Expect(timeoutPhases).To(ConsistOf("initial", "broadcast"))

	g.Expect(byName).ToNot(HaveKey("nginx_gateway_fabric_agent_slow_config_acks_total"))
}

func TestControllerNoopCollector(t *testing.T) {
	t.Parallel()

	c := collectors.NewControllerNoopCollector()
	c.ObserveLastEventBatchProcessTime(time.Millisecond)
	c.ObserveConfigAckDuration("broadcast", time.Millisecond)
	c.IncConfigPushTimeout("initial")
}
