//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/nats-io/nats.go"

	ingestbridge "github.com/yansigit/platform-labs/fleet-reliability-lab/ingest-bridge"
	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/contract"
	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/labpass"
	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/mqttx"
	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/sink"
)

func TestMQTTToNATS(t *testing.T) {
	root := moduleRoot(t)
	up(t, root)
	t.Cleanup(func() { down(root) })

	api := "http://127.0.0.1:18083"
	waitEMQX(t, api+"/api/v5/status", 90*time.Second)
	if err := bootstrapEMQX(api, labpass.Dev(), []string{"vdev-001", "ingest-bridge"}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	schemas, err := contract.NewValidator(filepath.Join(root, "contracts", "schemas"))
	if err != nil {
		t.Fatal(err)
	}
	natsSink, err := sink.ConnectNATS(ctx, "nats://127.0.0.1:4222")
	if err != nil {
		t.Fatal(err)
	}
	defer natsSink.Close()
	bridge := ingestbridge.New("ingest-bridge", schemas, natsSink)

	nc, err := nats.Connect("nats://127.0.0.1:4222")
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	got := make(chan *nats.Msg, 4)
	if _, err := nc.ChanSubscribe("fleet.v1.telemetry.>", got); err != nil {
		t.Fatal(err)
	}
	dlq := make(chan *nats.Msg, 2)
	if _, err := nc.ChanSubscribe("fleet.v1.dlq.bridge", dlq); err != nil {
		t.Fatal(err)
	}

	ingest, err := mqttx.Dial(ctx, mqttx.Options{
		Addr: "127.0.0.1:1883", ClientID: "svc-ingest-0",
		Username: "ingest-bridge", Password: labpass.Dev(),
		KeepAlive: 15, SessionExpiry: 60,
		OnMessage: func(m mqttx.Message) {
			_, _ = bridge.Handle(context.Background(), m.Topic, m.Payload, m.User)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ingest.Close()
	if err := ingest.Subscribe(ctx, map[string]byte{
		"$share/ingest/fleet/v1/+/+/telemetry": 0,
	}); err != nil {
		t.Fatal(err)
	}

	dev, err := mqttx.Dial(ctx, mqttx.Options{
		Addr: "127.0.0.1:1883", ClientID: "dev-lab-vdev-001",
		Username: "vdev-001", Password: labpass.Dev(), KeepAlive: 30,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()

	payload := []byte(`{"schema_version":1,"device_id":"vdev-001","robot_class":"virtual","seq":1,"ts":"` + time.Now().UTC().Format(time.RFC3339Nano) + `","uptime_ms":1000,"position":null,"battery":{"pct":90,"voltage":24.1},"motor_temp_c":[],"error_flags":[],"link":{"rssi":-60,"latency_ms_hint":5},"fw_version":"v0.4.1"}`)
	start := time.Now()
	if err := dev.Publish(ctx, mqttx.Message{
		Topic: "fleet/v1/lab/vdev-001/telemetry", Payload: payload,
		User: map[string]string{"seq": "1"},
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case msg := <-got:
		latency := time.Since(start)
		t.Logf("mqtt_to_nats_latency=%s subject=%s bytes=%d", latency, msg.Subject, len(msg.Data))
		if msg.Subject != "fleet.v1.telemetry.lab.vdev-001" {
			t.Fatal(msg.Subject)
		}
		var env contract.Envelope
		if err := json.Unmarshal(msg.Data, &env); err != nil {
			t.Fatal(err)
		}
		if env.EnvelopeVersion != "1" || env.DeviceID != "vdev-001" || env.Channel != "telemetry" || env.Seq != 1 {
			t.Fatalf("%+v", env)
		}
		if latency > 2*time.Second {
			t.Fatalf("latency %s over the 2s SLO target", latency)
		}
		writeEvidence(t, root, latency)
	case <-time.After(15 * time.Second):
		t.Fatal("no NATS message")
	}

	// Same seq is a duplicate and must not produce a second JetStream/core message.
	if err := dev.Publish(ctx, mqttx.Message{Topic: "fleet/v1/lab/vdev-001/telemetry", Payload: payload}); err != nil {
		t.Fatal(err)
	}
	select {
	case msg := <-got:
		t.Fatalf("duplicate delivered: %s", msg.Subject)
	case <-time.After(500 * time.Millisecond):
	}

	if err := dev.Publish(ctx, mqttx.Message{Topic: "fleet/v1/lab/vdev-001/telemetry", Payload: []byte("{")}); err != nil {
		t.Fatal(err)
	}
	select {
	case msg := <-dlq:
		if !bytes.Contains(msg.Data, []byte("schema")) && !bytes.Contains(msg.Data, []byte("json")) {
			t.Fatalf("dlq body %s", msg.Data)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("poison payload did not reach the DLQ")
	}
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
}

func dockerBin() (string, []string) {
	if exec.Command("docker", "info").Run() == nil {
		return "docker", nil
	}
	return "sudo", []string{"docker"}
}

func up(t *testing.T, root string) {
	t.Helper()
	bin, prefix := dockerBin()
	args := append(prefix, "compose", "-f", filepath.Join(root, "docker-compose.yml"), "--profile", "core", "up", "-d", "emqx", "nats")
	// sudo drops the parent environment, so pass the lab password on the command.
	pass := "EMQX_DASHBOARD_PASSWORD=" + labpass.Dev()
	if bin == "sudo" {
		args = append([]string{"env", pass}, args...)
	}
	cmd := exec.Command(bin, args...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), pass)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("compose up: %v\n%s", err, out)
	}
}

func down(root string) {
	bin, prefix := dockerBin()
	args := append(prefix, "compose", "-f", filepath.Join(root, "docker-compose.yml"), "--profile", "core", "down", "-v")
	cmd := exec.Command(bin, args...)
	cmd.Dir = root
	_ = cmd.Run()
}

func waitEMQX(t *testing.T, url string, d time.Duration) {
	t.Helper()
	deadline := time.Now().Add(d)
	var last error
	for time.Now().Before(deadline) {
		resp, err := http.Get(url)
		if err == nil {
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK && bytes.Contains(body, []byte("is started")) {
				return
			}
			last = fmt.Errorf("status %d body %q", resp.StatusCode, body)
		} else {
			last = err
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s: %v", url, last)
}

func bootstrapEMQX(api, password string, users []string) error {
	body, _ := json.Marshal(map[string]string{"username": "admin", "password": password})
	resp, err := http.Post(api+"/api/v5/login", "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var login struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(raw, &login); err != nil || login.Token == "" {
		return fmt.Errorf("login %s: %s", resp.Status, raw)
	}
	authBody := []byte(`{"mechanism":"password_based","backend":"built_in_database","user_id_type":"username","password_hash_algorithm":{"name":"sha256","salt_position":"prefix"}}`)
	req, _ := http.NewRequest(http.MethodPost, api+"/api/v5/authentication", bytes.NewReader(authBody))
	req.Header.Set("Authorization", "Bearer "+login.Token)
	req.Header.Set("Content-Type", "application/json")
	aresp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	aresp.Body.Close()
	if aresp.StatusCode >= 300 && aresp.StatusCode != http.StatusConflict && aresp.StatusCode != http.StatusBadRequest {
		return fmt.Errorf("authenticator %s", aresp.Status)
	}
	for _, user := range users {
		ub, _ := json.Marshal(map[string]string{"user_id": user, "password": password})
		ureq, _ := http.NewRequest(http.MethodPost, api+"/api/v5/authentication/password_based:built_in_database/users", bytes.NewReader(ub))
		ureq.Header.Set("Authorization", "Bearer "+login.Token)
		ureq.Header.Set("Content-Type", "application/json")
		uresp, err := http.DefaultClient.Do(ureq)
		if err != nil {
			return err
		}
		io.Copy(io.Discard, uresp.Body)
		uresp.Body.Close()
		if uresp.StatusCode >= 300 && uresp.StatusCode != http.StatusConflict {
			return fmt.Errorf("user %s: %s", user, uresp.Status)
		}
	}
	return nil
}

func writeEvidence(t *testing.T, root string, latency time.Duration) {
	t.Helper()
	dir := filepath.Join(root, "evidence")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	doc := map[string]any{
		"path":        "mqtt-to-nats",
		"latency":     latency.String(),
		"latency_us":  latency.Microseconds(),
		"slo_limit_s": 2,
		"broker":      "emqx/emqx:6.3.3",
		"nats":        "nats:2.15.2-alpine",
		"single_shot": true,
		"note":        "one message on localhost; not a percentile from a soak",
	}
	raw, _ := json.MarshalIndent(doc, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, "mqtt-nats-latency.json"), append(raw, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}
