// Package metrics serves /metrics, /healthz and /readyz.
package metrics

import (
	"log/slog"
	"net/http"
	"sync/atomic"

	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Ready flips /readyz to 200 once the service is connected.
var Ready atomic.Bool

// Serve starts the HTTP server on addr in the background.
func Serve(addr string) {
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.Handler())
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, _ *http.Request) {
		if !Ready.Load() {
			http.Error(w, "not ready", http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte("ready"))
	})
	go func() {
		if err := http.ListenAndServe(addr, mux); err != nil {
			slog.Error("metrics server", "err", err)
		}
	}()
}

// Env returns the variable or a default.
func Env(key, def string) string {
	if v, ok := lookup(key); ok && v != "" {
		return v
	}
	return def
}
