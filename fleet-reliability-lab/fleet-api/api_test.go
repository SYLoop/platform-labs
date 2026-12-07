package fleetapi

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/contract"
	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/fleetstore"
	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/sink"
)

func TestCommandRoundTrip(t *testing.T) {
	schemas, err := contract.NewValidator(filepath.Join("..", "contracts", "schemas"))
	if err != nil {
		t.Fatal(err)
	}
	store := fleetstore.New()
	store.Register("vdev-001", "lab", "virtual")
	mem := &sink.Memory{}
	api := New(store, schemas, mem)
	srv := httptest.NewServer(api.Handler())
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/healthz")
	if err != nil || resp.StatusCode != 200 {
		t.Fatal(resp.StatusCode, err)
	}
	resp.Body.Close()
	body := []byte(`{"schema_version":1,"command_id":"7f9c24e8-3b17-4c22-9d0a-5e6f18a2b041","type":"pause","params":{},"issued_at":"2026-12-06T18:00:00.123Z","ttl_ms":30000,"traceparent":"00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"}`)
	resp, err = http.Post(srv.URL+"/v1/devices/vdev-001/commands", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatal(resp.Status)
	}
	if len(mem.Snapshot()) != 1 || mem.Snapshot()[0].Subject != "fleet.v1.cmd.lab.vdev-001" {
		t.Fatalf("%+v", mem.Snapshot())
	}
	resp, err = http.Post(srv.URL+"/v1/devices/vdev-001/commands", "application/json", bytes.NewReader([]byte(`{}`)))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatal(resp.Status)
	}
}
