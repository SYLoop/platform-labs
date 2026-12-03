"""Retention run: apply every table's retention rule from the catalog to
the source, the lake and the warehouse, verify, and emit evidence.

    python -m dataplatform.governance.retention [--dry-run]

Order: payments -> orders (delete, FK order) -> customers (anonymize).
Steps: (1) one source transaction applies all rules and records the
affected keys; (2) wait until CDC has landed that transaction in the lake;
(3) rewrite lake files without the expired change records (deleted keys:
every record; anonymized keys: every record older than the anonymizing
change); (4) rebuild warehouse + governed serving files; (5) verify zero
remaining rows per store; (6) JSON + markdown evidence.
"""
from __future__ import annotations

import argparse
import json
import sys

import psycopg

from dataplatform.config import settings
from dataplatform.governance import ops
from dataplatform.governance.catalog import Catalog


def _ids(xs) -> str:
    return "[" + ",".join(str(int(x)) for x in xs) + "]::BIGINT[]" if xs else "[]::BIGINT[]"


def anonymize_set_clause(cat: Catalog, table: str) -> str:
    sets = []
    for col in cat.pii_columns(table):
        spec = cat.tables[table]["columns"][col]
        if spec.get("mask") == "email":
            sets.append(f"{col} = 'erased+' || {cat.tables[table]['primary_key']} || '@invalid'")
        else:
            sets.append(f"{col} = '[anonymized]'")
    return ", ".join(sets)


def run(dry_run: bool = False) -> dict:
    s = settings()
    cat = Catalog.load()
    t = cat.tables
    rid = ops.run_id("retention")
    started = ops.now_iso()
    rules, keys = [], {}
    with psycopg.connect(s.source_dsn) as conn:
        with conn.transaction(), conn.cursor() as cur:
            cur.execute("SELECT txid_current(), now()")
            tx_id, db_now = cur.fetchone()
            cut = {}
            for name in ("payments", "orders", "customers"):
                r = t[name]["retention"]
                cur.execute("SELECT now() - make_interval(days => %s)", (r["days"],))
                cut[name] = cur.fetchone()[0]
            cur.execute("SELECT order_id FROM shop.orders WHERE created_at < %s", (cut["orders"],))
            order_ids = [r[0] for r in cur.fetchall()]
            cur.execute("SELECT payment_id FROM shop.payments WHERE created_at < %s OR order_id = ANY(%s)",
                        (cut["payments"], order_ids))
            payment_ids = [r[0] for r in cur.fetchall()]
            anon_col = cat.pii_columns("customers")[0]
            cur.execute(f"SELECT customer_id FROM shop.customers WHERE updated_at < %s "
                        f"AND {anon_col} NOT LIKE 'erased+%%'", (cut["customers"],))
            customer_ids = [r[0] for r in cur.fetchall()]
            if not dry_run:
                cur.execute("DELETE FROM shop.payments WHERE payment_id = ANY(%s)", (payment_ids,))
                cur.execute("DELETE FROM shop.orders WHERE order_id = ANY(%s)", (order_ids,))
                cur.execute(f"UPDATE shop.customers SET {anonymize_set_clause(cat, 'customers')} "
                            "WHERE customer_id = ANY(%s)", (customer_ids,))
            else:
                raise psycopg.Rollback()
    keys = {"payments": payment_ids, "orders": order_ids, "customers": customer_ids}
    for name in ("payments", "orders", "customers"):
        r = t[name]["retention"]
        rules.append({"rule": r["rule"], "table": name, "action": r["action"], "days": r["days"],
                      "time_column": r["time_column"], "cutoff": cut[name].isoformat(), "basis": r["basis"],
                      "source_rows": len(keys[name])})
    if dry_run:
        return {"dry_run": True, "rules": rules}

    landed = ops.wait_for_tx(tx_id, {n: len(k) for n, k in keys.items() if k})
    lake = {}
    if payment_ids:
        lake["payments"] = ops.rewrite_lake("payments", "t.payment_id IN (SELECT id FROM k)",
                                            f"CREATE TABLE k AS SELECT unnest({_ids(payment_ids)}) AS id")
    if order_ids:
        lake["orders"] = ops.rewrite_lake("orders", "t.order_id IN (SELECT id FROM k)",
                                          f"CREATE TABLE k AS SELECT unnest({_ids(order_ids)}) AS id")
    if customer_ids:
        lake["customers"] = ops.rewrite_lake(
            "customers", "EXISTS (SELECT 1 FROM k WHERE k.id = t.customer_id AND t._lsn < k.lsn)",
            f"CREATE TABLE k AS SELECT customer_id AS id, min(_lsn) AS lsn FROM read_parquet("
            f"'s3://{s.lake_bucket}/raw/customers/*/*.parquet', hive_partitioning = false) "
            f"WHERE _tx_id = {tx_id} GROUP BY 1")
    warehouse = ops.rebuild_warehouse()

    pii = cat.pii_columns("customers")[0]
    verification = verify(keys, cut, pii)
    report = {
        "title": "Retention run evidence", "kind": "retention", "run_id": rid,
        "started_at": started, "finished_at": ops.now_iso(), "catalog_sha256": cat.sha256,
        "rules": rules,
        "actions": {
            "source (PostgreSQL commerce.shop)": {"transaction_id": tx_id, "db_time": db_now.isoformat(),
                                                  "deleted": {"payments": len(payment_ids), "orders": len(order_ids)},
                                                  "anonymized": {"customers": len(customer_ids),
                                                                 "columns": cat.pii_columns("customers")},
                                                  "key_fingerprints_sample": {
                                                      n: [ops.fingerprint(x) for x in k[:5]] for n, k in keys.items()}},
            "cdc (Debezium -> Kafka -> lake)": landed,
            "lake (s3://%s/raw)" % s.lake_bucket: {n: {"files_rewritten": len(v),
                                                        "records_dropped": sum(f["rows_dropped"] for f in v),
                                                        "files": v[:20]} for n, v in lake.items()},
            "warehouse (DuckDB + serving files)": warehouse,
        },
        "verification": verification,
        "verified": all(v["remaining"] == 0 for v in verification),
        "notes": [
            "Kafka topics are transport only, retention.ms = 7 days: change records for these keys age out of "
            "Kafka within 7 days of this run; they are not rewritten in place.",
            "Key fingerprints are salted SHA-256 prefixes, so the report itself carries no raw identifiers.",
        ],
    }
    report["evidence"] = ops.write_evidence(report, "retention")
    return report


def verify(keys: dict, cut: dict, pii: str) -> list[dict]:
    s = settings()
    out = []
    with psycopg.connect(s.source_dsn) as conn:
        def q(sql, params=()):
            return conn.execute(sql, params).fetchone()[0]
        out += [
            {"store": "source", "check": "payments with created_at < cutoff",
             "remaining": q("SELECT count(*) FROM shop.payments WHERE created_at < %s", (cut["payments"],))},
            {"store": "source", "check": "orders with created_at < cutoff",
             "remaining": q("SELECT count(*) FROM shop.orders WHERE created_at < %s", (cut["orders"],))},
            {"store": "source", "check": f"customers past window with raw {pii}",
             "remaining": q(f"SELECT count(*) FROM shop.customers WHERE updated_at < %s AND {pii} NOT LIKE 'erased+%%'",
                            (cut["customers"],))},
        ]
    lake = ops.lake_con()
    for table, col in (("payments", "payment_id"), ("orders", "order_id")):
        ids = keys[table]
        out.append({"store": "lake", "check": f"raw.{table} change records for expired keys",
                    "remaining": lake.execute(f"SELECT count(*) FROM raw.{table} WHERE {col} IN "
                                              f"(SELECT unnest({_ids(ids)}))").fetchone()[0] if ids else 0})
    cids = keys["customers"]
    out.append({"store": "lake", "check": f"raw.customers records with raw {pii} for anonymized keys",
                "remaining": lake.execute(f"SELECT count(*) FROM raw.customers WHERE customer_id IN "
                                          f"(SELECT unnest({_ids(cids)})) AND {pii} NOT LIKE 'erased+%'")
                .fetchone()[0] if cids else 0})
    from dataplatform.warehouse.duck import connect
    wh = connect(read_only=True)
    for table, col in (("stg_payments", "payment_id"), ("stg_orders", "order_id")):
        ids = keys[table[4:]]
        out.append({"store": "warehouse", "check": f"staging.{table} expired keys",
                    "remaining": wh.execute(f"SELECT count(*) FROM staging.{table} WHERE {col} IN "
                                            f"(SELECT unnest({_ids(ids)}))").fetchone()[0] if ids else 0})
    out.append({"store": "warehouse", "check": f"marts.mart_customer_risk raw {pii} for anonymized keys",
                "remaining": wh.execute(f"SELECT count(*) FROM marts.mart_customer_risk WHERE customer_id IN "
                                        f"(SELECT unnest({_ids(cids)})) AND {pii} NOT LIKE 'erased+%'")
                .fetchone()[0] if cids else 0})
    wh.close()
    out.append({"store": "serving (admin file)", "check": f"mart_customer_risk raw {pii} for anonymized keys",
                "remaining": ops.serving_count("admin", f"SELECT count(*) FROM {{db}}.mart_customer_risk WHERE "
                                               f"customer_id IN (SELECT unnest({_ids(cids)})) AND "
                                               f"{pii} NOT LIKE 'erased+%'") if cids else 0})
    return out


def main(argv=None) -> int:
    p = argparse.ArgumentParser()
    p.add_argument("--dry-run", action="store_true")
    a = p.parse_args(argv)
    report = run(a.dry_run)
    print(json.dumps(report, indent=2, default=str)[:8000])
    return 0 if a.dry_run or report["verified"] else 1


if __name__ == "__main__":
    sys.exit(main())
