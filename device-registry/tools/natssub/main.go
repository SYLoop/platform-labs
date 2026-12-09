// Command natssub prints the first N messages on a NATS subject, one JSON line
// each. The e2e script uses it to observe device events. It prints "subscribed"
// once the subscription is active.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/nats-io/nats.go"
)

func main() {
	url := flag.String("url", "nats://127.0.0.1:4222", "NATS server URL")
	subject := flag.String("subject", "", "subject to subscribe to")
	n := flag.Int("n", 1, "messages to print before exiting")
	timeout := flag.Duration("timeout", 30*time.Second, "give up after this long")
	flag.Parse()
	if *subject == "" {
		log.Fatal("-subject is required")
	}

	nc, err := nats.Connect(*url)
	if err != nil {
		log.Fatal(err)
	}
	defer nc.Close()
	sub, err := nc.SubscribeSync(*subject)
	if err != nil {
		log.Fatal(err)
	}
	if err := nc.Flush(); err != nil {
		log.Fatal(err)
	}
	fmt.Println("subscribed")

	deadline := time.Now().Add(*timeout)
	for i := 0; i < *n; i++ {
		msg, err := sub.NextMsg(time.Until(deadline))
		if err != nil {
			log.Fatalf("waiting for message %d: %v", i+1, err)
		}
		fmt.Fprintf(os.Stdout, "%s\n", msg.Data)
	}
}
