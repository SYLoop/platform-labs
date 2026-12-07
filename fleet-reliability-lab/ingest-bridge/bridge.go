// Package ingestbridge turns MQTT fleet/v1 publishes into envelope v1 and
// requires the primary sink (NATS JetStream) to accept them.
package ingestbridge

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/contract"
	"github.com/yansigit/platform-labs/fleet-reliability-lab/internal/sink"
)

const (
	OutcomeAccepted  = "accepted"
	OutcomeDuplicate = "duplicate"
	OutcomeInvalid   = "invalid"
	OutcomeError     = "error"
)

// Metrics are ingest counters and the freshness histogram. No device_id label.
type Metrics struct {
	Reg       *prometheus.Registry
	Messages  *prometheus.CounterVec
	Freshness prometheus.Histogram
	ClockSkew prometheus.Counter
	SeqGaps   prometheus.Counter
}

// NewMetrics registers ingest series. The le="2" bucket is the latency SLO boundary.
func NewMetrics() *Metrics {
	reg := prometheus.NewRegistry()
	m := &Metrics{
		Reg: reg,
		Messages: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "fleetlab_ingest_messages_total",
			Help: "Ingest outcomes. accepted and duplicate are good for the SLO.",
		}, []string{"outcome"}),
		Freshness: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    "fleetlab_ingest_freshness_seconds",
			Help:    "received_at minus device ts, floored at zero. The 2 second bucket is the latency SLO.",
			Buckets: []float64{0.05, 0.1, 0.25, 0.5, 1, 2, 5, 10},
		}),
		ClockSkew: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "fleetlab_ingest_clock_skew_total",
			Help: "Messages whose device timestamp differs from received_at by more than 2s. They are not dropped.",
		}),
		SeqGaps: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "fleetlab_ingest_seq_gaps_total",
			Help: "Telemetry sequence gaps. Messages are not dropped.",
		}),
	}
	reg.MustRegister(m.Messages, m.Freshness, m.ClockSkew, m.SeqGaps)
	return m
}

// Bridge is the MQTT to NATS (and optional Pub/Sub) path.
type Bridge struct {
	Source  string
	Schemas *contract.Validator
	Primary sink.Sink
	Extra   []sink.Sink
	Now     func() time.Time
	Metrics *Metrics

	mu      sync.Mutex
	seen    map[string]time.Time
	lastSeq map[string]uint64
	ttl     time.Duration
}

// New builds a bridge. Primary is required.
func New(source string, schemas *contract.Validator, primary sink.Sink) *Bridge {
	return &Bridge{
		Source: source, Schemas: schemas, Primary: primary,
		Now: time.Now, Metrics: NewMetrics(),
		seen: map[string]time.Time{}, lastSeq: map[string]uint64{},
		ttl: 10 * time.Minute,
	}
}

// Handle validates one MQTT publish and sinks the envelope.
// A non-nil error means the caller must not MQTT-PUBACK.
// Invalid payloads are sent to the DLQ and return a nil error so poison is not retried.
func (b *Bridge) Handle(ctx context.Context, topic string, payload []byte, user map[string]string) (string, error) {
	now := b.Now()
	parsed, err := contract.ParseTopic(topic)
	if err != nil {
		return b.invalid(ctx, topic, payload, "topic", now)
	}
	if err := b.Schemas.ValidateChannel(parsed.Channel, payload); err != nil {
		return b.invalid(ctx, topic, payload, "schema", now)
	}
	env, err := contract.BuildEnvelope(b.Source, parsed, payload, now, user["seq"], user["traceparent"])
	if err != nil {
		return b.invalid(ctx, topic, payload, "envelope", now)
	}
	if ts, ok := contract.PayloadTime(payload); ok {
		delta := now.Sub(ts)
		if delta < 0 {
			delta = -delta
		}
		if delta > contract.ClockSkewLimit {
			b.Metrics.ClockSkew.Inc()
		}
		age := now.Sub(ts).Seconds()
		if age < 0 {
			age = 0
		}
		b.Metrics.Freshness.Observe(age)
	}
	if parsed.Channel == "telemetry" {
		b.noteSeq(parsed.DeviceID, env.Seq)
	}
	key := contract.DedupeKey(parsed, env.Seq, payload)
	if b.duplicate(key, now) {
		b.Metrics.Messages.WithLabelValues(OutcomeDuplicate).Inc()
		return OutcomeDuplicate, nil
	}
	body, err := json.Marshal(env)
	if err != nil {
		b.Metrics.Messages.WithLabelValues(OutcomeError).Inc()
		return OutcomeError, err
	}
	if len(body) > contract.MaxEnvelopeSize {
		return b.invalid(ctx, topic, payload, "envelope-size", now)
	}
	msgID := contract.DedupeKey(parsed, env.Seq, payload)
	msg := sink.Message{Subject: parsed.NATSSubject(), Body: body, MsgID: msgID}
	if err := b.Primary.Publish(ctx, msg); err != nil {
		b.forget(key)
		b.Metrics.Messages.WithLabelValues(OutcomeError).Inc()
		return OutcomeError, err
	}
	for _, extra := range b.Extra {
		if err := extra.Publish(ctx, msg); err != nil {
			b.Metrics.Messages.WithLabelValues(OutcomeError).Inc()
			return OutcomeError, err
		}
	}
	b.Metrics.Messages.WithLabelValues(OutcomeAccepted).Inc()
	return OutcomeAccepted, nil
}

func (b *Bridge) noteSeq(device string, seq uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	prev, ok := b.lastSeq[device]
	if ok && seq > prev+1 {
		b.Metrics.SeqGaps.Inc()
	}
	if !ok || seq > prev {
		b.lastSeq[device] = seq
	}
}

func (b *Bridge) duplicate(key string, now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for k, t := range b.seen {
		if now.Sub(t) > b.ttl {
			delete(b.seen, k)
		}
	}
	if _, ok := b.seen[key]; ok {
		return true
	}
	b.seen[key] = now
	return false
}

func (b *Bridge) forget(key string) {
	b.mu.Lock()
	delete(b.seen, key)
	b.mu.Unlock()
}

func (b *Bridge) invalid(ctx context.Context, topic string, payload []byte, reason string, now time.Time) (string, error) {
	doc, err := json.Marshal(map[string]any{
		"reason": reason, "mqtt_topic": topic, "payload": string(payload),
		"at": now.UTC().Format(time.RFC3339Nano),
	})
	if err != nil {
		b.Metrics.Messages.WithLabelValues(OutcomeError).Inc()
		return OutcomeError, err
	}
	if b.Primary != nil {
		if err := b.Primary.Publish(ctx, sink.Message{Subject: "fleet.v1.dlq.bridge", Body: doc}); err != nil {
			b.Metrics.Messages.WithLabelValues(OutcomeError).Inc()
			return OutcomeError, err
		}
	}
	b.Metrics.Messages.WithLabelValues(OutcomeInvalid).Inc()
	return OutcomeInvalid, nil
}
