"""CDC lag: source commit -> row visible in a warehouse query.

    python -m dataplatform.bench.cdc_lag --probes 300 --load-rate 50 --out /evidence/cdc-lag

While a background generator drives OLTP traffic (--load-rate tx/s), a
probe inserts one order per iteration in its own transaction, takes the
wall-clock time when COMMIT returns, then polls the warehouse query
`SELECT count(*) FROM raw.orders WHERE order_id = ?` (DuckDB over the
lake on MinIO, the same views dbt's staging builds on) every --poll-ms
until the row is visible. lag = visible - commit, same host clock.
The query's own cost is included (that is what "visible" means).
Also reported, for every change row landed during the run: the sink-side
lag from PostgreSQL commit (source.ts_ms) to parquet landing (_landed_at_ms).
"""
from __future__ import annotations

import argparse
import json
import random
import statistics
import sys
import threading
import time
from datetime import datetime, timezone

import psycopg

from dataplatform.config import settings
from dataplatform.source import generator
from dataplatform.warehouse.duck import connect, init_raw


def pct(xs: list[float], p: float) -> float:
    xs = sorted(xs)
    k = (len(xs) - 1) * p / 100
    lo, hi = int(k), min(int(k) + 1, len(xs) - 1)
    return xs[lo] + (xs[hi] - xs[lo]) * (k - lo)


def summary(xs: list[float]) -> dict:
    return {"n": len(xs), "min": round(min(xs), 3), "p50": round(pct(xs, 50), 3), "p95": round(pct(xs, 95), 3),
            "p99": round(pct(xs, 99), 3), "max": round(max(xs), 3), "mean": round(statistics.mean(xs), 3)}


def main(argv=None) -> int:
    p = argparse.ArgumentParser()
    p.add_argument("--probes", type=int, default=300)
    p.add_argument("--load-rate", type=float, default=50)
    p.add_argument("--poll-ms", type=int, default=50)
    p.add_argument("--timeout", type=float, default=60)
    p.add_argument("--out", default="/tmp/cdc-lag")
    a = p.parse_args(argv)
    s = settings()

    stop = threading.Event()
    load_result = {}

    def load():
        with psycopg.connect(s.source_dsn, autocommit=True) as c:
            load_result.update(generator.stream(c, a.load_rate, 10 ** 9, 7, stop_flag=stop))

    th = threading.Thread(target=load, daemon=True)
    th.start()

    duck = connect(":memory:")
    for setting in ("SET enable_external_file_cache = true", "SET parquet_metadata_cache = true"):
        try:
            duck.execute(setting)
        except Exception:  # noqa: BLE001 - optional optimizations
            pass
    init_raw(duck)
    rng = random.Random(99)
    lags, query_ms, started = [], [], datetime.now(timezone.utc)
    t_start_ms = int(time.time() * 1000)
    with psycopg.connect(s.source_dsn, autocommit=True) as conn:
        for i in range(a.probes):
            with conn.transaction(), conn.cursor() as cur:
                cur.execute("SELECT customer_id, email, full_name, phone, country, segment, created_at, updated_at "
                            "FROM shop.customers ORDER BY customer_id LIMIT 1 OFFSET %s", (rng.randrange(1000),))
                c = dict(zip(generator.COLS["customers"], cur.fetchone()))
                cur.execute("SELECT max(order_id) + 1 FROM shop.orders")
                (oid,) = cur.fetchone()
                oid += 50_000_000  # probe id space, never collides with the load generator
                o, pay = generator.make_order(rng, oid, c, datetime.now(timezone.utc))
                generator._insert(cur, "orders", [o])
            t_commit = time.time()
            while True:
                q0 = time.time()
                n = duck.execute("SELECT count(*) FROM raw.orders WHERE order_id = ?", [oid]).fetchone()[0]
                query_ms.append((time.time() - q0) * 1000)
                if n:
                    lags.append(time.time() - t_commit)
                    break
                if time.time() - t_commit > a.timeout:
                    raise TimeoutError(f"probe {oid} not visible after {a.timeout}s")
                time.sleep(a.poll_ms / 1000)
    stop.set()
    th.join(timeout=10)
    t_end_ms = int(time.time() * 1000)
    sink = [r[0] / 1000 for r in duck.execute(
        "SELECT _landed_at_ms - _source_ts_ms FROM raw.orders WHERE NOT _snapshot AND _source_ts_ms BETWEEN ? AND ? "
        "UNION ALL SELECT _landed_at_ms - _source_ts_ms FROM raw.payments WHERE NOT _snapshot "
        "AND _source_ts_ms BETWEEN ? AND ?", [t_start_ms, t_end_ms, t_start_ms, t_end_ms]).fetchall()]
    files = duck.execute("SELECT count(DISTINCT filename) FROM read_parquet(?, filename = true)",
                         [f"s3://{s.lake_bucket}/raw/orders/*/*.parquet"]).fetchone()[0]
    out = {
        "measured_at": started.isoformat(), "duration_s": round((t_end_ms - t_start_ms) / 1000, 1),
        "config": {"probes": a.probes, "load_rate_tx_per_s": a.load_rate, "poll_ms": a.poll_ms,
                   "sink_flush_ms": "FLUSH_MS (default 500)", "debezium_poll_interval_ms": 100},
        "background_load": load_result,
        "commit_to_warehouse_visible_s": summary(lags),
        "warehouse_poll_query_ms": summary(query_ms),
        "sink_commit_to_landed_s (all change rows in window)": summary(sink) if sink else None,
        "lake_files_orders_at_end": files,
    }
    with open(a.out + ".json", "w") as f:
        json.dump(out, f, indent=2)
    print(json.dumps(out, indent=2))
    return 0


if __name__ == "__main__":
    sys.exit(main())
