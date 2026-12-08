"""Rewrite and count Parquet files on a local lake tree.

The MinIO path lives in dataplatform.governance.ops.rewrite_lake. This module
is the same rules on a filesystem, which is the stand-in when MinIO is not
running. Predicates are integer comparisons built by the caller.
"""
from __future__ import annotations

import os
from pathlib import Path

import duckdb


def _skipped(exc: Exception) -> bool:
    text = str(exc).lower()
    return "not found" in text or "binder" in text or "no files found" in text


def rewrite_tree(root: Path, predicate: str) -> list[dict]:
    changed = []
    if not root.exists():
        return changed
    con = duckdb.connect()
    for path in sorted(root.rglob("*.parquet")):
        src = f"read_parquet('{path}', hive_partitioning = false) AS t"
        try:
            hit = con.execute(f"SELECT count(*) FROM {src} WHERE {predicate}").fetchone()[0]
        except Exception as exc:  # noqa: BLE001
            if _skipped(exc):
                continue
            raise
        if not hit:
            continue
        before = con.execute(f"SELECT count(*) FROM {src}").fetchone()[0]
        tmp = Path(str(path) + ".rewrite")
        con.execute(
            f"COPY (SELECT t.* FROM {src} WHERE NOT ({predicate})) TO '{tmp}' (FORMAT parquet, COMPRESSION zstd)")
        left = con.execute(f"SELECT count(*) FROM read_parquet('{tmp}')").fetchone()[0]
        if left == 0:
            tmp.unlink(missing_ok=True)
            path.unlink(missing_ok=True)
            after = 0
        else:
            os.replace(tmp, path)
            after = before - hit
        changed.append({"object": str(path.relative_to(root)), "rows_before": before,
                        "rows_dropped": hit, "rows_after": after})
    con.close()
    return changed


def count_tree(root: Path, predicate: str) -> int:
    if not root.exists():
        return 0
    con = duckdb.connect()
    total = 0
    for path in sorted(root.rglob("*.parquet")):
        try:
            total += con.execute(
                f"SELECT count(*) FROM read_parquet('{path}', hive_partitioning = false) WHERE {predicate}"
            ).fetchone()[0]
        except Exception as exc:  # noqa: BLE001
            if _skipped(exc):
                continue
            raise
    con.close()
    return total
