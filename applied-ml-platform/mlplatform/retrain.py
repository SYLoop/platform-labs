"""Scheduled retraining (CronJob in the cluster; `scripts/local.sh run` locally).

Each run "releases" the next chronological slice: the latest registered
version's `train_through` + 1 becomes the newest training slice and the
slice after it is the unseen evaluation period. The run trains both
families, registers the validation-selected one as a new version with
alias `challenger`, scores challenger AND current champion on the same
evaluation slice, and moves alias `champion` only on a measured win:

  promote  iff  delta AUC >= MIN_AUC_GAIN
           and  the paired-bootstrap 90% CI lower bound of delta AUC > 0
           and  Brier(challenger) <= Brier(champion) + MAX_BRIER_REGRESSION

Everything (both fits, both scores, the bootstrap, the decision and its
reasons) is one MLflow parent run with child runs; the decision is also a
tag on the model version and a JSON/Markdown report artifact. When every
slice is used the run logs `no_new_data` and exits 0.
"""
from __future__ import annotations

import json
import sys
import time

import mlflow
from mlflow import MlflowClient

from mlplatform import data, evaluate, features, report, train
from mlplatform.config import settings


def decide(boot: dict, champ: dict, chall: dict, min_gain: float, max_brier_reg: float) -> tuple[bool, list[str]]:
    reasons, ok = [], True
    if boot["delta_auc"] >= min_gain:
        reasons.append(f"delta AUC {boot['delta_auc']:+.4f} >= {min_gain}")
    else:
        ok = False
        reasons.append(f"delta AUC {boot['delta_auc']:+.4f} < required {min_gain}")
    if boot["ci90_low"] > 0:
        reasons.append(f"bootstrap 90% CI low {boot['ci90_low']:+.4f} > 0")
    else:
        ok = False
        reasons.append(f"bootstrap 90% CI low {boot['ci90_low']:+.4f} <= 0 (win not significant)")
    if chall["brier"] <= champ["brier"] + max_brier_reg:
        reasons.append(f"Brier {chall['brier']:.4f} vs champion {champ['brier']:.4f} (within +{max_brier_reg})")
    else:
        ok = False
        reasons.append(f"Brier regressed {chall['brier']:.4f} > {champ['brier']:.4f} + {max_brier_reg}")
    return ok, reasons


def _latest_train_through(client: MlflowClient, name: str) -> int:
    versions = client.search_model_versions(f"name='{name}'")
    return max(int(v.tags.get("train_through", -1)) for v in versions)


def run() -> dict:
    s = settings()
    mlflow.set_tracking_uri(s.mlflow_uri)
    mlflow.set_experiment(s.experiment)
    client = MlflowClient()
    t0 = time.perf_counter()
    champ_mv = client.get_model_version_by_alias(s.model_name, "champion")
    through = _latest_train_through(client, s.model_name) + 1
    ev = through + 1
    if ev >= s.n_slices:
        with mlflow.start_run(run_name="retrain-no-new-data"):
            mlflow.set_tags({"run_kind": "retrain", "decision": "no_new_data"})
            mlflow.log_params({"champion_version": champ_mv.version, "next_eval_slice": ev, "n_slices": s.n_slices})
        out = {"decision": "no_new_data", "champion_version": champ_mv.version,
               "elapsed_seconds": round(time.perf_counter() - t0, 2)}
        print(json.dumps(out))
        return out
    df = data.load(s.n_slices)
    with mlflow.start_run(run_name=f"retrain-slice-{ev}") as parent:
        mlflow.set_tags({"run_kind": "retrain", "feature_set": features.load_spec()["version"]})
        mlflow.log_params({"train_slices": f"0-{through}", "eval_slice": ev, "champion_version": champ_mv.version,
                           "min_auc_gain": s.min_auc_gain, "max_brier_regression": s.max_brier_regression,
                           "bootstrap_rounds": s.bootstrap_rounds, "seed": s.seed})
        ctx, cands, chosen, holdout = train.train_window(df, through, ev, s.seed, f"retrain-s{ev}")
        version = train.register(client, chosen, ctx)
        client.set_registered_model_alias(s.model_name, "challenger", version)

        champion = mlflow.sklearn.load_model(f"models:/{s.model_name}/{champ_mv.version}")
        champ_thr = float(champ_mv.tags.get("threshold", 0.5))
        p_champ, m_champ = train.score(champion, holdout, champ_thr)
        p_chall = chosen.model.predict_proba(holdout)[:, 1]
        y = features.target(holdout)
        boot = evaluate.paired_bootstrap_auc(y, p_chall, p_champ, s.bootstrap_rounds, s.seed)
        promote, reasons = decide(boot, m_champ, chosen.holdout, s.min_auc_gain, s.max_brier_regression)
        decision = "promoted" if promote else "kept_champion"
        if promote:
            client.set_registered_model_alias(s.model_name, "champion", version)
            client.set_model_version_tag(s.model_name, champ_mv.version, "retired_by", version)
        client.set_model_version_tag(s.model_name, version, "decision", decision)
        mlflow.set_tags({"decision": decision, "challenger_version": version,
                         "champion_version_after": version if promote else champ_mv.version})
        mlflow.log_metrics({"champion_holdout_roc_auc": m_champ["roc_auc"],
                            "challenger_holdout_roc_auc": chosen.holdout["roc_auc"],
                            "delta_auc": boot["delta_auc"], "delta_auc_ci90_low": boot["ci90_low"],
                            "delta_auc_ci90_high": boot["ci90_high"], "p_challenger_better": boot["p_new_better"],
                            "champion_holdout_brier": m_champ["brier"],
                            "challenger_holdout_brier": chosen.holdout["brier"],
                            "promoted": float(promote)})
        payload = {"kind": "promotion-decision", "parent_run_id": parent.info.run_id, "context": ctx,
                   "decision": decision, "reasons": reasons, "bootstrap": boot,
                   "champion": {"version": champ_mv.version, "family": champ_mv.tags.get("family"),
                                "train_through": champ_mv.tags.get("train_through"), "holdout": m_champ},
                   "challenger": {"version": version, "family": chosen.family, "run_id": chosen.run_id,
                                  "train_through": through, "holdout": chosen.holdout},
                   "candidates": [{"family": c.family, "run_id": c.run_id, "validation": c.val,
                                   "holdout": c.holdout, "fit_seconds": round(c.fit_seconds, 3)} for c in cands],
                   "rule": {"min_auc_gain": s.min_auc_gain, "max_brier_regression": s.max_brier_regression,
                            "bootstrap_rounds": s.bootstrap_rounds},
                   "elapsed_seconds": round(time.perf_counter() - t0, 2)}
        mlflow.log_metric("elapsed_seconds", payload["elapsed_seconds"])
        train._write_reports(f"promotion-slice-{ev}", payload, report.decision_md(payload))
    out = {"decision": decision, "eval_slice": ev, "challenger_version": version,
           "champion_version": version if promote else champ_mv.version, "delta_auc": round(boot["delta_auc"], 4),
           "ci90_low": round(boot["ci90_low"], 4), "elapsed_seconds": payload["elapsed_seconds"]}
    print(json.dumps(out))
    return out


if __name__ == "__main__":
    run()
    sys.exit(0)
