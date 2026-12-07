// Package statewriter applies uplink envelopes and exports the freshness counters
// Pyrra burns. Each Sample adds the current fresh and stale counts so the
// occurrence ratio tracks the gauge.
package statewriter

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/contract"
	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/fleetstore"
)

// Writer is the state-writer core.
type Writer struct {
	Store  *fleetstore.Store
	Reg    *prometheus.Registry
	Checks *prometheus.CounterVec
	Writes prometheus.Counter
}

// New registers metrics. result is fresh or stale. device_id is not a label.
func New(store *fleetstore.Store) *Writer {
	reg := prometheus.NewRegistry()
	w := &Writer{
		Store: store,
		Reg:   reg,
		Checks: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "fleetlab_freshness_checks_total",
			Help: "Freshness observations. result=stale is the bad selector for device-freshness.",
		}, []string{"result"}),
		Writes: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "fleetlab_state_writes_total",
			Help: "Accepted state and telemetry writes.",
		}),
	}
	reg.MustRegister(w.Checks, w.Writes)
	return w
}

// Apply stores a newer envelope.
func (w *Writer) Apply(env contract.Envelope, received time.Time) bool {
	if !w.Store.Apply(env, received) {
		return false
	}
	w.Writes.Inc()
	return true
}

// Sample records one observation per enabled device.
func (w *Writer) Sample(now time.Time) (fresh, stale int) {
	fresh, stale = w.Store.Sample(now)
	if fresh > 0 {
		w.Checks.WithLabelValues("fresh").Add(float64(fresh))
	}
	if stale > 0 {
		w.Checks.WithLabelValues("stale").Add(float64(stale))
	}
	return fresh, stale
}
