package rules

// Reference data. Static and versioned with the rules so every verdict
// is reproducible from (event, rules_version, preceding events).

// Version is stamped on every verdict.
const Version = "2026.11.1"

// BlockedCards are tokenised card IDs on the internal blocklist.
var BlockedCards = map[string]bool{
	"card-00013": true, "card-00042": true, "card-00077": true,
	"card-00128": true, "card-00256": true, "card-00404": true,
}

// BlockedMerchants are merchants under investigation.
var BlockedMerchants = map[string]bool{
	"merch-0666": true, "merch-0999": true,
}

// HighRiskMCC are merchant category codes that always get a human look.
var HighRiskMCC = map[string]bool{
	"7995": true, // gambling
	"6051": true, // quasi-cash / crypto
	"4829": true, // money transfer
}

// ReferencePriceCents is the last trade price used by the price-band
// (fat-finger) check. In production this comes from a market-data feed;
// here it is fixed so the check is deterministic.
var ReferencePriceCents = map[string]int64{
	"ACME": 18_250, "GLOBX": 9_420, "INITC": 31_075, "UMBRL": 4_210,
	"WAYNE": 52_300, "STARK": 27_840, "OSCRP": 1_515, "TYRLL": 66_090,
}

// RestrictedSymbols may not be traded (e.g. pending corporate action).
var RestrictedSymbols = map[string]bool{
	"OSCRP": true,
}
