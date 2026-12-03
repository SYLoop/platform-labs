from __future__ import annotations

import os
import resource

import torch

BASE_MODEL = os.environ.get("BASE_MODEL", "Qwen/Qwen2.5-0.5B-Instruct")
BASE_REVISION = os.environ.get("BASE_REVISION", "main")


def setup_threads() -> int:
    n = int(os.environ.get("TORCH_THREADS", "6"))
    torch.set_num_threads(n)
    return n


def peak_rss_mb() -> float:
    return resource.getrusage(resource.RUSAGE_SELF).ru_maxrss / 1024


def load(adapter: str | None = None):
    from transformers import AutoModelForCausalLM, AutoTokenizer

    tok = AutoTokenizer.from_pretrained(BASE_MODEL, revision=BASE_REVISION)
    model = AutoModelForCausalLM.from_pretrained(BASE_MODEL, revision=BASE_REVISION, dtype=torch.float32)
    if adapter:
        from peft import PeftModel

        model = PeftModel.from_pretrained(model, adapter)
    return tok, model


def resolved_revision() -> str:
    try:
        from huggingface_hub import model_info

        return model_info(BASE_MODEL, revision=BASE_REVISION).sha
    except Exception:  # noqa: BLE001 - offline
        return BASE_REVISION
