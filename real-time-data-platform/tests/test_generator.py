import random
from datetime import datetime, timezone

from dataplatform.source import generator

TS = datetime(2026, 1, 1, tzinfo=timezone.utc)


def batch(seed):
    rng = random.Random(seed)
    cs = [generator.make_customer(rng, i, TS) for i in range(1, 50)]
    return cs, [generator.make_order(rng, i, cs[i % len(cs)], TS) for i in range(1, 200)]


def test_same_seed_same_data():
    assert batch(42) == batch(42)
    assert batch(42) != batch(43)


def test_values_respect_source_constraints():
    cs, orders = batch(1)
    for c in cs:
        assert c["segment"] in ("consumer", "smb", "enterprise") and c["email"].endswith("@example.com")
    for o, p in orders:
        assert o["status"] in ("placed", "paid", "shipped", "cancelled", "refunded")
        assert p["status"] in ("captured", "failed", "refunded") and 0 <= p["risk_score"] <= 100
        assert (p["card_last4"] is None) == (p["method"] != "card")
        assert o["total_amount"] == p["amount"] >= 0
