package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"path/filepath"

	"github.com/yansigit/platform-labs/fleet-reliability-lab/fleet-api"
	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/contract"
	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/fleetstore"
	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/sink"
)

func main() {
	dir := os.Getenv("SCHEMA_DIR")
	if dir == "" {
		dir = filepath.Join("contracts", "schemas")
	}
	schemas, err := contract.NewValidator(dir)
	if err != nil {
		log.Fatal(err)
	}
	var pub sink.Sink
	if url := os.Getenv("NATS_URL"); url != "" {
		n, err := sink.ConnectNATS(context.Background(), url)
		if err != nil {
			log.Fatal(err)
		}
		defer n.Close()
		pub = n
	}
	api := fleetapi.New(fleetstore.New(), schemas, pub)
	addr := os.Getenv("FLEET_API_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	log.Printf("fleet-api %s", addr)
	if err := http.ListenAndServe(addr, api.Handler()); err != nil {
		log.Fatal(err)
	}
}
