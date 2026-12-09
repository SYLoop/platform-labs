package ingestbridge

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/SYProds/platform-labs/fleet-reliability-lab/internal/contract"
	"github.com/SYProds/platform-labs/fleet-reliability-lab/internal/sink"
)

func telem() []byte {
	return []byte(`{"schema_version":1,"device_id":"vdev-017","robot_class":"virtual","seq":1842,"ts":"2026-12-06T18:00:00.123Z","uptime_ms":3600123,"position":null,"battery":{"pct":87.5,"voltage":24.1},"motor_temp_c":[],"error_flags":[],"link":{"rssi":-63,"latency_ms_hint":12},"fw_version":"v0.4.1"}`)
}

func newBridge(t *testing.T, primary sink.Sink) *Bridge {
	t.Helper()
	v, err := contract.NewValidator("../contracts/schemas")
	if err != nil {
		t.Fatal(err)
	}
	b := New("fleetsim", v, primary)
	b.Now = func() time.Time { return time.Date(2026, 12, 6, 18, 0, 0, 200000000, time.UTC) }
	return b
}

func TestAcceptDuplicateInvalidAndSkew(t *testing.T) {
	mem := &sink.Memory{}
	ps := &sink.PubSub{Mode: "fake"}
	b := newBridge(t, mem)
	b.Extra = []sink.Sink{ps}
	ctx := context.Background()
	topic := "fleet/v1/lab/vdev-017/telemetry"
	out, err := b.Handle(ctx, topic, telem(), map[string]string{"traceparent": "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"})
	if err != nil || out != OutcomeAccepted {
		t.Fatalf("%s %v", out, err)
	}
	if len(mem.Snapshot()) != 1 || mem.Snapshot()[0].Subject != "fleet.v1.telemetry.lab.vdev-017" {
		t.Fatalf("%+v", mem.Snapshot())
	}
	if len(ps.Recs) != 1 {
		t.Fatal("pubsub fake did not see the envelope")
	}
	out, err = b.Handle(ctx, topic, telem(), nil)
	if err != nil || out != OutcomeDuplicate {
		t.Fatalf("dup %s %v", out, err)
	}
	if len(mem.Snapshot()) != 1 {
		t.Fatal("duplicate was published again")
	}
	out, err = b.Handle(ctx, topic, []byte(`{`), nil)
	if err != nil || out != OutcomeInvalid {
		t.Fatalf("invalid %s %v", out, err)
	}
	foundDLQ := false
	for _, r := range mem.Snapshot() {
		if r.Subject == "fleet.v1.dlq.bridge" {
			foundDLQ = true
		}
	}
	if !foundDLQ {
		t.Fatal("missing dlq")
	}
	skewed := []byte(`{"schema_version":1,"device_id":"vdev-017","robot_class":"virtual","seq":1845,"ts":"2026-12-06T17:00:00Z","uptime_ms":1,"position":null,"battery":{"pct":1,"voltage":1},"motor_temp_c":[],"error_flags":[],"link":{"rssi":null,"latency_ms_hint":0},"fw_version":"v0.0.1"}`)
	out, err = b.Handle(ctx, topic, skewed, nil)
	if err != nil || out != OutcomeAccepted {
		t.Fatalf("skew %s %v", out, err)
	}
	if testutil.ToFloat64(b.Metrics.ClockSkew) != 1 {
		t.Fatalf("clock skew %v", testutil.ToFloat64(b.Metrics.ClockSkew))
	}
	if testutil.ToFloat64(b.Metrics.SeqGaps) != 1 {
		t.Fatalf("seq gap %v", testutil.ToFloat64(b.Metrics.SeqGaps))
	}
}

func TestBucketLabelIsTwo(t *testing.T) {
	b := newBridge(t, &sink.Memory{})
	b.Metrics.Freshness.Observe(1.5)
	fams, err := b.Metrics.Reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range fams {
		if f.GetName() != "fleetlab_ingest_freshness_seconds" {
			continue
		}
		for _, m := range f.GetMetric() {
			for _, bk := range m.GetHistogram().GetBucket() {
				if bk.GetUpperBound() == 2 {
					found = true
				}
			}
		}
	}
	if !found {
		t.Fatal(`histogram is missing the le="2" bucket`)
	}
}

// A restarted device starts seq at 1 again; its telemetry must still reach the sink.
func TestDeviceRestartReusingSeqIsAccepted(t *testing.T) {
	mem := &sink.Memory{}
	b := newBridge(t, mem)
	topic := "fleet/v1/lab/vdev-017/telemetry"
	first := []byte(`{"schema_version":1,"device_id":"vdev-017","robot_class":"virtual","seq":1,"ts":"2026-12-06T17:59:58Z","uptime_ms":100,"position":null,"battery":{"pct":90,"voltage":24.1},"motor_temp_c":[],"error_flags":[],"link":{"rssi":-60,"latency_ms_hint":5},"fw_version":"v0.4.1"}`)
	restarted := []byte(`{"schema_version":1,"device_id":"vdev-017","robot_class":"virtual","seq":1,"ts":"2026-12-06T18:00:00Z","uptime_ms":100,"position":null,"battery":{"pct":90,"voltage":24.1},"motor_temp_c":[],"error_flags":[],"link":{"rssi":-60,"latency_ms_hint":5},"fw_version":"v0.4.1"}`)
	for i, p := range [][]byte{first, restarted} {
		out, err := b.Handle(context.Background(), topic, p, nil)
		if err != nil || out != OutcomeAccepted {
			t.Fatalf("publish %d: %s %v", i, out, err)
		}
	}
	recs := mem.Snapshot()
	if len(recs) != 2 || recs[0].MsgID == recs[1].MsgID {
		t.Fatalf("restarted device must get a new Nats-Msg-Id: %+v", recs)
	}
}

func TestPrimaryFailureDoesNotAck(t *testing.T) {
	b := newBridge(t, failSink{})
	_, err := b.Handle(context.Background(), "fleet/v1/lab/vdev-017/telemetry", telem(), nil)
	if err == nil {
		t.Fatal("expected sink error")
	}
}

func TestPubSubLiveIsGate(t *testing.T) {
	ps := &sink.PubSub{Mode: "live"}
	err := ps.Publish(context.Background(), sink.Message{Subject: "fleet.v1.telemetry.lab.vdev-017", Body: []byte(`{}`)})
	if !errors.Is(err, sink.ErrGateG1) {
		t.Fatal(err)
	}
	dry := &sink.PubSub{Mode: "dry-run"}
	if err := dry.Publish(context.Background(), sink.Message{Subject: "s", Body: []byte(`{"envelope_version":"1"}`)}); err != nil {
		t.Fatal(err)
	}
	if len(dry.Recs) != 1 {
		t.Fatal("dry-run did not record")
	}
}

type failSink struct{}

func (failSink) Name() string { return "fail" }
func (failSink) Publish(context.Context, sink.Message) error {
	return errors.New("nats down")
}
