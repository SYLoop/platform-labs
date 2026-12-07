package fleetstore

import (
	"testing"
	"time"

	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/contract"
)

func TestSeqGuardAndFreshnessBurn(t *testing.T) {
	s := New()
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	for i := 1; i <= 10; i++ {
		id := "vdev-00" + string(rune('0'+i))
		if i == 10 {
			id = "vdev-010"
		}
		s.Register(id, "lab", "virtual")
		env := contract.Envelope{DeviceID: id, Site: "lab", Channel: "telemetry", Seq: 5, Payload: []byte(`{}`)}
		if !s.Apply(env, now) {
			t.Fatal("apply")
		}
		if s.Apply(env, now.Add(time.Second)) {
			t.Fatal("older or equal seq must not apply")
		}
	}
	fresh, stale := s.Sample(now.Add(time.Second))
	if fresh != 10 || stale != 0 {
		t.Fatalf("before kill fresh=%d stale=%d", fresh, stale)
	}
	if n := s.KillFraction(0.2, now.Add(time.Second)); n != 2 {
		t.Fatal(n)
	}
	fresh, stale = s.Sample(now.Add(2 * time.Second))
	if fresh != 8 || stale != 2 {
		t.Fatalf("after kill fresh=%d stale=%d", fresh, stale)
	}
	// 20% stale against a 1% budget is a 20x burn. The alert test is promtool.
	ratio := float64(stale) / float64(fresh+stale)
	if ratio < 0.19 || ratio > 0.21 {
		t.Fatal(ratio)
	}
}
