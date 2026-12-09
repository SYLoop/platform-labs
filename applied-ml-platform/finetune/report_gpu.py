"""Report for the GPU track (run_gpu.sh): one row per model/configuration, mean and spread over seeds, the CPU
track's main result as the reference row, per-intent accuracy and failure analysis. Logs MLflow runs in
experiment `banking77-lora-router-gpu` when MLFLOW_TRACKING_URI is set.

  python -m finetune.report_gpu --runs finetune/runs/gpu --out ../docs/evidence/lora-gpu
"""
from __future__ import annotations

import argparse
import json
import os
import statistics as st
from collections import Counter
from pathlib import Path

from finetune.data import INTENTS

MODELS = {"qwen05": "Qwen2.5-0.5B-Instruct", "lfm3": "LFM3-1.7B", "gemma4": "Gemma 4 E4B-it"}
CONFIGS = {"base": "base (no adapter)", "r16-qkvo": "LoRA r=16, q/k/v/o only", "r16-all": "LoRA r=16, attn+MLP"}
METRICS = ("strict_accuracy", "lenient_accuracy", "macro_f1", "invalid_rate", "probe_accuracy")
CPU_REF = Path(__file__).resolve().parents[1] / "docs" / "evidence" / "lora" / "eval-r16.metrics.json"


def collect(runs: Path) -> list[dict]:
    groups: dict[tuple[str, str], list[dict]] = {}
    for m in sorted(runs.glob("*/*/eval/metrics.json")):
        model, run = m.parts[-4], m.parts[-3]
        cfg = run.rsplit("-s", 1)[0] if run != "base" else "base"
        t = m.parent.parent / "train_summary.json"
        groups.setdefault((model, cfg), []).append(
            {"run": run, "metrics": json.loads(m.read_text()), "train": json.loads(t.read_text()) if t.exists() else None})
    order = [(mk, ck) for mk in MODELS for ck in CONFIGS]
    return [{"model": mk, "config": ck, "runs": groups[(mk, ck)]} for mk, ck in order if (mk, ck) in groups]


def agg(vals: list[float], fmt: str = ".3f") -> str:
    if len(vals) == 1:
        return f"{vals[0]:{fmt}}"
    return f"{st.mean(vals):{fmt}} ± {st.stdev(vals):{fmt}} ({min(vals):{fmt}}-{max(vals):{fmt}})"


def per_intent_mean(g: dict) -> dict[str, float]:
    return {c: st.mean(r["metrics"]["per_intent_accuracy"][c] for r in g["runs"]) for c in INTENTS}


def render(rows: list[dict]) -> str:
    L = ["# LoRA fine-tune on GPU: before/after evaluation", "",
         "Same task, prompts, test set (480 official BANKING77 test messages, 12 intents, 6 confusable pairs), "
         "probe and greedy decoding as the CPU track (`docs/evidence/lora/`). Multi-seed rows show mean ± sample "
         "standard deviation (min-max); the seed also draws the 40/intent training sample.", "",
         "| model | configuration | seeds | strict acc | lenient acc | macro F1 | invalid replies | probe acc | train s | "
         "peak VRAM MB (train) |", "|---|---|---:|---:|---:|---:|---:|---:|---:|---:|"]
    if CPU_REF.exists():
        m = json.loads(CPU_REF.read_text())
        L.append(f"| Qwen2.5-0.5B-Instruct (CPU fp32, reference) | LoRA r=16, q/k/v/o only | 1 | "
                 f"{m['strict_accuracy']:.3f} | {m['lenient_accuracy']:.3f} | {m['macro_f1']:.3f} | {m['invalid_rate']:.3f} | "
                 f"{m['probe_accuracy']:.3f} | 548.5 | - |")
    for g in rows:
        rs = g["runs"]
        cols = [agg([r["metrics"][k] for r in rs]) for k in METRICS]
        tr = [r["train"] for r in rs if r["train"]]
        ts = agg([t["train_seconds"] for t in tr], ".1f") if tr else "-"
        vram = max(t["hardware"].get("peak_vram_mb", 0) for t in tr) if tr else "-"
        dtype = rs[0]["metrics"].get("hardware", {}).get("dtype", "")
        L.append(f"| {MODELS[g['model']]} ({dtype}) | {CONFIGS[g['config']]} | {len(rs)} | " + " | ".join(cols)
                 + f" | {ts} | {vram} |")

    t0 = next((r["train"] for g in rows for r in g["runs"] if r["train"]), None)
    if t0:
        c, hw = t0["config"], t0["hardware"]
        L += ["", f"Training: rank {c['rank']}, alpha {c['alpha']}, lr {c['lr']}, {c['epochs']} epochs, effective "
              f"batch {c['batch']} (micro {c['micro_batch']} x accumulation {c['grad_accum']}), {c['n_per_intent']} "
              f"examples/intent, {c['optimizer']}, {c['schedule']}; adapter weights in float32. Hardware: "
              f"{hw.get('gpu', hw['device'])}, CUDA {hw.get('cuda', '-')}, torch {hw['torch']}."]
        L += ["", "| model | configuration | target modules | trainable params | total params |", "|---|---|---|---:|---:|"]
        for g in rows:
            t = next((r["train"] for r in g["runs"] if r["train"]), None)
            if t:
                L.append(f"| {MODELS[g['model']]} | {CONFIGS[g['config']]} | `{t['config']['targets']}` | "
                         f"{t['trainable_params']:,} | {t['total_params']:,} |")

    L += ["", "## Per-intent strict accuracy (mean over seeds)", "",
          "| intent | " + " | ".join(f"{MODELS[g['model']]} {g['config']}" for g in rows) + " |",
          "|---|" + "---:|" * len(rows)]
    pim = [per_intent_mean(g) for g in rows]
    for c in INTENTS:
        L.append(f"| {c} | " + " | ".join(f"{p[c]:.3f}" for p in pim) + " |")

    L += ["", "## Failure analysis (measured, attn+MLP LoRA vs the same model's base)", ""]
    by = {(g["model"], g["config"]): g for g in rows}
    for mk in MODELS:
        base, main = by.get((mk, "base")), by.get((mk, "r16-all")) or by.get((mk, "r16-qkvo"))
        if not (base and main):
            continue
        b, m = per_intent_mean(base), per_intent_mean(main)
        worse = [f"{c} ({b[c]:.2f} -> {m[c]:.2f})" for c in INTENTS if m[c] < b[c]]
        weakest = sorted(INTENTS, key=lambda c: m[c])[:3]
        conf = Counter()
        for r in main["runs"]:
            for x in r["metrics"]["top_confusions"]:
                conf[(x["gold"], x["predicted"])] += x["count"]
        bp = st.mean(r["metrics"]["probe_accuracy"] for r in base["runs"])
        mp = st.mean(r["metrics"]["probe_accuracy"] for r in main["runs"])
        L += [f"- **{MODELS[mk]}** ({CONFIGS[main['config']]}, {len(main['runs'])} seed(s)): worse than base on "
              f"{', '.join(worse) or 'no intent'}; weakest after tuning: "
              f"{', '.join(f'{c} {m[c]:.2f}' for c in weakest)}; top confusions summed over seeds: "
              + "; ".join(f"{g} -> {p} x{n}" for (g, p), n in conf.most_common(3))
              + f"; probe {bp:.3f} -> {mp:.3f}."]
    L.append("")
    return "\n".join(L)


def log_mlflow(rows: list[dict], runs: Path) -> None:
    import mlflow

    mlflow.set_tracking_uri(os.environ["MLFLOW_TRACKING_URI"])
    mlflow.set_experiment("banking77-lora-router-gpu")
    for g in rows:
        for r in g["runs"]:
            with mlflow.start_run(run_name=f"{g['model']}/{r['run']}"):
                mlflow.set_tags({"track": "lora-gpu", "model": MODELS[g["model"]], "configuration": CONFIGS[g["config"]]})
                if r["train"]:
                    t = r["train"]
                    mlflow.log_params({**t["config"], "base_model": t["base_model"], "base_revision": t["base_revision"]})
                    mlflow.log_metrics({"train_seconds": t["train_seconds"], "trainable_params": t["trainable_params"],
                                        "peak_vram_mb": t["hardware"].get("peak_vram_mb", 0)})
                mlflow.log_metrics({k: r["metrics"][k] for k in METRICS})
                mlflow.log_artifact(str(runs / g["model"] / r["run"] / "eval" / "metrics.json"))


def main(argv=None) -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--runs", default=str(Path(__file__).parent / "runs" / "gpu"))
    ap.add_argument("--out", required=True)
    a = ap.parse_args(argv)
    runs, out = Path(a.runs), Path(a.out)
    out.mkdir(parents=True, exist_ok=True)
    rows = collect(runs)
    (out / "before-after.md").write_text(render(rows))
    if os.environ.get("MLFLOW_TRACKING_URI"):
        log_mlflow(rows, runs)
    print((out / "before-after.md").read_text())
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
