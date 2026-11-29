package feed

import (
	"reflect"
	"testing"
	"time"

	"github.com/yansigit/platform-labs/real-time-decisioning-platform/internal/event"
	"github.com/yansigit/platform-labs/real-time-decisioning-platform/internal/rules"
)

func TestSeededAndDeterministic(t *testing.T) {
	now := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	a, b := New(7), New(7)
	for i := 0; i < 1000; i++ {
		if x, y := a.Next(now), b.Next(now); !reflect.DeepEqual(x, y) {
			t.Fatalf("event %d differs", i)
		}
	}
}

// The feed must exercise every verdict so dashboards and alerts have data.
func TestFeedCoversAllDecisions(t *testing.T) {
	g, e := New(42), rules.New(rules.Defaults())
	now := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	seen := map[string]int{}
	codes := map[string]bool{}
	for i := 0; i < 20_000; i++ {
		ev := g.Next(now.Add(time.Duration(i) * 50 * time.Millisecond))
		r := e.Evaluate(ev)
		seen[r.Decision]++
		for _, c := range r.ReasonCodes {
			codes[c] = true
		}
	}
	for _, d := range []string{event.Approve, event.Review, event.Decline} {
		if seen[d] == 0 {
			t.Fatalf("no %s in %v", d, seen)
		}
	}
	if seen[event.Approve] < seen[event.Review]+seen[event.Decline] {
		t.Fatalf("approvals should dominate: %v", seen)
	}
	for _, c := range []string{rules.CodeBlockedCard, rules.CodeVelocityReview, rules.CodePriceBandDecline, rules.CodeAmountDecline, rules.CodeRestrictedSymbol} {
		if !codes[c] {
			t.Errorf("reason %s never produced", c)
		}
	}
	t.Logf("decisions: %v", seen)
}
