package fleetsim

import (
	"encoding/json"
	"net"
	"testing"
	"time"

	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/contract"
)

func TestStateMachineAndBattery(t *testing.T) {
	p := Profiles()["lan-good"]
	d := NewDevice("lab", "vdev-001", 1, p)
	wall := time.Date(2026, 12, 6, 18, 0, 0, 0, time.UTC)
	out := d.Advance(Tick, wall)
	if d.State != StateIdle {
		t.Fatalf("state %s", d.State)
	}
	if len(out) == 0 || out[0].Channel != "status" {
		t.Fatalf("boot status missing: %+v", out)
	}
	before := d.BatteryPct
	d.State = StateNavigating
	d.Advance(time.Hour, wall.Add(time.Hour))
	if d.BatteryPct >= before {
		t.Fatalf("navigating SoC did not fall: %v -> %v", before, d.BatteryPct)
	}
	// 40 W * 1 h / 240 Wh = 16.666 percentage points.
	want := before - (40.0/240.0)*100
	if diff := d.BatteryPct - want; diff > 0.2 || diff < -0.2 {
		t.Fatalf("SoC %v want about %v", d.BatteryPct, want)
	}
	d.State = StateCharging
	d.BatteryPct = 50
	d.Advance(time.Hour, wall.Add(2*time.Hour))
	if d.BatteryPct <= 50 {
		t.Fatalf("charging did not raise SoC: %v", d.BatteryPct)
	}
}

func TestTelemetryRateAndSchema(t *testing.T) {
	v := validator(t)
	d := NewDevice("lab", "vdev-017", 7, Profiles()["lan-good"])
	start := time.Date(2026, 12, 6, 18, 0, 0, 0, time.UTC)
	var telem int
	for i := 0; i < 30; i++ {
		for _, m := range d.Advance(Tick, start.Add(time.Duration(i+1)*Tick)) {
			if m.Channel == "telemetry" {
				telem++
				if err := v.Validate("telemetry-v1", m.Payload); err != nil {
					t.Fatalf("%s: %s", err, m.Payload)
				}
			}
		}
	}
	// 3 seconds of logical time, 1 Hz, first second may include the boot tick.
	if telem < 2 || telem > 4 {
		t.Fatalf("telemetry count %d", telem)
	}
}

func TestCommandIdempotentAndExpired(t *testing.T) {
	d := NewDevice("lab", "vdev-001", 3, Profiles()["lan-good"])
	d.State = StateNavigating
	now := time.Date(2026, 12, 6, 18, 0, 0, 0, time.UTC)
	cmd := Command{
		CommandID: "7f9c24e8-3b17-4c22-9d0a-5e6f18a2b041",
		Type:      "pause",
		IssuedAt:  now,
		TTL:       30 * time.Second,
	}
	acks := d.HandleCommand(cmd, now)
	if len(acks) != 3 {
		t.Fatalf("acks %d", len(acks))
	}
	statuses := ackStatuses(t, acks)
	if statuses[0] != "received" || statuses[1] != "accepted" || statuses[2] != "completed" {
		t.Fatal(statuses)
	}
	if d.State != StateIdle {
		t.Fatal(d.State)
	}
	again := d.HandleCommand(cmd, now.Add(time.Second))
	if len(again) != 1 || ackStatuses(t, again)[0] != "completed" {
		t.Fatalf("idempotent ack %+v", again)
	}
	if d.State != StateIdle {
		t.Fatal("replay changed state")
	}
	late := Command{CommandID: "11111111-1111-4111-8111-111111111111", Type: "resume", IssuedAt: now, TTL: time.Second}
	got := d.HandleCommand(late, now.Add(5*time.Second))
	if ackStatuses(t, got)[0] != "expired" || d.State != StateIdle {
		t.Fatalf("expired %+v state %s", got, d.State)
	}
}

func TestOTARollback(t *testing.T) {
	d := NewDevice("lab", "vdev-001", 1, Profiles()["lan-good"])
	d.OTAFail = 1
	d.State = StateIdle
	now := time.Now().UTC()
	acks := d.HandleCommand(Command{CommandID: "22222222-2222-4222-8222-222222222222", Type: "ota_stage", IssuedAt: now, TTL: time.Minute}, now)
	if ackStatuses(t, acks)[2] != "failed" || d.State != StateIdle {
		t.Fatalf("rollback %v %s", ackStatuses(t, acks), d.State)
	}
}

func TestFleetShardAndKill(t *testing.T) {
	f, err := NewFleet(Scenario{Seed: 9, Site: "lab", Devices: 10, Profile: "wifi-warehouse", Shard: "1/2"})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Devices) != 5 {
		t.Fatalf("shard size %d", len(f.Devices))
	}
	if f.Devices[0].ID != "vdev-002" {
		t.Fatal(f.Devices[0].ID)
	}
	full, err := NewFleet(Scenario{Seed: 1, Devices: 50, Profile: "lan-good"})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 6, 18, 0, 0, 0, time.UTC)
	msgs := full.Run(2*time.Second, start)
	var telem int
	for _, m := range msgs {
		if m.Channel == "telemetry" {
			telem++
		}
	}
	// 50 devices * 1 Hz * ~2 s, boot tick included. Allow a wide band.
	if telem < 50 || telem > 150 {
		t.Fatalf("telemetry %d", telem)
	}
	killed := full.KillFraction(0.2, start.Add(3*time.Second))
	if len(killed) != 10 {
		t.Fatalf("killed %d", len(killed))
	}
	var offline int
	for _, d := range full.Devices {
		if d.State == StateOffline {
			offline++
		}
	}
	if offline != 10 {
		t.Fatal(offline)
	}
}

func TestNetworkShimLossAndDelay(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	var slept time.Duration
	c := Wrap(a, Profile{LatencyMean: 5 * time.Millisecond, Jitter: 0, Loss: 1, CapBps: 0}, nil, func(d time.Duration) {
		slept += d
	})
	n, err := c.Write([]byte("hi"))
	if err != nil || n != 2 {
		t.Fatalf("write %d %v", n, err)
	}
	if slept != 5*time.Millisecond {
		t.Fatal(slept)
	}
	b.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
	buf := make([]byte, 8)
	if _, err := b.Read(buf); err == nil {
		t.Fatal("loss should not deliver")
	}
	capped := Wrap(a, Profile{LatencyMean: 0, CapBps: 8000}, nil, func(time.Duration) {})
	// 8 bytes at 8000 bit/s = 8 ms.
	if got := capped.Delay(8); got < 7*time.Millisecond || got > 9*time.Millisecond {
		t.Fatal(got)
	}
}

func TestBackoffClamp(t *testing.T) {
	d := NewDevice("lab", "vdev-001", 1, Profiles()["wifi-warehouse"])
	if d.Backoff(0) != time.Second {
		t.Fatal(d.Backoff(0))
	}
	if d.Backoff(10) != 16*time.Second {
		t.Fatal(d.Backoff(10))
	}
}

func TestMetricsHaveNoDeviceLabel(t *testing.T) {
	m := NewMetrics()
	m.Published.WithLabelValues("telemetry", "ok").Inc()
	fams, err := m.Reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range fams {
		for _, met := range f.GetMetric() {
			for _, lp := range met.GetLabel() {
				if lp.GetName() == "device_id" {
					t.Fatal("device_id label")
				}
			}
		}
	}
}

func ackStatuses(t *testing.T, acks []Out) []string {
	t.Helper()
	var s []string
	for _, a := range acks {
		var body struct {
			Status string `json:"status"`
		}
		if err := json.Unmarshal(a.Payload, &body); err != nil {
			t.Fatal(err)
		}
		s = append(s, body.Status)
	}
	return s
}

func validator(t *testing.T) *contract.Validator {
	t.Helper()
	v, err := contract.NewValidator("../contracts/schemas")
	if err != nil {
		t.Fatal(err)
	}
	return v
}
