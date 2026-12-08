"""dbt_batch_dag: the platform's dbt project as orchestrated tasks.

refresh_raw -> dbt_run (staging + marts) -> dbt_test (quality gate) -> publish

publish (governed per-role serving files on MinIO, read by the API) runs
only if every dbt test passed: a failing test fails dbt_test and leaves
publish upstream_failed, so bad data never reaches the serving layer.
"""
from __future__ import annotations

import pendulum

from airflow.sdk import DAG

from rtdp_common import DEFAULT_ARGS, pod_task

with DAG(
    dag_id="dbt_batch_dag",
    schedule="*/30 * * * *",
    start_date=pendulum.datetime(2026, 12, 1, tz="UTC"),
    catchup=False,
    max_active_runs=1,
    default_args=DEFAULT_ARGS,
    tags=["real-time-data-platform", "dbt"],
    doc_md=__doc__,
) as dag:
    refresh_raw = pod_task("refresh_raw", ["python", "-m", "dataplatform.warehouse.duck", "init"], warehouse=True)
    dbt_run = pod_task("dbt_run", ["sh", "-c", "cd /app/dbt && dbt-ol run"], warehouse=True)
    # Quality gate: a data test failure is a data problem, not a flaky
    # task, so it is not retried.
    dbt_test = pod_task("dbt_test", ["sh", "-c", "cd /app/dbt && dbt-ol test"], warehouse=True, retries=0)
    publish = pod_task("publish", ["sh", "-c", "python -m dataplatform.governance.enforce check && "
                                               "python -m dataplatform.governance.enforce publish && "
                                               "python -m dataplatform.lake.publish_mart --run-id {{ ts_nodash }}"],
                        warehouse=True)
    refresh_raw >> dbt_run >> dbt_test >> publish
