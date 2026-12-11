"""Load the commerce change log into Snowflake RAW (phase 2).

    python -m dataplatform.warehouse.snowflake_load [--seed 42] [--customers 2000] [--orders 20000]
                                                    [--updates 0.05] [--deletes 20] [--out /tmp/rtdp-parquet]

Builds the same seeded rows as `dataplatform.source.generator seed`, shaped
like the lake's CDC change log (one row per Debezium change event: the
snapshot read `r`, then status updates `u` and a few deletes `d` with higher
LSNs and Kafka offsets), writes one parquet file per table, PUTs it to the
table stage and COPYs it into RAW.<TABLE> with MATCH_BY_COLUMN_NAME. The
dbt staging models then rebuild current state with the same latest-change-
wins rule as on DuckDB.

This is a batch load of the change log, not the Kafka Connect Snowpipe
Streaming sink (`snowflake/commerce-snowflake-sink.json`), which would need
the full CDC stack running.

Connection (env): SNOWFLAKE_ACCOUNT, SNOWFLAKE_USER, and either
SNOWFLAKE_PRIVATE_KEY_PATH or SNOWFLAKE_PASSWORD. Role RTDP_LOADER,
warehouse RTDP_WH, database RTDP.
"""
from __future__ import annotations

import argparse
import json
import os
import random
from datetime import datetime, timedelta, timezone
from decimal import Decimal
from pathlib import Path

from dataplatform.source.generator import COLS, make_customer, make_order

DDL = {
    "customers": "customer_id NUMBER(19,0), email STRING, full_name STRING, phone STRING, country STRING, "
                 "segment STRING, created_at TIMESTAMP_TZ, updated_at TIMESTAMP_TZ",
    "orders": "order_id NUMBER(19,0), customer_id NUMBER(19,0), status STRING, currency STRING, "
              "total_amount NUMBER(12,2), created_at TIMESTAMP_TZ, updated_at TIMESTAMP_TZ",
    "payments": "payment_id NUMBER(19,0), order_id NUMBER(19,0), method STRING, card_last4 STRING, "
                "amount NUMBER(12,2), status STRING, risk_score NUMBER(5,0), created_at TIMESTAMP_TZ, "
                "updated_at TIMESTAMP_TZ",
}
CDC_DDL = ("_op STRING, _lsn NUMBER(19,0), _tx_id NUMBER(19,0), _snapshot BOOLEAN, _kafka_partition NUMBER(10,0), "
           "_kafka_offset NUMBER(19,0), _landed_at_ms NUMBER(19,0), _source_ts_ms NUMBER(19,0), date DATE")


def build_change_log(seed: int, customers: int, orders: int, update_share: float, deletes: int,
                     anchor: datetime, window_days: int = 90) -> dict[str, list[dict]]:
    rng = random.Random(seed)
    span = window_days * 86400
    cust = [make_customer(rng, cid, anchor - timedelta(seconds=rng.randrange(span))) for cid in range(1, customers + 1)]
    ords, pays = [], []
    for oid in range(1, orders + 1):
        c = cust[rng.randrange(customers)]
        ts = max(c["created_at"], anchor - timedelta(seconds=rng.randrange(span)))
        o, p = make_order(rng, oid, c, ts)
        ords.append(o)
        pays.append(p)

    log: dict[str, list[dict]] = {"customers": [], "orders": [], "payments": []}
    lsn = 1000
    offsets = {t: 0 for t in log}

    def emit(table: str, row: dict, op: str, snapshot: bool, when: datetime) -> None:
        nonlocal lsn
        lsn += 1
        offsets[table] += 1
        ms = int(when.timestamp() * 1000)
        rec = {k: row[k] for k in COLS[table]}
        rec.update({"_op": op, "_lsn": lsn, "_tx_id": lsn // 3, "_snapshot": snapshot, "_kafka_partition": 0,
                    "_kafka_offset": offsets[table], "_landed_at_ms": ms + 400, "_source_ts_ms": ms,
                    "date": when.date()})
        log[table].append(rec)

    snap = anchor - timedelta(minutes=30)
    for table, rows in (("customers", cust), ("orders", ords), ("payments", pays)):
        for r in rows:
            emit(table, r, "r", True, snap)
    # Later changes: order status moves (paid -> shipped) and a few deletes.
    upd = rng.sample(range(orders), int(orders * update_share))
    for i in upd:
        o = dict(ords[i])
        if o["status"] != "paid":
            continue
        when = anchor - timedelta(minutes=rng.randrange(1, 25))
        o.update(status="shipped", updated_at=when)
        emit("orders", o, "u", False, when)
    # shop.payments references shop.orders, so the source deletes the
    # payment first; the change log carries both deletes in that order.
    for i in rng.sample(range(orders), deletes):
        when = anchor - timedelta(minutes=rng.randrange(1, 25))
        emit("payments", pays[i], "d", False, when)
        emit("orders", ords[i], "d", False, when)
    return log


def write_parquet(log: dict[str, list[dict]], out: Path) -> dict[str, Path]:
    import pyarrow as pa
    import pyarrow.parquet as pq

    out.mkdir(parents=True, exist_ok=True)
    paths = {}
    for table, rows in log.items():
        cols = {k: [r[k] for r in rows] for k in rows[0]}
        for k, v in cols.items():
            if v and isinstance(next((x for x in v if x is not None), None), Decimal):
                cols[k] = pa.array(v, type=pa.decimal128(12, 2))
        path = out / f"{table}.parquet"
        pq.write_table(pa.table(cols), path)
        paths[table] = path
    return paths


def connect(role: str):
    import snowflake.connector as sc

    kw = dict(account=os.environ["SNOWFLAKE_ACCOUNT"], user=os.environ["SNOWFLAKE_USER"], role=role,
              warehouse="RTDP_WH", database="RTDP", login_timeout=30)
    key = os.environ.get("SNOWFLAKE_PRIVATE_KEY_PATH", "")
    if key:
        kw["private_key_file"] = key
    else:
        kw["password"] = os.environ["SNOWFLAKE_PASSWORD"]
    return sc.connect(**kw)


def load(paths: dict[str, Path]) -> dict:
    result = {}
    with connect("RTDP_LOADER") as con:
        cur = con.cursor()
        cur.execute("USE SECONDARY ROLES NONE")  # act with the loader role only
        cur.execute("USE SCHEMA RTDP.RAW")
        cur.execute("CREATE FILE FORMAT IF NOT EXISTS parquet_ff TYPE = PARQUET USE_LOGICAL_TYPE = TRUE")
        for table, path in paths.items():
            t = table.upper()
            # IF NOT EXISTS + TRUNCATE, not CREATE OR REPLACE: a replaced table
            # loses the masking policies and tags applied by governance.sql.
            cur.execute(f"CREATE TABLE IF NOT EXISTS {t} ({DDL[table]}, {CDC_DDL})")
            cur.execute(f"TRUNCATE TABLE {t}")
            cur.execute(f"PUT 'file://{path}' @%{t} OVERWRITE = TRUE AUTO_COMPRESS = FALSE")
            cur.execute(f"COPY INTO {t} FROM @%{t} FILE_FORMAT = (FORMAT_NAME = parquet_ff) "
                        "MATCH_BY_COLUMN_NAME = CASE_INSENSITIVE PURGE = TRUE")
            copy = cur.fetchall()
            cur.execute(f"SELECT _op, COUNT(*) FROM {t} GROUP BY 1 ORDER BY 1")
            result[table] = {"copy": [(r[0], r[1], r[3]) for r in copy], "rows_by_op": dict(cur.fetchall())}
    return result


def main(argv=None) -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--seed", type=int, default=42)
    ap.add_argument("--customers", type=int, default=2000)
    ap.add_argument("--orders", type=int, default=20000)
    ap.add_argument("--updates", type=float, default=0.05)
    ap.add_argument("--deletes", type=int, default=20)
    ap.add_argument("--out", default="/tmp/rtdp-parquet")
    a = ap.parse_args(argv)
    anchor = datetime.now(timezone.utc).replace(second=0, microsecond=0)
    log = build_change_log(a.seed, a.customers, a.orders, a.updates, a.deletes, anchor)
    paths = write_parquet(log, Path(a.out))
    print(json.dumps(load(paths), indent=1, default=str))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
