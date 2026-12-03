"""One-shot, idempotent setup of this project's footprint on the SHARED
services (it never runs its own Postgres or MinIO).

PostgreSQL (ADMIN_PG_DSN = shared-services superuser):
  role mlflow, db mlflow (owner mlflow): MLflow tracking + model registry
MinIO (root credentials):
  buckets aml-data (datasets), aml-mlflow (MLflow artifacts)
  users   aml-pipeline (read/write aml-data; training jobs, ingest)
          aml-mlflow   (read/write aml-mlflow; only the MLflow server,
                        which proxies artifacts for every client)
"""
from __future__ import annotations

import os
import sys
import time

import psycopg
from minio import Minio
from minio.credentials import StaticProvider
from minio.minioadmin import MinioAdmin
from psycopg import sql

from mlplatform.config import settings

ARTIFACT_BUCKET = os.environ.get("ARTIFACT_BUCKET", "aml-mlflow")


def _wait_pg(dsn: str, timeout: float = 120) -> None:
    deadline = time.monotonic() + timeout
    while True:
        try:
            with psycopg.connect(dsn, connect_timeout=3):
                return
        except psycopg.OperationalError:
            if time.monotonic() > deadline:
                raise
            time.sleep(2)


def postgres(admin_dsn: str) -> None:
    _wait_pg(admin_dsn)
    pw = os.environ["MLFLOW_DB_PASSWORD"]
    with psycopg.connect(admin_dsn, autocommit=True) as conn, conn.cursor() as cur:
        cur.execute("SELECT 1 FROM pg_roles WHERE rolname = 'mlflow'")
        verb = "ALTER" if cur.fetchone() else "CREATE"
        cur.execute(sql.SQL("{} ROLE mlflow WITH LOGIN PASSWORD {}").format(sql.SQL(verb), sql.Literal(pw)))
        cur.execute("SELECT 1 FROM pg_database WHERE datname = 'mlflow'")
        if not cur.fetchone():
            cur.execute("CREATE DATABASE mlflow OWNER mlflow")
    print("postgres: role + database mlflow ready")


def _rw_policy(bucket: str) -> dict:
    return {"Version": "2012-10-17", "Statement": [{"Effect": "Allow", "Action": ["s3:*"],
            "Resource": [f"arn:aws:s3:::{bucket}", f"arn:aws:s3:::{bucket}/*"]}]}


def minio() -> None:
    s = settings()
    root_user, root_pw = os.environ["MINIO_ROOT_USER"], os.environ["MINIO_ROOT_PASSWORD"]
    client = Minio(s.s3_host, access_key=root_user, secret_key=root_pw, secure=s.s3_secure)
    for _ in range(60):
        try:
            client.list_buckets()
            break
        except Exception:  # noqa: BLE001 - MinIO still starting
            time.sleep(2)
    admin = MinioAdmin(endpoint=s.s3_host, credentials=StaticProvider(root_user, root_pw), secure=s.s3_secure)
    for bucket, user, secret_env in ((s.data_bucket, "aml-pipeline", "PIPELINE_S3_SECRET"),
                                     (ARTIFACT_BUCKET, "aml-mlflow", "MLFLOW_S3_SECRET")):
        if not client.bucket_exists(bucket):
            client.make_bucket(bucket)
        admin.policy_add(user, policy=_rw_policy(bucket))
        admin.user_add(user, os.environ[secret_env])
        try:
            admin.attach_policy([user], user=user)
        except Exception as exc:  # noqa: BLE001 - already attached on re-runs
            if "already" not in str(exc).lower():
                raise
    print(f"minio: buckets {s.data_bucket}, {ARTIFACT_BUCKET}; users aml-pipeline, aml-mlflow ready")


def main() -> int:
    postgres(os.environ["ADMIN_PG_DSN"])
    minio()
    return 0


if __name__ == "__main__":
    sys.exit(main())
