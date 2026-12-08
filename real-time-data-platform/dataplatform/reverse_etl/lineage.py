"""OpenLineage for one activation sync: warehouse mart column to product column."""
from __future__ import annotations

import time

from dataplatform import lineage
from dataplatform.config import settings


def mart_namespace(warehouse_path: str) -> str:
    return f"duckdb://{warehouse_path}"


def events(mart_run_id: str, run_id: str, warehouse_path: str) -> list[dict]:
    """Two run events. risk_flag on the product table is the mart's risk_flag."""
    s = settings()
    mart_ns = mart_namespace(warehouse_path)
    mart_name = "warehouse.marts.mart_customer_risk"
    product_ns = "postgres://commerce"
    product_name = "product.account_risk"
    column = lineage._facet(
        "ColumnLineageDatasetFacet",
        fields={
            "risk_flag": {"inputFields": [{
                "namespace": mart_ns,
                "name": mart_name,
                "field": "risk_flag",
                "transformations": [{"type": "DIRECT", "subtype": "IDENTITY",
                                     "description": f"activation sync {mart_run_id}"}],
            }]},
        },
    )
    inp = {"namespace": mart_ns, "name": mart_name,
           "facets": {"schema": lineage.schema_facet([("risk_flag", "string"), ("customer_id", "long")])}}
    out = {"namespace": product_ns, "name": product_name,
           "facets": {"schema": lineage.schema_facet([("risk_flag", "string"), ("customer_id", "long")]),
                      "columnLineage": column}}
    now = time.time()
    built = []
    for kind in ("START", "COMPLETE"):
        built.append({
            "eventType": kind,
            "eventTime": lineage._iso(now),
            "producer": lineage.PRODUCER,
            "schemaURL": lineage.SCHEMA_URL,
            "run": {"runId": run_id, "facets": {}},
            "job": {"namespace": s.lineage_namespace, "name": "reverse-etl.mart_customer_risk", "facets": {}},
            "inputs": [inp],
            "outputs": [out],
        })
    return built


def emit_sync(mart_run_id: str, run_id: str, warehouse_path: str) -> list[dict]:
    s = settings()
    built = events(mart_run_id, run_id, warehouse_path)
    for event in built:
        if not s.openlineage_url:
            continue
        import requests
        response = requests.post(s.openlineage_url.rstrip("/") + "/api/v1/lineage", json=event, timeout=10)
        response.raise_for_status()
    return built


def mart_build_event(run_id: str, warehouse_path: str) -> dict:
    """Lineage for a mart build this process actually ran.

    risk_flag is an aggregate of payments.risk_score (and the failed-payment
    count) keyed by shop.customers. The evidence script emits this only
    after it has built the mart from those source rows.
    """
    s = settings()
    mart_ns = mart_namespace(warehouse_path)
    product_inputs = [
        {"namespace": "postgres://commerce", "name": "commerce.shop.customers",
         "facets": {"schema": lineage.schema_facet([("customer_id", "long")])}},
        {"namespace": "postgres://commerce", "name": "commerce.shop.payments",
         "facets": {"schema": lineage.schema_facet([("risk_score", "int")])}},
    ]
    column = lineage._facet(
        "ColumnLineageDatasetFacet",
        fields={
            "customer_id": {"inputFields": [{
                "namespace": "postgres://commerce", "name": "commerce.shop.customers",
                "field": "customer_id",
                "transformations": [{"type": "DIRECT", "subtype": "IDENTITY"}],
            }]},
            "risk_flag": {"inputFields": [{
                "namespace": "postgres://commerce", "name": "commerce.shop.payments",
                "field": "risk_score",
                "transformations": [{"type": "INDIRECT", "subtype": "AGGREGATION",
                                     "description": "high when max(risk_score) >= 90 or failed payments >= 3"}],
            }]},
        },
    )
    out = {"namespace": mart_ns, "name": "warehouse.marts.mart_customer_risk",
           "facets": {"schema": lineage.schema_facet([("customer_id", "long"), ("risk_flag", "string")]),
                      "columnLineage": column}}
    now = time.time()
    return {
        "eventType": "COMPLETE",
        "eventTime": lineage._iso(now),
        "producer": lineage.PRODUCER,
        "schemaURL": lineage.SCHEMA_URL,
        "run": {"runId": run_id, "facets": {}},
        "job": {"namespace": s.lineage_namespace, "name": "warehouse.build.mart_customer_risk", "facets": {}},
        "inputs": product_inputs,
        "outputs": [out],
    }
