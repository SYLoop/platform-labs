package gate

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/yansigit/platform-labs/real-time-decisioning-platform/internal/event"
	"github.com/yansigit/platform-labs/real-time-decisioning-platform/internal/rules"
)

type memDedup struct {
	seen map[string]bool
	fail bool
}

func (m *memDedup) Claim(_ context.Context, id string) (bool, error) {
	if m.fail {
		return false, errors.New("redis down")
	}
	if m.seen[id] {
		return false, nil
	}
	m.seen[id] = true
	return true, nil
}

func (m *memDedup) Release(_ context.Context, ids []string) error {
	for _, id := range ids {
		delete(m.seen, id)
	}
	return nil
}

var now = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

func newProc(f Faults) (*Processor, *memDedup) {
	d := &memDedup{seen: map[string]bool{}}
	return &Processor{Engine: rules.New(rules.Defaults()), Dedup: d, Faults: f,
		Now: func() time.Time { return now }, Sleep: func(time.Duration) {}}, d
}

func payment(id string, amount int64) []byte {
	b, _ := json.Marshal(event.Envelope{EventID: id, Type: event.TypeCardPayment, CreatedAt: now.Add(-40 * time.Millisecond),
		Payment: &event.CardPayment{CardID: "card-1", MerchantID: "merch-1", MCC: "5411", AmountMinor: amount,
			Currency: "USD", CardCountry: "US", MerchantCountry: "US", Channel: "pos"}})
	return b
}

func TestVerdictAndLatency(t *testing.T) {
	p, _ := newProc(Faults{})
	out, err := p.Process(context.Background(), payment("evt-1", 300_000))
	if err != nil || out.Kind != KindVerdict {
		t.Fatalf("%v %v", out.Kind, err)
	}
	v := out.Verdict
	if v.Decision != event.Review || v.ReasonCodes[0] != rules.CodeAmountReview || v.LatencyMs != 40 || v.RulesVersion != rules.Version {
		t.Fatalf("%+v", v)
	}
	if out.Key != "evt-1" {
		t.Fatalf("verdicts must be keyed by event id, got %q", out.Key)
	}
}

func TestDuplicateSuppressed(t *testing.T) {
	p, _ := newProc(Faults{})
	ctx := context.Background()
	first, _ := p.Process(ctx, payment("evt-2", 100))
	second, _ := p.Process(ctx, payment("evt-2", 100))
	if first.Kind != KindVerdict || second.Kind != KindDuplicate {
		t.Fatalf("%s then %s", first.Kind, second.Kind)
	}
}

func TestReleaseAllowsRetryAfterAbort(t *testing.T) {
	p, d := newProc(Faults{})
	ctx := context.Background()
	p.Process(ctx, payment("evt-3", 100))
	d.Release(ctx, []string{"evt-3"}) // transaction aborted
	if out, _ := p.Process(ctx, payment("evt-3", 100)); out.Kind != KindVerdict {
		t.Fatalf("retry after abort was %s", out.Kind)
	}
}

func TestDedupOutageFailsClosed(t *testing.T) {
	p, d := newProc(Faults{})
	d.fail = true
	if _, err := p.Process(context.Background(), payment("evt-4", 100)); err == nil {
		t.Fatal("want error so the batch aborts")
	}
}

func TestInjectedErrorsAreDeterministic(t *testing.T) {
	count := func() (fails int) {
		p, _ := newProc(Faults{ErrorPercent: 50})
		for i := 0; i < 1000; i++ {
			out, _ := p.Process(context.Background(), payment(time.Duration(i).String(), 100))
			if out.Kind == KindFailure {
				if !errors.Is(out.Err, ErrInjected) {
					t.Fatal(out.Err)
				}
				fails++
			}
		}
		return
	}
	a, b := count(), count()
	if a != b || a < 400 || a > 600 {
		t.Fatalf("fails %d / %d", a, b)
	}
}

func TestMalformedGoesToDLQ(t *testing.T) {
	p, _ := newProc(Faults{})
	out, err := p.Process(context.Background(), []byte("{not json"))
	if err != nil || out.Kind != KindFailure {
		t.Fatalf("%s %v", out.Kind, err)
	}
}
