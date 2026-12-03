"""Print the registry and retraining history as an auditor would read it:
every model version with its tags and aliases, and every retraining run
with its decision, deltas and timing (straight from the MLflow server).

  python -m mlplatform.inspect_registry
"""
from __future__ import annotations

import json

import mlflow
from mlflow import MlflowClient

from mlplatform.config import settings


def main() -> int:
    s = settings()
    mlflow.set_tracking_uri(s.mlflow_uri)
    c = MlflowClient()
    rm = c.get_registered_model(s.model_name)
    print(f"registered model: {rm.name}")
    print(f"aliases: {json.dumps(dict(sorted(rm.aliases.items())) if isinstance(rm.aliases, dict) else rm.aliases)}")
    print("\nversion | family | train_through | eval_slice | holdout_auc | decision | retired_by | run_id")
    for v in sorted(c.search_model_versions(f"name='{s.model_name}'"), key=lambda v: int(v.version)):
        t = v.tags
        print(f"v{v.version} | {t.get('family')} | {t.get('train_through')} | {t.get('eval_slice')} | "
              f"{t.get('holdout_roc_auc')} | {t.get('decision')} | {t.get('retired_by', '-')} | {v.run_id}")
    exp = c.get_experiment_by_name(s.experiment)
    runs = c.search_runs([exp.experiment_id], "tags.run_kind = 'retrain'", order_by=["attributes.start_time ASC"])
    print("\nretraining runs (oldest first):")
    print("start (UTC) | run | decision | champion before -> after | delta AUC | CI90 low | champ AUC | chall AUC | s")
    for r in runs:
        m, t, p = r.data.metrics, r.data.tags, r.data.params
        import datetime as dt
        start = dt.datetime.fromtimestamp(r.info.start_time / 1000, dt.timezone.utc).strftime("%Y-%m-%d %H:%M:%S")
        print(f"{start} | {r.info.run_name} | {t.get('decision')} | v{p.get('champion_version')} -> "
              f"v{t.get('champion_version_after', p.get('champion_version'))} | {m.get('delta_auc', float('nan')):+.4f} | "
              f"{m.get('delta_auc_ci90_low', float('nan')):+.4f} | {m.get('champion_holdout_roc_auc', float('nan')):.4f} | "
              f"{m.get('challenger_holdout_roc_auc', float('nan')):.4f} | {m.get('elapsed_seconds', 0):.1f}")
    total = c.search_runs([exp.experiment_id], max_results=1000)
    print(f"\nMLflow runs in experiment {s.experiment!r}: {len(total)} (parents + one child per model family)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
