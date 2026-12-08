"""Filesystem lake rewrite drops the subject and leaves the other customer."""
from pathlib import Path

import duckdb

from dataplatform.governance.lake_files import count_tree, rewrite_tree


def _write(root: Path, customer_id: int, order_id: int) -> None:
    path = root / "curated" / "table=orders" / "date=2026-12-01"
    path.mkdir(parents=True, exist_ok=True)
    con = duckdb.connect()
    con.execute(
        "COPY (SELECT ?::BIGINT AS customer_id, ?::BIGINT AS order_id, 'paid' AS status) "
        f"TO '{path / f'{customer_id}.parquet'}' (FORMAT parquet)",
        [customer_id, order_id],
    )


def test_rewrite_removes_only_the_subject(tmp_path):
    _write(tmp_path, 7, 70)
    _write(tmp_path, 8, 80)
    changed = rewrite_tree(tmp_path, "customer_id = 7")
    assert changed and changed[0]["rows_dropped"] == 1
    assert count_tree(tmp_path, "customer_id = 7") == 0
    assert count_tree(tmp_path, "customer_id = 8") == 1
