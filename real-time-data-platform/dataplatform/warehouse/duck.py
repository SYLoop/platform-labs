"""DuckDB warehouse over the parquet lake on MinIO.

    python -m dataplatform.warehouse.duck init     create/refresh schema raw (views over the lake)

The warehouse file (WAREHOUSE_PATH) holds: raw.* views over
s3://<lake>/raw/<table>/ (the CDC change log, visible as soon as the sink
lands a file), dbt's staging views and mart tables, and the governed
per-role schemas. S3 credentials are a per-connection temporary secret,
never persisted in the file.
"""
from __future__ import annotations

import os
import sys
import time

import duckdb

from dataplatform import lineage
from dataplatform.config import settings


def connect(path: str | None = None, read_only: bool = False, s3_key: str | None = None,
            s3_secret: str | None = None) -> duckdb.DuckDBPyConnection:
    s = settings()
    cfg = {}
    ext_dir = os.environ.get("DUCKDB_EXTENSION_DIRECTORY")
    if ext_dir:
        cfg["extension_directory"] = ext_dir
    con = duckdb.connect(path if path is not None else s.warehouse_path, read_only=read_only, config=cfg)
    con.execute("LOAD httpfs")
    con.execute(
        "CREATE OR REPLACE TEMPORARY SECRET lake (TYPE s3, KEY_ID ?, SECRET ?, ENDPOINT ?, REGION ?, "
        "URL_STYLE 'path', USE_SSL ?)",
        [s3_key or s.s3_access_key, s3_secret or s.s3_secret_key, s.s3_host, s.s3_region, s.s3_secure],
    )
    return con


def lake_glob(table: str) -> str:
    # LAKE_RAW_PREFIX lets the same dbt project run over another change log with the
    # same shape (e.g. the Spark scale dataset under scale/raw) for cross-checks.
    prefix = os.environ.get("LAKE_RAW_PREFIX", "raw").strip("/")
    return f"s3://{settings().lake_bucket}/{prefix}/{table}/*/*.parquet"


def init_raw(con: duckdb.DuckDBPyConnection) -> list[str]:
    s = settings()
    con.execute("CREATE SCHEMA IF NOT EXISTS raw")
    created = []
    for table in s.tables:
        con.execute(
            f"CREATE OR REPLACE VIEW raw.{table} AS SELECT * FROM read_parquet('{lake_glob(table)}', "
            "hive_partitioning = true, union_by_name = true)")
        created.append(f"raw.{table}")
    return created


def emit_raw_lineage(con: duckdb.DuckDBPyConnection) -> None:
    s = settings()
    now = time.time()
    for table in s.tables:
        cols = con.execute(f"DESCRIBE raw.{table}").fetchall()
        fields = [(c[0], c[1]) for c in cols]
        names = [c[0] for c in cols if c[0] != "date"]
        inp = {"namespace": lineage.lake_ns(s), "name": f"raw/{table}"}
        out = {"namespace": lineage.warehouse_ns(s), "name": f"warehouse.raw.{table}",
               "facets": {"schema": lineage.schema_facet(fields),
                          "columnLineage": lineage.identity_column_lineage(names, lineage.lake_ns(s),
                                                                           f"raw/{table}")}}
        run = lineage.new_run_id()
        for ev in ("START", "COMPLETE"):
            lineage.emit(s.openlineage_url, ev, s.lineage_namespace, f"warehouse.register_raw.{table}", run, now,
                         [inp], [out])


def main(argv: list[str]) -> int:
    cmd = argv[0] if argv else "init"
    if cmd != "init":
        print(__doc__)
        return 2
    con = connect()
    views = init_raw(con)
    counts = {v: con.execute(f"SELECT count(*) FROM {v}").fetchone()[0] for v in views}
    emit_raw_lineage(con)
    con.close()
    print({"views": counts})
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
