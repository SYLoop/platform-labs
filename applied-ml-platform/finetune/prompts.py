"""Prompt format shared by training and evaluation (the model's chat template)."""
from __future__ import annotations

from finetune.data import INTENTS

SYSTEM = ("You route banking customer-support messages. Reply with exactly one intent label from this list "
          "and nothing else:\n" + "\n".join(INTENTS))


def router_messages(text: str) -> list[dict]:
    return [{"role": "system", "content": SYSTEM}, {"role": "user", "content": text}]


def probe_messages(prompt: str) -> list[dict]:
    return [{"role": "user", "content": prompt}]


def normalise(out: str) -> str:
    first = out.strip().splitlines()[0] if out.strip() else ""
    return first.strip().strip("`'\".:;,").strip().lower()


def parse_label(out: str) -> tuple[str | None, str | None]:
    """(strict, lenient): strict = the first line IS a label; lenient = the
    first label name that appears anywhere in the output."""
    n = normalise(out)
    strict = n if n in INTENTS else None
    low = out.lower()
    hits = sorted((low.find(i), -len(i), i) for i in INTENTS if i in low)
    return strict, (hits[0][2] if hits else None)
