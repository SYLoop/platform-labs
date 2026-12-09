#!/usr/bin/env bash
# GPU LoRA track: the 1-3B-on-a-GPU comparison the design doc asked for, rerunnable on one 24 GB card.
#   qwen05  Qwen2.5-0.5B-Instruct, bf16, the CPU track's main config (seed 13): GPU-vs-CPU reproduction check
#   lfm3    LiquidAI LFM3-1.7B, bf16: base, LoRA attn+MLP x 3 seeds, LoRA q/k/v/o-only ablation
#   gemma4  google/gemma-4-E4B-it, 4-bit NF4 base (bf16 does not fit training on 24 GB): base, LoRA x 3 seeds
# The seed also draws the 40/intent training sample, so seed spread includes data-sample variance.
#
#   finetune/run_gpu.sh <evidence-dir>
set -euo pipefail
cd "$(dirname "$0")/.."
OUT=${1:?evidence dir}
R=${RUNS_DIR:-finetune/runs/gpu}
SEEDS=${SEEDS:-"13 14 15"}
mkdir -p "$R" "$OUT"
: > "$OUT/timings.txt"
t() { local s=$SECONDS; "$@"; echo "[timing] ${BASE_MODEL} $* : $((SECONDS - s)) s" | tee -a "$OUT/timings.txt"; }

QKVO=q_proj,k_proj,v_proj,o_proj
LFM3_ALL=q_proj,k_proj,v_proj,o_proj,in_proj,out_proj,w1,w2,w3          # attention + short-conv + MLP
GEMMA_ALL='re:model\.language_model\.layers\.\d+\.(self_attn\.[qkvo]_proj|mlp\.(gate|up|down)_proj)'

train_eval() {  # <model-key> <run-name> <seed> <targets>
  local d="$R/$1/$2"
  t python -m finetune.train_lora --out "$d" --seed "$3" --targets "$4"
  t python -m finetune.evaluate --adapter "$d/adapter" --out "$d/eval"
  rm -rf "$d/adapter"  # adapters are reproducible from the script; keep evidence only
}

export BASE_MODEL=Qwen/Qwen2.5-0.5B-Instruct
t python -m finetune.evaluate --out "$R/qwen05/base/eval"
train_eval qwen05 r16-qkvo-s13 13 "$QKVO"

export BASE_MODEL=LiquidAI/LFM3-1.7B
t python -m finetune.evaluate --out "$R/lfm3/base/eval"
for s in $SEEDS; do train_eval lfm3 "r16-all-s$s" "$s" "$LFM3_ALL"; done
train_eval lfm3 r16-qkvo-s13 13 "$QKVO"

export BASE_MODEL=google/gemma-4-E4B-it FINETUNE_LOAD_4BIT=1
t python -m finetune.evaluate --out "$R/gemma4/base/eval"
for s in $SEEDS; do train_eval gemma4 "r16-all-s$s" "$s" "$GEMMA_ALL"; done
unset FINETUNE_LOAD_4BIT

python -m finetune.report_gpu --runs "$R" --out "$OUT"
(cd "$R" && find . \( -name metrics.json -o -name train_summary.json -o -name predictions.jsonl -o -name loss_log.jsonl \) \
  | tar -cf - -T -) | (cd "$OUT" && tar -xf -)
