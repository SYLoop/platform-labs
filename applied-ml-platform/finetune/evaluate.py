"""Rerunnable before/after evaluation.

  python -m finetune.evaluate --out runs/eval-base
  python -m finetune.evaluate --adapter runs/r16/adapter --out runs/eval-r16

Greedy decoding (deterministic), batched with left padding. Scores:
  task:  strict accuracy (the reply IS one label), lenient accuracy (first
         label mentioned anywhere), invalid-reply rate, macro F1 (strict),
         per-intent accuracy, top confusions;
  probe: exact-match accuracy on generated arithmetic/copy items asked
         without the router prompt (capability retention).
"""
from __future__ import annotations

import argparse
import json
import time
from collections import Counter
from pathlib import Path

import torch

from finetune import common, prompts
from finetune.data import INTENTS, probe_items, task_split


def generate(tok, model, message_lists: list[list[dict]], max_new: int, bs: int) -> list[str]:
    tok.padding_side = "left"
    outs = []
    for i in range(0, len(message_lists), bs):
        texts = [common.chat(tok, m, add_generation_prompt=True)
                 for m in message_lists[i:i + bs]]
        enc = tok(texts, return_tensors="pt", padding=True, add_special_tokens=False).to(common.DEVICE)
        with torch.no_grad():
            gen = model.generate(**enc, max_new_tokens=max_new, do_sample=False, pad_token_id=tok.pad_token_id)
        outs += tok.batch_decode(gen[:, enc["input_ids"].shape[1]:], skip_special_tokens=True)
        print(f"generated {len(outs)}/{len(message_lists)}", flush=True)
    return outs


def macro_f1(gold: list[str], pred: list[str | None]) -> float:
    f1s = []
    for c in INTENTS:
        tp = sum(g == c and p == c for g, p in zip(gold, pred))
        fp = sum(g != c and p == c for g, p in zip(gold, pred))
        fn = sum(g == c and p != c for g, p in zip(gold, pred))
        f1s.append(0.0 if tp == 0 else 2 * tp / (2 * tp + fp + fn))
    return sum(f1s) / len(f1s)


def main(argv=None) -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--adapter")
    ap.add_argument("--out", required=True)
    ap.add_argument("--batch", type=int, default=16)
    ap.add_argument("--limit", type=int, default=0, help="first N test items only (smoke runs)")
    a = ap.parse_args(argv)
    threads = common.setup_threads()
    out = Path(a.out)
    out.mkdir(parents=True, exist_ok=True)
    _, test = task_split(40)
    probes = probe_items()
    if a.limit:
        test, probes = test[:a.limit], probes[:max(3, a.limit // 4)]
    tok, model = common.load(a.adapter)
    model.eval()
    model.generation_config.temperature = None
    model.generation_config.top_p = None
    model.generation_config.top_k = None
    t0 = time.perf_counter()
    raw = generate(tok, model, [prompts.router_messages(r["text"]) for r in test], 16, a.batch)
    task_s = time.perf_counter() - t0
    t1 = time.perf_counter()
    praw = generate(tok, model, [prompts.probe_messages(p["prompt"]) for p in probes], 12, a.batch)
    probe_s = time.perf_counter() - t1

    gold = [r["label"] for r in test]
    strict, lenient = zip(*(prompts.parse_label(o) for o in raw))
    per_intent = {c: round(sum(g == c and s == c for g, s in zip(gold, strict)) / max(1, gold.count(c)), 4)
                  for c in INTENTS}
    confusions = Counter((g, s or "<invalid>") for g, s in zip(gold, strict) if g != s)
    probe_ok = [prompts.normalise(o) == p["answer"].lower() for o, p in zip(praw, probes)]
    kinds = sorted({p["kind"] for p in probes})
    metrics = {
        "model": common.BASE_MODEL + (" + LoRA " + a.adapter if a.adapter else " (base)"),
        "adapter": a.adapter, "test_items": len(test), "probe_items": len(probes),
        "strict_accuracy": round(sum(g == s for g, s in zip(gold, strict)) / len(test), 4),
        "lenient_accuracy": round(sum(g == s for g, s in zip(gold, lenient)) / len(test), 4),
        "invalid_rate": round(sum(s is None for s in strict) / len(test), 4),
        "macro_f1": round(macro_f1(gold, list(strict)), 4),
        "per_intent_accuracy": per_intent,
        "top_confusions": [{"gold": g, "predicted": p, "count": n} for (g, p), n in confusions.most_common(10)],
        "probe_accuracy": round(sum(probe_ok) / len(probes), 4),
        "probe_accuracy_by_kind": {k: round(sum(ok for ok, p in zip(probe_ok, probes) if p["kind"] == k)
                                            / sum(p["kind"] == k for p in probes), 4) for k in kinds},
        "task_seconds": round(task_s, 1), "probe_seconds": round(probe_s, 1), "torch_threads": threads,
        "hardware": common.hardware(threads),
        "decoding": "greedy, max_new_tokens 16 (task) / 12 (probe)",
    }
    with (out / "predictions.jsonl").open("w") as f:
        for r, o, s in zip(test, raw, strict):
            f.write(json.dumps({"text": r["text"], "gold": r["label"], "output": o, "strict": s}) + "\n")
        for p, o, ok in zip(probes, praw, probe_ok):
            f.write(json.dumps({"probe": p["prompt"], "answer": p["answer"], "output": o, "correct": ok}) + "\n")
    (out / "metrics.json").write_text(json.dumps(metrics, indent=1))
    print(json.dumps({k: v for k, v in metrics.items() if k not in ("per_intent_accuracy", "top_confusions")}))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
