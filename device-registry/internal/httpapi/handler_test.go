package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SYProds/platform-labs/device-registry/internal/config"
	"github.com/SYProds/platform-labs/device-registry/internal/device"
	"github.com/SYProds/platform-labs/device-registry/internal/telemetry"
	"go.opentelemetry.io/otel/trace/noop"
)

// fakeReg is a canned Registry: no store, cache or bus.
type fakeReg struct{ getErr error }

func (f fakeReg) Register(_ context.Context, fleet string, in device.NewDevice) (device.Device, error) {
	return device.Device{ID: in.ID, FleetID: fleet, Name: in.Name, Kind: in.Kind}, nil
}
func (f fakeReg) Get(_ context.Context, fleet, id string) (device.Device, error) {
	if f.getErr != nil {
		return device.Device{}, f.getErr
	}
	return device.Device{ID: id, FleetID: fleet}, nil
}
func (f fakeReg) List(context.Context, string, device.Status) ([]device.Device, error) {
	return nil, nil
}
func (f fakeReg) UpdateState(context.Context, string, string, device.State) (device.Device, error) {
	return device.Device{}, nil
}
func (f fakeReg) Decommission(context.Context, string, string) (device.Device, error) {
	return device.Device{}, nil
}

func newTestRouter(reg Registry) http.Handler {
	cfg := config.Config{APIKeys: map[string]string{"key-a": "fleet-a"}}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	return New(reg, cfg, telemetry.NewMetrics(), noop.NewTracerProvider().Tracer("test"), log)
}

func do(h http.Handler, method, path, key, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if key != "" {
		req.Header.Set("X-API-Key", key)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestAuth(t *testing.T) {
	h := newTestRouter(fakeReg{})
	const path = "/v1/fleets/fleet-a/devices/dev-1"

	if rec := do(h, http.MethodGet, path, "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("no key: status %d, want 401", rec.Code)
	}
	if rec := do(h, http.MethodGet, path, "nope", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unknown key: status %d, want 401", rec.Code)
	}
	if rec := do(h, http.MethodGet, "/v1/fleets/fleet-b/devices/dev-1", "key-a", ""); rec.Code != http.StatusForbidden {
		t.Fatalf("key for another fleet: status %d, want 403", rec.Code)
	}
	if rec := do(h, http.MethodGet, path, "key-a", ""); rec.Code != http.StatusOK {
		t.Fatalf("valid key: status %d, want 200", rec.Code)
	}
}

func TestRegisterAndErrorMapping(t *testing.T) {
	h := newTestRouter(fakeReg{getErr: device.ErrNotFound})

	rec := do(h, http.MethodPost, "/v1/fleets/fleet-a/devices", "key-a", `{"id":"dev-1","name":"amr","kind":"amr"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("register: status %d, want 201", rec.Code)
	}
	var d device.Device
	if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil || d.ID != "dev-1" {
		t.Fatalf("register body = %s", rec.Body.String())
	}

	if rec := do(h, http.MethodPost, "/v1/fleets/fleet-a/devices", "key-a", `{"id":"dev-1","bogus":1}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field: status %d, want 400", rec.Code)
	}
	if rec := do(h, http.MethodGet, "/v1/fleets/fleet-a/devices/dev-1", "key-a", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("not found: status %d, want 404", rec.Code)
	}
}

func TestHealthzIsOpen(t *testing.T) {
	if rec := do(newTestRouter(fakeReg{}), http.MethodGet, "/healthz", "", ""); rec.Code != http.StatusOK {
		t.Fatalf("healthz: status %d, want 200", rec.Code)
	}
}
