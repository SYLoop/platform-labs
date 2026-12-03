"""Runtime settings, all from the environment (no secret defaults)."""
from __future__ import annotations

import os
from dataclasses import dataclass
from functools import lru_cache
from urllib.parse import urlparse


@dataclass(frozen=True)
class Settings:
    mlflow_uri: str
    experiment: str
    model_name: str
    s3_endpoint: str
    s3_access_key: str
    s3_secret_key: str
    s3_region: str
    data_bucket: str
    n_slices: int
    initial_train_slices: int
    min_auc_gain: float
    max_brier_regression: float
    bootstrap_rounds: int
    seed: int

    @property
    def s3_host(self) -> str:
        return urlparse(self.s3_endpoint).netloc or self.s3_endpoint

    @property
    def s3_secure(self) -> bool:
        return self.s3_endpoint.startswith("https://")


@lru_cache(maxsize=1)
def settings() -> Settings:
    e = os.environ.get
    return Settings(
        mlflow_uri=e("MLFLOW_TRACKING_URI", "http://mlflow:5000"),
        experiment=e("MLFLOW_EXPERIMENT", "bank-marketing-propensity"),
        model_name=e("MODEL_NAME", "bank-marketing-propensity"),
        s3_endpoint=e("S3_ENDPOINT", "http://minio:9000"),
        s3_access_key=e("S3_ACCESS_KEY", "aml-pipeline"),
        s3_secret_key=e("S3_SECRET_KEY", ""),
        s3_region=e("S3_REGION", "us-east-1"),
        data_bucket=e("DATA_BUCKET", "aml-data"),
        n_slices=int(e("N_SLICES", "10")),
        initial_train_slices=int(e("INITIAL_TRAIN_SLICES", "5")),
        min_auc_gain=float(e("MIN_AUC_GAIN", "0.005")),
        max_brier_regression=float(e("MAX_BRIER_REGRESSION", "0.005")),
        bootstrap_rounds=int(e("BOOTSTRAP_ROUNDS", "1000")),
        seed=int(e("SEED", "7")),
    )
