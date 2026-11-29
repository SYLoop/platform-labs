// Package event defines the wire format shared by the feed producer and
// the decision gate: an envelope around either a card payment or an
// equity order, and the verdict the gate emits for it.
package event

import "time"

// Event types.
const (
	TypeCardPayment = "card_payment"
	TypeEquityOrder = "equity_order"
)

// Decisions, ordered by severity (see Severity).
const (
	Approve = "APPROVE"
	Review  = "REVIEW"
	Decline = "DECLINE"
)

// Severity orders decisions so the strictest rule wins.
func Severity(decision string) int {
	switch decision {
	case Decline:
		return 2
	case Review:
		return 1
	default:
		return 0
	}
}

// Envelope is one message on payments.events or orders.events.
type Envelope struct {
	EventID   string       `json:"event_id"`
	Type      string       `json:"type"`
	CreatedAt time.Time    `json:"created_at"`
	Payment   *CardPayment `json:"payment,omitempty"`
	Order     *EquityOrder `json:"order,omitempty"`
}

// CardPayment is a card authorisation request. Amounts are minor units
// (cents) so no float rounding enters the rules.
type CardPayment struct {
	CardID          string `json:"card_id"` // tokenised PAN
	MerchantID      string `json:"merchant_id"`
	MCC             string `json:"mcc"`
	AmountMinor     int64  `json:"amount_minor"`
	Currency        string `json:"currency"`
	CardCountry     string `json:"card_country"`
	MerchantCountry string `json:"merchant_country"`
	Channel         string `json:"channel"` // ecom | pos
}

// EquityOrder is a limit order. Prices are in cents.
type EquityOrder struct {
	OrderID         string `json:"order_id"`
	AccountID       string `json:"account_id"`
	Symbol          string `json:"symbol"`
	Side            string `json:"side"` // BUY | SELL
	Quantity        int64  `json:"quantity"`
	LimitPriceCents int64  `json:"limit_price_cents"`
}

// Verdict is one message on decisions.verdicts, keyed by event_id.
type Verdict struct {
	EventID      string    `json:"event_id"`
	Type         string    `json:"type"`
	Subject      string    `json:"subject"` // card_id or account_id
	Decision     string    `json:"decision"`
	ReasonCodes  []string  `json:"reason_codes"`
	Details      []string  `json:"details,omitempty"`
	RulesVersion string    `json:"rules_version"`
	EventTime    time.Time `json:"event_time"`
	DecidedAt    time.Time `json:"decided_at"`
	LatencyMs    float64   `json:"latency_ms"`
}

// Failure is one message on decisions.dlq: an event the gate could not
// score. It is counted against the availability SLO.
type Failure struct {
	EventID  string    `json:"event_id"`
	Type     string    `json:"type"`
	Error    string    `json:"error"`
	FailedAt time.Time `json:"failed_at"`
}
