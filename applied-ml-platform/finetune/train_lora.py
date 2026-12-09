"""LoRA instruction tuning (plain PyTorch loop over a PEFT model), CPU fp32 or GPU (bf16 base, fp32 adapter).

  python -m finetune.train_lora --out runs/r16 [--rank 16 --alpha 32 --lr 2e-4 --epochs 2 --n-per-intent 40]

Loss is computed on the assistant answer tokens only (prompt masked with
-100). Writes the adapter, a per-step loss log and train_summary.json.
"""
from __future__ import annotations

import argparse
import json
import math
import random
import time
from pathlib import Path

import torch

from finetune import common, prompts
from finetune.data import task_split


def encode(tok, row: dict) -> tuple[list[int], list[int]]:
    msgs = prompts.router_messages(row["text"])
    prompt = common.chat(tok, msgs, add_generation_prompt=True)
    full = common.chat(tok, msgs + [{"role": "assistant", "content": row["label"]}])
    assert full.startswith(prompt)
    p_ids = tok(prompt, add_special_tokens=False).input_ids
    f_ids = tok(full.rstrip("\n"), add_special_tokens=False).input_ids
    return f_ids, [-100] * len(p_ids) + f_ids[len(p_ids):]


def batches(enc: list, bs: int, pad: int, rng: random.Random):
    idx = list(range(len(enc)))
    rng.shuffle(idx)
    for i in range(0, len(idx), bs):
        chunk = [enc[j] for j in idx[i:i + bs]]
        n = max(len(c[0]) for c in chunk)
        ids = torch.full((len(chunk), n), pad, dtype=torch.long)
        lab = torch.full((len(chunk), n), -100, dtype=torch.long)
        att = torch.zeros((len(chunk), n), dtype=torch.long)
        for k, (x, y) in enumerate(chunk):
            ids[k, :len(x)], lab[k, :len(y)], att[k, :len(x)] = torch.tensor(x), torch.tensor(y), 1
        yield ids, lab, att


def main(argv=None) -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--out", required=True)
    ap.add_argument("--rank", type=int, default=16)
    ap.add_argument("--alpha", type=int, default=32)
    ap.add_argument("--dropout", type=float, default=0.05)
    ap.add_argument("--lr", type=float, default=2e-4)
    ap.add_argument("--epochs", type=int, default=2)
    ap.add_argument("--batch", type=int, default=4, help="micro-batch")
    ap.add_argument("--grad-accum", type=int, default=2, help="effective batch = batch x grad-accum")
    ap.add_argument("--n-per-intent", type=int, default=40)
    ap.add_argument("--targets", default="q_proj,k_proj,v_proj,o_proj",
                    help="comma list of module names, or re:<regex> on full module paths (e.g. to skip the "
                         "vision/audio towers of a multimodal model)")
    ap.add_argument("--seed", type=int, default=13)
    a = ap.parse_args(argv)

    from peft import LoraConfig, get_peft_model

    torch.manual_seed(a.seed)
    threads = common.setup_threads()
    out = Path(a.out)
    out.mkdir(parents=True, exist_ok=True)
    train_rows, _ = task_split(a.n_per_intent, a.seed)
    tok, model = common.load()
    targets = a.targets.removeprefix("re:") if a.targets.startswith("re:") else a.targets.split(",")
    model = get_peft_model(model, LoraConfig(r=a.rank, lora_alpha=a.alpha, lora_dropout=a.dropout,
                                             target_modules=targets, task_type="CAUSAL_LM"))
    for p in model.parameters():  # adapter weights train in fp32 even when the frozen base is bf16
        if p.requires_grad:
            p.data = p.data.float()
    trainable = sum(p.numel() for p in model.parameters() if p.requires_grad)
    total = sum(p.numel() for p in model.parameters())
    enc = [encode(tok, r) for r in train_rows]
    total_steps = math.ceil(len(enc) / (a.batch * a.grad_accum)) * a.epochs
    warmup = max(1, int(0.06 * total_steps))
    opt = torch.optim.AdamW([p for p in model.parameters() if p.requires_grad], lr=a.lr, weight_decay=0.0)
    sched = torch.optim.lr_scheduler.LambdaLR(
        opt, lambda s: min(1.0, (s + 1) / warmup) * max(0.0, (total_steps - s) / max(1, total_steps - warmup)))
    rng = random.Random(a.seed)
    model.train()
    log, step, t0, tokens = [], 0, time.perf_counter(), 0
    for epoch in range(a.epochs):
        micro = list(batches(enc, a.batch, tok.pad_token_id, rng))
        for g in range(0, len(micro), a.grad_accum):
            group, loss_sum = micro[g:g + a.grad_accum], 0.0
            for ids, lab, att in group:
                ids, lab, att = ids.to(common.DEVICE), lab.to(common.DEVICE), att.to(common.DEVICE)
                loss = model(input_ids=ids, attention_mask=att, labels=lab).loss / len(group)
                loss.backward()
                loss_sum += float(loss.detach())
                tokens += int(att.sum())
            torch.nn.utils.clip_grad_norm_(model.parameters(), 1.0)
            opt.step()
            sched.step()
            opt.zero_grad(set_to_none=True)
            step += 1
            log.append({"step": step, "epoch": epoch, "loss": round(loss_sum, 5),
                        "lr": sched.get_last_lr()[0], "elapsed_s": round(time.perf_counter() - t0, 2)})
            if step % 10 == 0 or step == total_steps:
                print(json.dumps(log[-1]), flush=True)
    train_s = time.perf_counter() - t0
    model.save_pretrained(out / "adapter")
    summary = {
        "base_model": common.BASE_MODEL, "base_revision": common.resolved_revision(),
        "config": {"rank": a.rank, "alpha": a.alpha, "dropout": a.dropout, "lr": a.lr, "epochs": a.epochs,
                   "batch": a.batch * a.grad_accum, "micro_batch": a.batch, "grad_accum": a.grad_accum, "n_per_intent": a.n_per_intent, "targets": a.targets, "seed": a.seed,
                   "schedule": "linear warmup 6% then linear decay", "optimizer": "AdamW",
                   "dtype": f"base {common.hardware(threads)['dtype']}, adapter float32"},
        "train_examples": len(enc), "steps": step, "train_tokens": tokens,
        "trainable_params": trainable, "total_params": total,
        "train_seconds": round(train_s, 1), "tokens_per_second": round(tokens / train_s, 1),
        "first_loss": log[0]["loss"], "final_loss_mean_last10": round(sum(x["loss"] for x in log[-10:]) / 10, 5),
        "hardware": common.hardware(threads),
        "peak_rss_mb": round(common.peak_rss_mb(), 0),
    }
    (out / "loss_log.jsonl").write_text("\n".join(json.dumps(x) for x in log) + "\n")
    (out / "train_summary.json").write_text(json.dumps(summary, indent=1))
    print(json.dumps(summary))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
