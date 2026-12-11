"""python -m dataplatform.reverse_etl dry-run|apply|serve --mart-run-id ID

MART_SOURCE=snowflake reads the mart from Snowflake (role RTDP_ACTIVATION)
instead of the DuckDB warehouse file."""
from __future__ import annotations

import argparse
import json
import os
import sys

import duckdb

from dataplatform.config import settings
from dataplatform.reverse_etl import lineage, postgres as pg


def _sync_snowflake(mode: str, mart_run_id: str) -> dict:
    from dataplatform.reverse_etl.snowflake_source import SnowflakeMart
    from dataplatform.reverse_etl.sync import load_spec, service_role

    mart = SnowflakeMart(service_role(load_spec()))
    try:
        # OpenLineage emit is DuckDB-namespaced today; not emitted for this source.
        return pg.sync_database(dsn=settings().source_dsn, mart_db=mart, mode=mode, mart_run_id=mart_run_id)
    finally:
        mart.close()


def _sync(mode: str, mart_run_id: str) -> dict:
    if os.environ.get("MART_SOURCE", "duckdb") == "snowflake":
        return _sync_snowflake(mode, mart_run_id)
    path = os.environ.get("MART_DUCKDB") or settings().warehouse_path
    con = duckdb.connect(path, read_only=True)
    try:
        report = pg.sync_database(dsn=settings().source_dsn, mart_db=con, mode=mode, mart_run_id=mart_run_id)
    finally:
        con.close()
    if report["status"] == "ok":
        lineage.emit_sync(mart_run_id, report["run_id"], path)
    return report


def main(argv=None) -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("command", choices=("dry-run", "apply", "serve", "drain"))
    parser.add_argument("--mart-run-id", default="")
    args = parser.parse_args(argv)
    if args.command == "serve":
        import uvicorn
        from dataplatform.reverse_etl.api import app
        uvicorn.run(app, host="0.0.0.0", port=int(os.environ.get("PORT", "8010")))
        return 0
    if args.command == "drain":
        path = os.environ.get("MART_DUCKDB") or settings().warehouse_path
        con = duckdb.connect(path, read_only=True)
        try:
            reports = pg.drain(settings().source_dsn, con)
        finally:
            con.close()
        print(json.dumps(reports, default=str))
        return 0 if all(r.get("status") == "ok" for r in reports) else 1
    if not args.mart_run_id:
        print("--mart-run-id is required", file=sys.stderr)
        return 2
    report = _sync(args.command, args.mart_run_id)
    print(json.dumps(report, default=str))
    return 0 if report["status"] == "ok" else 1


if __name__ == "__main__":
    sys.exit(main())
