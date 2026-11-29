// Package feed generates a synthetic, seeded stream of card payments
// and equity orders with realistic shapes and a known share of risky
// patterns (blocklisted cards, high amounts, card-testing bursts,
// cross-border spend, fat-finger orders, restricted symbols), so every
// verdict type shows up at a steady rate.
package feed

import (
	"fmt"
	"math"
	"math/rand/v2"
	"sort"
	"time"

	"github.com/yansigit/platform-labs/real-time-decisioning-platform/internal/event"
	"github.com/yansigit/platform-labs/real-time-decisioning-platform/internal/rules"
)

// Generator is deterministic for a given seed and sequence of Next calls.
type Generator struct {
	rng       *rand.Rand
	seq       uint64
	symbols   []string
	burstCard string
	burstLeft int
	countries []string
	mccs      []string
	// OrderShare is the fraction of events that are equity orders.
	OrderShare float64
}

// New returns a generator seeded with seed.
func New(seed uint64) *Generator {
	syms := make([]string, 0, len(rules.ReferencePriceCents))
	for s := range rules.ReferencePriceCents {
		syms = append(syms, s)
	}
	sort.Strings(syms) // map order is random; keep the generator deterministic
	return &Generator{
		rng:        rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15)),
		symbols:    syms,
		countries:  []string{"US", "US", "US", "US", "GB", "DE", "FR", "CA", "SG", "BR"},
		mccs:       []string{"5411", "5812", "5999", "4111", "5732", "5651", "5541", "7995", "6051"},
		OrderShare: 0.3,
	}
}

// Next returns the next event stamped with now.
func (g *Generator) Next(now time.Time) event.Envelope {
	g.seq++
	id := fmt.Sprintf("evt-%d-%08d", now.Unix()/86400, g.seq)
	if g.burstLeft == 0 && g.rng.Float64() < g.OrderShare {
		return event.Envelope{EventID: id, Type: event.TypeEquityOrder, CreatedAt: now, Order: g.order()}
	}
	return event.Envelope{EventID: id, Type: event.TypeCardPayment, CreatedAt: now, Payment: g.payment()}
}

func (g *Generator) payment() *event.CardPayment {
	r := g.rng
	card := fmt.Sprintf("card-%05d", r.IntN(500))
	// Card-testing burst: one card fires ~12 small payments back to back.
	if g.burstLeft > 0 {
		card = g.burstCard
		g.burstLeft--
	} else if r.Float64() < 0.004 {
		g.burstCard, g.burstLeft = card, 11
	}
	// Log-normal amounts, median ~45.00; a thin tail of large tickets.
	amount := int64(math.Exp(r.NormFloat64()*0.9+math.Log(4_500))) + 50
	switch x := r.Float64(); {
	case x < 0.004:
		amount = 1_000_000 + r.Int64N(2_000_000) // over hard limit
	case x < 0.02:
		amount = 200_000 + r.Int64N(600_000) // review band
	}
	home := g.countries[r.IntN(len(g.countries))]
	merchCountry := home
	if r.Float64() < 0.06 {
		merchCountry = g.countries[r.IntN(len(g.countries))]
	}
	mcc := g.mccs[r.IntN(len(g.mccs)-2)] // common MCCs
	if r.Float64() < 0.02 {
		mcc = g.mccs[len(g.mccs)-2+r.IntN(2)] // high-risk MCC
	}
	channel := "pos"
	if r.Float64() < 0.4 {
		channel = "ecom"
	}
	return &event.CardPayment{
		CardID: card, MerchantID: fmt.Sprintf("merch-%04d", r.IntN(1000)), MCC: mcc,
		AmountMinor: amount, Currency: "USD", CardCountry: home, MerchantCountry: merchCountry, Channel: channel,
	}
}

func (g *Generator) order() *event.EquityOrder {
	r := g.rng
	sym := g.symbols[r.IntN(len(g.symbols))]
	ref := rules.ReferencePriceCents[sym]
	// Normal orders sit within +/-3% of reference.
	price := ref + int64(float64(ref)*(r.Float64()*0.06-0.03))
	switch x := r.Float64(); {
	case x < 0.01:
		price = ref * 10 // decimal slip
	case x < 0.02:
		price = ref * 85 / 100
	case x < 0.05:
		price = ref * 106 / 100 // review band
	}
	qty := int64(1 + r.IntN(500))
	if r.Float64() < 0.01 {
		qty = 150_000
	}
	side := "BUY"
	if r.IntN(2) == 0 {
		side = "SELL"
	}
	return &event.EquityOrder{
		OrderID: fmt.Sprintf("ord-%08d", g.seq), AccountID: fmt.Sprintf("acct-%04d", r.IntN(300)),
		Symbol: sym, Side: side, Quantity: qty, LimitPriceCents: price,
	}
}
