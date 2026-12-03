"""Task data for the LoRA track.

BANKING77 (Casanueva et al. 2020, PolyAI; CC BY 4.0;
https://github.com/PolyAI-LDN/task-specific-datasets): customer-support
messages labelled with 77 banking intents. The task uses 12 intents
chosen to include six deliberately confusable pairs (arrival vs delivery
estimate, lost vs compromised card, ...), so the failure analysis has
something real to look at. Train: N_PER_INTENT examples per intent from
the official train split (seeded sample); test: every official test
example of those intents (40 each).

General-capability probe: generated arithmetic and copy items (no
external data) asked WITHOUT the router prompt, to measure whether the
adapter damaged unrelated behaviour.
"""
from __future__ import annotations

import hashlib
import io
import os
import random
import urllib.request
from pathlib import Path

import pandas as pd

BASE = "https://raw.githubusercontent.com/PolyAI-LDN/task-specific-datasets/master/banking_data"
SHA256 = {"train.csv": "b06e26ac675513959a63135f11b94ea7786ed02da65db93a5650d8838cbc664b",
          "test.csv": "d12d6e3bc4c3103966ae786dc435913c0c563dfa328f5a3646d0e62cfeeb474d"}
INTENTS = [
    "card_arrival", "card_delivery_estimate",
    "lost_or_stolen_card", "compromised_card",
    "declined_card_payment", "declined_transfer",
    "pending_transfer", "transfer_not_received_by_recipient",
    "exchange_rate", "wrong_exchange_rate_for_cash_withdrawal",
    "top_up_failed", "top_up_reverted",
]
CACHE = Path(os.environ.get("FINETUNE_DATA_DIR", Path(__file__).resolve().parent / "runs" / "data"))


def _fetch(name: str) -> pd.DataFrame:
    CACHE.mkdir(parents=True, exist_ok=True)
    path = CACHE / f"banking77-{name}"
    if not path.exists():
        path.write_bytes(urllib.request.urlopen(f"{BASE}/{name}", timeout=60).read())
    raw = path.read_bytes()
    if hashlib.sha256(raw).hexdigest() != SHA256[name]:
        raise RuntimeError(f"sha256 mismatch for {name}")
    return pd.read_csv(io.BytesIO(raw))


def task_split(n_per_intent: int, seed: int = 13) -> tuple[list[dict], list[dict]]:
    train, test = _fetch("train.csv"), _fetch("test.csv")
    parts = [train[train["category"] == c].sort_values("text") for c in INTENTS]
    tr = pd.concat([p.sample(n=min(n_per_intent, len(p)), random_state=seed) for p in parts])
    tr = tr.sample(frac=1.0, random_state=seed)
    test = test[test["category"].isin(INTENTS)].sort_values(["category", "text"])

    def rows(d: pd.DataFrame) -> list[dict]:
        return [{"text": t.strip(), "label": c} for t, c in zip(d["text"], d["category"])]

    return rows(tr), rows(test)


def probe_items(seed: int = 99, n_each: int = 20) -> list[dict]:
    rng = random.Random(seed)
    words = ["river", "orange", "planet", "window", "silver", "garden", "rocket", "pencil", "castle", "forest",
             "candle", "bridge", "violet", "marble", "tunnel", "harbor", "meadow", "falcon", "copper", "lantern"]
    items = []
    for _ in range(n_each):
        a, b = rng.randint(10, 99), rng.randint(10, 99)
        items.append({"kind": "add", "prompt": f"What is {a} + {b}? Answer with the number only.",
                      "answer": str(a + b)})
    for _ in range(n_each):
        a, b = rng.randint(2, 9), rng.randint(11, 30)
        items.append({"kind": "multiply", "prompt": f"What is {a} times {b}? Answer with the number only.",
                      "answer": str(a * b)})
    for _ in range(n_each):
        w = rng.sample(words, 4)
        items.append({"kind": "copy_last_word",
                      "prompt": f"Repeat only the last word of this list, nothing else: {', '.join(w)}",
                      "answer": w[-1]})
    return items
