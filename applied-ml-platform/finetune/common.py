from __future__ import annotations

import os
import platform
import resource

import torch

BASE_MODEL = os.environ.get("BASE_MODEL", "Qwen/Qwen2.5-0.5B-Instruct")
BASE_REVISION = os.environ.get("BASE_REVISION", "main")
# cpu (default when no GPU) keeps the original fp32 track; cuda loads the frozen base in bf16.
DEVICE = os.environ.get("FINETUNE_DEVICE", "cuda" if torch.cuda.is_available() else "cpu")
DTYPE = {"float32": torch.float32, "bfloat16": torch.bfloat16}[
    os.environ.get("FINETUNE_DTYPE", "bfloat16" if DEVICE == "cuda" else "float32")]
# QLoRA: frozen base in 4-bit NF4 (bitsandbytes, GPU only). For models whose bf16 weights do not fit with
# training activations, e.g. Gemma 4 E4B (8.6B params incl. towers) on a 24 GB card.
LOAD_4BIT = os.environ.get("FINETUNE_LOAD_4BIT") == "1"


def setup_threads() -> int:
    n = int(os.environ.get("TORCH_THREADS", "6"))
    torch.set_num_threads(n)
    return n


def peak_rss_mb() -> float:
    return resource.getrusage(resource.RUSAGE_SELF).ru_maxrss / 1024


def chat(tok, messages: list[dict], **kw) -> str:
    # enable_thinking=False: hybrid-reasoning templates (LFM3) otherwise open a <think> block, so the answer
    # never fits the label budget. Templates without the switch (Qwen2.5, Gemma 4) ignore it.
    return tok.apply_chat_template(messages, tokenize=False, enable_thinking=False, **kw)


def load(adapter: str | None = None):
    from transformers import AutoModelForCausalLM, AutoTokenizer

    tok = AutoTokenizer.from_pretrained(BASE_MODEL, revision=BASE_REVISION)
    if LOAD_4BIT:
        from transformers import BitsAndBytesConfig

        q = BitsAndBytesConfig(load_in_4bit=True, bnb_4bit_quant_type="nf4", bnb_4bit_compute_dtype=DTYPE,
                               bnb_4bit_use_double_quant=True)
        model = AutoModelForCausalLM.from_pretrained(BASE_MODEL, revision=BASE_REVISION, dtype=DTYPE,
                                                     quantization_config=q, device_map={"": 0})
    else:
        model = AutoModelForCausalLM.from_pretrained(BASE_MODEL, revision=BASE_REVISION, dtype=DTYPE).to(DEVICE)
    if adapter:
        from peft import PeftModel

        model = PeftModel.from_pretrained(model, adapter)
    return tok, model


def hardware(threads: int) -> dict:
    hw = {"device": DEVICE, "dtype": "nf4 4-bit" if LOAD_4BIT else str(DTYPE).removeprefix("torch."),
          "torch_threads": threads,
          "cpu": platform.processor() or platform.machine(), "torch": torch.__version__}
    if DEVICE == "cuda":
        hw |= {"gpu": torch.cuda.get_device_name(0), "cuda": torch.version.cuda,
               "peak_vram_mb": round(torch.cuda.max_memory_allocated() / 2**20)}
    return hw


def resolved_revision() -> str:
    try:
        from huggingface_hub import model_info

        return model_info(BASE_MODEL, revision=BASE_REVISION).sha
    except Exception:  # noqa: BLE001 - offline
        return BASE_REVISION
