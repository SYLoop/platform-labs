"""Runtime configuration, from the environment only (12-factor).

Nothing here has a secret default: credentials come from the env file
written by scripts/local.sh (compose) or from Kubernetes Secrets.
"""
from __future__ import annotations

import os
from dataclasses import dataclass, field


def _env(name: str, default: str | None = None) -> str:
    value = os.environ.get(name, default)
    if value is None:
        raise RuntimeError(f"missing required environment variable {name}")
    return value


@dataclass(frozen=True)
class Settings:
    source_dsn: str = field(default_factory=lambda: _env("SOURCE_DSN", ""))
    kafka_bootstrap: str = field(default_factory=lambda: _env("KAFKA_BOOTSTRAP", "kafka:9092"))
    registry_url: str = field(default_factory=lambda: _env("REGISTRY_URL", "http://apicurio:8080"))
    topic_prefix: str = field(default_factory=lambda: _env("TOPIC_PREFIX", "commerce"))
    source_schema: str = field(default_factory=lambda: _env("SOURCE_SCHEMA", "shop"))
    s3_endpoint: str = field(default_factory=lambda: _env("S3_ENDPOINT", "http://minio:9000"))
    s3_access_key: str = field(default_factory=lambda: _env("S3_ACCESS_KEY", ""))
    s3_secret_key: str = field(default_factory=lambda: _env("S3_SECRET_KEY", ""))
    s3_region: str = field(default_factory=lambda: _env("S3_REGION", "us-east-1"))
    lake_bucket: str = field(default_factory=lambda: _env("LAKE_BUCKET", "rtdp-lake"))
    warehouse_bucket: str = field(default_factory=lambda: _env("WAREHOUSE_BUCKET", "rtdp-warehouse"))
    evidence_bucket: str = field(default_factory=lambda: _env("EVIDENCE_BUCKET", "rtdp-evidence"))
    warehouse_path: str = field(default_factory=lambda: _env("WAREHOUSE_PATH", "/data/warehouse.duckdb"))
    openlineage_url: str = field(default_factory=lambda: _env("OPENLINEAGE_URL", ""))
    lineage_namespace: str = field(default_factory=lambda: _env("LINEAGE_NAMESPACE", "real-time-data-platform"))
    catalog_path: str = field(default_factory=lambda: _env("CATALOG_PATH", "/app/catalog/classification.yaml"))
    dbt_project_dir: str = field(default_factory=lambda: _env("DBT_PROJECT_DIR", "/app/dbt"))

    @property
    def tables(self) -> list[str]:
        return ["customers", "orders", "payments"]

    def topic(self, table: str) -> str:
        return f"{self.topic_prefix}.{self.source_schema}.{table}"

    @property
    def s3_host(self) -> str:
        return self.s3_endpoint.split("://", 1)[-1]

    @property
    def s3_secure(self) -> bool:
        return self.s3_endpoint.startswith("https://")


def settings() -> Settings:
    return Settings()
