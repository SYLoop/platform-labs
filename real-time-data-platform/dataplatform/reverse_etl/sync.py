"""Plan and apply one reverse-ETL sync.

The planner is pure: it decides insert, update, skip, or quarantine from
the mart rows, the hashes already stored, and the catalog. Dry-run returns
that plan and writes nothing to the target. Apply hands the plan to the
caller in batches; a catalog refusal returns before that hand-off, so the
previous target rows stay.
"""
from __future__ import annotations

import hashlib
import json
import os
import uuid
from datetime import date, datetime, timezone
from decimal import Decimal
from pathlib import Path

import yaml

from dataplatform.governance.catalog import Catalog

SPEC_PATH = Path(__file__).resolve().parents[2] / "reverse-etl" / "syncspec.yaml"
ALLOWED_FLAGS = {"none", "watch", "high"}


class SyncRefused(Exception):
    """The catalog or the service role rejected the sync before any write."""


def load_spec(path: str | Path | None = None) -> dict:
    return yaml.safe_load(Path(path or SPEC_PATH).read_text())


def service_role(spec: dict) -> str:
    role = os.environ.get("REVERSE_ETL_ROLE", spec["service_role"])
    if role == "reader":
        raise SyncRefused("reverse ETL refuses the reader role")
    return role


def content_hash(row: dict, columns: list[str]) -> str:
    payload = {c: _norm(row.get(c)) for c in columns}
    blob = json.dumps(payload, sort_keys=True, separators=(",", ":"), default=str)
    return hashlib.sha256(blob.encode()).hexdigest()


def _norm(value):
    if isinstance(value, datetime):
        if value.tzinfo is None:
            value = value.replace(tzinfo=timezone.utc)
        return value.astimezone(timezone.utc).isoformat()
    if isinstance(value, date):
        return value.isoformat()
    if isinstance(value, Decimal):
        return format(value, "f")
    return value


def check_columns(catalog: Catalog, spec: dict) -> None:
    """Fail when a mapped column is unclassified or not an allowed class.

    A column that was public when the sync spec was written and is later
    reclassified to pii fails here, because pii is not in allow_classes.
    """
    refused = []
    allowed = set(spec["allow_classes"])
    for column in spec["columns"]:
        info = catalog.column(spec["mart"], column)
        if info is None:
            refused.append(f"{column}: unclassified")
            continue
        if info["class"] not in allowed:
            refused.append(f"{column}: class {info['class']} is not in allow_classes {sorted(allowed)}")
    if refused:
        raise SyncRefused("; ".join(refused))


def _as_utc(value):
    if value is None or not isinstance(value, (datetime, str)):
        return None
    if isinstance(value, str):
        value = datetime.fromisoformat(value.replace("Z", "+00:00"))
    if value.tzinfo is None:
        value = value.replace(tzinfo=timezone.utc)
    return value.astimezone(timezone.utc)


def plan(rows: list[dict], existing: dict, spec: dict, watermark) -> list[dict]:
    """existing maps the target key to the stored content hash."""
    key = spec["key"]
    columns = spec["columns"]
    mark = spec["watermark_column"]
    watermark_at = _as_utc(watermark)
    decided = []
    for row in rows:
        row_at = _as_utc(row.get(mark))
        if watermark_at is not None and row_at is not None and row_at < watermark_at:
            continue
        hashed = content_hash(row, columns)
        reason = None
        previous = existing.get(row[key])
        if previous == hashed:
            action = "skip"
        elif row.get("risk_flag") not in ALLOWED_FLAGS:
            action = "quarantine"
            reason = f"risk_flag {row.get('risk_flag')!r} is not one of {sorted(ALLOWED_FLAGS)}"
        elif previous is None:
            action = "insert"
        else:
            action = "update"
        decided.append({
            "key": row[key],
            "action": action,
            "hash": hashed,
            "reason": reason,
            "row": {c: row.get(c) for c in columns},
        })
    return decided


def counts(plans: list[dict]) -> dict:
    out = {"rows_read": len(plans), "rows_inserted": 0, "rows_updated": 0, "rows_skipped": 0, "rows_quarantined": 0}
    for item in plans:
        out[{"insert": "rows_inserted", "update": "rows_updated", "skip": "rows_skipped",
             "quarantine": "rows_quarantined"}[item["action"]]] += 1
    return out


def run_sync(*, rows: list[dict], mode: str, catalog: Catalog, spec: dict, existing: dict,
             apply_batch, mart_run_id: str, watermark=None, started: float | None = None) -> dict:
    """Dry-run never calls apply_batch. A refused sync never calls it either."""
    import time
    if mode not in ("dry-run", "apply"):
        raise SyncRefused(f"unknown mode {mode}")
    t0 = started if started is not None else time.time()
    run_id = f"sync-{datetime.now(timezone.utc).strftime('%Y%m%dT%H%M%SZ')}-{uuid.uuid4().hex[:8]}"
    base = {
        "run_id": run_id, "mart": spec["mart"], "mart_run_id": mart_run_id, "mode": mode,
        "service_role": os.environ.get("REVERSE_ETL_ROLE", spec["service_role"]),
        "writes_applied": False,
        "rows_read": 0, "rows_inserted": 0, "rows_updated": 0, "rows_skipped": 0, "rows_quarantined": 0,
        "rejected": [],
    }
    try:
        base["service_role"] = service_role(spec)
        check_columns(catalog, spec)
    except SyncRefused as exc:
        base.update(status="failed", reason=str(exc), duration_seconds=round(time.time() - t0, 4),
                    finished_at=datetime.now(timezone.utc).isoformat())
        return base
    plans = plan(rows, existing, spec, watermark)
    base.update(counts(plans))
    base["rejected"] = [{"key": p["key"], "reason": p["reason"]} for p in plans if p["action"] == "quarantine"]
    marks = [r.get(spec["watermark_column"]) for r in rows if r.get(spec["watermark_column"]) is not None]
    base["watermark"] = _norm(max(marks)) if marks else None
    if mode == "apply" and apply_batch is not None:
        batch = spec.get("batch_size", 500)
        for start in range(0, len(plans), batch):
            apply_batch(plans[start:start + batch], run_id, mart_run_id)
        base["writes_applied"] = True
    base.update(status="ok", duration_seconds=round(time.time() - t0, 4),
                finished_at=datetime.now(timezone.utc).isoformat())
    return base
