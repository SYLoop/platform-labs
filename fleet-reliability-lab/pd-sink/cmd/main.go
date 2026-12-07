// Command pd-sink serves a local Events API v2. It is not PagerDuty.
// Gate G-2 replaces the Alertmanager URL with https://events.pagerduty.com/v2/enqueue
// and mounts a routing key file that is never committed.
package main

import (
	"log"
	"net/http"
	"os"

	"github.com/yansigit/platform-labs/fleet-reliability-lab/pd-sink"
)

func main() {
	addr := os.Getenv("PD_SINK_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8082"
	}
	log.Printf("pd-sink listening on %s (not PagerDuty; gate G-2 is closed)", addr)
	if err := http.ListenAndServe(addr, (&pdsink.Server{}).Handler()); err != nil {
		log.Fatal(err)
	}
}
