"""Shared task factory for the Real-Time Data Platform DAGs.

Every task runs the platform's own image (dataplatform package, dbt-duckdb,
DuckDB extensions) as a pod through KubernetesPodOperator, so the batch
layer runs exactly the code the rest of the platform runs. With the
KubernetesExecutor the operator itself also runs in its own worker pod.
"""
from __future__ import annotations

import os
from datetime import timedelta

from kubernetes.client import models as k8s

from airflow.providers.cncf.kubernetes.operators.pod import KubernetesPodOperator

NAMESPACE = os.environ.get("RTDP_NAMESPACE", "rtdp-processing")
IMAGE = os.environ.get("RTDP_APP_IMAGE", "ghcr.io/yansigit/real-time-data-platform:latest")
SPARK_IMAGE = os.environ.get("RTDP_SPARK_IMAGE", "ghcr.io/yansigit/real-time-data-platform-spark-job:latest")
SECRET = "rtdp-processing-secrets"


def _secret(name: str, key: str) -> k8s.V1EnvVar:
    return k8s.V1EnvVar(name=name, value_from=k8s.V1EnvVarSource(
        secret_key_ref=k8s.V1SecretKeySelector(name=SECRET, key=key)))


ENV = [
    _secret("COMMERCE_DB_PASSWORD", "commerce-db-password"),
    k8s.V1EnvVar(name="SOURCE_DSN", value="postgresql://commerce_app:$(COMMERCE_DB_PASSWORD)@postgres:5432/commerce"),
    k8s.V1EnvVar(name="KAFKA_BOOTSTRAP", value="kafka:9092"),
    k8s.V1EnvVar(name="REGISTRY_URL", value="http://apicurio:8080"),
    k8s.V1EnvVar(name="S3_ENDPOINT", value="http://minio:9000"),
    k8s.V1EnvVar(name="S3_ACCESS_KEY", value="rtdp-pipeline"),
    _secret("S3_SECRET_KEY", "pipeline-s3-secret"),
    _secret("GOVERNANCE_HASH_SALT", "governance-hash-salt"),
    k8s.V1EnvVar(name="OPENLINEAGE_URL", value="http://marquez:5000"),
    k8s.V1EnvVar(name="WAREHOUSE_PATH", value="/data/warehouse.duckdb"),
    k8s.V1EnvVar(name="EVIDENCE_DIR", value="/tmp/evidence"),
    k8s.V1EnvVar(name="HOME", value="/tmp"),
]

# The DuckDB warehouse file lives on one PVC that the batch tasks share
# (they run one after another: max_active_runs=1 and a single writer per DAG).
WAREHOUSE = k8s.V1Volume(name="warehouse", persistent_volume_claim=k8s.V1PersistentVolumeClaimVolumeSource(
    claim_name="rtdp-warehouse"))
WAREHOUSE_MOUNT = k8s.V1VolumeMount(name="warehouse", mount_path="/data")

DEFAULT_ARGS = {
    "owner": "real-time-data-platform",
    "retries": 2,
    "retry_delay": timedelta(seconds=20),
    "retry_exponential_backoff": True,
    "max_retry_delay": timedelta(minutes=5),
}


def pod_task(task_id: str, cmd: list[str], *, warehouse: bool = False, lineage_parent: bool = True,
             image: str | None = None, security_context=None, resources=None,
             **kw) -> KubernetesPodOperator:
    env = list(ENV)
    if lineage_parent:
        # "<namespace>/<job>/<run id>" of this Airflow task run, so the
        # platform's own OpenLineage events nest under it in Marquez.
        env.append(k8s.V1EnvVar(
            name="OPENLINEAGE_PARENT_ID",
            value="{{ macros.OpenLineageProviderPlugin.lineage_parent_id(task_instance) }}"))
    return KubernetesPodOperator(
        task_id=task_id,
        name=task_id.replace("_", "-"),
        namespace=NAMESPACE,
        image=image or IMAGE,
        image_pull_policy="IfNotPresent",
        cmds=cmd[:1],
        arguments=cmd[1:],
        env_vars=env,
        volumes=[WAREHOUSE] if warehouse else [],
        volume_mounts=[WAREHOUSE_MOUNT] if warehouse else [],
        security_context=security_context or k8s.V1PodSecurityContext(
            run_as_non_root=True, run_as_user=10001, run_as_group=10001, fs_group=10001),
        container_resources=resources or k8s.V1ResourceRequirements(requests={"cpu": "100m", "memory": "256Mi"},
                                                                    limits={"memory": "2Gi"}),
        get_logs=True,
        on_finish_action="delete_succeeded_pod",
        **kw,
    )
