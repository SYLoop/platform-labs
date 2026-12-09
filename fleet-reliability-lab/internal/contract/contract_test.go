package contract

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func schemaDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", "..", "contracts", "schemas"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestParseTopic(t *testing.T) {
	got, err := ParseTopic("fleet/v1/lab/vdev-017/telemetry")
	if err != nil {
		t.Fatal(err)
	}
	if got.Site != "lab" || got.DeviceID != "vdev-017" || got.Channel != "telemetry" {
		t.Fatalf("%+v", got)
	}
	if got.NATSSubject() != "fleet.v1.telemetry.lab.vdev-017" {
		t.Fatal(got.NATSSubject())
	}
	ps, err := got.PubSubTopic()
	if err != nil || ps != "fleet-v1-telemetry" {
		t.Fatalf("pubsub %s %v", ps, err)
	}
	cfg, err := ParseTopic("fleet/v1/lab/sim-robot-01/config/reported")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Channel != "config.reported" || cfg.NATSSubject() != "fleet.v1.config.reported.lab.sim-robot-01" {
		t.Fatalf("%+v %s", cfg, cfg.NATSSubject())
	}
	ack, err := ParseTopic("fleet/v1/lab/vdev-017/cmd-ack")
	if err != nil {
		t.Fatal(err)
	}
	if ack.Channel != "cmdack" || ack.NATSSubject() != "fleet.v1.cmdack.lab.vdev-017" {
		t.Fatal(ack)
	}
	if _, err := ParseTopic("fleet/v1/BAD/vdev-017/telemetry"); err == nil {
		t.Fatal("expected bad site")
	}
	if _, err := ParseTopic("edgex/incoming/data/vdev-017/battery"); err == nil {
		t.Fatal("expected non-canonical topic to fail")
	}
}

func TestSchemasMatchDesignExamples(t *testing.T) {
	v, err := NewValidator(schemaDir(t))
	if err != nil {
		t.Fatal(err)
	}
	virtual := []byte(`{"schema_version":1,"device_id":"vdev-017","robot_class":"virtual","seq":1842,"ts":"2026-12-06T18:00:00.123Z","uptime_ms":3600123,"position":null,"battery":{"pct":87.5,"voltage":24.1},"motor_temp_c":[],"error_flags":[],"link":{"rssi":-63,"latency_ms_hint":12},"fw_version":"v0.4.1"}`)
	if err := v.Validate("telemetry-v1", virtual); err != nil {
		t.Fatal(err)
	}
	sim := []byte(`{"schema_version":1,"device_id":"sim-robot-01","robot_class":"sim","seq":120,"ts":"2026-12-06T12:00:00.500Z","uptime_ms":60000,"position":{"x":1.2,"y":3.4,"heading":90.0},"battery":{"pct":87.0,"voltage":24.1},"motor_temp_c":[31.2],"error_flags":[],"link":{"rssi":null,"latency_ms_hint":0},"fw_version":"v0.1.0"}`)
	if err := v.Validate("telemetry-v1", sim); err != nil {
		t.Fatal(err)
	}
	if err := v.Validate("telemetry-v1", []byte(`{"schema_version":1,"device_id":"vdev-017","robot_class":"virtual","seq":1,"ts":"2026-12-06T18:00:00Z","uptime_ms":1,"position":{"x":1,"y":2,"heading":0},"battery":{"pct":1,"voltage":1},"motor_temp_c":[],"error_flags":[],"link":{"rssi":null,"latency_ms_hint":0},"fw_version":"v0.0.1"}`)); err == nil {
		t.Fatal("virtual with position must fail")
	}
	cmd := []byte(`{"schema_version":1,"command_id":"7f9c24e8-3b17-4c22-9d0a-5e6f18a2b041","type":"pause","params":{},"issued_at":"2026-12-06T18:00:00.123Z","ttl_ms":30000,"traceparent":"00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"}`)
	if err := v.Validate("command-v1", cmd); err != nil {
		t.Fatal(err)
	}
	ack := []byte(`{"schema_version":1,"command_id":"7f9c24e8-3b17-4c22-9d0a-5e6f18a2b041","status":"completed","reason":"","ts":"2026-12-06T18:00:00.180Z"}`)
	if err := v.Validate("command-ack-v1", ack); err != nil {
		t.Fatal(err)
	}
	ev := []byte(`{"schema_version":1,"device_id":"sim-robot-01","event_type":"estop_triggered","severity":"warning","ts":"2026-12-06T18:00:00.200Z","data":{"source":"lidar","min_range_m":0.31}}`)
	if err := v.Validate("event-v1", ev); err != nil {
		t.Fatal(err)
	}
	st := []byte(`{"schema_version":1,"device_id":"vdev-017","state":"offline","reason":"lwt","ts":"2026-12-06T17:00:00.000Z"}`)
	if err := v.Validate("status-v1", st); err != nil {
		t.Fatal(err)
	}
	if err := v.Validate("telemetry-v1", []byte(`{`)); err == nil {
		t.Fatal("invalid json must fail")
	}
	if err := v.Validate("telemetry-v1", bytesOf(MaxTelemetrySize+10)); err == nil {
		t.Fatal("oversize telemetry must fail")
	}
}

func bytesOf(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = 'a'
	}
	return b
}

func TestEnvelopeRoundTrip(t *testing.T) {
	v, err := NewValidator(schemaDir(t))
	if err != nil {
		t.Fatal(err)
	}
	topic, err := ParseTopic("fleet/v1/lab/vdev-017/telemetry")
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte(`{"schema_version":1,"device_id":"vdev-017","robot_class":"virtual","seq":1842,"ts":"2026-12-06T18:00:00.123Z","uptime_ms":3600123,"position":null,"battery":{"pct":87.5,"voltage":24.1},"motor_temp_c":[],"error_flags":[],"link":{"rssi":-63,"latency_ms_hint":12},"fw_version":"v0.4.1"}`)
	recv := time.Date(2026, 12, 6, 18, 0, 0, 200000000, time.UTC)
	env, err := BuildEnvelope("fleetsim", topic, payload, recv, "", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	if err != nil {
		t.Fatal(err)
	}
	if env.Seq != 1842 || env.Channel != "telemetry" || env.EnvelopeVersion != "1" {
		t.Fatalf("%+v", env)
	}
	raw, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Validate("envelope-v1", raw); err != nil {
		t.Fatal(err)
	}
	if DedupeKey(topic, env.Seq, payload) != "vdev-017:telemetry:1842:1796580000123000000" {
		t.Fatal(DedupeKey(topic, env.Seq, payload))
	}
	pt, ok := PayloadTime(payload)
	if !ok || recv.Sub(pt) > ClockSkewLimit {
		t.Fatalf("time %v %v", pt, ok)
	}
}
