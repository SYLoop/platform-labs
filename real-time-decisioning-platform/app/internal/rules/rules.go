// Package rules is the deterministic decision gate: a fixed set of
// explainable checks over card payments and equity orders. Given the
// same events in the same order it always returns the same verdicts.
// The only state is the per-card velocity window, which runs on event
// time (created_at), never on the wall clock.
package rules

import (
	"fmt"
	"sort"
	"time"

	"github.com/yansigit/platform-labs/real-time-decisioning-platform/internal/event"
)

// Reason codes. Stable identifiers; downstream systems key on them.
const (
	CodeAmountReview     = "AMOUNT_OVER_REVIEW_LIMIT"
	CodeAmountDecline    = "AMOUNT_OVER_HARD_LIMIT"
	CodeBlockedCard      = "BLOCKLISTED_CARD"
	CodeBlockedMerchant  = "BLOCKLISTED_MERCHANT"
	CodeVelocityReview   = "VELOCITY_REVIEW"
	CodeVelocityDecline  = "VELOCITY_DECLINE"
	CodeCrossBorder      = "CROSS_BORDER_HIGH_VALUE"
	CodeHighRiskMCC      = "HIGH_RISK_MCC"
	CodePriceBandReview  = "PRICE_BAND_REVIEW"
	CodePriceBandDecline = "PRICE_BAND_FAT_FINGER"
	CodeNotionalReview   = "NOTIONAL_OVER_REVIEW_LIMIT"
	CodeQuantityDecline  = "QUANTITY_OVER_HARD_LIMIT"
	CodeRestrictedSymbol = "RESTRICTED_SYMBOL"
	CodeUnknownSymbol    = "UNKNOWN_SYMBOL"
	CodeMalformed        = "MALFORMED_EVENT"
)

// Limits are the tunable thresholds. Defaults() is what runs; tests
// pin their own values.
type Limits struct {
	ReviewAmountMinor    int64
	DeclineAmountMinor   int64
	CrossBorderMinor     int64
	VelocityWindow       time.Duration
	VelocityReviewCount  int
	VelocityDeclineCount int
	PriceBandReviewBps   int64 // deviation from reference, basis points
	PriceBandDeclineBps  int64
	NotionalReviewCents  int64
	MaxQuantity          int64
}

// Defaults returns the production limits.
func Defaults() Limits {
	return Limits{
		ReviewAmountMinor:    200_000,   // 2,000.00
		DeclineAmountMinor:   1_000_000, // 10,000.00
		CrossBorderMinor:     50_000,    // 500.00
		VelocityWindow:       60 * time.Second,
		VelocityReviewCount:  6,
		VelocityDeclineCount: 11,
		PriceBandReviewBps:   500,         // 5 %
		PriceBandDeclineBps:  1000,        // 10 %
		NotionalReviewCents:  100_000_000, // 1,000,000.00
		MaxQuantity:          100_000,
	}
}

// Result is the outcome of one evaluation.
type Result struct {
	Decision    string
	ReasonCodes []string
	Details     []string
}

// Engine evaluates events. Not safe for concurrent use: the decision
// gate drives it from a single goroutine, in partition order.
type Engine struct {
	limits   Limits
	velocity *velocityWindow
}

// New returns an engine with the given limits.
func New(l Limits) *Engine {
	return &Engine{limits: l, velocity: newVelocityWindow(l.VelocityWindow)}
}

// Evaluate scores one event.
func (e *Engine) Evaluate(env event.Envelope) Result {
	var r result
	switch {
	case env.Type == event.TypeCardPayment && env.Payment != nil:
		e.payment(env, env.Payment, &r)
	case env.Type == event.TypeEquityOrder && env.Order != nil:
		e.order(env.Order, &r)
	default:
		r.add(event.Decline, CodeMalformed, "unknown type or missing body")
	}
	return r.finish()
}

func (e *Engine) payment(env event.Envelope, p *event.CardPayment, r *result) {
	l := e.limits
	if p.AmountMinor <= 0 || p.CardID == "" {
		r.add(event.Decline, CodeMalformed, "non-positive amount or missing card")
		return
	}
	if BlockedCards[p.CardID] {
		r.add(event.Decline, CodeBlockedCard, p.CardID)
	}
	if BlockedMerchants[p.MerchantID] {
		r.add(event.Decline, CodeBlockedMerchant, p.MerchantID)
	}
	switch {
	case p.AmountMinor > l.DeclineAmountMinor:
		r.add(event.Decline, CodeAmountDecline, fmt.Sprintf("amount %d > %d", p.AmountMinor, l.DeclineAmountMinor))
	case p.AmountMinor > l.ReviewAmountMinor:
		r.add(event.Review, CodeAmountReview, fmt.Sprintf("amount %d > %d", p.AmountMinor, l.ReviewAmountMinor))
	}
	if p.CardCountry != p.MerchantCountry && p.AmountMinor > l.CrossBorderMinor {
		r.add(event.Review, CodeCrossBorder, p.CardCountry+"->"+p.MerchantCountry)
	}
	if HighRiskMCC[p.MCC] {
		r.add(event.Review, CodeHighRiskMCC, "mcc "+p.MCC)
	}
	n := e.velocity.observe(p.CardID, env.CreatedAt)
	switch {
	case n >= l.VelocityDeclineCount:
		r.add(event.Decline, CodeVelocityDecline, fmt.Sprintf("%d txns in %s", n, l.VelocityWindow))
	case n >= l.VelocityReviewCount:
		r.add(event.Review, CodeVelocityReview, fmt.Sprintf("%d txns in %s", n, l.VelocityWindow))
	}
}

func (e *Engine) order(o *event.EquityOrder, r *result) {
	l := e.limits
	if o.Quantity <= 0 || o.LimitPriceCents <= 0 {
		r.add(event.Decline, CodeMalformed, "non-positive quantity or price")
		return
	}
	if RestrictedSymbols[o.Symbol] {
		r.add(event.Decline, CodeRestrictedSymbol, o.Symbol)
	}
	ref, ok := ReferencePriceCents[o.Symbol]
	if !ok {
		r.add(event.Decline, CodeUnknownSymbol, o.Symbol)
	} else {
		dev := o.LimitPriceCents - ref
		if dev < 0 {
			dev = -dev
		}
		bps := dev * 10_000 / ref
		switch {
		case bps > l.PriceBandDeclineBps:
			r.add(event.Decline, CodePriceBandDecline, fmt.Sprintf("%d bps from reference %d", bps, ref))
		case bps > l.PriceBandReviewBps:
			r.add(event.Review, CodePriceBandReview, fmt.Sprintf("%d bps from reference %d", bps, ref))
		}
	}
	if o.Quantity > l.MaxQuantity {
		r.add(event.Decline, CodeQuantityDecline, fmt.Sprintf("qty %d > %d", o.Quantity, l.MaxQuantity))
	}
	if notional := o.Quantity * o.LimitPriceCents; notional > l.NotionalReviewCents {
		r.add(event.Review, CodeNotionalReview, fmt.Sprintf("notional %d > %d", notional, l.NotionalReviewCents))
	}
}

type result struct {
	decision string
	codes    []string
	details  []string
}

func (r *result) add(decision, code, detail string) {
	if event.Severity(decision) > event.Severity(r.decision) {
		r.decision = decision
	}
	r.codes = append(r.codes, code)
	r.details = append(r.details, code+": "+detail)
}

func (r *result) finish() Result {
	if r.decision == "" {
		r.decision = event.Approve
	}
	sort.Strings(r.codes)
	sort.Strings(r.details)
	if r.codes == nil {
		r.codes = []string{}
	}
	return Result{Decision: r.decision, ReasonCodes: r.codes, Details: r.details}
}

// velocityWindow counts events per key over a sliding event-time window.
type velocityWindow struct {
	window time.Duration
	seen   map[string][]time.Time
	lastGC time.Time
}

func newVelocityWindow(w time.Duration) *velocityWindow {
	return &velocityWindow{window: w, seen: map[string][]time.Time{}}
}

// observe records t for key and returns the count within (t-window, t].
func (v *velocityWindow) observe(key string, t time.Time) int {
	cutoff := t.Add(-v.window)
	ts := v.seen[key]
	kept := ts[:0]
	for _, x := range ts {
		if x.After(cutoff) {
			kept = append(kept, x)
		}
	}
	kept = append(kept, t)
	v.seen[key] = kept
	// Bound memory: drop idle keys once per window of event time.
	if t.Sub(v.lastGC) > v.window {
		for k, xs := range v.seen {
			if len(xs) == 0 || !xs[len(xs)-1].After(cutoff) {
				delete(v.seen, k)
			}
		}
		v.lastGC = t
	}
	return len(kept)
}
