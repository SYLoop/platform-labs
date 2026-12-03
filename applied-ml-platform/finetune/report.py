"""Before/after table + failure analysis from the eval runs, and (when
MLFLOW_TRACKING_URI is set) one MLflow run per configuration in
experiment `banking77-lora-router`, on the same backbone as track 1.

  python -m finetune.report --runs runs --out ../docs/evidence/lora
"""
from __future__ import annotations

import argparse
import json
import os
from pathlib import Path

from finetune.data import INTENTS

CONFIGS = [  # (label, train dir or None for the base model, eval dir)
    ("base (no adapter)", None, "eval-base"),
    ("LoRA r=16, 40/intent (main)", "r16", "eval-r16"),
    ("LoRA r=4, 40/intent (ablation)", "r4", "eval-r4"),
    ("LoRA r=16, 10/intent (ablation)", "r16-n10", "eval-r16-n10"),
]


def load(runs: Path):
    rows = []
    for label, tdir, edir in CONFIGS:
        m = runs / edir / "metrics.json"
        if not m.exists():
            continue
        t = json.loads((runs / tdir / "train_summary.json").read_text()) if tdir else None
        rows.append({"label": label, "train_dir": tdir, "eval_dir": edir, "metrics": json.loads(m.read_text()),
                     "train": t})
    return rows


def failure_analysis(base: dict, main: dict, runs: Path) -> list[str]:
    out = []
    b, m = base["per_intent_accuracy"], main["per_intent_accuracy"]
    worse = [c for c in INTENTS if m[c] < b[c]]
    flat = [c for c in INTENTS if m[c] == b[c]]
    weakest = sorted(INTENTS, key=lambda c: m[c])[:3]
    out.append(f"- Intents where the fine-tune was WORSE than the base model: "
               f"{', '.join(f'{c} ({b[c]:.2f} -> {m[c]:.2f})' for c in worse) or 'none'}.")
    out.append(f"- Intents with no change: {', '.join(f'{c} ({m[c]:.2f})' for c in flat) or 'none'}.")
    out.append(f"- Weakest intents after tuning: {', '.join(f'{c} {m[c]:.2f}' for c in weakest)}.")
    if main["top_confusions"]:
        conf = "; ".join(f"{x['gold']} -> {x['predicted']} x{x['count']}" for x in main["top_confusions"][:5])
        out.append(f"- Remaining confusions (gold -> predicted, count): {conf}.")
    d = main["probe_accuracy"] - base["probe_accuracy"]
    kinds = "; ".join(f"{k} {base['probe_accuracy_by_kind'][k]:.2f} -> {v:.2f}"
                      for k, v in main["probe_accuracy_by_kind"].items())
    out.append(f"- General-capability probe (no router prompt, adapter active): {base['probe_accuracy']:.3f} -> "
               f"{main['probe_accuracy']:.3f} ({d:+.3f}); by kind: {kinds}.")
    return out


def render(rows: list[dict], runs: Path) -> str:
    L = ["# LoRA fine-tune: before/after evaluation", "",
         "Task: route BANKING77 customer messages to one of 12 intents (6 confusable pairs), 480 official test "
         "messages; greedy decoding. Probe: 60 generated arithmetic/copy questions asked without the router "
         "prompt (capability retention).", "",
         "| configuration | strict acc | lenient acc | invalid replies | macro F1 | probe acc | train s | eval s |",
         "|---|---:|---:|---:|---:|---:|---:|---:|"]
    for r in rows:
        m, t = r["metrics"], r["train"]
        L.append(f"| {r['label']} | {m['strict_accuracy']:.4f} | {m['lenient_accuracy']:.4f} | {m['invalid_rate']:.4f} "
                 f"| {m['macro_f1']:.4f} | {m['probe_accuracy']:.4f} | {t['train_seconds'] if t else '-'} "
                 f"| {m['task_seconds'] + m['probe_seconds']:.1f} |")
    L += ["", "## Training configurations", "",
          "| configuration | rank | alpha | lr | epochs | batch | examples | steps | tokens | trainable params | "
          "tokens/s | first loss | final loss (last 10) | peak RSS MB |",
          "|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|"]
    for r in rows:
        t = r["train"]
        if t:
            c = t["config"]
            L.append(f"| {r['label']} | {c['rank']} | {c['alpha']} | {c['lr']} | {c['epochs']} | {c['batch']} | "
                     f"{t['train_examples']} | {t['steps']} | {t['train_tokens']} | {t['trainable_params']:,} | "
                     f"{t['tokens_per_second']} | {t['first_loss']} | {t['final_loss_mean_last10']} | "
                     f"{t['peak_rss_mb']:.0f} |")
    t0 = next((r["train"] for r in rows if r["train"]), None)
    if t0:
        L += ["", f"Base model `{t0['base_model']}` at revision `{t0['base_revision']}`; LoRA on "
              f"`{t0['config']['targets']}`, dropout {t0['config']['dropout']}, {t0['config']['optimizer']}, "
              f"{t0['config']['schedule']}, {t0['config']['dtype']}; hardware: {t0['hardware']['device']} only, "
              f"{t0['hardware']['torch_threads']} torch threads, torch {t0['hardware']['torch']}."]
    L += ["", "## Per-intent strict accuracy", "", "| intent | " + " | ".join(r["label"] for r in rows) + " |",
          "|---|" + "---:|" * len(rows)]
    for c in INTENTS:
        L.append(f"| {c} | " + " | ".join(f"{r['metrics']['per_intent_accuracy'][c]:.3f}" for r in rows) + " |")
    by = {r["eval_dir"]: r["metrics"] for r in rows}
    if "eval-base" in by and "eval-r16" in by:
        L += ["", "## Failure analysis (measured, main configuration vs base)", ""]
        L += failure_analysis(by["eval-base"], by["eval-r16"], runs)
    L.append("")
    return "\n".join(L)


def log_mlflow(rows: list[dict], runs: Path) -> list[str]:
    import mlflow

    mlflow.set_tracking_uri(os.environ["MLFLOW_TRACKING_URI"])
    mlflow.set_experiment("banking77-lora-router")
    ids = []
    for r in rows:
        m, t = r["metrics"], r["train"]
        with mlflow.start_run(run_name=r["eval_dir"]) as run:
            mlflow.set_tags({"track": "lora", "configuration": r["label"]})
            if t:
                mlflow.log_params({**t["config"], "base_model": t["base_model"], "base_revision": t["base_revision"]})
                mlflow.log_metrics({"train_seconds": t["train_seconds"], "tokens_per_second": t["tokens_per_second"],
                                    "final_loss": t["final_loss_mean_last10"], "trainable_params": t["trainable_params"]})
                mlflow.log_artifacts(str(runs / r["train_dir"] / "adapter"), artifact_path="adapter")
                mlflow.log_artifact(str(runs / r["train_dir"] / "loss_log.jsonl"))
            mlflow.log_metrics({k: m[k] for k in ("strict_accuracy", "lenient_accuracy", "invalid_rate", "macro_f1",
                                                  "probe_accuracy")})
            mlflow.log_artifact(str(runs / r["eval_dir"] / "metrics.json"))
            mlflow.log_artifact(str(runs / r["eval_dir"] / "predictions.jsonl"))
            ids.append(run.info.run_id)
    return ids


def main(argv=None) -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--runs", default=str(Path(__file__).parent / "runs"))
    ap.add_argument("--out", required=True)
    a = ap.parse_args(argv)
    runs, out = Path(a.runs), Path(a.out)
    out.mkdir(parents=True, exist_ok=True)
    rows = load(runs)
    (out / "before-after.md").write_text(render(rows, runs))
    summary = [{"configuration": r["label"], "train": r["train"],
                "metrics": r["metrics"]} for r in rows]
    if os.environ.get("MLFLOW_TRACKING_URI"):
        for s, rid in zip(summary, log_mlflow(rows, runs)):
            s["mlflow_run_id"] = rid
    (out / "before-after.json").write_text(json.dumps(summary, indent=1))
    print((out / "before-after.md").read_text())
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
