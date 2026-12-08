"""Measured evidence for the reverse-ETL and lakehouse amendment.

Uses local PostgreSQL (SOURCE_DSN) and a filesystem lake (LAKE_FS_ROOT).
No credentials are printed. The DSN is read from the environment.

    SOURCE_DSN=postgresql://rtdp_lab@/commerce \
    python3 scripts/amendment_evidence.py
"""
from __future__ import annotations

import json
import os
import shutil
import subprocess
import sys
import time
import urllib.request
from datetime import datetime, timezone
from pathlib import Path

import duckdb
import yaml

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT))
os.environ.setdefault("CATALOG_PATH", str(ROOT / "catalog" / "classification.yaml"))
os.environ.setdefault("SOURCE_DSN", "postgresql://rtdp_lab@/commerce")
os.environ.setdefault("GOVERNANCE_HASH_SALT", "evidence-salt")
os.environ.setdefault("REVERSE_ETL_ROLE", "activation")

OUT = ROOT / "docs" / "evidence" / "amendment"
WHEN = datetime(2026, 12, 1, 12, tzinfo=timezone.utc)


def _write(path: Path, payload) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    if isinstance(payload, str):
        path.write_text(payload)
    else:
        path.write_text(json.dumps(payload, indent=2, default=str) + "\n")


def _mart(path: Path) -> None:
    if path.exists():
        path.unlink()
    con = duckdb.connect(str(path))
    con.execute("CREATE SCHEMA marts")
    con.execute(
        """
        CREATE TABLE marts.mart_customer_risk (
            customer_id BIGINT, segment VARCHAR, risk_flag VARCHAR, max_risk_score INTEGER,
            lifetime_orders BIGINT, lifetime_captured DECIMAL(14,2), failed_payments BIGINT,
            updated_at TIMESTAMPTZ)
        """)
    rows = [
        (1, "consumer", "high", 95, 2, "40.00", 3, WHEN),
        (2, "smb", "none", 10, 1, "12.00", 0, WHEN),
        (3, "enterprise", "watch", 70, 4, "80.00", 1, WHEN),
        (4, "consumer", "bogus", 1, 1, "1.00", 0, WHEN),
    ]
    con.executemany("INSERT INTO marts.mart_customer_risk VALUES (?,?,?,?,?,?,?,?)", rows)
    con.close()


def _seed_source() -> None:
    import psycopg
    from dataplatform.source.generator import apply_schema
    with psycopg.connect(os.environ["SOURCE_DSN"], autocommit=True) as conn:
        apply_schema(conn)
        conn.execute("DROP SCHEMA IF EXISTS product CASCADE")
        conn.execute("TRUNCATE shop.payments, shop.orders, shop.customers CASCADE")
        conn.execute(
            """
            INSERT INTO shop.customers
                (customer_id, email, full_name, phone, country, segment, created_at, updated_at)
            VALUES
                (1, 'a@example.com', 'Subject One', '5551112222', 'CA', 'consumer', %s, %s),
                (2, 'b@example.com', 'Kept Two', '5553334444', 'CA', 'smb', %s, %s)
            """,
            (WHEN, WHEN, WHEN, WHEN),
        )
        conn.execute(
            """
            INSERT INTO shop.orders
                (order_id, customer_id, status, currency, total_amount, created_at, updated_at)
            VALUES
                (100, 1, 'paid', 'USD', 40.00, %s, %s),
                (200, 2, 'paid', 'USD', 12.00, %s, %s)
            """,
            (WHEN, WHEN, WHEN, WHEN),
        )
        conn.execute(
            """
            INSERT INTO shop.payments
                (payment_id, order_id, method, card_last4, amount, status, risk_score, created_at, updated_at)
            VALUES
                (1000, 100, 'card', '4242', 40.00, 'failed', 95, %s, %s),
                (2000, 200, 'card', '1111', 12.00, 'captured', 10, %s, %s)
            """,
            (WHEN, WHEN, WHEN, WHEN),
        )


def _sync(mode: str, mart_run_id: str, mart: Path, catalog: str | None = None) -> dict:
    from dataplatform.governance.catalog import Catalog
    from dataplatform.reverse_etl import postgres as pg
    env_catalog = os.environ.get("CATALOG_PATH")
    if catalog:
        os.environ["CATALOG_PATH"] = catalog
    con = duckdb.connect(str(mart), read_only=True)
    try:
        report = pg.sync_database(
            dsn=os.environ["SOURCE_DSN"], mart_db=con, mode=mode, mart_run_id=mart_run_id,
            catalog=Catalog.load(catalog) if catalog else None)
    finally:
        con.close()
        if env_catalog:
            os.environ["CATALOG_PATH"] = env_catalog
    if report["status"] == "ok" and not catalog:
        from dataplatform.reverse_etl import lineage
        lineage.emit_sync(mart_run_id, report["run_id"], str(mart))
    return report


def _account_rows() -> list[dict]:
    import psycopg
    with psycopg.connect(os.environ["SOURCE_DSN"]) as conn:
        cur = conn.execute(
            "SELECT customer_id, risk_flag, content_hash FROM product.account_risk ORDER BY customer_id")
        return [{"customer_id": r[0], "risk_flag": r[1], "content_hash": r[2]} for r in cur.fetchall()]


def _api(customer_id: int) -> dict:
    os.environ["API_KEYS"] = "reader:evidence-reader"
    os.environ["WAREHOUSE_PATH"] = "/tmp/rtdp-api-unused.duckdb"
    from dataplatform.api import main as api
    import uvicorn
    config = uvicorn.Config(api.app, host="127.0.0.1", port=18011, log_level="warning")
    server = uvicorn.Server(config)
    import threading
    thread = threading.Thread(target=server.run, daemon=True)
    thread.start()
    deadline = time.time() + 10
    last = None
    while time.time() < deadline:
        try:
            req = urllib.request.Request(
                f"http://127.0.0.1:18011/v1/accounts/{customer_id}/activation",
                headers={"X-API-Key": "evidence-reader"})
            with urllib.request.urlopen(req, timeout=2) as resp:
                body = json.loads(resp.read().decode())
                server.should_exit = True
                return {"status": resp.status, "body": body}
        except Exception as exc:  # noqa: BLE001
            last = str(exc)
            time.sleep(0.2)
    server.should_exit = True
    raise SystemExit(f"activation API did not respond: {last}")


def _pii_catalog(dest: Path) -> None:
    raw = yaml.safe_load((ROOT / "catalog" / "classification.yaml").read_text())
    raw["models"]["mart_customer_risk"]["columns"]["risk_flag"] = {"class": "pii", "mask": "name"}
    dest.write_text(yaml.safe_dump(raw))


def _landing(root: Path) -> None:
    """Hive landing: duplicate payment 1, a delete, and a second date. Snappy."""
    con = duckdb.connect()
    con.execute(
        """
        CREATE TABLE p (
            payment_id BIGINT, order_id BIGINT, method VARCHAR, amount VARCHAR, status VARCHAR,
            risk_score INTEGER, created_at TIMESTAMPTZ, updated_at TIMESTAMPTZ,
            _op VARCHAR, _lsn BIGINT, _kafka_offset BIGINT)
        """)
    rows = [
        (1, 100, "card", "10.00", "captured", 10, WHEN, WHEN, "c", 1, 1),
        (1, 100, "card", "12.00", "captured", 90, WHEN, WHEN, "u", 2, 2),
        (2, 100, "card", "5.00", "failed", 1, WHEN, WHEN, "c", 1, 3),
        (2, 100, "card", "5.00", "failed", 1, WHEN, WHEN, "d", 4, 4),
        (3, 200, "wallet", "7.00", "captured", 3, WHEN, WHEN, "c", 1, 5),
    ]
    con.executemany("INSERT INTO p VALUES (?,?,?,?,?,?,?,?,?,?,?)", rows)
    # Enough repeated status values that the Parquet writer emits a dictionary page.
    con.execute(
        """
        INSERT INTO p
        SELECT 1000 + i, 200, 'card', '1.00',
               CASE WHEN i % 20 = 0 THEN 'failed' ELSE 'captured' END,
               1, TIMESTAMPTZ '2026-12-01 12:00:00+00', TIMESTAMPTZ '2026-12-01 12:00:00+00',
               'c', 1, 1000 + i
        FROM range(500) t(i)
        """)
    parts = [
        ("2026-12-01", "01", "payment_id = 1 AND _lsn = 1"),
        ("2026-12-01", "02", "payment_id = 1 AND _lsn = 2 OR payment_id = 2"),
        ("2026-12-02", "03", "payment_id = 3"),
        ("2026-12-01", "04", "payment_id >= 1000"),
    ]
    for day, hour, pred in parts:
        dest = root / f"table=payments/date={day}/hour={hour}"
        dest.mkdir(parents=True, exist_ok=True)
        con.execute(
            f"COPY (SELECT * FROM p WHERE {pred}) TO '{dest / 'part.parquet'}' (FORMAT parquet, COMPRESSION snappy)")
    con.close()


def _run_compact(landing: Path, curated: Path, run_id: str) -> tuple[int, str]:
    env = os.environ.copy()
    env["SPARK_MASTER"] = "local[2]"
    env["JAVA_HOME"] = env.get("JAVA_HOME", "/usr/lib/jvm/java-21-openjdk-amd64")
    proc = subprocess.run(
        [sys.executable, str(ROOT / "batch-processing/jobs/compact_lake.py"),
         "--landing", str(landing), "--landing-layout", "hive",
         "--curated", str(curated), "--run-id", run_id],
        cwd=str(ROOT), env=env, text=True, capture_output=True)
    line = next((l for l in proc.stdout.splitlines() if l.startswith("RESULT ")), "")
    return proc.returncode, line or proc.stderr[-2000:]


def _erasure_lake(root: Path) -> None:
    con = duckdb.connect()
    for customer, order in ((1, 100), (2, 200)):
        for prefix in (
            f"raw/customers/date=2026-12-01/{customer}.parquet",
            f"landing/table=customers/date=2026-12-01/hour=01/{customer}.parquet",
            f"curated/customers/date=2026-12-01/{customer}.parquet",
            f"curated/table=customers/date=2026-12-01/{customer}.parquet",
            f"marts/mart_customer_risk/run_id=evidence/{customer}.parquet",
        ):
            path = root / prefix
            path.parent.mkdir(parents=True, exist_ok=True)
            con.execute(
                "COPY (SELECT ?::BIGINT AS customer_id, 'consumer' AS segment) "
                f"TO '{path}' (FORMAT parquet, COMPRESSION zstd)",
                [customer])
        pay = root / f"raw/payments/date=2026-12-01/{order}.parquet"
        pay.parent.mkdir(parents=True, exist_ok=True)
        con.execute(
            "COPY (SELECT ?::BIGINT AS payment_id, ?::BIGINT AS order_id, 'card' AS method) "
            f"TO '{pay}' (FORMAT parquet)",
            [order, order])
    con.close()


def main() -> int:
    OUT.mkdir(parents=True, exist_ok=True)
    work = Path("/tmp/rtdp-amendment")
    if work.exists():
        shutil.rmtree(work)
    work.mkdir()
    mart = work / "warehouse.duckdb"
    _mart(mart)
    _seed_source()
    os.environ["MART_DUCKDB"] = str(mart)
    os.environ["WAREHOUSE_PATH"] = str(mart)
    os.environ["LAKE_FS_ROOT"] = str(work / "lake")

    dry = _sync("dry-run", "dbt-evidence-1", mart)
    _write(OUT / "sync-dry-run.json", dry)
    apply = _sync("apply", "dbt-evidence-1", mart)
    _write(OUT / "sync-apply.json", apply)
    rerun = _sync("apply", "dbt-evidence-1", mart)
    _write(OUT / "sync-rerun.json", rerun)
    accounts_before_pii = _account_rows()
    api = _api(1)
    _write(OUT / "activation-api.json", api)
    catalog = work / "pii-catalog.yaml"
    _pii_catalog(catalog)
    failed = _sync("apply", "dbt-evidence-1", mart, catalog=str(catalog))
    _write(OUT / "sync-pii-fail.json", failed)
    accounts_after_pii = _account_rows()

    landing = work / "landing"
    curated = work / "curated"
    _landing(landing)
    code, line = _run_compact(landing, curated, "compact-evidence-1")
    compact = json.loads(line.split(" ", 1)[1]) if line.startswith("RESULT ") else {"raw": line, "exit": code}
    compact["exit"] = code
    _write(OUT / "compact-result.json", compact)

    # Additive column, then a drop that must not replace the partition.
    con = duckdb.connect()
    added = landing / "table=payments/date=2026-12-03/hour=01"
    added.mkdir(parents=True)
    con.execute(
        """
        COPY (
          SELECT 9::BIGINT payment_id, 200::BIGINT order_id, 'card' method, '1.00' amount,
                 'captured' status, 1 risk_score,
                 TIMESTAMPTZ '2026-12-03 00:00:00+00' created_at,
                 TIMESTAMPTZ '2026-12-03 00:00:00+00' updated_at,
                 'c' _op, 1::BIGINT _lsn, 1::BIGINT _kafka_offset, 'hello' note
        ) TO '%s' (FORMAT parquet, COMPRESSION snappy)
        """ % (added / "part.parquet"))
    add_code, add_line = _run_compact(landing, curated, "compact-evidence-add")
    drop_dir = work / "landing-drop"
    shutil.copytree(landing, drop_dir)
    # Rewrite one file without status by projecting the columns the reader will see.
    # A new tree that omits status is enough: the previous manifest lists status.
    bare = work / "landing-bare"
    bare_part = bare / "table=payments/date=2026-12-01/hour=01"
    bare_part.mkdir(parents=True)
    con.execute(
        """
        COPY (
          SELECT 1::BIGINT payment_id, 100::BIGINT order_id, 'card' method, '12.00' amount,
                 90 risk_score,
                 TIMESTAMPTZ '2026-12-01 12:00:00+00' created_at,
                 TIMESTAMPTZ '2026-12-01 12:00:00+00' updated_at,
                 'u' _op, 2::BIGINT _lsn, 2::BIGINT _kafka_offset
        ) TO '%s' (FORMAT parquet, COMPRESSION snappy)
        """ % (bare_part / "part.parquet"))
    manifests_before = sorted(p.name for p in (curated / "_manifests").glob("*.json"))
    drop_code, drop_err = _run_compact(bare, curated, "compact-evidence-drop")
    manifests_after = sorted(p.name for p in (curated / "_manifests").glob("*.json"))
    con.close()

    from dataplatform.lake.parquet_meta import column_report
    footer = []
    for path in sorted((curated / "table=payments").rglob("*.parquet")):
        footer.append(column_report(path))
    _write(OUT / "parquet-footer.json", footer)

    from dataplatform.lake.prune import compare
    prune = compare(work / "prune")
    _write(OUT / "prune-counts.json", {
        "rows": prune["rows"],
        "partitioned_counts": prune["partitioned_counts"],
        "flat_counts": prune["flat_counts"],
    })
    _write(OUT / "prune-explain.txt",
           "--- partitioned EXPLAIN ANALYZE ---\n" + prune["partitioned_explain"]
           + "\n--- flat EXPLAIN ANALYZE ---\n" + prune["flat_explain"] + "\n")

    lake = work / "erase-lake"
    _erasure_lake(lake)
    from dataplatform.governance.erasure import run_local
    os.environ["EVIDENCE_DIR"] = str(OUT)
    erasure = run_local(1, "REQ-AMENDMENT-1", str(lake), str(mart))
    _write(OUT / "erasure.json", {k: erasure[k] for k in ("run_id", "verified", "verification", "notes")})

    from dataplatform.governance import lake_files
    survivor = {
        "source_customer_2": None,
        "lake_customer_2": lake_files.count_tree(lake, "customer_id = 2"),
        "lake_order_200": lake_files.count_tree(lake, "order_id = 200"),
        "warehouse_customer_2": duckdb.connect(str(mart), read_only=True).execute(
            "SELECT count(*) FROM marts.mart_customer_risk WHERE customer_id = 2").fetchone()[0],
    }
    import psycopg
    with psycopg.connect(os.environ["SOURCE_DSN"]) as conn:
        survivor["source_customer_2"] = conn.execute(
            "SELECT count(*) FROM shop.customers WHERE customer_id = 2").fetchone()[0]

    from dataplatform.reverse_etl.lineage import events, mart_build_event
    lineage_events = events("dbt-evidence-1", apply["run_id"], str(mart))
    lineage_events.append(mart_build_event(apply["run_id"], str(mart)))
    _write(OUT / "lineage-events.json", lineage_events)
    marquez = {"posted": False, "reason": "OPENLINEAGE_URL is not set"}
    url = os.environ.get("OPENLINEAGE_URL", "")
    if url:
        import requests
        for event in lineage_events:
            requests.post(url.rstrip("/") + "/api/v1/lineage", json=event, timeout=10).raise_for_status()
        marquez = {"posted": True, "url": url}

    summary = {
        "dry_run": {k: dry[k] for k in ("status", "rows_read", "rows_inserted", "rows_updated", "rows_skipped",
                                        "rows_quarantined", "writes_applied", "mart_run_id")},
        "apply": {k: apply[k] for k in ("status", "rows_read", "rows_inserted", "rows_updated", "rows_skipped",
                                        "rows_quarantined", "writes_applied", "mart_run_id", "run_id")},
        "rerun": {k: rerun[k] for k in ("status", "rows_read", "rows_inserted", "rows_updated", "rows_skipped",
                                        "rows_quarantined", "writes_applied")},
        "counts_match": (
            dry["rows_read"] == apply["rows_read"]
            and dry["rows_inserted"] == apply["rows_inserted"]
            and dry["rows_updated"] == apply["rows_updated"]
            and dry["rows_skipped"] == apply["rows_skipped"]
            and dry["rows_quarantined"] == apply["rows_quarantined"]
        ),
        "activation_api": api,
        "pii_fail_status": failed["status"],
        "pii_fail_reason": failed.get("reason"),
        "account_rows_unchanged_after_pii_fail": accounts_before_pii == accounts_after_pii,
        "account_rows_after_apply": accounts_before_pii,
        "compact_exit": code,
        "compact": {k: compact.get(k) for k in ("rows_in", "rows_out", "status", "file_size_gate")},
        "additive_exit": add_code,
        "additive_result": add_line,
        "drop_exit": drop_code,
        "drop_stderr_tail": drop_err[-500:] if not str(drop_err).startswith("RESULT") else drop_err,
        "manifests_before_drop": manifests_before,
        "manifests_after_drop": manifests_after,
        "prune": {
            "rows": prune["rows"],
            "partitioned_counts": prune["partitioned_counts"],
            "flat_counts": prune["flat_counts"],
        },
        "erasure_verified": erasure["verified"],
        "erasure_verification": erasure["verification"],
        "survivor": survivor,
        "marquez": marquez,
    }
    _write(OUT / "summary.json", summary)
    print(json.dumps(summary, indent=2, default=str))
    return 0 if (
        summary["counts_match"] and summary["rerun"]["rows_inserted"] == 0
        and summary["rerun"]["rows_updated"] == 0 and failed["status"] == "failed"
        and erasure["verified"] and code == 0 and drop_code == 2 and add_code == 0
        and api["body"]["row"]["risk_flag"] == "high"
    ) else 1


if __name__ == "__main__":
    sys.exit(main())
