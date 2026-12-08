"""lake_ingest_dag: curate the CDC landing zone, then compact it.

`curate` rebuilds curated/<table>/date=<ds>/data.parquet (current state by
business date). `compact` is the PySpark job in
batch-processing/jobs/compact_lake.py. It reads the Hive landing prefix and
the existing CDC landing prefix and writes curated/table=<table>/date=<ds>/
as lake/LAKE-LAYOUT.md specifies. Neither task invents a third layout.

Retry demonstration: trigger with conf {"fail_on_try": 1}; the first attempt
of `curate` exits non-zero on purpose and the retry succeeds.
"""
from __future__ import annotations

import pendulum
from kubernetes.client import models as k8s

from airflow.sdk import DAG

from rtdp_common import DEFAULT_ARGS, SPARK_IMAGE, pod_task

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
    curate = pod_task(
        "curate",
        ["python", "-m", "dataplatform.orchestration.lake_ingest",
         "--date", "{{ ds }}",
         "--try-number", "{{ ti.try_number }}",
         "--fail-on-try", "{{ (dag_run.conf or {}).get('fail_on_try', 0) }}"],
    )
    # The Spark image runs as uid 185. Paths are the layout standard.
    compact = pod_task(
        "compact",
        ["/opt/spark/bin/spark-submit", "--master", "local[*]",
         "/opt/rtdp/jobs/compact_lake.py",
         "--landing", "s3a://rtdp-lake/landing", "--landing-layout", "hive",
         "--landing", "s3a://rtdp-lake/raw", "--landing-layout", "cdc",
         "--curated", "s3a://rtdp-lake/curated",
         "--run-id", "lake_ingest_{{ ds }}"],
        image=SPARK_IMAGE,
        security_context=k8s.V1PodSecurityContext(
            run_as_non_root=True, run_as_user=185, run_as_group=185, fs_group=185),
        resources=k8s.V1ResourceRequirements(requests={"cpu": "200m", "memory": "1Gi"},
                                             limits={"memory": "4Gi"}),
    )
    curate >> compact
