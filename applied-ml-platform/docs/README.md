# Applied ML Platform: measured evidence (2026-12-03)

Side project. Everything below was run on one 8-vCPU, 15.6 GB, **no-GPU** Linux box, against the shared-services
stack (PostgreSQL 16 for the MLflow backend, MinIO for datasets and artifacts) with the local compose stack
(`HOST_GATEWAY=1`). Raw output is in `evidence/`. Timestamps in the files are UTC.

## Acceptance criteria

| # | Criterion | Result | Command | Evidence |
|---|---|---|---|---|
| 1 | Retraining completes end to end unattended; MLflow run + promotion decision inspectable | 4 retraining runs, 16-20 s each, no manual step: slice 6 **kept champion** (dAUC -0.0006, 90% CI low -0.014); slices 7, 8, 9 **promoted** (dAUC +0.105 / +0.112 / +0.080, CI lows +0.073 / +0.094 / +0.068); a 5th run correctly logged `no_new_data`. 16 MLflow runs; every version carries `decision`, `retired_by`, metrics tags | `HOST_GATEWAY=1 scripts/evidence.sh` (runs `python -m mlplatform.retrain` x5; `python -m mlplatform.inspect_registry`) | `evidence/track1/05-retraining-runs.txt`, `06-registry.txt`, `promotion-slice-{6..9}.{md,json}` |
| 2 | Model-comparison report with real metrics, baseline vs XGBoost | Holdout (next unseen time slice) ROC AUC 0.3662 logreg vs 0.3874 XGBoost; PR AUC, precision, recall, F1, Brier, log loss, ECE and reliability tables in the report | `HOST_GATEWAY=1 scripts/local.sh run python -m mlplatform.train initial` | `evidence/track1/model-comparison.md` / `.json`, `03-initial-training.txt` |
| 3 | Fine-tune before/after table from a rerunnable script incl. >=1 negative result | See table below; 1 intent got worse, the probe change is noise, 10/intent is clearly worse | `finetune/run_all.sh docs/evidence/lora` (container: `Dockerfile.finetune`; ~28 min total) | `evidence/lora/before-after.md`, `*.metrics.json`, `*.predictions.jsonl`, `timings.txt` |
| 4 | Serving endpoint answers a live prediction request in the deployed environment | **Deployed on throwaway k3s v1.37.2 via Argo CD v3.6.3** (apps Synced/Healthy; image `f48c8ca` pulled anonymously from GHCR): live `POST /v1/predict` -> HTTP 200 served by champion v3 (also promoted by CronJob-created runs with no manual trigger: slice 6 kept, slice 7 promoted, matching the compose run); local compose: p50 8.5 ms, p95 11.0 ms over 200 requests; RBAC 401/403/200; invalid input 422 x4 | `infra/local/cluster.sh up applied-ml-platform` then port-forward `svc/api` and curl (script in `evidence/k3s-e2e/e2e.txt`); compose: `HOST_GATEWAY=1 scripts/evidence.sh` | `evidence/k3s-e2e/e2e.txt`, `evidence/track1/07-api.txt`, `08-unit-tests.txt` (16 passed) |

## Track 1 honest reading

- The task is hard under a **real time split**: the champion's AUC on the next period is 0.39-0.71 depending on the
  slice, versus 0.79 (logreg) / 0.80 (XGBoost) on a random split of the same data
  (`model-comparison.md`, "Reference: random split"). The gap is temporal drift (the 2008 to 2010 positive rate rises
  from 2.8% to 45.9%), not a broken model. AUC 0.387 for the first champion means worse than chance on that slice.
- XGBoost beat the baseline on the first holdout only by 0.021 AUC. Later windows chose logistic regression (v4, v5)
  when it validated better. Selection uses validation, never the holdout; the holdout AUC of the *non-selected*
  family is sometimes higher (slice 6: logreg 0.695 vs XGBoost 0.539), i.e. selection on a small chronological
  validation window is noisy.
- Promotion is a statistical gate: slice 6 shows a nominal tie being refused.
- The 5-run sequence was produced by running the job back to back (20 s apart) rather than waiting for a schedule;
  the same entry point is what the CronJob runs.

## Track 2: LoRA before/after (Qwen2.5-0.5B-Instruct, CPU, BANKING77 12 intents, 480 test messages)

| configuration | strict acc | invalid replies | macro F1 | probe acc (60 items) | train s |
|---|---:|---:|---:|---:|---:|
| base | 0.3479 | 0.1292 | 0.3206 | 0.8167 | - |
| LoRA r=16, 480 examples (main) | **0.8979** | 0.0104 | 0.9025 | 0.8333 | 548.5 |
| LoRA r=4, 480 examples | 0.8333 | 0.0063 | 0.8365 | 0.8333 | 532.5 |
| LoRA r=16, 120 examples | 0.7625 | 0.0292 | 0.7704 | 0.8000 | 132.1 |

Config: rank 16, alpha 32, lr 2e-4, 2 epochs, effective batch 8 (micro 4 x accumulation 2), q/k/v/o, fp32,
6 CPU threads, 120 optimizer steps, 106,584 tokens at ~194 tokens/s, 2.16 M trainable parameters, peak RSS ~6.1 GB.

Negative / cautionary results (all measured, `evidence/lora/before-after.md`):

- **declined_transfer got worse** (0.85 -> 0.825) and 6 of its examples were relabelled `declined_card_payment`.
- **card_delivery_estimate is still only 0.75**; 10 of 40 are predicted `card_arrival`. The confusable-pair design
  held: the pairs are where the tuned model still fails (pending_transfer <-> transfer_not_received_by_recipient too).
- **No capability gain or loss can be claimed**: the probe moved 0.817 -> 0.833 (one item of 60); multiply went
  down 1.00 -> 0.95 while add and copy went up. That is within noise, not an improvement.
- **Data size matters more than rank**: r=4 loses 6.5 points, 120 examples loses 13.5 points to the main run.
- Limits: single seed, one run per configuration, no confidence intervals; a 0.5B model rather than the 1-3B the
  design doc suggested (a 1.5B fp32 step was OOM-killed on this box, and an 8-example micro-batch hit the memory
  limit at 8 GB, hence micro-batch 4); the fine-tuned task is a narrow 12-class routing task, and the base model's
  "invalid replies" (13%) account for part of the baseline gap, though lenient accuracy (0.354) shows most of its
  deficit is wrong labels, not format.

## Track 2 GPU follow-up: LFM3-1.7B and Gemma 4 E4B (RTX 3090)

Run 2026-12-09 on one NVIDIA RTX 3090 (24 GB), driver CUDA 13.2, torch 2.15.0+cu132, in a container capped at
8 CPUs / 32 GB. Same 12-intent task, router prompt, 480 test messages, 60-item probe and greedy decoding as the
CPU track above; LoRA r=16, alpha 32, lr 2e-4, 2 epochs, effective batch 8, adapters in fp32. Command:
`finetune/run_gpu.sh docs/evidence/lora-gpu` (~25 min). Full table, target modules, per-intent accuracy and
raw predictions: `evidence/lora-gpu/before-after.md` and the per-run `metrics.json` / `predictions.jsonl`.
The GPU run used transformers 5.27.0, peft 0.22.0, bitsandbytes 0.50.2, accelerate 1.16.0 on Python 3.13, not the
CPU image (`Dockerfile.finetune` pins transformers 5.25.1 and installs CPU torch).

| model (base precision) | configuration | seeds | strict acc | invalid replies | probe acc | train s | peak VRAM MB |
|---|---|---:|---:|---:|---:|---:|---:|
| Qwen2.5-0.5B (CPU fp32, reference above) | LoRA q/k/v/o | 1 | 0.898 | 0.010 | 0.833 | 548.5 | - |
| Qwen2.5-0.5B (bf16) | LoRA q/k/v/o | 1 | 0.881 | 0.010 | 0.817 | 45.8 | 2,981 |
| LFM3-1.7B (bf16) | base | 1 | 0.260 | 0.504 | 0.283 | - | - |
| LFM3-1.7B (bf16) | LoRA q/k/v/o only | 1 | 0.892 | 0.002 | 0.850 | 41.2 | 5,946 |
| LFM3-1.7B (bf16) | LoRA attn + conv + MLP | 3 | **0.909 ± 0.005** | 0.004 | 0.983 | 61.7 | 7,423 |
| Gemma 4 E4B-it (NF4 4-bit) | base | 1 | 0.748 | 0.000 | 1.000 | - | - |
| Gemma 4 E4B-it (NF4 4-bit) | LoRA attn + MLP (language model only) | 3 | **0.917 ± 0.004** | 0.000 | 1.000 | 166.0 | 19,930 |

Honest reading (all measured, see the evidence files):

- **Model size mostly buys zero-shot accuracy, not tuned accuracy.** Untuned, Gemma 4 E4B (0.748) is far ahead
  of LFM3-1.7B (0.260) and Qwen2.5-0.5B (0.350). After the same 480-example LoRA, all three land at 0.88-0.92.
  Gemma 4 beats LFM3 by 0.008 on the mean, with seed ranges that nearly overlap (0.912-0.921 vs 0.904-0.915),
  at 2.7x the training time and 2.7x the VRAM. On this narrow task LFM3-1.7B is the better cost/accuracy point.
- **LFM3's base numbers measure format compliance, not knowledge.** Half its untuned replies explain the choice
  instead of giving a label (invalid 0.504; lenient accuracy only 0.408, because it also invents labels such as
  `card_compromised`). Its probe score of 0.283 is the same effect: it answers `61 + 58 = 119` with working
  shown, which the exact-match probe scores as wrong. So the probe rise to 0.983 after tuning means "answers
  tersely now", not a capability gain. The probe is not a valid retention check for this model.
- **Only 11 of LFM3's 24 layers have attention** (the rest are short-convolution blocks), so the CPU track's
  q/k/v/o-only config adapts less than half the network. It still reaches 0.892 (single seed); adding the conv
  and MLP projections (7x the trainable parameters) adds about 1.7 points.
- **GPU bf16 does not bit-reproduce the CPU fp32 run.** The identical Qwen config and seed scores 0.881 on the
  GPU vs 0.898 on the CPU (8 of 480 items), with the same confusion profile (card_delivery_estimate ->
  card_arrival is still the top error). Training is 12x faster (45.8 s vs 548.5 s).
- **The confusable pairs are where every model still fails**: card_delivery_estimate vs card_arrival,
  transfer_not_received_by_recipient vs pending_transfer, declined_transfer vs declined_card_payment. Tuned
  Gemma 4 is marginally worse than its own base on transfer_not_received_by_recipient (0.750 -> 0.742).
- Limits: 3 seeds and the seed also draws the 40/intent training sample, so the spread mixes initialisation
  and data-sample variance; no confidence intervals beyond the seed spread; Gemma 4 runs on a 4-bit base
  because bf16 training ran out of memory on 24 GB, so its numbers carry quantisation; a 12-class routing task
  is narrow. Tuned LFM3 occasionally emits a stray `</think>` (e.g. `121</think>121`), counted as wrong.

## Other measured facts

- CI run for `f48c8ca` (verify + image): success (run 47174970014). An earlier run (47173607159) failed at the push of
  the fine-tune image (GHCR package does not exist for that name); fixed by publishing the app image only.
- MLflow's built-in GenAI job runner grew past a 1.5 GiB limit on this box and was OOM-killed repeatedly; it is
  disabled (`MLFLOW_SERVER_ENABLE_JOB_EXECUTION=false`), after which the server is stable at ~361 MiB.
