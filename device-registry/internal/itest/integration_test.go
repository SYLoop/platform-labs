//go:build integration

// Integration tests run against real PostgreSQL, Redis and NATS. CI provides
// them as service containers; locally point the TEST_* variables at them.
package itest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/SYProds/platform-labs/device-registry/internal/cache/rediscache"
	"github.com/SYProds/platform-labs/device-registry/internal/config"
	"github.com/SYProds/platform-labs/device-registry/internal/device"
	"github.com/SYProds/platform-labs/device-registry/internal/events/natsbus"
	"github.com/SYProds/platform-labs/device-registry/internal/httpapi"
	"github.com/SYProds/platform-labs/device-registry/internal/registry"
	"github.com/SYProds/platform-labs/device-registry/internal/store/postgres"
	"github.com/SYProds/platform-labs/device-registry/internal/telemetry"
	"github.com/nats-io/nats.go"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

const apiKey = "it-key"

func requireEnv(t *testing.T, name string) string {
	t.Helper()
	v := os.Getenv(name)
	if v == "" {
		t.Fatalf("%s must be set for integration tests", name)
	}
	return v
}

// TestRegisterCachedReadAndEvents runs the whole stack with real dependencies:
// register -> read (cache fill) -> read (cache hit) -> state change -> read
// returns the new state -> NATS events observed for each write.
func TestRegisterCachedReadAndEvents(t *testing.T) {
	ctx := context.Background()
	cfg := config.Config{
		DatabaseURL: requireEnv(t, "TEST_DATABASE_URL"),
		RedisURL:    requireEnv(t, "TEST_REDIS_URL"),
		NATSURL:     requireEnv(t, "TEST_NATS_URL"),
		CacheTTL:    time.Minute,
	}
	fleet := fmt.Sprintf("it-%d", time.Now().UnixNano()%1_000_000_000)
	cfg.APIKeys = map[string]string{apiKey: fleet}

	store, closeStore, err := postgres.Open(cfg)
	must(t, err)
	t.Cleanup(closeStore)
	must(t, store.Migrate(ctx))

	cache, closeCache, err := rediscache.Open(cfg)
	must(t, err)
	t.Cleanup(closeCache)

	bus, closeBus, err := natsbus.Open(cfg)
	must(t, err)
	t.Cleanup(closeBus)

	metrics := telemetry.NewMetrics()
	tracer, closeTracer, err := telemetry.NewTracer(cfg)
	must(t, err)
	t.Cleanup(closeTracer)
	log := telemetry.NewLogger()

	svc := registry.NewService(store, cache, bus, metrics, tracer, log)
	srv := httptest.NewServer(httpapi.New(svc, cfg, metrics, tracer, log))
	t.Cleanup(srv.Close)

	nc, err := nats.Connect(cfg.NATSURL)
	must(t, err)
	t.Cleanup(nc.Close)
	sub, err := nc.SubscribeSync(fmt.Sprintf("fleet.v1.%s.dev-1.events", fleet))
	must(t, err)
	must(t, nc.Flush())

	base := srv.URL + "/v1/fleets/" + fleet + "/devices"

	code, _ := call(t, http.MethodPost, base, `{"id":"dev-1","name":"amr-1","kind":"amr"}`)
	expect(t, "register", code, http.StatusCreated)
	expectEvent(t, sub, "registered", 0)

	code, _ = call(t, http.MethodGet, base+"/dev-1", "")
	expect(t, "first read", code, http.StatusOK)
	code, _ = call(t, http.MethodGet, base+"/dev-1", "")
	expect(t, "cached read", code, http.StatusOK)
	if hits := testutil.ToFloat64(metrics.CacheHits); hits != 1 {
		t.Fatalf("cache hits = %v, want 1", hits)
	}

	code, _ = call(t, http.MethodPut, base+"/dev-1/state",
		`{"status":"active","battery":42,"position":{"x":1.5,"y":-2},"error":""}`)
	expect(t, "state update", code, http.StatusOK)

	_, body := call(t, http.MethodGet, base+"/dev-1", "")
	var got device.Device
	must(t, json.Unmarshal(body, &got))
	if got.State.Battery != 42 || got.State.Position.X != 1.5 {
		t.Fatalf("read after write returned %+v, want the new state (cache not invalidated)", got.State)
	}
	expectEvent(t, sub, "state-changed", 42)

	code, _ = call(t, http.MethodDelete, base+"/dev-1", "")
	expect(t, "decommission", code, http.StatusOK)
	expectEvent(t, sub, "decommissioned", 42)
}

type envelope struct {
	SchemaVersion int           `json:"schema_version"`
	EventType     string        `json:"event_type"`
	FleetID       string        `json:"fleet_id"`
	DeviceID      string        `json:"device_id"`
	Data          device.Device `json:"data"`
}

func expectEvent(t *testing.T, sub *nats.Subscription, eventType string, battery int) {
	t.Helper()
	msg, err := sub.NextMsg(5 * time.Second)
	if err != nil {
		t.Fatalf("waiting for %s event: %v", eventType, err)
	}
	var e envelope
	must(t, json.Unmarshal(msg.Data, &e))
	if e.SchemaVersion != 1 || e.EventType != eventType || e.DeviceID != "dev-1" {
		t.Fatalf("event = %+v, want %s for dev-1", e, eventType)
	}
	if battery != 0 && e.Data.State.Battery != battery {
		t.Fatalf("%s event battery = %d, want %d", eventType, e.Data.State.Battery, battery)
	}
}

func call(t *testing.T, method, url, body string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, url, bytes.NewBufferString(body))
	must(t, err)
	req.Header.Set("X-API-Key", apiKey)
	resp, err := http.DefaultClient.Do(req)
	must(t, err)
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	must(t, err)
	return resp.StatusCode, b
}

func expect(t *testing.T, what string, got, want int) {
	t.Helper()
	if got != want {
		t.Fatalf("%s: status %d, want %d", what, got, want)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
