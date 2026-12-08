"""Shared machinery for retention and erasure runs: wait for CDC to land
a source transaction in the lake, rewrite lake files without the affected
records, rebuild the warehouse, and write the evidence report."""
from __future__ import annotations

import hashlib
import io
import json
import os
import subprocess
import time
import uuid
from datetime import datetime, timezone
from pathlib import Path

from minio import Minio
from minio.commonconfig import CopySource

from dataplatform.config import settings
from dataplatform.governance import enforce
from dataplatform.lake.zones import erasure_prefixes
from dataplatform.warehouse.duck import connect, init_raw


def now_iso() -> str:
    return datetime.now(timezone.utc).isoformat(timespec="milliseconds")


def run_id(prefix: str) -> str:
    return f"{prefix}-{datetime.now(timezone.utc).strftime('%Y%m%dT%H%M%SZ')}-{uuid.uuid4().hex[:6]}"


def fingerprint(value) -> str:
    salt = os.environ.get("GOVERNANCE_HASH_SALT", "")
    return hashlib.sha256(f"{salt}{value}".encode()).hexdigest()[:16]


def lake_con():
    """In-memory DuckDB with raw.* views over the lake (no warehouse file lock)."""
    con = connect(":memory:")
    init_raw(con)
    return con


def wait_for_tx(tx_id: int, expected: dict[str, int], timeout: float = 120) -> dict:
    """Block until the lake holds `expected[table]` change events of source tx `tx_id`."""
    con = lake_con()
    t0 = time.monotonic()
    while True:
        got = {t: con.execute(f"SELECT count(*) FROM raw.{t} WHERE _tx_id = ?", [tx_id]).fetchone()[0]
               for t in expected}
        if all(got[t] >= n for t, n in expected.items()):
            return {"tx_id": tx_id, "landed": got, "seconds": round(time.monotonic() - t0, 2)}
        if time.monotonic() - t0 > timeout:
            raise TimeoutError(f"CDC did not land tx {tx_id}: expected {expected}, got {got}")
        time.sleep(0.5)


def rewrite_lake(table: str, drop_predicate: str, keys_sql: str | None = None) -> list[dict]:
    """Rewrite every lake file of `table` that has rows matching `drop_predicate`
    (SQL over the file's columns; may reference temp table `k`), without them.
    Returns per-file before/after row counts and ETags."""
    s = settings()
    client = Minio(s.s3_host, access_key=s.s3_access_key, secret_key=s.s3_secret_key, secure=s.s3_secure)
    con = connect(":memory:")
    if keys_sql:
        con.execute(keys_sql)
    changed = []
    # raw/ is the CDC landing zone. landing/, both curated prefixes, and marts/
    # are the zones this amendment added; a file without the subject column is skipped.
    for prefix in erasure_prefixes(table):
        for obj in client.list_objects(s.lake_bucket, prefix=prefix, recursive=True):
            if not obj.object_name or not obj.object_name.endswith(".parquet"):
                continue
            url = f"s3://{s.lake_bucket}/{obj.object_name}"
            src = f"read_parquet('{url}', hive_partitioning = false) AS t"
            try:
                hit = con.execute(f"SELECT count(*) FROM {src} WHERE {drop_predicate}").fetchone()[0]
            except Exception as exc:  # noqa: BLE001 - marts files that do not carry this key
                if "not found" in str(exc).lower() or "binder" in str(exc).lower():
                    continue
                raise
            if not hit:
                continue
            before = con.execute(f"SELECT count(*) FROM {src}").fetchone()[0]
            tmp = obj.object_name + ".rewrite"
            con.execute(f"COPY (SELECT t.* FROM {src} WHERE NOT ({drop_predicate})) TO 's3://{s.lake_bucket}/{tmp}' "
                        "(FORMAT parquet, COMPRESSION zstd)")
            new = client.copy_object(s.lake_bucket, obj.object_name, CopySource(s.lake_bucket, tmp))
            client.remove_object(s.lake_bucket, tmp)
            changed.append({"object": obj.object_name, "zone": prefix, "rows_before": before, "rows_dropped": hit,
                            "rows_after": before - hit, "etag_before": obj.etag, "etag_after": new.etag})
    return changed


def rebuild_warehouse() -> dict:
    """dbt build (marts recomputed from the rewritten lake) + governed views + serving files."""
    t0 = time.monotonic()
    env = dict(os.environ)
    cmd = ["dbt-ol", "build"] if env.get("OPENLINEAGE_URL") else ["dbt", "build"]
    env.setdefault("OPENLINEAGE_NAMESPACE", settings().lineage_namespace)
    res = subprocess.run(cmd, cwd=settings().dbt_project_dir, env=env, capture_output=True, text=True)
    if res.returncode != 0:
        raise RuntimeError("dbt build failed:\n" + res.stdout[-4000:])
    summary = next((l for l in res.stdout.splitlines() if "PASS=" in l), "")
    con = connect()
    init_raw(con)
    enforce.apply(con)
    published = enforce.publish(con)
    con.close()
    return {"dbt": summary.split("  ", 1)[-1].strip(), "serving": {r: v["key"] for r, v in published.items()},
            "seconds": round(time.monotonic() - t0, 2)}


def serving_count(role: str, sql: str) -> int:
    """Run a count against a role's published serving file (as the pipeline)."""
    s = settings()
    con = connect(":memory:")
    con.execute(f"ATTACH 's3://{s.warehouse_bucket}/serving/{role}/warehouse.duckdb' AS srv (READ_ONLY)")
    n = con.execute(sql.replace("{db}", "srv")).fetchone()[0]
    con.close()
    return n


def write_evidence(report: dict, kind: str) -> dict:
    """JSON + markdown, stored in the evidence bucket and EVIDENCE_DIR."""
    s = settings()
    body = json.dumps(report, indent=2, default=str, sort_keys=False)
    report_sha = hashlib.sha256(body.encode()).hexdigest()
    md = render_markdown(report, report_sha)
    rid = report["run_id"]
    client = Minio(s.s3_host, access_key=s.s3_access_key, secret_key=s.s3_secret_key, secure=s.s3_secure)
    keys = {}
    for ext, data, ctype in (("json", body, "application/json"), ("md", md, "text/markdown")):
        key = f"{kind}/{rid}.{ext}"
        raw = data.encode()
        client.put_object(s.evidence_bucket, key, io.BytesIO(raw), len(raw), content_type=ctype)
        keys[ext] = f"s3://{s.evidence_bucket}/{key}"
    out_dir = os.environ.get("EVIDENCE_DIR")
    if out_dir:
        Path(out_dir).mkdir(parents=True, exist_ok=True)
        Path(out_dir, f"{rid}.json").write_text(body)
        Path(out_dir, f"{rid}.md").write_text(md)
    return {"report_sha256": report_sha, **keys}


def render_markdown(r: dict, sha: str) -> str:
    L = [f"# {r['title']}", "", f"- Run id: `{r['run_id']}`", f"- Kind: {r['kind']}",
         f"- Started: {r['started_at']}", f"- Finished: {r['finished_at']}",
         f"- Catalog: `catalog/classification.yaml` sha256 `{r['catalog_sha256']}`",
         f"- Result: **{'PASS' if r['verified'] else 'FAIL'}**", f"- JSON report sha256: `{sha}`", ""]
    if r.get("request"):
        L += ["## Request", ""] + [f"- {k}: `{v}`" for k, v in r["request"].items()] + [""]
    if r.get("rules"):
        L += ["## Rules applied", "", "| Rule | Table | Action | Window | Cutoff | Basis | Rows affected (source) |",
              "|---|---|---|---|---|---|---|"]
        for x in r["rules"]:
            L.append(f"| {x['rule']} | {x['table']} | {x['action']} | {x['days']} d on `{x['time_column']}` "
                     f"| {x['cutoff']} | {x['basis']} | {x['source_rows']} |")
        L.append("")
    L += ["## Actions per store", ""]
    for store, detail in r["actions"].items():
        L.append(f"### {store}")
        L.append("")
        L.append("```json")
        L.append(json.dumps(detail, indent=2, default=str)[:6000])
        L.append("```")
        L.append("")
    L += ["## Verification (must all be 0)", "", "| Store | Check | Rows remaining |", "|---|---|---|"]
    for v in r["verification"]:
        L.append(f"| {v['store']} | `{v['check']}` | {v['remaining']} |")
    L += ["", "## Notes", ""] + [f"- {n}" for n in r.get("notes", [])] + [""]
    return "\n".join(L)
