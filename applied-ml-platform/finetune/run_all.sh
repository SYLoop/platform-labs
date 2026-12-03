#!/usr/bin/env bash
# Full LoRA track, rerunnable: base eval, main fine-tune + eval, two
# ablations + evals, then the before/after report (and MLflow runs when
# MLFLOW_TRACKING_URI is set). CPU only; ~25-35 min on 8 vCPUs.
#
#   finetune/run_all.sh <evidence-dir>
set -euo pipefail
cd "$(dirname "$0")/.."
OUT=${1:?evidence dir}
R=${RUNS_DIR:-finetune/runs}
mkdir -p "$R" "$OUT"
t() { local s=$SECONDS; "$@"; echo "[timing] $* : $((SECONDS - s)) s" | tee -a "$OUT/timings.txt"; }
: > "$OUT/timings.txt"
t python -m finetune.evaluate --out "$R/eval-base"
t python -m finetune.train_lora --out "$R/r16" --rank 16 --alpha 32
t python -m finetune.evaluate --adapter "$R/r16/adapter" --out "$R/eval-r16"
t python -m finetune.train_lora --out "$R/r4" --rank 4 --alpha 8
t python -m finetune.evaluate --adapter "$R/r4/adapter" --out "$R/eval-r4"
t python -m finetune.train_lora --out "$R/r16-n10" --rank 16 --alpha 32 --n-per-intent 10
t python -m finetune.evaluate --adapter "$R/r16-n10/adapter" --out "$R/eval-r16-n10"
python -m finetune.report --runs "$R" --out "$OUT"
for d in eval-base eval-r16 eval-r4 eval-r16-n10; do cp "$R/$d/metrics.json" "$OUT/$d.metrics.json"; cp "$R/$d/predictions.jsonl" "$OUT/$d.predictions.jsonl"; done
for d in r16 r4 r16-n10; do cp "$R/$d/train_summary.json" "$OUT/$d.train_summary.json"; cp "$R/$d/loss_log.jsonl" "$OUT/$d.loss_log.jsonl"; done
