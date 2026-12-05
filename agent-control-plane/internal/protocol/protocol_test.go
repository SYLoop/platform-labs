package protocol

import (
	"encoding/json"
	"testing"
	"time"
)

func TestEnvelopeRoundTrip(t *testing.T) {
	b, err := Encode(TypeHeartbeat, Heartbeat{Seq: 7, SentAtNs: 42})
	if err != nil {
		t.Fatal(err)
	}
	var env Envelope
	if err := json.Unmarshal(b, &env); err != nil || env.Type != TypeHeartbeat {
		t.Fatalf("%s %v", b, err)
	}
	var hb Heartbeat
	if err := json.Unmarshal(env.Data, &hb); err != nil || hb.Seq != 7 || hb.SentAtNs != 42 {
		t.Fatal(hb, err)
	}
}

func telemetryFrame(n int) []byte {
	ev := make([]TelemetryEvent, n)
	for i := range ev {
		ev[i] = TelemetryEvent{TS: time.Now(), Seq: int64(i), Kind: "metrics", CPUPct: 33.3, MemMB: 4096, ProcCount: 200}
	}
	b, _ := Encode(TypeTelemetry, Telemetry{Events: ev})
	return b
}

// BenchmarkDecodeTelemetry5: the gateway's per-frame parse cost for the
// load test's frame shape (5 events per frame).
func BenchmarkDecodeTelemetry5(b *testing.B) {
	f := telemetryFrame(5)
	b.SetBytes(int64(len(f)))
	b.ReportAllocs()
	for b.Loop() {
		var env Envelope
		_ = json.Unmarshal(f, &env)
		var t Telemetry
		_ = json.Unmarshal(env.Data, &t)
	}
}

func BenchmarkEncodePolicy(b *testing.B) {
	p := PolicyDoc{Version: 12, Group: "*", Body: json.RawMessage(`{"heartbeat_interval_s":10,"telemetry_interval_s":5}`),
		Mode: "enforce", Allow: []string{"filesystem/read_file", "github/*", "jira/get_issue", "docs/search"}, PushedAt: time.Now()}
	b.ReportAllocs()
	for b.Loop() {
		_, _ = Encode(TypePolicy, p)
	}
}
