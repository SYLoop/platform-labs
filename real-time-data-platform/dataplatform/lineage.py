"""OpenLineage events (to Marquez) for the jobs this project owns.

Dataset naming follows the OpenLineage naming spec so the graph joins
across producers:
  Kafka topic     namespace kafka://<bootstrap>      name <topic>      (Debezium emits these)
  lake (MinIO)    namespace s3://<lake bucket>       name raw/<table>
  warehouse       namespace duckdb://<warehouse path> name warehouse.raw.<table>   (dbt-ol uses the same)
"""
from __future__ import annotations

import uuid
from datetime import datetime, timezone

import requests

PRODUCER = "https://github.com/yansigit/platform-labs/tree/main/real-time-data-platform"
SCHEMA_URL = "https://openlineage.io/spec/2-0-2/OpenLineage.json#/definitions/RunEvent"
FACET = "https://openlineage.io/spec/facets/1-0-0/"


def new_run_id() -> str:
    return str(uuid.uuid4())


def _iso(ts: float) -> str:
    return datetime.fromtimestamp(ts, tz=timezone.utc).isoformat()


def _facet(name: str, **body) -> dict:
    return {"_producer": PRODUCER, "_schemaURL": f"{FACET}{name}.json", **body}


def schema_facet(columns: list[tuple[str, str]]) -> dict:
    return _facet("SchemaDatasetFacet", fields=[{"name": n, "type": t} for n, t in columns])


def identity_column_lineage(columns: list[str], ns: str, name: str) -> dict:
    return _facet("ColumnLineageDatasetFacet", fields={
        c: {"inputFields": [{"namespace": ns, "name": name, "field": c,
                             "transformations": [{"type": "DIRECT", "subtype": "IDENTITY"}]}]}
        for c in columns})


def kafka_ns(s) -> str:
    return f"kafka://{s.kafka_bootstrap}"


def lake_ns(s) -> str:
    return f"s3://{s.lake_bucket}"


def warehouse_ns(s) -> str:
    return f"duckdb://{s.warehouse_path}"


def emit(url: str, event_type: str, job_ns: str, job: str, run_id: str, ts: float,
         inputs: list[dict], outputs: list[dict], job_facets: dict | None = None,
         run_facets: dict | None = None) -> None:
    if not url:
        return
    event = {
        "eventType": event_type, "eventTime": _iso(ts), "producer": PRODUCER, "schemaURL": SCHEMA_URL,
        "run": {"runId": run_id, "facets": run_facets or {}},
        "job": {"namespace": job_ns, "name": job, "facets": job_facets or {}},
        "inputs": inputs, "outputs": outputs,
    }
    r = requests.post(url.rstrip("/") + "/api/v1/lineage", json=event, timeout=10)
    r.raise_for_status()


def _avro_type(f: dict) -> str:
    t = f["type"]
    if isinstance(t, list):
        t = [x for x in t if x != "null"][0]
    if isinstance(t, dict):
        return t.get("connect.name") or t.get("logicalType") or t.get("type")
    return t


def emit_sink_window(s, table: str, fields: list[dict], run_id: str, start: float, end: float, rows: int) -> None:
    cols = [f["name"] for f in fields]
    topic = s.topic(table)
    inp = {"namespace": kafka_ns(s), "name": topic,
           "facets": {"schema": schema_facet([(f["name"], _avro_type(f)) for f in fields])}}
    out = {"namespace": lake_ns(s), "name": f"raw/{table}",
           "facets": {"schema": schema_facet([(f["name"], _avro_type(f)) for f in fields]
                                             + [("_op", "string"), ("_lsn", "long"), ("_source_ts_ms", "long")]),
                      "columnLineage": identity_column_lineage(cols, kafka_ns(s), topic)},
           "outputFacets": {"outputStatistics": {"_producer": PRODUCER,
                                                 "_schemaURL": f"{FACET}OutputStatisticsOutputDatasetFacet.json",
                                                 "rowCount": rows}}}
    job = f"lake-sink.{table}"
    emit(s.openlineage_url, "START", s.lineage_namespace, job, run_id, start, [inp], [out])
    emit(s.openlineage_url, "COMPLETE", s.lineage_namespace, job, run_id, end, [inp], [out])
