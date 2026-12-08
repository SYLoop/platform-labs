"""Compaction gates. The PySpark session is covered by the evidence run."""
import importlib.util
from pathlib import Path

from dataplatform.lake.parquet_meta import column_report
from dataplatform.lake.zones import ROW_GROUP_BYTES, TARGET_MAX_BYTES, TARGET_MIN_BYTES, erasure_prefixes

ROOT = Path(__file__).resolve().parents[1]


def _job():
    path = ROOT / "batch-processing" / "jobs" / "compact_lake.py"
    spec = importlib.util.spec_from_file_location("compact_lake", path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def test_bounds_match_the_layout_module():
    job = _job()
    assert job.TARGET_MIN_BYTES == TARGET_MIN_BYTES
    assert job.TARGET_MAX_BYTES == TARGET_MAX_BYTES
    assert job.ROW_GROUP_BYTES == ROW_GROUP_BYTES


def test_schema_evolution_rejects_a_drop_and_allows_an_add():
    job = _job()
    assert job.schema_evolution_error(["status", "amount"], ["amount"]) is not None
    assert job.schema_evolution_error(["status"], ["status", "note"]) is None
    assert job.schema_evolution_error(None, ["status"]) is None


def test_file_size_gate_fails_only_above_the_max():
    job = _job()
    over = job.file_size_report([("a", TARGET_MAX_BYTES + 1)])
    assert over["pass"] is False
    under = job.file_size_report([("a", 1000)])
    assert under["pass"] is True
    assert under["under_target"][0]["bytes"] == 1000


def test_erasure_prefixes_cover_the_standard_zones():
    prefixes = erasure_prefixes("payments")
    assert "raw/payments/" in prefixes
    assert "landing/table=payments/" in prefixes
    assert "curated/payments/" in prefixes
    assert "curated/table=payments/" in prefixes
    assert "marts/" in prefixes


def test_dictionary_page_is_visible_on_a_low_cardinality_column(tmp_path):
    import duckdb
    path = tmp_path / "status.parquet"
    con = duckdb.connect()
    con.execute("CREATE TABLE t AS SELECT 'captured' AS status, i::BIGINT AS payment_id FROM range(100) t(i)")
    con.execute(f"COPY t TO '{path}' (FORMAT parquet, COMPRESSION zstd)")
    report = column_report(path)
    status = next(c for c in report["columns"] if c["name"] == "status")
    assert "ZSTD" in status["compression"].upper()
    assert status["dictionary_pages"] is True
