package pdsink

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestEnqueueIsNotPagerDuty(t *testing.T) {
	s := &Server{}
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	body := []byte(`{"routing_key":"fleetlab-sink-key","event_action":"trigger","dedup_key":"device-freshness","payload":{"summary":"error budget burn","source":"fleetlab","severity":"critical"}}`)
	resp, err := http.Post(srv.URL+"/v2/enqueue", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatal(resp.Status)
	}
	if resp.Header.Get("X-Fleetlab-Evidence") != "not-pagerduty" {
		t.Fatal(resp.Header.Get("X-Fleetlab-Evidence"))
	}
	if len(s.Incidents) != 1 || s.Incidents[0].Evidence != "not-pagerduty" || s.Incidents[0].EventAction != "trigger" {
		t.Fatalf("%+v", s.Incidents)
	}
}
