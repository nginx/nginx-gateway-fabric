package collectors_test

import (
	"testing"
	"time"

	. "github.com/onsi/gomega"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/metrics/collectors"
)

func TestControllerCollector_ConfigAckMetrics(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	reg := prometheus.NewRegistry()
	c := collectors.NewControllerCollector(map[string]string{"class": "nginx"})
	g.Expect(reg.Register(c)).To(Succeed())

	c.ObserveLastEventBatchProcessTime(15 * time.Millisecond)
	c.ObserveConfigAckDuration(500 * time.Microsecond)
	c.IncConfigPushTimeout("initial")
	c.IncConfigPushTimeout("broadcast")
	c.IncSlowConfigAck("broadcast")

	families, err := reg.Gather()
	g.Expect(err).ToNot(HaveOccurred())

	byName := make(map[string]int, len(families))
	for _, mf := range families {
		byName[mf.GetName()] = len(mf.GetMetric())
	}

	g.Expect(byName).To(HaveKey("nginx_gateway_fabric_agent_config_ack_duration_milliseconds"))
	g.Expect(byName).To(HaveKeyWithValue("nginx_gateway_fabric_agent_config_push_timeouts_total", 2))
	g.Expect(byName).To(HaveKeyWithValue("nginx_gateway_fabric_agent_slow_config_acks_total", 1))
}

func TestControllerNoopCollector(t *testing.T) {
	t.Parallel()

	c := collectors.NewControllerNoopCollector()
	c.ObserveLastEventBatchProcessTime(time.Millisecond)
	c.ObserveConfigAckDuration(time.Millisecond)
	c.IncConfigPushTimeout("initial")
	c.IncSlowConfigAck("broadcast")
}
