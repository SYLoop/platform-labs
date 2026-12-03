"""Seeded, reproducible synthetic data for the commerce source.

    python -m dataplatform.source.generator seed   [--seed 42] [--customers 2000] [--orders 20000]
    python -m dataplatform.source.generator stream [--rate 50] [--duration 60]
    python -m dataplatform.source.generator age    [--share 0.08] [--days 900]
    python -m dataplatform.source.generator fingerprint

Reproducibility: every value except wall-clock timestamps is a pure
function of the seed; timestamps are offsets from an anchor (default:
now, rounded to the minute) so freshness checks pass on a fresh seed.
`fingerprint` hashes the timestamp-free content, so two seeds with the
same --seed print the same fingerprint.
"""
from __future__ import annotations

import argparse
import hashlib
import json
import random
import sys
import time
from datetime import datetime, timedelta, timezone
from decimal import Decimal
from pathlib import Path

import psycopg

from dataplatform.config import settings

FIRST = ["Avery", "Jordan", "Riley", "Morgan", "Casey", "Taylor", "Quinn", "Harper", "Rowan", "Emerson",
         "Hayden", "Sawyer", "Reese", "Parker", "Dakota", "Skyler", "Finley", "Kendall", "Logan", "Peyton"]
LAST = ["Nguyen", "Okafor", "Silva", "Kowalski", "Haddad", "Larsen", "Moreau", "Tanaka", "Byrne", "Castillo",
        "Fischer", "Iyer", "Johansson", "Kim", "Lopez", "Mensah", "Novak", "Park", "Rossi", "Walsh"]
COUNTRIES = [("CA", "CAD"), ("US", "USD"), ("GB", "GBP"), ("DE", "EUR"), ("FR", "EUR")]
SEGMENTS = [("consumer", 0.80), ("smb", 0.17), ("enterprise", 0.03)]
METHODS = [("card", 0.75), ("wallet", 0.15), ("bank_transfer", 0.10)]


def _pick(rng: random.Random, weighted):
    r, acc = rng.random(), 0.0
    for value, weight in weighted:
        acc += weight
        if r <= acc:
            return value
    return weighted[-1][0]


def make_customer(rng: random.Random, cid: int, ts: datetime) -> dict:
    first, last = rng.choice(FIRST), rng.choice(LAST)
    country, _ = rng.choice(COUNTRIES)
    return {
        "customer_id": cid,
        "email": f"{first.lower()}.{last.lower()}{cid}@example.com",
        "full_name": f"{first} {last}",
        # 555-01xx is reserved for fiction in the NANP.
        "phone": f"+1-604-555-01{cid % 100:02d}",
        "country": country,
        "segment": _pick(rng, SEGMENTS),
        "created_at": ts,
        "updated_at": ts,
    }


def make_order(rng: random.Random, oid: int, customer: dict, ts: datetime) -> tuple[dict, dict]:
    currency = dict(COUNTRIES)[customer["country"]]
    scale = {"consumer": 1, "smb": 4, "enterprise": 20}[customer["segment"]]
    amount = Decimal(str(round(rng.lognormvariate(3.6, 0.9) * scale, 2)))
    method = _pick(rng, METHODS)
    risk = min(100, int(rng.betavariate(1.3, 6) * 100) + (25 if amount > 2000 else 0))
    pstatus = "failed" if rng.random() < (0.04 + risk / 400) else "captured"
    if pstatus == "captured" and rng.random() < 0.03:
        pstatus = "refunded"
    status = {"failed": "cancelled", "refunded": "refunded"}.get(pstatus, rng.choice(["paid", "paid", "shipped"]))
    order = {"order_id": oid, "customer_id": customer["customer_id"], "status": status,
             "currency": currency, "total_amount": amount, "created_at": ts, "updated_at": ts}
    payment = {"payment_id": oid, "order_id": oid, "method": method,
               "card_last4": f"{rng.randrange(10000):04d}" if method == "card" else None,
               "amount": amount, "status": pstatus, "risk_score": risk, "created_at": ts, "updated_at": ts}
    return order, payment


COLS = {
    "customers": ["customer_id", "email", "full_name", "phone", "country", "segment", "created_at", "updated_at"],
    "orders": ["order_id", "customer_id", "status", "currency", "total_amount", "created_at", "updated_at"],
    "payments": ["payment_id", "order_id", "method", "card_last4", "amount", "status", "risk_score",
                 "created_at", "updated_at"],
}


def _insert(cur, table: str, rows: list[dict]) -> None:
    if not rows:
        return
    cols = COLS[table]
    with cur.copy(f"COPY shop.{table} ({', '.join(cols)}) FROM STDIN") as cp:
        for row in rows:
            cp.write_row([row[c] for c in cols])


def apply_schema(conn) -> None:
    conn.execute((Path(__file__).parent / "schema.sql").read_text())


def seed(conn, seed_value: int, customers: int, orders: int, anchor: datetime, window_days: int) -> dict:
    rng = random.Random(seed_value)
    apply_schema(conn)
    with conn.cursor() as cur:
        cur.execute("TRUNCATE shop.payments, shop.orders, shop.customers")
        span = window_days * 86400
        cust_rows = []
        for cid in range(1, customers + 1):
            cust_rows.append(make_customer(rng, cid, anchor - timedelta(seconds=rng.randrange(span))))
        order_rows, pay_rows = [], []
        for oid in range(1, orders + 1):
            c = cust_rows[rng.randrange(customers)]
            ts = anchor - timedelta(seconds=rng.randrange(span))
            if ts < c["created_at"]:
                ts = c["created_at"]
            o, p = make_order(rng, oid, c, ts)
            order_rows.append(o)
            pay_rows.append(p)
        _insert(cur, "customers", cust_rows)
        _insert(cur, "orders", order_rows)
        _insert(cur, "payments", pay_rows)
    conn.commit()
    return {"customers": customers, "orders": orders, "payments": orders, "seed": seed_value,
            "fingerprint": fingerprint(conn)}


def fingerprint(conn) -> str:
    """sha256 over the timestamp-free content of every table, in key order."""
    h = hashlib.sha256()
    for table, cols in COLS.items():
        content = [c for c in cols if c not in ("created_at", "updated_at")]
        with conn.cursor() as cur:
            cur.execute(f"SELECT {', '.join(content)} FROM shop.{table} ORDER BY 1")
            for row in cur:
                h.update(json.dumps([str(v) for v in row]).encode())
    return h.hexdigest()


def stream(conn, rate: float, duration: float, seed_value: int, stop_flag=None) -> dict:
    """Live OLTP-style traffic: new orders+payments, status updates, new customers."""
    rng = random.Random(seed_value + int(time.time()))
    with conn.cursor() as cur:
        cur.execute("SELECT coalesce(max(customer_id),0) FROM shop.customers")
        (max_cid,) = cur.fetchone()
        cur.execute("SELECT coalesce(max(order_id),0) FROM shop.orders")
        (max_oid,) = cur.fetchone()
    counts = {"orders": 0, "customers": 0, "updates": 0}
    interval = 1.0 / rate
    deadline = time.monotonic() + duration
    nxt = time.monotonic()
    while time.monotonic() < deadline and not (stop_flag and stop_flag.is_set()):
        now = datetime.now(timezone.utc)
        with conn.transaction(), conn.cursor() as cur:
            r = rng.random()
            if r < 0.05:
                max_cid += 1
                c = make_customer(rng, max_cid, now)
                _insert(cur, "customers", [c])
                counts["customers"] += 1
            elif r < 0.15 and max_oid > 0:
                cur.execute("UPDATE shop.orders SET status = 'shipped', updated_at = %s "
                            "WHERE order_id = %s AND status = 'paid'", (now, rng.randint(1, max_oid)))
                counts["updates"] += 1
            else:
                cur.execute("SELECT * FROM shop.customers WHERE customer_id = %s", (rng.randint(1, max_cid),))
                row = cur.fetchone()
                if row:
                    c = dict(zip(COLS["customers"], row))
                    max_oid += 1
                    o, p = make_order(rng, max_oid, c, now)
                    _insert(cur, "orders", [o])
                    _insert(cur, "payments", [p])
                    counts["orders"] += 1
        nxt += interval
        delay = nxt - time.monotonic()
        if delay > 0:
            time.sleep(delay)
    return counts


def age(conn, share: float, days: int, seed_value: int) -> dict:
    """Artificially age a deterministic subset of orders (and their payments)
    by `days`+jitter, plus customers whose every order is aged."""
    with conn.transaction(), conn.cursor() as cur:
        cur.execute(
            """
            WITH picked AS (
              SELECT order_id,
                     now() - make_interval(days => %(days)s + (abs(hashtext(order_id::text || %(seed)s)) %% 365)) AS ts
              FROM shop.orders
              WHERE abs(hashtext(order_id::text || %(seed)s)) %% 10000 < %(cut)s
            ), o AS (
              UPDATE shop.orders t SET created_at = p.ts, updated_at = p.ts
              FROM picked p WHERE t.order_id = p.order_id RETURNING t.order_id
            )
            UPDATE shop.payments t SET created_at = p.ts, updated_at = p.ts
            FROM picked p WHERE t.order_id = p.order_id
            """,
            {"days": days, "seed": str(seed_value), "cut": int(share * 10000)},
        )
        payments = cur.rowcount
        cur.execute(
            """
            UPDATE shop.customers c
               SET created_at = now() - make_interval(days => %(days)s + 400),
                   updated_at = now() - make_interval(days => %(days)s + 400)
             WHERE NOT EXISTS (SELECT 1 FROM shop.orders o WHERE o.customer_id = c.customer_id
                               AND o.created_at > now() - make_interval(days => %(days)s))
            """,
            {"days": days},
        )
        customers = cur.rowcount
        cur.execute("SELECT count(*) FROM shop.orders WHERE created_at < now() - make_interval(days => %s)", (days,))
        (orders,) = cur.fetchone()
    return {"aged_orders": orders, "aged_payments": payments, "aged_customers": customers, "days": days}


def main(argv=None) -> int:
    p = argparse.ArgumentParser(prog="generator")
    sub = p.add_subparsers(dest="cmd", required=True)
    s = sub.add_parser("seed")
    s.add_argument("--seed", type=int, default=42)
    s.add_argument("--customers", type=int, default=2000)
    s.add_argument("--orders", type=int, default=20000)
    s.add_argument("--window-days", type=int, default=90)
    s.add_argument("--anchor", help="ISO timestamp; default now (UTC, minute)")
    st = sub.add_parser("stream")
    st.add_argument("--rate", type=float, default=50)
    st.add_argument("--duration", type=float, default=60)
    st.add_argument("--seed", type=int, default=42)
    a = sub.add_parser("age")
    a.add_argument("--share", type=float, default=0.08)
    a.add_argument("--days", type=int, default=900)
    a.add_argument("--seed", type=int, default=42)
    sub.add_parser("fingerprint")
    args = p.parse_args(argv)

    # autocommit: every generator transaction is explicit (conn.transaction())
    # and commits on its own, like an OLTP client; seed commits once.
    with psycopg.connect(settings().source_dsn, autocommit=args.cmd != "seed") as conn:
        if args.cmd == "seed":
            anchor = (datetime.fromisoformat(args.anchor) if args.anchor
                      else datetime.now(timezone.utc).replace(second=0, microsecond=0))
            t0 = time.monotonic()
            out = seed(conn, args.seed, args.customers, args.orders, anchor, args.window_days)
            out["seconds"] = round(time.monotonic() - t0, 2)
        elif args.cmd == "stream":
            out = stream(conn, args.rate, args.duration, args.seed)
        elif args.cmd == "age":
            out = age(conn, args.share, args.days, args.seed)
        else:
            out = {"fingerprint": fingerprint(conn)}
    print(json.dumps(out, default=str))
    return 0


if __name__ == "__main__":
    sys.exit(main())
