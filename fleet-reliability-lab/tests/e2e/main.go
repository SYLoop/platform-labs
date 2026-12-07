// Command e2e-sim checks one sim robot path on a lab that is already up:
// Gazebo pose text, the gateway, EMQX, ingest-bridge, NATS, an in-process
// state-writer, and fleet-api. Postgres is not on this path. The running
// ingest-bridge is uplink only, so this process republishes the NATS command
// onto MQTT as the ingest-bridge user. The gateway's completed ack is the
// contract status, not a Nav2 result.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/nats-io/nats.go"

	fleetapi "github.com/yansigit/platform-labs/fleet-reliability-lab/fleet-api"
	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/contract"
	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/fleetstore"
	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/labpass"
	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/mqttx"
	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/sink"
	"github.com/yansigit/platform-labs/fleet-reliability-lab/state-writer"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "e2e-sim: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	schemas, err := contract.NewValidator(env("SCHEMA_DIR", "contracts/schemas"))
	if err != nil {
		return err
	}
	if err := ensureUsers(ctx); err != nil {
		return err
	}
	nc, err := nats.Connect(env("NATS_URL", "nats://127.0.0.1:4222"), nats.Name("e2e-sim"))
	if err != nil {
		return err
	}
	defer nc.Close()

	tel := make(chan *nats.Msg, 16)
	for _, id := range []string{"sim-robot-01", "sim-robot-02"} {
		if _, err := nc.ChanSubscribe("fleet.v1.telemetry.lab."+id, tel); err != nil {
			return err
		}
	}
	acks := make(chan *nats.Msg, 8)
	if _, err := nc.ChanSubscribe("fleet.v1.cmdack.lab.sim-robot-01", acks); err != nil {
		return err
	}
	if err := nc.Flush(); err != nil {
		return err
	}

	store := fleetstore.New()
	store.Register("sim-robot-01", "lab", "sim")
	store.Register("sim-robot-02", "lab", "sim")
	writer := statewriter.New(store)
	seen := map[string]bool{}
	deadline := time.Now().Add(40 * time.Second)
	for len(seen) < 2 && time.Now().Before(deadline) {
		select {
		case msg := <-tel:
			var env contract.Envelope
			if err := json.Unmarshal(msg.Data, &env); err != nil {
				return err
			}
			if !writer.Apply(env, time.Now().UTC()) && !seen[env.DeviceID] {
				return fmt.Errorf("state-writer rejected %s", env.DeviceID)
			}
			seen[env.DeviceID] = true
		case <-ctx.Done():
			return fmt.Errorf("timed out waiting for telemetry, saw %v", seen)
		}
	}
	if len(seen) < 2 {
		return fmt.Errorf("timed out waiting for telemetry, saw %v", seen)
	}

	pub, err := sink.ConnectNATS(ctx, env("NATS_URL", "nats://127.0.0.1:4222"))
	if err != nil {
		return err
	}
	defer pub.Close()
	api := fleetapi.New(store, schemas, pub)
	srv := &http.Server{Addr: env("E2E_HTTP", "127.0.0.1:18081"), Handler: api.Handler()}
	go func() { _ = srv.ListenAndServe() }()
	defer srv.Close()

	sess, err := mqttx.Dial(ctx, mqttx.Options{
		Addr: env("MQTT_ADDR", "127.0.0.1:1883"), ClientID: "e2e-downlink",
		Username: "ingest-bridge", Password: labpass.Dev(), KeepAlive: 30,
	})
	if err != nil {
		return fmt.Errorf("downlink mqtt: %w", err)
	}
	defer sess.Close()
	cmds := make(chan *nats.Msg, 4)
	if _, err := nc.ChanSubscribe("fleet.v1.cmd.lab.sim-robot-01", cmds); err != nil {
		return err
	}
	go func() {
		for msg := range cmds {
			var env contract.Envelope
			if json.Unmarshal(msg.Data, &env) != nil || len(env.Payload) == 0 {
				continue
			}
			pctx, pcancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = sess.Publish(pctx, mqttx.Message{Topic: env.MQTTTopic, QoS: 1, Payload: env.Payload})
			pcancel()
		}
	}()

	base := "http://" + srv.Addr
	twinBody, code, err := getJSON(base + "/v1/devices/sim-robot-01/twin")
	if err != nil {
		return err
	}
	if code != 200 {
		return fmt.Errorf("twin status %d", code)
	}
	var twin struct {
		Class string          `json:"Class"`
		State json.RawMessage `json:"State"`
	}
	if err := json.Unmarshal(twinBody, &twin); err != nil {
		return err
	}
	var telem struct {
		RobotClass string `json:"robot_class"`
		Position   struct {
			X       float64 `json:"x"`
			Y       float64 `json:"y"`
			Heading float64 `json:"heading"`
		} `json:"position"`
		Battery struct {
			Pct     float64 `json:"pct"`
			Voltage float64 `json:"voltage"`
		} `json:"battery"`
	}
	if err := json.Unmarshal(twin.State, &telem); err != nil {
		return err
	}
	if telem.RobotClass != "sim" || telem.Battery.Pct != 90 || telem.Position.X == 0 && telem.Position.Y == 0 {
		return fmt.Errorf("twin payload %+v", telem)
	}

	commandID := newUUID()
	issued := time.Now().UTC().Format(time.RFC3339Nano)
	cmd := []byte(fmt.Sprintf(`{"schema_version":1,"command_id":"%s","type":"pause","params":{},"issued_at":"%s","ttl_ms":30000,"traceparent":"00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"}`, commandID, issued))
	t0 := time.Now()
	resp, err := http.Post(base+"/v1/devices/sim-robot-01/commands", "application/json", bytes.NewReader(cmd))
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		return fmt.Errorf("command status %d", resp.StatusCode)
	}
	var ackEnv contract.Envelope
	select {
	case msg := <-acks:
		if err := json.Unmarshal(msg.Data, &ackEnv); err != nil {
			return err
		}
	case <-time.After(15 * time.Second):
		return fmt.Errorf("cmd-ack not completed within 15s")
	}
	var ack struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(ackEnv.Payload, &ack); err != nil {
		return err
	}
	if ack.Status != "completed" {
		return fmt.Errorf("ack status %q", ack.Status)
	}
	elapsed := time.Since(t0)
	result := map[string]any{
		"ok":              true,
		"devices":         []string{"sim-robot-01", "sim-robot-02"},
		"twin_class":      twin.Class,
		"robot_class":     telem.RobotClass,
		"position":        telem.Position,
		"battery_pct":     telem.Battery.Pct,
		"battery_voltage": telem.Battery.Voltage,
		"command_id":      commandID,
		"ack_status":      ack.Status,
		"pause_to_ack":    elapsed.String(),
		"pause_to_ack_ms": elapsed.Milliseconds(),
		"postgres":        "not on this path",
		"state_writer":    "in-process Apply of the NATS envelope the running ingest-bridge published",
		"downlink":        "this process republished the NATS command payload to MQTT as ingest-bridge",
		"nav2":            "not running; the gateway ack is the command-ack-v1 contract status",
	}
	raw, _ := json.MarshalIndent(result, "", "  ")
	fmt.Println(string(raw))
	path := env("E2E_EVIDENCE", "evidence/e2e-sim.json")
	return os.WriteFile(path, append(raw, '\n'), 0o644)
}

func getJSON(url string) ([]byte, int, error) {
	var last error
	for i := 0; i < 20; i++ {
		resp, err := http.Get(url)
		if err != nil {
			last = err
			time.Sleep(100 * time.Millisecond)
			continue
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return body, resp.StatusCode, nil
	}
	return nil, 0, last
}

func ensureUsers(ctx context.Context) error {
	pass := labpass.Dev()
	login, _ := json.Marshal(map[string]string{"username": "admin", "password": pass})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://127.0.0.1:18083/api/v5/login", bytes.NewReader(login))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("emqx login: %w", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("emqx login status %d", resp.StatusCode)
	}
	var tok struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(body, &tok); err != nil {
		return err
	}
	for _, user := range []string{"sim-robot-01", "sim-robot-02"} {
		payload, _ := json.Marshal(map[string]string{"user_id": user, "password": pass})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://127.0.0.1:18083/api/v5/authentication/password_based:built_in_database/users", bytes.NewReader(payload))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tok.Token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode >= 300 && resp.StatusCode != http.StatusConflict {
			return fmt.Errorf("create %s status %d", user, resp.StatusCode)
		}
	}
	return nil
}

func newUUID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
