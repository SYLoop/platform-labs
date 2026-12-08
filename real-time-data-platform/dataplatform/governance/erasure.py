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
import os
import sys

import psycopg

from pathlib import Path

from dataplatform.config import settings
from dataplatform.governance import lake_files, ops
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
            "lake (s3://%s zones raw, landing, curated, marts)" % s.lake_bucket: {n: {"files_rewritten": len(v),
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
    bucket = s.lake_bucket
    for label, glob, pred in (
        ("landing raw", f"s3://{bucket}/raw/*/*/*.parquet", f"customer_id = {sid}"),
        ("landing hive", f"s3://{bucket}/landing/table=*/*/*/*.parquet", f"customer_id = {sid}"),
        ("curated current", f"s3://{bucket}/curated/*/*/*.parquet", f"customer_id = {sid}"),
        ("curated compact", f"s3://{bucket}/curated/table=*/*/*.parquet", f"customer_id = {sid}"),
        ("marts", f"s3://{bucket}/marts/*/*/*.parquet", f"customer_id = {sid}"),
    ):
        out.append({"store": "lake", "check": f"{label} files of subject",
                    "remaining": _zone_remaining(lake, glob, pred)})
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


def _zone_remaining(con, glob: str, predicate: str) -> int:
    """0 when the prefix has no files or none of them carry the column."""
    try:
        return con.execute(
            f"SELECT count(*) FROM read_parquet('{glob}', hive_partitioning = true, union_by_name = true) "
            f"WHERE {predicate}").fetchone()[0]
    except Exception as exc:  # noqa: BLE001
        text = str(exc).lower()
        if "no files found" in text or "does not exist" in text or "binder" in text or "not found" in text:
            return 0
        raise


def run_local(subject: int, request_id: str, lake_root: str, warehouse_path: str) -> dict:
    """Erase one subject from PostgreSQL, a filesystem lake, and a DuckDB file.

    This is the base erasure job's lake step without waiting for Debezium.
    CDC is not running. The lake files are the copy of record.
    """
    s = settings()
    cat = Catalog.load()
    rid = ops.run_id("erasure")
    started = ops.now_iso()
    root = Path(lake_root)
    sid = int(subject)
    with psycopg.connect(s.source_dsn) as conn:
        with conn.transaction(), conn.cursor() as cur:
            cur.execute("SELECT order_id FROM shop.orders WHERE customer_id = %s", (sid,))
            order_ids = [r[0] for r in cur.fetchall()]
            cur.execute("DELETE FROM shop.payments WHERE order_id = ANY(%s) RETURNING payment_id", (order_ids,))
            payment_ids = [r[0] for r in cur.fetchall()]
            cur.execute("DELETE FROM shop.orders WHERE customer_id = %s", (sid,))
            cur.execute("DELETE FROM shop.customers WHERE customer_id = %s", (sid,))
            customers = cur.rowcount
    if customers == 0:
        raise SystemExit(f"subject {subject} not found in source")
    lake_changes = lake_files.rewrite_tree(root, f"customer_id = {sid}")
    if order_ids:
        lake_changes += lake_files.rewrite_tree(root, "order_id IN (" + ", ".join(str(int(i)) for i in order_ids) + ")")
    warehouse_deleted = _delete_warehouse_subject(warehouse_path, sid, order_ids)
    verification = _verify_local(sid, order_ids, root, warehouse_path)
    report = {
        "title": "Erasure (right to be forgotten) run evidence", "kind": "erasure", "run_id": rid,
        "started_at": started, "finished_at": ops.now_iso(), "catalog_sha256": cat.sha256,
        "request": {"request_id": request_id, "subject_table": "customers",
                    "subject_fingerprint": ops.fingerprint(sid),
                    "scope": "source, filesystem lake zones, warehouse file"},
        "actions": {
            "source (PostgreSQL commerce.shop)": {"deleted": {"customers": customers, "orders": len(order_ids),
                                                               "payments": len(payment_ids)}},
            "lake (filesystem)": lake_changes,
            "warehouse": warehouse_deleted,
        },
        "verification": verification,
        "verified": all(v["remaining"] == 0 for v in verification),
        "notes": [
            "Filesystem lake: MinIO was not used for this run. Prefixes are the layout standard's relative paths.",
            "CDC was not running, so this run does not wait for a Debezium transaction.",
            "The report identifies the subject only by a salted SHA-256 fingerprint.",
        ],
    }
    evidence = os.environ.get("EVIDENCE_DIR")
    report["evidence"] = {}
    if evidence:
        Path(evidence).mkdir(parents=True, exist_ok=True)
        body = json.dumps(report, indent=2, default=str)
        Path(evidence, f"{rid}.json").write_text(body)
        report["evidence"] = {"dir": evidence}
    return report


def _delete_warehouse_subject(path: str, subject: int, order_ids: list[int]) -> list[dict]:
    import duckdb
    con = duckdb.connect(path)
    deleted = []
    tables = con.execute(
        "SELECT table_schema, table_name FROM information_schema.columns WHERE column_name = 'customer_id' "
        "AND table_schema NOT IN ('information_schema')").fetchall()
    seen = set()
    for schema, table in tables:
        if (schema, table) in seen:
            continue
        seen.add((schema, table))
        kind = con.execute(
            "SELECT table_type FROM information_schema.tables WHERE table_schema = ? AND table_name = ?",
            [schema, table]).fetchone()
        if not kind or kind[0] != "BASE TABLE":
            continue
        before = con.execute(
            f'SELECT count(*) FROM "{schema}"."{table}" WHERE customer_id = {int(subject)}').fetchone()[0]
        con.execute(f'DELETE FROM "{schema}"."{table}" WHERE customer_id = {int(subject)}')
        deleted.append({"relation": f"{schema}.{table}", "deleted_rows": before})
    if order_ids:
        pay_tables = con.execute(
            "SELECT table_schema, table_name FROM information_schema.columns "
            "WHERE column_name = 'order_id' AND table_schema NOT IN ('information_schema')").fetchall()
        ids = ", ".join(str(int(i)) for i in order_ids)
        for schema, table in pay_tables:
            kind = con.execute(
                "SELECT table_type FROM information_schema.tables WHERE table_schema = ? AND table_name = ?",
                [schema, table]).fetchone()
            if not kind or kind[0] != "BASE TABLE":
                continue
            before = con.execute(
                f'SELECT count(*) FROM "{schema}"."{table}" WHERE order_id IN ({ids})').fetchone()[0]
            con.execute(f'DELETE FROM "{schema}"."{table}" WHERE order_id IN ({ids})')
            deleted.append({"relation": f"{schema}.{table} by order_id", "deleted_rows": before})
    con.close()
    return deleted


def _verify_local(subject: int, order_ids: list[int], root: Path, warehouse_path: str) -> list[dict]:
    s = settings()
    sid = int(subject)
    out = []
    with psycopg.connect(s.source_dsn) as conn:
        for table, pred, params in (
            ("customers", "customer_id = %s", (sid,)),
            ("orders", "customer_id = %s", (sid,)),
            ("payments", "order_id = ANY(%s)", (order_ids or [0],)),
        ):
            out.append({"store": "source", "check": f"shop.{table} rows of subject",
                        "remaining": conn.execute(f"SELECT count(*) FROM shop.{table} WHERE {pred}", params).fetchone()[0]})
    out.append({"store": "lake", "check": "filesystem parquet customer_id = subject",
                "remaining": lake_files.count_tree(root, f"customer_id = {sid}")})
    if order_ids:
        out.append({"store": "lake", "check": "filesystem parquet subject's order_id",
                    "remaining": lake_files.count_tree(
                        root, "order_id IN (" + ", ".join(str(int(i)) for i in order_ids) + ")")})
    import duckdb
    wh = duckdb.connect(warehouse_path, read_only=True)
    tables = wh.execute(
        "SELECT table_schema, table_name FROM information_schema.columns WHERE column_name = 'customer_id' "
        "AND table_schema NOT IN ('information_schema')").fetchall()
    seen = set()
    for schema, table in tables:
        if (schema, table) in seen:
            continue
        seen.add((schema, table))
        out.append({"store": "warehouse", "check": f"{schema}.{table} WHERE customer_id = subject",
                    "remaining": wh.execute(f'SELECT count(*) FROM "{schema}"."{table}" WHERE customer_id = {sid}').fetchone()[0]})
    wh.close()
    return out


def main(argv=None) -> int:
    p = argparse.ArgumentParser()
    p.add_argument("--subject", type=int, required=True)
    p.add_argument("--request-id", default="REQ-UNSET")
    p.add_argument("--lake-root", default="", help="filesystem lake; skips CDC and MinIO")
    p.add_argument("--warehouse", default="", help="DuckDB file, required with --lake-root")
    a = p.parse_args(argv)
    if a.lake_root:
        if not a.warehouse:
            print("--warehouse is required with --lake-root", file=sys.stderr)
            return 2
        report = run_local(a.subject, a.request_id, a.lake_root, a.warehouse)
    else:
        report = run(a.subject, a.request_id)
    print(json.dumps({k: report[k] for k in ("run_id", "verified", "verification", "evidence")}, indent=2))
    return 0 if report["verified"] else 1


if __name__ == "__main__":
    sys.exit(main())
