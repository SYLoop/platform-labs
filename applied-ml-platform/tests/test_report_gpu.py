"""GPU LoRA report: seed grouping and mean/spread aggregation on synthetic run output (no torch, no GPU)."""
import json

from finetune import report_gpu
from finetune.data import INTENTS


def _metrics(acc: float) -> dict:
    return {"strict_accuracy": acc, "lenient_accuracy": acc, "macro_f1": acc, "invalid_rate": 0.0, "probe_accuracy": 0.9,
            "per_intent_accuracy": {c: acc for c in INTENTS}, "probe_accuracy_by_kind": {},
            "top_confusions": [{"gold": INTENTS[0], "predicted": INTENTS[1], "count": 2}],
            "hardware": {"dtype": "bfloat16"}}


def _write(root, model, run, acc, train=True):
    d = root / model / run
    (d / "eval").mkdir(parents=True)
    (d / "eval" / "metrics.json").write_text(json.dumps(_metrics(acc)))
    if train:
        (d / "train_summary.json").write_text(json.dumps({
            "train_seconds": 10.0, "trainable_params": 1, "total_params": 2, "base_model": "m",
            "config": {"targets": "q_proj", "rank": 16, "alpha": 32, "lr": 2e-4, "epochs": 2, "batch": 8,
                       "micro_batch": 4, "grad_accum": 2, "n_per_intent": 40, "optimizer": "AdamW",
                       "schedule": "s"},
            "hardware": {"device": "cuda", "gpu": "g", "cuda": "13.2", "torch": "t", "peak_vram_mb": 123}}))


def test_seeds_group_into_one_row_with_spread(tmp_path):
    _write(tmp_path, "lfm3", "base", 0.5, train=False)
    for seed, acc in (("13", 0.8), ("14", 0.9), ("15", 1.0)):
        _write(tmp_path, "lfm3", f"r16-all-s{seed}", acc)
    rows = report_gpu.collect(tmp_path)
    assert [(r["model"], r["config"], len(r["runs"])) for r in rows] == [("lfm3", "base", 1), ("lfm3", "r16-all", 3)]
    md = report_gpu.render(rows)
    assert "| LFM3-1.7B (bfloat16) | LoRA r=16, attn+MLP | 3 | 0.900 ± 0.100 (0.800-1.000) | 0.900 ± 0.100 (0.800-1.000)" in md
    assert "worse than base on no intent" in md
