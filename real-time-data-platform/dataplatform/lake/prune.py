"""Predicate pushdown: partitioned Parquet versus the same files flat.

Writes a small Hive-partitioned tree (date= four days, two files each)
and a copy of those eight files in one directory, then prints DuckDB
EXPLAIN ANALYZE for `WHERE date = DATE '2026-12-01'`.

The partitioned plan reports `Scanning Files: 2/8`. The flat plan reports
`Total Files Read: 8`.
"""
from __future__ import annotations

import argparse
import json
import re
import shutil
from pathlib import Path

import duckdb


def build_fixture(root: Path) -> dict:
    if root.exists():
        shutil.rmtree(root)
    part = root / "partitioned"
    flat = root / "flat"
    part.mkdir(parents=True)
    flat.mkdir(parents=True)
    con = duckdb.connect()
    for day, n in (("2026-12-01", 50), ("2026-12-02", 50), ("2026-12-03", 50), ("2026-12-04", 50)):
        con.execute(
            """CREATE OR REPLACE TABLE day AS
               SELECT r.range::BIGINT AS customer_id, 'captured' AS status,
                      1.0 AS amount, CAST(? AS DATE) AS date
               FROM range(?) r""",
            [day, n],
        )
        dest = part / f"date={day}"
        dest.mkdir()
        con.execute(f"COPY day TO '{dest / 'a.parquet'}' (FORMAT parquet, COMPRESSION snappy)")
        con.execute(f"COPY day TO '{dest / 'b.parquet'}' (FORMAT parquet, COMPRESSION snappy)")
    files = sorted(part.rglob("*.parquet"))
    for i, src in enumerate(files):
        (flat / f"f{i}.parquet").write_bytes(src.read_bytes())
    return {"partitioned": str(part), "flat": str(flat), "files": len(files)}


def explain(con: duckdb.DuckDBPyConnection, sql: str) -> str:
    return con.execute("EXPLAIN ANALYZE " + sql).fetchone()[1]


def scanned_files(plan: str) -> dict:
    """Pull the file counts DuckDB printed. Missing keys stay absent."""
    out = {}
    scanning = re.search(r"Scanning Files:\s*(\d+)/(\d+)", plan)
    if scanning:
        out["scanning_files"] = int(scanning.group(1))
        out["scanning_files_total"] = int(scanning.group(2))
    total = re.search(r"Total Files Read:\s*(\d+)", plan)
    if total:
        out["total_files_read"] = int(total.group(1))
    return out


def compare(root: Path) -> dict:
    layout = build_fixture(root)
    con = duckdb.connect()
    part_sql = (
        f"SELECT count(*) FROM read_parquet('{layout['partitioned']}/*/*.parquet', "
        "hive_partitioning=true) WHERE date = DATE '2026-12-01'"
    )
    flat_sql = (
        f"SELECT count(*) FROM read_parquet('{layout['flat']}/*.parquet', "
        "hive_partitioning=false) WHERE date = DATE '2026-12-01'"
    )
    part_plan = explain(con, part_sql)
    flat_plan = explain(con, flat_sql)
    part_n = con.execute(part_sql).fetchone()[0]
    flat_n = con.execute(flat_sql).fetchone()[0]
    return {
        "layout": layout,
        "rows": {"partitioned": part_n, "flat": flat_n},
        "partitioned_counts": scanned_files(part_plan),
        "flat_counts": scanned_files(flat_plan),
        "partitioned_explain": part_plan,
        "flat_explain": flat_plan,
    }


def main(argv=None) -> int:
    p = argparse.ArgumentParser()
    p.add_argument("--root", default="/tmp/rtdp-prune")
    a = p.parse_args(argv)
    result = compare(Path(a.root))
    print(json.dumps({k: v for k, v in result.items() if not k.endswith("explain")}, indent=2))
    print("--- partitioned EXPLAIN ANALYZE ---")
    print(result["partitioned_explain"])
    print("--- flat EXPLAIN ANALYZE ---")
    print(result["flat_explain"])
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
