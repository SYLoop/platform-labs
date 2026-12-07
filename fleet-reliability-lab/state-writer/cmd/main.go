package main

import (
	"log"
	"net/http"
	"os"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/fleetstore"
	"github.com/yansigit/platform-labs/fleet-reliability-lab/state-writer"
)

func main() {
	w := statewriter.New(fleetstore.New())
	addr := os.Getenv("STATE_WRITER_ADDR")
	if addr == "" {
		addr = "127.0.0.1:9096"
	}
	go func() {
		t := time.NewTicker(15 * time.Second)
		defer t.Stop()
		for now := range t.C {
			w.Sample(now)
		}
	}()
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.HandlerFor(w.Reg, promhttp.HandlerOpts{}))
	mux.HandleFunc("/healthz", func(rw http.ResponseWriter, _ *http.Request) { rw.WriteHeader(http.StatusOK) })
	log.Printf("state-writer %s", addr)
	if err := http.ListenAndServe(addr, mux); err != nil {
		log.Fatal(err)
	}
}
