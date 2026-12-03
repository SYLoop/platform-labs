"""Prediction API: serves the registry's `champion` alias.

Auth: `X-API-Key` header; keys map to roles via
API_KEYS="admin:<k>,scorer:<k>,viewer:<k>" (same pattern as the other
platforms). viewer < scorer < admin.

  GET  /health             liveness (no auth)
  GET  /ready              200 once a champion is loaded (no auth)
  GET  /v1/whoami          role of the key                      (viewer)
  GET  /v1/model           served version, family, metrics      (viewer)
  POST /v1/predict         1..1000 validated records -> scores  (scorer)
  POST /v1/admin/reload    re-resolve the champion alias now    (admin)

The alias is re-resolved every MODEL_REFRESH_S seconds, so a promotion by
the retraining job reaches the API without a redeploy.
"""
from __future__ import annotations

import hmac
import os
import threading
import time
from typing import Literal

import pandas as pd
from fastapi import Depends, FastAPI, Header, HTTPException
from pydantic import BaseModel, ConfigDict, Field

from mlplatform.config import settings

REFRESH_S = float(os.environ.get("MODEL_REFRESH_S", "60"))
RANK = {"viewer": 0, "scorer": 1, "admin": 2}
app = FastAPI(title="Applied ML Platform prediction API", version="1.0.0")


class Record(BaseModel):
    """One bank-marketing contact (UCI Bank Marketing columns; `duration` is
    deliberately absent, see feature set v1)."""

    model_config = ConfigDict(populate_by_name=True, extra="forbid")

    age: int = Field(ge=17, le=100)
    job: Literal["admin.", "blue-collar", "entrepreneur", "housemaid", "management", "retired", "self-employed",
                 "services", "student", "technician", "unemployed", "unknown"]
    marital: Literal["divorced", "married", "single", "unknown"]
    education: Literal["basic.4y", "basic.6y", "basic.9y", "high.school", "illiterate", "professional.course",
                       "university.degree", "unknown"]
    default: Literal["no", "unknown", "yes"]
    housing: Literal["no", "unknown", "yes"]
    loan: Literal["no", "unknown", "yes"]
    contact: Literal["cellular", "telephone"]
    month: Literal["jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"]
    day_of_week: Literal["mon", "tue", "wed", "thu", "fri"]
    campaign: int = Field(ge=1, le=100)
    pdays: int = Field(ge=0, le=999, description="days since previous contact; 999 = never contacted")
    previous: int = Field(ge=0, le=100)
    poutcome: Literal["failure", "nonexistent", "success"]
    emp_var_rate: float = Field(alias="emp.var.rate", ge=-10, le=10)
    cons_price_idx: float = Field(alias="cons.price.idx", ge=80, le=110)
    cons_conf_idx: float = Field(alias="cons.conf.idx", ge=-80, le=0)
    euribor3m: float = Field(ge=0, le=10)
    nr_employed: float = Field(alias="nr.employed", ge=4000, le=6000)


class PredictRequest(BaseModel):
    model_config = ConfigDict(extra="forbid")
    records: list[Record] = Field(min_length=1, max_length=1000)


class Champion:
    def __init__(self):
        self.lock = threading.Lock()
        self.model = None
        self.info: dict = {}
        self.checked = 0.0

    def _load(self) -> None:
        import mlflow
        from mlflow import MlflowClient

        s = settings()
        mlflow.set_tracking_uri(s.mlflow_uri)
        client = MlflowClient()
        mv = client.get_model_version_by_alias(s.model_name, "champion")
        if self.info.get("version") == mv.version and self.model is not None:
            return
        model = mlflow.sklearn.load_model(f"models:/{s.model_name}/{mv.version}")
        run = client.get_run(mv.run_id)
        self.model = model
        self.info = {"name": s.model_name, "alias": "champion", "version": mv.version,
                     "family": mv.tags.get("family"), "feature_set": mv.tags.get("feature_set"),
                     "train_through_slice": mv.tags.get("train_through"), "threshold": float(mv.tags["threshold"]),
                     "run_id": mv.run_id, "decision": mv.tags.get("decision"),
                     "holdout": {k.removeprefix("holdout_"): v for k, v in run.data.metrics.items()
                                 if k.startswith("holdout_")},
                     "loaded_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())}

    def get(self, force: bool = False):
        with self.lock:
            if force or self.model is None or time.monotonic() - self.checked > REFRESH_S:
                try:
                    self._load()
                    self.checked = time.monotonic()
                except Exception as exc:  # noqa: BLE001 - keep serving the last good model
                    self.checked = time.monotonic()
                    if self.model is None:
                        raise HTTPException(503, f"champion model unavailable: {type(exc).__name__}") from exc
            return self.model, dict(self.info)


champion = Champion()


def _keys() -> dict[str, str]:
    out = {}
    for pair in os.environ.get("API_KEYS", "").split(","):
        if ":" in pair:
            role, key = pair.split(":", 1)
            if role.strip() in RANK and key.strip():
                out[key.strip()] = role.strip()
    return out


def role_of(x_api_key: str = Header(default="")) -> str:
    for key, role in _keys().items():
        if x_api_key and hmac.compare_digest(key, x_api_key):
            return role
    raise HTTPException(status_code=401, detail="invalid or missing X-API-Key")


def require(minimum: str):
    def dep(role: str = Depends(role_of)) -> str:
        if RANK[role] < RANK[minimum]:
            raise HTTPException(status_code=403, detail=f"role {role!r} may not do this (needs {minimum})")
        return role
    return dep


@app.get("/health")
def health():
    return {"status": "ok"}


@app.get("/ready")
def ready():
    _, info = champion.get()
    return {"status": "ready", "version": info["version"]}


@app.get("/v1/whoami")
def whoami(role: str = Depends(require("viewer"))):
    return {"role": role}


@app.get("/v1/model")
def model_info(role: str = Depends(require("viewer"))):
    _, info = champion.get()
    return info


@app.post("/v1/predict")
def predict(req: PredictRequest, role: str = Depends(require("scorer"))):
    model, info = champion.get()
    df = pd.DataFrame([r.model_dump(by_alias=True) for r in req.records])
    t0 = time.perf_counter()
    p = model.predict_proba(df)[:, 1]
    ms = (time.perf_counter() - t0) * 1000
    thr = info["threshold"]
    return {"model": {"name": info["name"], "version": info["version"], "family": info["family"]},
            "threshold": thr, "inference_ms": round(ms, 3),
            "predictions": [{"probability": round(float(x), 6), "label": "yes" if x >= thr else "no"} for x in p]}


@app.post("/v1/admin/reload")
def reload(role: str = Depends(require("admin"))):
    _, info = champion.get(force=True)
    return {"reloaded": True, "version": info["version"]}
