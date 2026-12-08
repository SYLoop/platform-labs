"""PostgreSQL target for the activation sync.

Credentials come from SOURCE_DSN (environment or a file the caller loaded).
Nothing in this module puts a password on a command line.
"""
from __future__ import annotations

import json
from datetime import datetime, timezone
from decimal import Decimal
from pathlib import Path

import duckdb
import psycopg
from psycopg.types.json import Json

from dataplatform.governance.catalog import Catalog
from dataplatform.reverse_etl.sync import load_spec, run_sync

SCHEMA = Path(__file__).parent / "schema.sql"
_COLUMNS = ("customer_id", "segment", "risk_flag", "max_risk_score", "lifetime_orders",
            "lifetime_captured", "failed_payments", "updated_at")


def ensure_schema(conn) -> None:
    conn.execute(SCHEMA.read_text())
    conn.commit()


def load_mart(con: duckdb.DuckDBPyConnection, relation: str, columns: list[str]) -> list[dict]:
    if not all(part.replace("_", "").isalnum() for part in relation.split(".")):
        raise ValueError(f"refusing mart relation {relation}")
    quoted = ", ".join(columns)
    cur = con.execute(f"SELECT {quoted} FROM {relation}")
    names = [d[0] for d in cur.description]
    return [dict(zip(names, row)) for row in cur.fetchall()]


def existing_hashes(conn, spec: dict) -> dict:
    rows = conn.execute(
        f"SELECT {spec['key']}, content_hash FROM {spec['target_schema']}.{spec['target_table']}"
    ).fetchall()
    found = {row[0]: row[1] for row in rows}
    # A rejected row is already recorded. A re-run skips it instead of quarantining it again.
    for row in conn.execute("SELECT customer_id, content_hash FROM product.sync_quarantine").fetchall():
        found.setdefault(row[0], row[1])
    return found


def watermark(conn, mart: str):
    row = conn.execute("SELECT watermark FROM product.sync_state WHERE mart = %s", (mart,)).fetchone()
    return None if row is None else row[0]


def apply_batch(conn, plans: list[dict], run_id: str, mart_run_id: str) -> None:
    """One transaction per batch. A bad row rolls back to its savepoint and is quarantined."""
    with conn.transaction():
        for plan in plans:
            if plan["action"] == "skip":
                continue
            if plan["action"] == "quarantine":
                _quarantine(conn, run_id, plan)
                continue
            try:
                with conn.transaction():
                    _upsert(conn, plan, mart_run_id)
            except Exception as exc:  # noqa: BLE001 - the row is quarantined, the batch continues
                _quarantine(conn, run_id, plan, error=f"{type(exc).__name__}: {exc}")


def _upsert(conn, plan: dict, mart_run_id: str) -> None:
    row = plan["row"]
    conn.execute(
        """
        INSERT INTO product.account_risk (
            customer_id, segment, risk_flag, max_risk_score, lifetime_orders,
            lifetime_captured, failed_payments, updated_at, content_hash, synced_at, mart_run_id)
        VALUES (%s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s)
        ON CONFLICT (customer_id) DO UPDATE SET
            segment = EXCLUDED.segment,
            risk_flag = EXCLUDED.risk_flag,
            max_risk_score = EXCLUDED.max_risk_score,
            lifetime_orders = EXCLUDED.lifetime_orders,
            lifetime_captured = EXCLUDED.lifetime_captured,
            failed_payments = EXCLUDED.failed_payments,
            updated_at = EXCLUDED.updated_at,
            content_hash = EXCLUDED.content_hash,
            synced_at = EXCLUDED.synced_at,
            mart_run_id = EXCLUDED.mart_run_id
        """,
        (row["customer_id"], row["segment"], row["risk_flag"], row["max_risk_score"],
         row["lifetime_orders"], row["lifetime_captured"], row["failed_payments"],
         row["updated_at"], plan["hash"], datetime.now(timezone.utc), mart_run_id),
    )


def _quarantine(conn, run_id: str, plan: dict, error: str | None = None) -> None:
    conn.execute(
        "INSERT INTO product.sync_quarantine (run_id, customer_id, payload, content_hash, error) "
        "VALUES (%s, %s, %s, %s, %s)",
        (run_id, plan["key"], Json({k: _jsonable(v) for k, v in plan["row"].items()}),
         plan["hash"], error or plan["reason"]),
    )


def _jsonable(value):
    if isinstance(value, datetime):
        return value.isoformat()
    if isinstance(value, Decimal):
        return format(value, "f")
    return value


def store_report(conn, report: dict, spec: dict) -> None:
    conn.execute(
        """
        INSERT INTO product.sync_run (
            run_id, mart, mode, status, mart_run_id, rows_read, rows_inserted, rows_updated,
            rows_skipped, rows_quarantined, started_at, finished_at, report)
        VALUES (%s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s)
        """,
        (report["run_id"], report["mart"], report["mode"], report["status"], report["mart_run_id"],
         report["rows_read"], report["rows_inserted"], report["rows_updated"], report["rows_skipped"],
         report["rows_quarantined"], datetime.now(timezone.utc), datetime.now(timezone.utc),
         Json(json.loads(json.dumps(report, default=str)))),
    )
    if report["status"] == "ok" and report["mode"] == "apply":
        conn.execute(
            """
            INSERT INTO product.sync_state (mart, watermark, last_run_id, last_status)
            VALUES (%s, %s, %s, %s)
            ON CONFLICT (mart) DO UPDATE SET
                watermark = EXCLUDED.watermark, last_run_id = EXCLUDED.last_run_id, last_status = EXCLUDED.last_status
            """,
            (spec["mart"], report.get("watermark"), report["run_id"], report["status"]),
        )
    conn.commit()


def fetch_activation(customer_id: int, dsn: str) -> dict | None:
    with psycopg.connect(dsn) as conn:
        cur = conn.execute(
            """
            SELECT customer_id, segment, risk_flag, max_risk_score, lifetime_orders,
                   lifetime_captured, failed_payments, updated_at, mart_run_id
            FROM product.account_risk WHERE customer_id = %s
            """,
            (customer_id,),
        )
        row = cur.fetchone()
        if row is None:
            return None
        names = [d.name for d in cur.description]
        out = dict(zip(names, row))
        if isinstance(out["lifetime_captured"], object) and hasattr(out["lifetime_captured"], "to_eng_string"):
            pass
        out["lifetime_captured"] = str(out["lifetime_captured"])
        if isinstance(out["updated_at"], datetime):
            out["updated_at"] = out["updated_at"].isoformat()
        return out


def enqueue(dsn: str, mode: str, mart_run_id: str) -> dict:
    spec = load_spec()
    request_id = f"req-{datetime.now(timezone.utc).strftime('%Y%m%dT%H%M%SZ')}-{os_hex()}"
    with psycopg.connect(dsn) as conn:
        ensure_schema(conn)
        conn.execute(
            "INSERT INTO product.sync_request (request_id, mart, mode, status) VALUES (%s, %s, %s, 'queued')",
            (request_id, spec["mart"], mode),
        )
        conn.commit()
    return {"request_id": request_id, "status": "queued", "mode": mode, "mart_run_id": mart_run_id}


def os_hex() -> str:
    import uuid
    return uuid.uuid4().hex[:8]


def drain(dsn: str, mart_db: duckdb.DuckDBPyConnection) -> list[dict]:
    """Run every queued request. An empty queue is a successful no-op."""
    spec = load_spec()
    with psycopg.connect(dsn) as conn:
        ensure_schema(conn)
        queued = conn.execute(
            "SELECT request_id, mode FROM product.sync_request WHERE status = 'queued' ORDER BY created_at"
        ).fetchall()
    reports = []
    for request_id, mode in queued:
        report = sync_database(dsn=dsn, mart_db=mart_db, mode=mode, mart_run_id=request_id)
        with psycopg.connect(dsn) as conn:
            conn.execute("UPDATE product.sync_request SET status = %s WHERE request_id = %s",
                         (report["status"], request_id))
            conn.commit()
        reports.append(report)
    if not queued:
        reports.append({"status": "ok", "drained": 0, "mart": spec["mart"]})
    return reports


def sync_database(*, dsn: str, mart_db: duckdb.DuckDBPyConnection, mode: str, mart_run_id: str,
                  catalog: Catalog | None = None, spec: dict | None = None) -> dict:
    spec = spec or load_spec()
    catalog = catalog or Catalog.load()
    with psycopg.connect(dsn) as conn:
        ensure_schema(conn)
        try:
            rows = load_mart(mart_db, spec["mart_relation"], spec["columns"])
        except duckdb.CatalogException:
            # A serving extract has the mart table in main, not in schema marts.
            rows = load_mart(mart_db, spec["mart"], spec["columns"])
        current = existing_hashes(conn, spec)
        mark = watermark(conn, spec["mart"])

        def _apply(plans, run_id, run_mart):
            apply_batch(conn, plans, run_id, run_mart)

        report = run_sync(rows=rows, mode=mode, catalog=catalog, spec=spec, existing=current,
                          apply_batch=_apply if mode == "apply" else None, mart_run_id=mart_run_id, watermark=mark)
        store_report(conn, report, spec)
        return report
