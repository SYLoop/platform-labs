package statewriter

import (
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/contract"
	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/fleetstore"
)

func TestSampleRecordsStaleRatio(t *testing.T) {
	store := fleetstore.New()
	w := New(store)
	now := time.Now()
	for i := 0; i < 10; i++ {
		id := "vdev-10" + string(rune('0'+i))
		env := contract.Envelope{DeviceID: id, Site: "lab", Channel: "telemetry", Seq: 1, Payload: []byte(`{}`)}
		if !w.Apply(env, now) {
			t.Fatal("apply")
		}
	}
	store.KillFraction(0.2, now)
	fresh, stale := w.Sample(now)
	if fresh != 8 || stale != 2 {
		t.Fatalf("%d %d", fresh, stale)
	}
	if got := testutil.ToFloat64(w.Checks.WithLabelValues("stale")); got != 2 {
		t.Fatal(got)
	}
}
