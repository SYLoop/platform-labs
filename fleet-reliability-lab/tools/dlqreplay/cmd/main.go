// Command dlq-replay reads JSON lines and republishes them through the
// configured sink. PUBSUB_MODE=live exits with the G-1 error.
package main

import (
	"context"
	"log"
	"os"

	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/sink"
	"github.com/yansigit/platform-labs/fleet-reliability-lab/tools/dlqreplay"
)

func main() {
	var pub sink.Sink = &sink.Memory{}
	if os.Getenv("NATS_URL") != "" {
		n, err := sink.ConnectNATS(context.Background(), os.Getenv("NATS_URL"))
		if err != nil {
			log.Fatal(err)
		}
		defer n.Close()
		pub = n
	}
	n, err := dlqreplay.Replay(context.Background(), os.Stdin, pub)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("replayed %d", n)
}
