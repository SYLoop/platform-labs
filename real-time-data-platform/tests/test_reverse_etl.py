"""Reverse ETL planner: dry-run writes nothing, a repeat skips, PII fails closed."""
from datetime import datetime, timezone
from pathlib import Path

import yaml

from dataplatform.governance.catalog import Catalog
from dataplatform.reverse_etl.lineage import events
from dataplatform.reverse_etl.sync import content_hash, load_spec, run_sync

ROOT = Path(__file__).resolve().parents[1]
WHEN = datetime(2026, 12, 1, tzinfo=timezone.utc)


def _row(**over):
    base = {
        "customer_id": 1, "segment": "consumer", "risk_flag": "high", "max_risk_score": 95,
        "lifetime_orders": 2, "lifetime_captured": "12.00", "failed_payments": 0, "updated_at": WHEN,
    }
    base.update(over)
    return base


def _catalog() -> Catalog:
    return Catalog.load(str(ROOT / "catalog" / "classification.yaml"))


def test_spec_does_not_write_pii_columns():
    spec = load_spec()
    for column in ("email", "full_name", "phone"):
        assert column not in spec["columns"]
    assert spec["service_role"] == "activation"


def test_dry_run_does_not_call_apply_and_apply_is_idempotent(monkeypatch):
    monkeypatch.delenv("REVERSE_ETL_ROLE", raising=False)
    spec = load_spec()
    rows = [_row(customer_id=1), _row(customer_id=2, risk_flag="none", max_risk_score=10)]
    calls = []
    dry = run_sync(rows=rows, mode="dry-run", catalog=_catalog(), spec=spec, existing={},
                   apply_batch=lambda *a: calls.append(a), mart_run_id="dbt-1")
    assert dry["status"] == "ok" and dry["writes_applied"] is False and calls == []
    assert dry["rows_read"] == 2 and dry["rows_inserted"] == 2 and dry["rows_updated"] == 0

    stored = {}

    def apply(plans, run_id, mart_run_id):
        calls.append(run_id)
        for plan in plans:
            if plan["action"] in ("insert", "update"):
                stored[plan["key"]] = plan["hash"]

    first = run_sync(rows=rows, mode="apply", catalog=_catalog(), spec=spec, existing={},
                     apply_batch=apply, mart_run_id="dbt-1")
    assert first["rows_inserted"] == dry["rows_inserted"]
    assert first["rows_updated"] == dry["rows_updated"]
    assert first["writes_applied"] is True
    second = run_sync(rows=rows, mode="apply", catalog=_catalog(), spec=spec, existing=stored,
                      apply_batch=apply, mart_run_id="dbt-1", watermark=WHEN)
    assert second["rows_inserted"] == 0
    assert second["rows_updated"] == 0
    assert second["rows_skipped"] == 2


def test_reclassified_pii_fails_before_apply(tmp_path, monkeypatch):
    monkeypatch.delenv("REVERSE_ETL_ROLE", raising=False)
    raw = yaml.safe_load((ROOT / "catalog" / "classification.yaml").read_text())
    raw["models"]["mart_customer_risk"]["columns"]["risk_flag"] = {"class": "pii", "mask": "name"}
    path = tmp_path / "catalog.yaml"
    path.write_text(yaml.safe_dump(raw))
    called = []
    report = run_sync(rows=[_row()], mode="apply", catalog=Catalog.load(str(path)), spec=load_spec(),
                      existing={}, apply_batch=lambda *a: called.append(a), mart_run_id="dbt-1")
    assert report["status"] == "failed"
    assert "risk_flag" in report["reason"] and "pii" in report["reason"]
    assert called == []
    assert report["rows_inserted"] == 0


def test_bad_flag_is_quarantined_not_written():
    spec = load_spec()
    report_rows = [_row(risk_flag="bogus")]
    stored = {}

    def apply(plans, run_id, mart_run_id):
        for plan in plans:
            assert plan["action"] == "quarantine"
            assert plan["key"] not in stored

    report = run_sync(rows=report_rows, mode="apply", catalog=_catalog(), spec=spec, existing={},
                      apply_batch=apply, mart_run_id="dbt-1")
    assert report["rows_quarantined"] == 1
    assert report["rows_inserted"] == 0
    assert report["rejected"][0]["key"] == 1


def test_reader_role_is_refused(monkeypatch):
    monkeypatch.setenv("REVERSE_ETL_ROLE", "reader")
    report = run_sync(rows=[_row()], mode="apply", catalog=_catalog(), spec=load_spec(), existing={},
                      apply_batch=lambda *a: (_ for _ in ()).throw(AssertionError("wrote")),
                      mart_run_id="dbt-1")
    assert report["status"] == "failed"
    assert "reader" in report["reason"]


def test_hash_is_stable():
    spec = load_spec()
    assert content_hash(_row(), spec["columns"]) == content_hash(_row(), spec["columns"])


def test_lineage_event_traces_risk_flag_from_the_mart():
    built = events("dbt-1", "run-1", "/data/warehouse.duckdb")
    complete = built[-1]
    fields = complete["outputs"][0]["facets"]["columnLineage"]["fields"]
    source = fields["risk_flag"]["inputFields"][0]
    assert source["name"] == "warehouse.marts.mart_customer_risk"
    assert source["field"] == "risk_flag"
    assert complete["outputs"][0]["name"] == "product.account_risk"
    assert complete["job"]["name"] == "reverse-etl.mart_customer_risk"
