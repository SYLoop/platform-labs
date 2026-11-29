// decision-gate consumes payments.events and orders.events, scores each
// event with the deterministic rules engine and writes one verdict per
// event to decisions.verdicts (failures to decisions.dlq).
//
// Idempotency, two layers:
//  1. Exactly-once Kafka processing: a transactional consume->produce
//     session. Verdicts and the consumer-group offsets commit in one
//     transaction; an aborted batch is rewound and re-read, and
//     read_committed consumers never see its verdicts.
//  2. Event-level dedup in the shared Redis: SET NX on event_id (24h),
//     so an event the upstream re-sends gets no second verdict. Claims
//     made by an aborted batch are released before the retry.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/redis/go-redis/v9"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/yansigit/platform-labs/real-time-decisioning-platform/internal/gate"
	"github.com/yansigit/platform-labs/real-time-decisioning-platform/internal/metrics"
	"github.com/yansigit/platform-labs/real-time-decisioning-platform/internal/rules"
)

var (
	events = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "decision_gate_events_total",
		Help: "Committed outcomes by event type: approve, review, decline, error (DLQ), duplicate (suppressed).",
	}, []string{"type", "outcome"})
	reasons = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "decision_gate_reason_codes_total", Help: "Reason codes on committed verdicts.",
	}, []string{"type", "code"})
	latency = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "decision_gate_decision_latency_seconds",
		Help:    "Event created_at to verdict decided (end to end, includes queueing in Kafka).",
		Buckets: []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10, 30, 60},
	}, []string{"type"})
	batches = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "decision_gate_transactions_total", Help: "Consume->produce transactions by result.",
	}, []string{"result"})
	faultErr = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "decision_gate_fault_error_percent", Help: "Injected scorer error rate (drills only; 0 in normal operation).",
	})
	faultDelay = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "decision_gate_fault_delay_seconds", Help: "Injected scorer delay (drills only; 0 in normal operation).",
	})
)

type redisDedup struct {
	rdb *redis.Client
	ttl time.Duration
}

const dedupPrefix = "decisioning:dedup:"

func (d redisDedup) Claim(ctx context.Context, id string) (bool, error) {
	return d.rdb.SetNX(ctx, dedupPrefix+id, 1, d.ttl).Result()
}

func (d redisDedup) Release(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	keys := make([]string, len(ids))
	for i, id := range ids {
		keys[i] = dedupPrefix + id
	}
	return d.rdb.Del(ctx, keys...).Err()
}

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	metrics.Serve(metrics.Env("METRICS_ADDR", ":8080"))

	verdictsTopic := metrics.Env("VERDICTS_TOPIC", "decisions.verdicts")
	dlqTopic := metrics.Env("DLQ_TOPIC", "decisions.dlq")
	errPct, _ := strconv.Atoi(metrics.Env("FAULT_ERROR_PERCENT", "0"))
	delayMs, _ := strconv.Atoi(metrics.Env("FAULT_DELAY_MS", "0"))
	faultErr.Set(float64(errPct))
	faultDelay.Set(float64(delayMs) / 1000)

	rdb := redis.NewClient(&redis.Options{Addr: metrics.Env("REDIS_ADDR", "redis:6379"), DB: 0})
	sess, err := kgo.NewGroupTransactSession(
		kgo.SeedBrokers(strings.Split(metrics.Env("KAFKA_BROKERS", "localhost:9092"), ",")...),
		kgo.TransactionalID("decision-gate-"+metrics.Env("POD_NAME", "local")),
		kgo.ConsumerGroup(metrics.Env("CONSUMER_GROUP", "decision-gate")),
		kgo.ConsumeTopics(metrics.Env("PAYMENTS_TOPIC", "payments.events"), metrics.Env("ORDERS_TOPIC", "orders.events")),
		kgo.FetchIsolationLevel(kgo.ReadCommitted()),
		kgo.RequireStableFetchOffsets(),
		kgo.TransactionTimeout(60*time.Second),
	)
	if err != nil {
		slog.Error("kafka session", "err", err)
		os.Exit(1)
	}
	defer sess.Close()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	for ctx.Err() == nil {
		if rdb.Ping(ctx).Err() == nil && sess.Client().Ping(ctx) == nil {
			break
		}
		slog.Info("waiting for kafka and redis")
		time.Sleep(2 * time.Second)
	}
	metrics.Ready.Store(true)
	slog.Info("deciding", "rules_version", rules.Version, "fault_error_percent", errPct, "fault_delay_ms", delayMs)

	proc := &gate.Processor{
		Engine: rules.New(rules.Defaults()),
		Dedup:  redisDedup{rdb: rdb, ttl: 24 * time.Hour},
		Faults: gate.Faults{ErrorPercent: errPct, Delay: time.Duration(delayMs) * time.Millisecond},
		Now:    time.Now,
		Sleep:  time.Sleep,
	}
	dedup := proc.Dedup

	for {
		fetches := sess.PollRecords(ctx, 500)
		if fetches.IsClientClosed() || ctx.Err() != nil {
			return
		}
		fetches.EachError(func(t string, p int32, err error) {
			slog.Warn("fetch", "topic", t, "partition", p, "err", err)
		})
		if fetches.NumRecords() == 0 {
			continue
		}
		if err := sess.Begin(); err != nil {
			slog.Error("begin transaction", "err", err)
			os.Exit(1)
		}
		promise := kgo.AbortingFirstErrPromise(sess.Client())
		var (
			outs     []gate.Output
			claimed  []string
			batchErr error
			types    []string
		)
		fetches.EachRecord(func(r *kgo.Record) {
			if batchErr != nil {
				return
			}
			out, err := proc.Process(ctx, r.Value)
			if err != nil {
				batchErr = err
				return
			}
			switch out.Kind {
			case gate.KindVerdict:
				sess.Produce(ctx, &kgo.Record{Topic: verdictsTopic, Key: []byte(out.Key), Value: out.Value}, promise.Promise())
				claimed = append(claimed, out.Key)
				types = append(types, out.Verdict.Type)
			case gate.KindFailure:
				sess.Produce(ctx, &kgo.Record{Topic: dlqTopic, Key: []byte(out.Key), Value: out.Value}, promise.Promise())
				if out.Key != "unknown" {
					claimed = append(claimed, out.Key)
				}
				types = append(types, typeOf(r.Topic))
			default:
				types = append(types, typeOf(r.Topic))
			}
			outs = append(outs, out)
		})
		committed, err := sess.End(ctx, kgo.TransactionEndTry(batchErr == nil && promise.Err() == nil))
		if err != nil || !committed {
			batches.WithLabelValues("aborted").Inc()
			slog.Warn("transaction aborted; batch will be re-read", "err", err, "batch_err", batchErr, "records", len(outs))
			if rerr := dedup.Release(context.Background(), claimed); rerr != nil {
				slog.Error("release dedup claims", "err", rerr)
			}
			if batchErr != nil {
				time.Sleep(time.Second)
			}
			continue
		}
		batches.WithLabelValues("committed").Inc()
		for i, out := range outs {
			switch out.Kind {
			case gate.KindVerdict:
				v := out.Verdict
				events.WithLabelValues(v.Type, strings.ToLower(v.Decision)).Inc()
				latency.WithLabelValues(v.Type).Observe(v.LatencyMs / 1000)
				for _, c := range v.ReasonCodes {
					reasons.WithLabelValues(v.Type, c).Inc()
				}
			case gate.KindFailure:
				events.WithLabelValues(types[i], "error").Inc()
			case gate.KindDuplicate:
				events.WithLabelValues(types[i], "duplicate").Inc()
			}
		}
	}
}

func typeOf(topic string) string {
	if strings.HasPrefix(topic, "orders") {
		return "equity_order"
	}
	return "card_payment"
}
