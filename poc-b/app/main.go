// POC-B sample service: a tiny HTTP API used to demonstrate progressive
// delivery (Argo Rollouts canary + Prometheus analysis) and server-side
// feature flags (OpenFeature with the flagd provider).
//
// Endpoints:
//
//	GET /healthz   liveness/readiness (process is up)
//	GET /behavior  the "business" endpoint; its response depends on the
//	               build version and on the "new-behavior" feature flag
//	GET /metrics   Prometheus metrics (http_requests_total by code)
package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"

	flagd "github.com/open-feature/go-sdk-contrib/providers/flagd/pkg"
	"github.com/open-feature/go-sdk/openfeature"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// release is the human-readable application release; bump it with any
// behavior change. version is the build identifier (the commit SHA in
// CI), set with -ldflags "-X main.version=...".
const release = "1.3.0"

var version = "dev"

var requests = promauto.NewCounterVec(prometheus.CounterOpts{
	Name: "http_requests_total",
	Help: "HTTP requests served, by handler and status code.",
}, []string{"handler", "code"})

type statusRecorder struct {
	http.ResponseWriter
	code int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.code = code
	r.ResponseWriter.WriteHeader(code)
}

func instrument(name string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w, code: http.StatusOK}
		h(rec, r)
		requests.WithLabelValues(name, strconv.Itoa(rec.code)).Inc()
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func main() {
	host := getenv("FLAGD_HOST", "flagd")
	port, _ := strconv.Atoi(getenv("FLAGD_PORT", "8013"))

	// OpenFeature with the flagd provider (RPC resolver). Flag values
	// are evaluated server-side by flagd; changes stream to the provider,
	// so a flag flip needs no redeploy of this service. Until the
	// provider is ready, evaluations return the code defaults.
	go connectFlagd(host, uint16(port))
	client := openfeature.NewClient("poc-b")

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "release": release, "version": version})
	})
	mux.HandleFunc("GET /behavior", instrument("behavior", func(w http.ResponseWriter, r *http.Request) {
		// DELIBERATELY BROKEN RELEASE (rollback demo): every request fails.
		if release == "1.3.0" {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "deliberate fault in 1.3.0", "release": release})
			return
		}
		newBehavior, _ := client.BooleanValue(r.Context(), "new-behavior", false, openfeature.EvaluationContext{})
		msg := "classic behavior (v1.2)"
		if newBehavior {
			msg = "NEW behavior (flag new-behavior=on)"
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"release":      release,
			"version":      version,
			"new-behavior": newBehavior,
			"message":      msg,
		})
	}))
	mux.Handle("GET /metrics", promhttp.Handler())

	addr := ":" + getenv("PORT", "8080")
	log.Printf("poc-b %s (%s) listening on %s (flagd %s:%d)", release, version, addr, host, port)
	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(srv.ListenAndServe())
}

// connectFlagd registers the flagd provider, retrying until flagd is
// reachable (e.g. when this pod starts before flagd does).
func connectFlagd(host string, port uint16) {
	for attempt := 1; ; attempt++ {
		provider, err := flagd.NewProvider(
			flagd.WithRPCResolver(),
			flagd.WithHost(host),
			flagd.WithPort(port),
			flagd.WithDeadline(5000),
			// No client-side cache: a flag change rolls the flagd pod
			// (hashed ConfigMap), and a cached value survived that
			// reconnect. One local gRPC call per evaluation is cheap.
			flagd.WithoutCache(),
		)
		if err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			err = openfeature.SetProviderWithContextAndWait(ctx, provider)
			cancel()
			if err == nil {
				log.Printf("flagd provider ready (%s:%d)", host, port)
				return
			}
			provider.Shutdown()
		}
		log.Printf("flagd provider not ready (attempt %d: %v); using flag defaults", attempt, err)
		time.Sleep(5 * time.Second)
	}
}

func getenv(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
