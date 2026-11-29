// Package gate turns one input record into its output: a verdict, a
// dead-letter failure, or nothing (a suppressed duplicate). It holds no
// Kafka code, so idempotency and fault behaviour are unit-testable; the
// decision-gate command wraps it in a transactional consume->produce
// loop.
package gate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"time"

	"github.com/yansigit/platform-labs/real-time-decisioning-platform/internal/event"
	"github.com/yansigit/platform-labs/real-time-decisioning-platform/internal/rules"
)

// Deduper remembers processed event IDs. Claim returns false when the
// ID was already claimed; Release undoes a claim whose transaction was
// aborted, so a retry is not mistaken for a duplicate.
type Deduper interface {
	Claim(ctx context.Context, eventID string) (bool, error)
	Release(ctx context.Context, eventIDs []string) error
}

// Faults injects failures for SLO / alert drills. Both are driven by
// configuration in git (deploy/k8s), never by the code path in normal
// operation. Erroring is deterministic per event ID.
type Faults struct {
	ErrorPercent int           // share of events that fail scoring
	Delay        time.Duration // added to every scoring call
}

// Outcome kinds.
const (
	KindVerdict   = "verdict"
	KindFailure   = "failure"
	KindDuplicate = "duplicate"
)

// Output of processing one record.
type Output struct {
	Kind    string
	Key     string
	Value   []byte
	Verdict *event.Verdict
	Err     error
}

// Processor is not safe for concurrent use (the rules engine keeps
// per-card velocity state); the gate runs it on one goroutine.
type Processor struct {
	Engine *rules.Engine
	Dedup  Deduper
	Faults Faults
	Now    func() time.Time
	Sleep  func(time.Duration)
}

// ErrInjected marks failures produced by Faults.
var ErrInjected = errors.New("injected scorer fault")

// Process handles one raw input value.
func (p *Processor) Process(ctx context.Context, raw []byte) (Output, error) {
	var env event.Envelope
	if err := json.Unmarshal(raw, &env); err != nil || env.EventID == "" {
		return p.failure("unknown", "", fmt.Errorf("decode: %v", err)), nil
	}
	fresh, err := p.Dedup.Claim(ctx, env.EventID)
	if err != nil {
		// Dedup store down: do not guess. Return the error so the batch
		// aborts and is retried (fail closed, nothing emitted twice).
		return Output{}, fmt.Errorf("dedup claim %s: %w", env.EventID, err)
	}
	if !fresh {
		return Output{Kind: KindDuplicate, Key: env.EventID}, nil
	}
	if p.Faults.Delay > 0 {
		p.Sleep(p.Faults.Delay)
	}
	if p.Faults.ErrorPercent > 0 && bucket(env.EventID) < p.Faults.ErrorPercent {
		return p.failure(env.EventID, env.Type, ErrInjected), nil
	}
	res := p.Engine.Evaluate(env)
	now := p.Now().UTC()
	v := event.Verdict{
		EventID: env.EventID, Type: env.Type, Subject: subject(env),
		Decision: res.Decision, ReasonCodes: res.ReasonCodes, Details: res.Details,
		RulesVersion: rules.Version, EventTime: env.CreatedAt, DecidedAt: now,
		LatencyMs: float64(now.Sub(env.CreatedAt).Microseconds()) / 1000,
	}
	b, _ := json.Marshal(v)
	return Output{Kind: KindVerdict, Key: env.EventID, Value: b, Verdict: &v}, nil
}

func (p *Processor) failure(id, typ string, err error) Output {
	f := event.Failure{EventID: id, Type: typ, Error: err.Error(), FailedAt: p.Now().UTC()}
	b, _ := json.Marshal(f)
	return Output{Kind: KindFailure, Key: id, Value: b, Err: err}
}

func subject(env event.Envelope) string {
	switch {
	case env.Payment != nil:
		return env.Payment.CardID
	case env.Order != nil:
		return env.Order.AccountID
	}
	return ""
}

// bucket maps an event ID to 0..99, stable across runs and replicas.
func bucket(id string) int {
	h := fnv.New32a()
	h.Write([]byte(id))
	return int(h.Sum32() % 100)
}
