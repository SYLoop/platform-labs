// feed-producer publishes the synthetic payments/orders feed to Kafka
// at a fixed rate, keyed by card / account so per-subject ordering (and
// the gate's velocity window) holds within a partition. A small share
// of events is re-sent verbatim to exercise the gate's deduplication.
package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"math/rand/v2"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/yansigit/platform-labs/real-time-decisioning-platform/internal/event"
	"github.com/yansigit/platform-labs/real-time-decisioning-platform/internal/feed"
	"github.com/yansigit/platform-labs/real-time-decisioning-platform/internal/metrics"
)

var (
	produced = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "feed_producer_events_total", Help: "Events acknowledged by Kafka, by type.",
	}, []string{"type"})
	duplicates = promauto.NewCounter(prometheus.CounterOpts{
		Name: "feed_producer_duplicates_total", Help: "Events deliberately re-sent with the same event_id.",
	})
	failures = promauto.NewCounter(prometheus.CounterOpts{
		Name: "feed_producer_errors_total", Help: "Produce attempts Kafka did not acknowledge.",
	})
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	metrics.Serve(metrics.Env("METRICS_ADDR", ":8080"))

	rate, _ := strconv.ParseFloat(metrics.Env("EVENTS_PER_SECOND", "20"), 64)
	dupPct, _ := strconv.ParseFloat(metrics.Env("DUPLICATE_PERCENT", "1"), 64)
	seed, _ := strconv.ParseUint(metrics.Env("SEED", "20261129"), 10, 64)
	paymentsTopic := metrics.Env("PAYMENTS_TOPIC", "payments.events")
	ordersTopic := metrics.Env("ORDERS_TOPIC", "orders.events")

	cl, err := kgo.NewClient(
		kgo.SeedBrokers(strings.Split(metrics.Env("KAFKA_BROKERS", "localhost:9092"), ",")...),
		kgo.ProducerLinger(20*time.Millisecond),
		kgo.RequiredAcks(kgo.AllISRAcks()), // idempotent producer (franz-go default)
	)
	if err != nil {
		slog.Error("kafka client", "err", err)
		os.Exit(1)
	}
	defer cl.Close()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	for ctx.Err() == nil {
		if err := cl.Ping(ctx); err == nil {
			break
		}
		slog.Info("waiting for kafka")
		time.Sleep(2 * time.Second)
	}
	metrics.Ready.Store(true)
	slog.Info("producing", "rate", rate, "seed", seed)

	gen := feed.New(seed)
	dupRng := rand.New(rand.NewPCG(seed, 1))
	tick := time.NewTicker(time.Duration(float64(time.Second) / rate))
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			cl.Flush(context.Background())
			return
		case now := <-tick.C:
			env := gen.Next(now.UTC())
			rec := record(env, paymentsTopic, ordersTopic)
			send(ctx, cl, rec, env.Type)
			if dupRng.Float64()*100 < dupPct {
				dup := *rec
				dup.Partition, dup.Offset = 0, 0
				duplicates.Inc()
				send(ctx, cl, &dup, env.Type)
			}
		}
	}
}

func record(env event.Envelope, paymentsTopic, ordersTopic string) *kgo.Record {
	b, _ := json.Marshal(env)
	if env.Type == event.TypeEquityOrder {
		return &kgo.Record{Topic: ordersTopic, Key: []byte(env.Order.AccountID), Value: b}
	}
	return &kgo.Record{Topic: paymentsTopic, Key: []byte(env.Payment.CardID), Value: b}
}

func send(ctx context.Context, cl *kgo.Client, r *kgo.Record, typ string) {
	cl.Produce(ctx, r, func(_ *kgo.Record, err error) {
		if err != nil {
			failures.Inc()
			slog.Warn("produce failed", "err", err)
			return
		}
		produced.WithLabelValues(typ).Inc()
	})
}
