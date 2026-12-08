"""Partition pruning: Hive layout reads 2 of 8 files; the flat copy reads 8."""
from dataplatform.lake.prune import compare


def test_explain_reports_fewer_files_when_partitioned(tmp_path):
    result = compare(tmp_path / "lake")
    assert result["rows"]["partitioned"] == result["rows"]["flat"] == 100
    assert result["partitioned_counts"]["scanning_files"] == 2
    assert result["partitioned_counts"]["scanning_files_total"] == 8
    assert result["flat_counts"]["total_files_read"] == 8
    assert "Scanning Files: 2/8" in result["partitioned_explain"]
    assert "Total Files Read: 8" in result["flat_explain"]
