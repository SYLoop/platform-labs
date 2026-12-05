"""retention_dag: the governance catalog's retention windows, on a schedule.

Runs the platform's retention job (dataplatform.governance.retention):
windows come from catalog/classification.yaml; expired records are deleted
or anonymized at the source, the CDC events are awaited in the lake, lake
files are rewritten, the warehouse is rebuilt, and the same evidence report
format as the manual runs is written to s3://rtdp-evidence/.
"""
from __future__ import annotations

import pendulum

from airflow.sdk import DAG

from rtdp_common import DEFAULT_ARGS, pod_task

with DAG(
    dag_id="retention_dag",
    schedule="@daily",
    start_date=pendulum.datetime(2026, 12, 1, tz="UTC"),
    catchup=False,
    max_active_runs=1,
    default_args=DEFAULT_ARGS,
    tags=["real-time-data-platform", "governance"],
    doc_md=__doc__,
) as dag:
    pod_task("apply_retention", ["python", "-m", "dataplatform.governance.retention"], warehouse=True)
