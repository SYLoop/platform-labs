// Command ingest-bridge subscribes to the ingest shared group and publishes
// envelope v1 to NATS JetStream. Pub/Sub stays off unless PUBSUB_MODE is
// dry-run or fake. live exits: gate G-1 is not open in this build.
package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	ingestbridge "github.com/yansigit/platform-labs/fleet-reliability-lab/ingest-bridge"
	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/contract"
	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/labpass"
	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/mqttx"
	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/sink"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	mode := env("PUBSUB_MODE", "off")
	if mode == "live" {
		log.Fatal(sink.ErrGateG1)
	}
	schemas, err := contract.NewValidator(env("SCHEMA_DIR", "contracts/schemas"))
	if err != nil {
		log.Fatal(err)
	}
	natsSink, err := sink.ConnectNATS(ctx, env("NATS_URL", "nats://127.0.0.1:4222"))
	if err != nil {
		log.Fatal(err)
	}
	defer natsSink.Close()
	bridge := ingestbridge.New(env("INGEST_SOURCE", "ingest-bridge"), schemas, natsSink)
	if mode == "dry-run" || mode == "fake" {
		bridge.Extra = []sink.Sink{&sink.PubSub{Mode: mode, Path: env("PUBSUB_DRY_RUN_PATH", "")}}
	}

	addr := env("MQTT_URL", "127.0.0.1:1883")
	session, err := mqttx.Dial(ctx, mqttx.Options{
		Addr: addr, ClientID: "svc-ingest-0",
		Username:  env("MQTT_USERNAME", "ingest-bridge"),
		Password:  env("MQTT_PASSWORD", labpass.Dev()),
		KeepAlive: 15, SessionExpiry: 60,
		OnMessage: func(m mqttx.Message) {
			hctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			outcome, err := bridge.Handle(hctx, m.Topic, m.Payload, m.User)
			if err != nil {
				log.Printf("ingest %s: %v", outcome, err)
				return
			}
		},
	})
	if err != nil {
		log.Fatal(err)
	}
	defer session.Close()
	if err := session.Subscribe(ctx, map[string]byte{
		"$share/ingest/fleet/v1/+/+/telemetry":       0,
		"$share/ingest/fleet/v1/+/+/state":           1,
		"$share/ingest/fleet/v1/+/+/events":          1,
		"$share/ingest/fleet/v1/+/+/cmd-ack":         1,
		"$share/ingest/fleet/v1/+/+/config/reported": 1,
		"$share/ingest/fleet/v1/+/+/status":          1,
	}); err != nil {
		log.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.HandlerFor(bridge.Metrics.Reg, promhttp.HandlerOpts{}))
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	srv := &http.Server{Addr: env("METRICS_ADDR", "127.0.0.1:9097"), Handler: mux}
	go func() { _ = srv.ListenAndServe() }()
	log.Printf("ingest-bridge up mqtt=%s pubsub=%s", addr, mode)
	<-ctx.Done()
	shut, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = srv.Shutdown(shut)
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
