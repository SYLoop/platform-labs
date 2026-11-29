package rules

import (
	"reflect"
	"testing"
	"time"

	"github.com/yansigit/platform-labs/real-time-decisioning-platform/internal/event"
)

var t0 = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

func pay(card string, amount int64, mod func(*event.CardPayment)) event.Envelope {
	p := &event.CardPayment{CardID: card, MerchantID: "merch-0001", MCC: "5411",
		AmountMinor: amount, Currency: "USD", CardCountry: "US", MerchantCountry: "US", Channel: "pos"}
	if mod != nil {
		mod(p)
	}
	return event.Envelope{EventID: "e", Type: event.TypeCardPayment, CreatedAt: t0, Payment: p}
}

func order(sym string, qty, price int64) event.Envelope {
	return event.Envelope{EventID: "o", Type: event.TypeEquityOrder, CreatedAt: t0,
		Order: &event.EquityOrder{OrderID: "o", AccountID: "acct-1", Symbol: sym, Side: "BUY", Quantity: qty, LimitPriceCents: price}}
}

func TestPayments(t *testing.T) {
	cases := []struct {
		name     string
		env      event.Envelope
		decision string
		codes    []string
	}{
		{"clean", pay("card-1", 4_500, nil), event.Approve, []string{}},
		{"review amount", pay("card-1", 250_000, nil), event.Review, []string{CodeAmountReview}},
		{"at review limit approves", pay("card-1", 200_000, nil), event.Approve, []string{}},
		{"hard limit", pay("card-1", 1_000_001, nil), event.Decline, []string{CodeAmountDecline}},
		{"blocked card", pay("card-00042", 100, nil), event.Decline, []string{CodeBlockedCard}},
		{"blocked merchant", pay("card-1", 100, func(p *event.CardPayment) { p.MerchantID = "merch-0666" }), event.Decline, []string{CodeBlockedMerchant}},
		{"cross border small approves", pay("card-1", 50_000, func(p *event.CardPayment) { p.MerchantCountry = "GB" }), event.Approve, []string{}},
		{"cross border high value", pay("card-1", 50_001, func(p *event.CardPayment) { p.MerchantCountry = "GB" }), event.Review, []string{CodeCrossBorder}},
		{"high risk mcc", pay("card-1", 100, func(p *event.CardPayment) { p.MCC = "7995" }), event.Review, []string{CodeHighRiskMCC}},
		{"strictest wins, codes sorted", pay("card-00042", 300_000, func(p *event.CardPayment) { p.MCC = "7995" }),
			event.Decline, []string{CodeAmountReview, CodeBlockedCard, CodeHighRiskMCC}},
		{"malformed", pay("", 100, nil), event.Decline, []string{CodeMalformed}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := New(Defaults()).Evaluate(c.env)
			if got.Decision != c.decision || !reflect.DeepEqual(got.ReasonCodes, c.codes) {
				t.Fatalf("got %s %v, want %s %v", got.Decision, got.ReasonCodes, c.decision, c.codes)
			}
			if len(got.Details) != len(got.ReasonCodes) {
				t.Fatalf("every reason code needs a detail: %v", got.Details)
			}
		})
	}
}

func TestVelocityUsesEventTime(t *testing.T) {
	e := New(Defaults())
	var last Result
	// 11 payments 5s apart: 6th reviews, 11th declines.
	for i := 1; i <= 11; i++ {
		env := pay("card-9", 1_000, nil)
		env.CreatedAt = t0.Add(time.Duration(i*5) * time.Second)
		last = e.Evaluate(env)
		switch {
		case i < 6 && last.Decision != event.Approve:
			t.Fatalf("txn %d: %s %v", i, last.Decision, last.ReasonCodes)
		case i >= 6 && i < 11 && last.Decision != event.Review:
			t.Fatalf("txn %d: want REVIEW, got %s %v", i, last.Decision, last.ReasonCodes)
		}
	}
	if last.Decision != event.Decline || last.ReasonCodes[0] != CodeVelocityDecline {
		t.Fatalf("11th txn: %s %v", last.Decision, last.ReasonCodes)
	}
	// Same card 2 minutes later (event time): window has emptied.
	env := pay("card-9", 1_000, nil)
	env.CreatedAt = t0.Add(5 * time.Minute)
	if r := e.Evaluate(env); r.Decision != event.Approve {
		t.Fatalf("after window: %s %v", r.Decision, r.ReasonCodes)
	}
	// Other cards are independent.
	other := pay("card-10", 1_000, nil)
	other.CreatedAt = t0.Add(55 * time.Second)
	if r := New(Defaults()).Evaluate(other); r.Decision != event.Approve {
		t.Fatalf("other card: %s", r.Decision)
	}
}

func TestOrders(t *testing.T) {
	ref := ReferencePriceCents["ACME"] // 18_250
	cases := []struct {
		name     string
		env      event.Envelope
		decision string
		codes    []string
	}{
		{"in band", order("ACME", 100, ref+100), event.Approve, []string{}},
		{"exactly 5% approves", order("ACME", 100, ref+ref*5/100), event.Approve, []string{}},
		{"6% review", order("ACME", 100, ref+ref*6/100), event.Review, []string{CodePriceBandReview}},
		{"fat finger x10", order("ACME", 100, ref*10), event.Decline, []string{CodePriceBandDecline}},
		{"fat finger sell low", order("ACME", 100, ref*85/100), event.Decline, []string{CodePriceBandDecline}},
		{"restricted", order("OSCRP", 10, 1_515), event.Decline, []string{CodeRestrictedSymbol}},
		{"unknown symbol", order("NOPE", 10, 100), event.Decline, []string{CodeUnknownSymbol}},
		{"quantity hard limit", order("OSCRP", 100_001, 1_515), event.Decline, []string{CodeNotionalReview, CodeQuantityDecline, CodeRestrictedSymbol}},
		{"notional review", order("TYRLL", 20_000, 66_090), event.Review, []string{CodeNotionalReview}},
		{"malformed", order("ACME", 0, ref), event.Decline, []string{CodeMalformed}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := New(Defaults()).Evaluate(c.env)
			if got.Decision != c.decision || !reflect.DeepEqual(got.ReasonCodes, c.codes) {
				t.Fatalf("got %s %v, want %s %v", got.Decision, got.ReasonCodes, c.decision, c.codes)
			}
		})
	}
}

func TestDeterministicReplay(t *testing.T) {
	var events []event.Envelope
	for i := 0; i < 200; i++ {
		env := pay("card-"+string(rune('a'+i%7)), int64(1_000+i*997%400_000), nil)
		env.CreatedAt = t0.Add(time.Duration(i) * 2 * time.Second)
		events = append(events, env)
		events = append(events, order("GLOBX", int64(1+i%50), 9_420+int64(i%30)*40))
	}
	run := func() []Result {
		e := New(Defaults())
		out := make([]Result, 0, len(events))
		for _, ev := range events {
			out = append(out, e.Evaluate(ev))
		}
		return out
	}
	if a, b := run(), run(); !reflect.DeepEqual(a, b) {
		t.Fatal("same input produced different verdicts")
	}
}

func TestUnknownType(t *testing.T) {
	r := New(Defaults()).Evaluate(event.Envelope{Type: "wire_transfer"})
	if r.Decision != event.Decline || r.ReasonCodes[0] != CodeMalformed {
		t.Fatalf("%v", r)
	}
}
