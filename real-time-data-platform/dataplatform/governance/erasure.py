"""Right-to-erasure run for one data subject (a customer): delete the
subject's rows in the source, wait for CDC to land the deletes, remove
every change record of the subject from the lake, rebuild the warehouse
and serving files, verify zero rows remain in source, lake and warehouse,
and emit the evidence report (same format as retention).

    python -m dataplatform.governance.erasure --subject <customer_id> [--request-id REQ-123]

Scope comes from the catalog: tables with `subject_key` are matched on it,
tables with `subject_via` through their parent's keys (payments via orders).
"""
from __future__ import annotations

import argparse
import json
import sys

import psycopg

from dataplatform.config import settings
from dataplatform.governance import ops
from dataplatform.governance.catalog import Catalog
from dataplatform.governance.retention import _ids
from dataplatform.warehouse.duck import connect


def run(subject: int, request_id: str) -> dict:
    s = settings()
    cat = Catalog.load()
    rid = ops.run_id("erasure")
    started = ops.now_iso()
    with psycopg.connect(s.source_dsn) as conn:
        with conn.transaction(), conn.cursor() as cur:
            cur.execute("SELECT txid_current(), now()")
            tx_id, db_now = cur.fetchone()
            cur.execute("SELECT order_id FROM shop.orders WHERE customer_id = %s", (subject,))
            order_ids = [r[0] for r in cur.fetchall()]
            cur.execute("DELETE FROM shop.payments WHERE order_id = ANY(%s) RETURNING payment_id", (order_ids,))
            payment_ids = [r[0] for r in cur.fetchall()]
            cur.execute("DELETE FROM shop.orders WHERE customer_id = %s", (subject,))
            cur.execute("DELETE FROM shop.customers WHERE customer_id = %s", (subject,))
            customers = cur.rowcount
    if customers == 0:
        raise SystemExit(f"subject {subject} not found in source")
    counts = {"customers": customers, "orders": len(order_ids), "payments": len(payment_ids)}
    landed = ops.wait_for_tx(tx_id, {k: v for k, v in counts.items() if v})

    lake = {
        "customers": ops.rewrite_lake("customers", f"t.customer_id = {int(subject)}"),
        "orders": ops.rewrite_lake("orders", f"t.customer_id = {int(subject)}"),
    }
    if order_ids:
        lake["payments"] = ops.rewrite_lake("payments", "t.order_id IN (SELECT id FROM k)",
                                            f"CREATE TABLE k AS SELECT unnest({_ids(order_ids)}) AS id")
    warehouse = ops.rebuild_warehouse()
    verification = verify(subject, order_ids)
    report = {
        "title": "Erasure (right to be forgotten) run evidence", "kind": "erasure", "run_id": rid,
        "started_at": started, "finished_at": ops.now_iso(), "catalog_sha256": cat.sha256,
        "request": {"request_id": request_id, "subject_table": "customers",
                    "subject_fingerprint": ops.fingerprint(subject),
                    "scope": "customers (subject_key), orders (subject_key), payments (subject_via orders)"},
        "actions": {
            "source (PostgreSQL commerce.shop)": {"transaction_id": tx_id, "db_time": db_now.isoformat(),
                                                  "deleted": counts},
            "cdc (Debezium -> Kafka -> lake)": landed,
            "lake (s3://%s/raw)" % s.lake_bucket: {n: {"files_rewritten": len(v),
                                                        "records_dropped": sum(f["rows_dropped"] for f in v),
                                                        "files": v} for n, v in lake.items()},
            "warehouse (DuckDB + serving files)": warehouse,
        },
        "verification": verification,
        "verified": all(v["remaining"] == 0 for v in verification),
        "notes": [
            "Kafka topics are transport only, retention.ms = 7 days: the subject's change records age out of "
            "Kafka within 7 days of this run; they are not rewritten in place.",
            "The report identifies the subject only by a salted SHA-256 fingerprint.",
        ],
    }
    report["evidence"] = ops.write_evidence(report, "erasure")
    return report


def verify(subject: int, order_ids: list[int]) -> list[dict]:
    s = settings()
    sid = int(subject)
    out = []
    with psycopg.connect(s.source_dsn) as conn:
        for table, pred, params in (
            ("customers", "customer_id = %s", (sid,)),
            ("orders", "customer_id = %s", (sid,)),
            ("payments", "order_id = ANY(%s)", (order_ids,)),
        ):
            out.append({"store": "source", "check": f"shop.{table} rows of subject",
                        "remaining": conn.execute(f"SELECT count(*) FROM shop.{table} WHERE {pred}", params).fetchone()[0]})
    lake = ops.lake_con()
    ids = _ids(order_ids)
    for table, pred in (("customers", f"customer_id = {sid}"), ("orders", f"customer_id = {sid}"),
                        ("payments", f"order_id IN (SELECT unnest({ids}))")):
        out.append({"store": "lake", "check": f"raw.{table} change records of subject",
                    "remaining": lake.execute(f"SELECT count(*) FROM raw.{table} WHERE {pred}").fetchone()[0]})
    wh = connect(read_only=True)
    # Every warehouse relation carrying the subject key, found from the catalog of the file itself.
    rels = wh.execute("SELECT table_schema, table_name FROM information_schema.columns "
                      "WHERE column_name = 'customer_id' AND table_schema NOT IN ('raw') "
                      "ORDER BY 1, 2").fetchall()
    for schema, table in rels:
        out.append({"store": "warehouse", "check": f"{schema}.{table} WHERE customer_id = subject",
                    "remaining": wh.execute(f'SELECT count(*) FROM "{schema}"."{table}" WHERE customer_id = {sid}')
                    .fetchone()[0]})
    for schema in ("staging", "gov_admin"):
        out.append({"store": "warehouse", "check": f"{schema}.stg_payments of subject's orders",
                    "remaining": wh.execute(f"SELECT count(*) FROM {schema}.stg_payments WHERE order_id IN "
                                            f"(SELECT unnest({ids}))").fetchone()[0]})
    wh.close()
    for role in ("admin", "analyst", "reader"):
        out.append({"store": f"serving ({role} file)", "check": "mart_customer_risk WHERE customer_id = subject",
                    "remaining": ops.serving_count(role, f"SELECT count(*) FROM {{db}}.mart_customer_risk "
                                                         f"WHERE customer_id = {sid}")})
    return out


def main(argv=None) -> int:
    p = argparse.ArgumentParser()
    p.add_argument("--subject", type=int, required=True)
    p.add_argument("--request-id", default="REQ-UNSET")
    a = p.parse_args(argv)
    report = run(a.subject, a.request_id)
    print(json.dumps({k: report[k] for k in ("run_id", "verified", "verification", "evidence")}, indent=2))
    return 0 if report["verified"] else 1


if __name__ == "__main__":
    sys.exit(main())
