package openslo2pyrra

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConvertDesignSLOs(t *testing.T) {
	dir := filepath.Join("..", "..", "observability", "slo", "openslo")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]SLO{}
	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		got, err := Convert(raw)
		if err != nil {
			t.Fatalf("%s: %v", e.Name(), err)
		}
		for _, s := range got {
			seen[s.Metadata.Name] = s
		}
	}
	api := seen["fleet-api-availability"]
	if api.Spec.Target != "99.9" || api.Spec.Window != "28d" {
		t.Fatalf("%+v", api.Spec)
	}
	if api.Spec.Indicator.Ratio == nil || api.Spec.Indicator.Ratio.Errors.Metric != `http_server_request_duration_seconds_count{job="fleet-api",status_code=~"5.."}` {
		t.Fatalf("errors selector %+v", api.Spec.Indicator.Ratio)
	}
	ok := seen["telemetry-ingest-success"]
	if ok.Spec.Target != "99.5" || !strings.Contains(ok.Spec.Indicator.Ratio.Errors.Metric, `outcome=~"invalid|error"`) {
		t.Fatalf("%+v", ok.Spec)
	}
	lat := seen["telemetry-ingest-latency"]
	if lat.Spec.Indicator.Latency == nil {
		t.Fatal("latency indicator missing")
	}
	if lat.Spec.Indicator.Latency.Total.Metric != `fleetlab_ingest_freshness_seconds_count{job="ingest-bridge"}` {
		t.Fatal(lat.Spec.Indicator.Latency.Total.Metric)
	}
	fresh := seen["device-freshness"]
	if fresh.Spec.Window != "7d" || fresh.Spec.Target != "99" {
		t.Fatalf("%+v", fresh.Spec)
	}
}

func TestRefusesShortWindow(t *testing.T) {
	raw := []byte(`
apiVersion: openslo/v1
kind: SLO
metadata: {name: too-short}
spec:
  budgetingMethod: Occurrences
  timeWindow: [{duration: 1d, isRolling: true}]
  indicator:
    spec:
      ratioMetric:
        bad: {metricSource: {type: Prometheus, spec: {query: 'sum(rate(up[5m]))'}}}
        total: {metricSource: {type: Prometheus, spec: {query: 'sum(rate(up[5m]))'}}}
  objectives: [{target: 0.99}]
`)
	if _, err := Convert(raw); err == nil {
		t.Fatal("1d window must be refused")
	}
}
