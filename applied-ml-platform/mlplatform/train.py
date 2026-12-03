"""Training: a scikit-learn baseline (logistic regression) and XGBoost on
the same versioned features, evaluated on a chronological validation
split (model selection, threshold) and on the next, unseen time slice
(holdout). Every fit is an MLflow run; the selected family is registered.

  python -m mlplatform.train initial [--force]   first champion (slices 0..INITIAL_TRAIN_SLICES-1)
"""
from __future__ import annotations

import argparse
import json
import os
import platform
import sys
import tempfile
import time
from dataclasses import dataclass, field
from pathlib import Path

import mlflow
import numpy as np
import pandas as pd
from mlflow import MlflowClient
from mlflow.models import infer_signature
from sklearn.linear_model import LogisticRegression
from sklearn.pipeline import Pipeline
from xgboost import XGBClassifier

from mlplatform import data, evaluate, features, report
from mlplatform.config import settings

FAMILIES = ("logreg", "xgboost")
VAL_FRACTION = 0.15
# skops (MLflow's default sklearn format) refuses unknown callables unless listed.
TRUSTED_TYPES = ["mlplatform.features.add_derived", "xgboost.core.Booster", "xgboost.sklearn.XGBClassifier"]


@dataclass
class Candidate:
    family: str
    model: Pipeline
    params: dict
    threshold: float
    val: dict
    holdout: dict = field(default_factory=dict)
    fit_seconds: float = 0.0
    run_id: str = ""
    model_uri: str = ""


def _split(train: pd.DataFrame) -> tuple[pd.DataFrame, pd.DataFrame]:
    cut = int(len(train) * (1 - VAL_FRACTION))  # chronological: validation = the latest rows
    return train.iloc[:cut], train.iloc[cut:]


def fit_family(family: str, train: pd.DataFrame, seed: int, version: str = features.DEFAULT_VERSION) -> Candidate:
    fit_df, val_df = _split(train)
    y_fit, y_val = features.target(fit_df, version), features.target(val_df, version)
    t0 = time.perf_counter()
    if family == "logreg":
        params = {"C": 0.5, "max_iter": 2000, "solver": "lbfgs"}
        prep = features.preprocessor(version, scale=True)
        clf = LogisticRegression(**params, random_state=seed)
        Xf = prep.fit_transform(fit_df)
        clf.fit(Xf, y_fit)
    elif family == "xgboost":
        params = {"n_estimators": 800, "learning_rate": 0.03, "max_depth": 4, "min_child_weight": 5,
                  "subsample": 0.8, "colsample_bytree": 0.8, "reg_lambda": 1.0, "early_stopping_rounds": 50,
                  "eval_metric": "auc", "tree_method": "hist", "n_jobs": int(os.environ.get("XGB_THREADS", "4"))}
        prep = features.preprocessor(version, scale=False)
        clf = XGBClassifier(**params, random_state=seed)
        Xf, Xv = prep.fit_transform(fit_df), None
        Xv = prep.transform(val_df)
        clf.fit(Xf, y_fit, eval_set=[(Xv, y_val)], verbose=False)
        params = {**params, "best_iteration": int(clf.best_iteration)}
    else:
        raise ValueError(family)
    model = Pipeline([("features", prep), ("model", clf)])
    fit_s = time.perf_counter() - t0
    p_val = model.predict_proba(val_df)[:, 1]
    thr = evaluate.best_f1_threshold(y_val, p_val)
    return Candidate(family, model, params, thr, evaluate.metrics(y_val, p_val, thr), fit_seconds=fit_s)


def score(model: Pipeline, df: pd.DataFrame, threshold: float, version: str = features.DEFAULT_VERSION):
    p = model.predict_proba(df)[:, 1]
    return p, evaluate.metrics(features.target(df, version), p, threshold)


def env_info() -> dict:
    import sklearn
    import xgboost

    return {"python": platform.python_version(), "sklearn": sklearn.__version__, "xgboost": xgboost.__version__,
            "mlflow": mlflow.__version__, "host_cpus": os.cpu_count()}


def log_candidate(c: Candidate, ctx: dict, holdout_df: pd.DataFrame) -> None:
    """Child run for one family: params, val_/holdout_ metrics, the model."""
    spec = features.load_spec()
    with mlflow.start_run(run_name=f"{ctx['run_kind']}-{c.family}", nested=True) as run:
        c.run_id = run.info.run_id
        mlflow.log_params({f"model.{k}": v for k, v in c.params.items()})
        mlflow.log_params({"family": c.family, "feature_set": spec["version"], "feature_set_sha256": spec["sha256"],
                           "train_slices": f"0-{ctx['train_through']}", "eval_slice": ctx["eval_slice"],
                           "train_rows": ctx["train_rows"], "threshold": round(c.threshold, 6)})
        mlflow.log_metrics({f"val_{k}": v for k, v in c.val.items() if isinstance(v, float)})
        mlflow.log_metrics({f"holdout_{k}": v for k, v in c.holdout.items() if isinstance(v, float)})
        mlflow.log_metric("fit_seconds", c.fit_seconds)
        example = holdout_df[features.input_columns()].head(3)
        info = mlflow.sklearn.log_model(c.model, name="model", input_example=example, skops_trusted_types=TRUSTED_TYPES,
                                 signature=infer_signature(example, c.model.predict_proba(example)[:, 1]))
        c.model_uri = info.model_uri


def register(client: MlflowClient, c: Candidate, ctx: dict) -> str:
    s = settings()
    try:
        client.get_registered_model(s.model_name)
    except Exception:  # noqa: BLE001
        client.create_registered_model(s.model_name, description=(
            "Bank-marketing term-deposit propensity (UCI Bank Marketing, CC BY 4.0). Aliases: champion = "
            "served by the API; challenger = the latest retrained candidate."))
    mv = client.create_model_version(s.model_name, source=c.model_uri, run_id=c.run_id)
    for k, v in {"family": c.family, "feature_set": features.load_spec()["version"],
                 "train_through": ctx["train_through"], "eval_slice": ctx["eval_slice"],
                 "threshold": round(c.threshold, 6), "holdout_roc_auc": round(c.holdout["roc_auc"], 6)}.items():
        client.set_model_version_tag(s.model_name, mv.version, k, str(v))
    return mv.version


def train_window(df: pd.DataFrame, train_through: int, eval_slice: int, seed: int, run_kind: str):
    train = df[df["slice"] <= train_through]
    holdout = df[df["slice"] == eval_slice]
    ctx = {"run_kind": run_kind, "train_through": train_through, "eval_slice": eval_slice,
           "train_rows": len(train), "holdout_rows": len(holdout)}
    cands = []
    for fam in FAMILIES:
        c = fit_family(fam, train, seed)
        _, c.holdout = score(c.model, holdout, c.threshold)
        log_candidate(c, ctx, holdout)
        cands.append(c)
    chosen = max(cands, key=lambda c: c.val["roc_auc"])  # selection on validation, never on the holdout
    return ctx, cands, chosen, holdout


def random_split_reference(df: pd.DataFrame, seed: int) -> dict:
    """In-distribution reference: the same families on a random 80/20 split
    of the WHOLE dataset (uses future rows, so never a deployable number;
    it shows how much of the holdout gap is drift rather than the model)."""
    from sklearn.model_selection import train_test_split
    from sklearn.metrics import roc_auc_score

    tr, te = train_test_split(df, test_size=0.2, random_state=seed, stratify=df["y"])
    tr = tr.sample(frac=1.0, random_state=seed)
    return {fam: round(float(roc_auc_score(features.target(te), fit_family(fam, tr, seed).model.predict_proba(te)[:, 1])), 4)
            for fam in FAMILIES}


def _write_reports(name: str, payload: dict, md: str) -> None:
    with tempfile.TemporaryDirectory() as d:
        Path(d, f"{name}.json").write_text(json.dumps(payload, indent=1, default=str))
        Path(d, f"{name}.md").write_text(md)
        mlflow.log_artifacts(d, artifact_path="reports")
    out = os.environ.get("REPORT_DIR")
    if out:
        Path(out).mkdir(parents=True, exist_ok=True)
        Path(out, f"{name}.json").write_text(json.dumps(payload, indent=1, default=str))
        Path(out, f"{name}.md").write_text(md)


def initial(force: bool = False) -> int:
    s = settings()
    mlflow.set_tracking_uri(s.mlflow_uri)
    mlflow.set_experiment(s.experiment)
    client = MlflowClient()
    try:
        cur = client.get_model_version_by_alias(s.model_name, "champion")
        if not force:
            print(json.dumps({"status": "champion exists", "version": cur.version}))
            return 0
    except Exception:  # noqa: BLE001 - no champion yet
        pass
    t0 = time.perf_counter()
    df = data.load(s.n_slices)
    through, ev = s.initial_train_slices - 1, s.initial_train_slices
    with mlflow.start_run(run_name="initial-training") as parent:
        mlflow.set_tags({"run_kind": "initial", "feature_set": features.load_spec()["version"]})
        mlflow.log_params({"train_slices": f"0-{through}", "eval_slice": ev, "n_slices": s.n_slices,
                           "seed": s.seed, **{f"env.{k}": v for k, v in env_info().items()}})
        ctx, cands, chosen, holdout = train_window(df, through, ev, s.seed, "initial")
        version = register(client, chosen, ctx)
        client.set_registered_model_alias(s.model_name, "champion", version)
        client.set_model_version_tag(s.model_name, version, "decision", "initial champion")
        payload = {"kind": "model-comparison", "parent_run_id": parent.info.run_id, "context": ctx,
                   "slices": data.slice_summary(df), "selected": chosen.family, "registered_version": version,
                   "candidates": [{"family": c.family, "run_id": c.run_id, "params": c.params,
                                   "fit_seconds": round(c.fit_seconds, 3), "validation": c.val,
                                   "holdout": c.holdout,
                                   "holdout_calibration": evaluate.calibration_table(
                                       features.target(holdout), c.model.predict_proba(holdout)[:, 1])}
                                  for c in cands],
                   "random_split_reference_roc_auc": random_split_reference(df, s.seed),
                   "env": env_info(), "elapsed_seconds": round(time.perf_counter() - t0, 2)}
        mlflow.log_metric("elapsed_seconds", payload["elapsed_seconds"])
        _write_reports("model-comparison", payload, report.comparison_md(payload))
    print(json.dumps({"status": "champion registered", "version": version, "family": chosen.family,
                      "holdout_roc_auc": round(chosen.holdout["roc_auc"], 4),
                      "elapsed_seconds": payload["elapsed_seconds"]}))
    return 0


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(prog="mlplatform.train")
    ap.add_argument("cmd", choices=["initial"])
    ap.add_argument("--force", action="store_true")
    a = ap.parse_args(argv)
    return initial(a.force)


if __name__ == "__main__":
    sys.exit(main())
