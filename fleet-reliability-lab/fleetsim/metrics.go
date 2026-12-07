package fleetsim

import (
	"fmt"

	"github.com/prometheus/client_golang/prometheus"
)

// Metrics are process-level. device_id is not a label.
type Metrics struct {
	Reg        *prometheus.Registry
	Connected  prometheus.Gauge
	Published  *prometheus.CounterVec
	Latency    prometheus.Histogram
	Reconnects prometheus.Counter
	ReconnectS prometheus.Histogram
}

// NewMetrics registers the fleetsim series on a private registry.
func NewMetrics() *Metrics {
	reg := prometheus.NewRegistry()
	m := &Metrics{
		Reg: reg,
		Connected: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "fleetsim_devices_connected",
			Help: "Virtual devices with a live MQTT session.",
		}),
		Published: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "fleetsim_messages_published_total",
			Help: "Publishes by channel and outcome.",
		}, []string{"channel", "outcome"}),
		Latency: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    "fleetsim_publish_latency_seconds",
			Help:    "Time from enqueue to MQTT write return.",
			Buckets: []float64{0.001, 0.005, 0.01, 0.05, 0.1, 0.5, 1, 2},
		}),
		Reconnects: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "fleetsim_reconnects_total",
			Help: "Device reconnects after a dropout.",
		}),
		ReconnectS: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    "fleetsim_reconnect_seconds",
			Help:    "Time from dropout to the next successful connect.",
			Buckets: []float64{0.5, 1, 2, 5, 10, 30, 60, 120},
		}),
	}
	mustNoDeviceLabel("fleetsim_messages_published_total", []string{"channel", "outcome"})
	reg.MustRegister(m.Connected, m.Published, m.Latency, m.Reconnects, m.ReconnectS)
	return m
}

func mustNoDeviceLabel(name string, labels []string) {
	for _, l := range labels {
		if l == "device_id" || l == "fleet.device_id" || l == "fleet_device_id" {
			panic(fmt.Sprintf("%s must not label %s", name, l))
		}
	}
}
