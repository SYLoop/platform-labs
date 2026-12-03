#!/bin/sh
# MLflow tracking + model registry server. Backend store: the shared
# PostgreSQL (database mlflow); artifacts: the shared MinIO
# (s3://aml-mlflow), proxied by this server so clients never hold S3
# credentials (--serve-artifacts). Schema migrations run on start.
set -eu
exec mlflow server \
  --backend-store-uri "postgresql+psycopg://mlflow:${MLFLOW_DB_PASSWORD:?}@${PGHOST:-postgres}:5432/mlflow" \
  --artifacts-destination "s3://${ARTIFACT_BUCKET:-aml-mlflow}/artifacts" \
  --serve-artifacts \
  --host 0.0.0.0 --port "${MLFLOW_PORT:-5000}" \
  --workers "${MLFLOW_WORKERS:-2}" \
  --allowed-hosts "${MLFLOW_ALLOWED_HOSTS:-mlflow,mlflow:5000,mlflow:5050,localhost,localhost:5000,localhost:5050,127.0.0.1,127.0.0.1:5000,127.0.0.1:5050}"
