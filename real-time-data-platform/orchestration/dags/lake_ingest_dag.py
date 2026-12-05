"""lake_ingest_dag: curate the CDC landing zone into curated/<table>/date=<ds>/.

One run per daily data interval. The task rebuilds that interval's curated
objects from the full change log and overwrites them, so re-runs and
backfills are idempotent (see dataplatform/orchestration/lake_ingest.py).

Retry demonstration: trigger with conf {"fail_on_try": 1}; the first attempt
exits non-zero on purpose and the retry succeeds.
"""
from __future__ import annotations

import pendulum

from airflow.sdk import DAG

from rtdp_common import DEFAULT_ARGS, pod_task

with DAG(
    dag_id="lake_ingest_dag",
    schedule="@daily",
    start_date=pendulum.datetime(2026, 9, 1, tz="UTC"),
    catchup=False,
    max_active_runs=4,
    default_args=DEFAULT_ARGS,
    tags=["real-time-data-platform", "lake"],
    doc_md=__doc__,
) as dag:
    pod_task(
        "curate",
        ["python", "-m", "dataplatform.orchestration.lake_ingest",
         "--date", "{{ ds }}",
         "--try-number", "{{ ti.try_number }}",
         "--fail-on-try", "{{ (dag_run.conf or {}).get('fail_on_try', 0) }}"],
    )
