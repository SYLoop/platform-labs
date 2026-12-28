"""Provider selection by config: LLM_PROVIDER=extractive|bedrock|vertex|openai-compat.

`extractive` (default) is the existing dependency-free generator, so a
deployment with no LLM config behaves exactly as before. Activating a
live provider is configuration only (see docs/runbook-live-providers.md).
"""
from __future__ import annotations

import os

from ..graph import ExtractiveGenerator, Generator
from .base import LLMGenerator, ProviderError

PROVIDERS = ("extractive", "bedrock", "vertex", "openai-compat")


def get_generator(provider: str | None = None, **kwargs) -> Generator:
    name = (provider or os.environ.get("LLM_PROVIDER") or "extractive").strip().lower()
    if name == "extractive":
        return ExtractiveGenerator()
    if name == "bedrock":
        from .bedrock import BedrockGenerator
        return BedrockGenerator(**kwargs)
    if name == "vertex":
        from .vertex import VertexGenerator
        return VertexGenerator(**kwargs)
    if name == "openai-compat":
        from .openai_compat import OpenAICompatGenerator
        return OpenAICompatGenerator(**kwargs)
    raise ValueError(f"unknown LLM_PROVIDER {name!r}; expected one of {PROVIDERS}")


__all__ = ["get_generator", "PROVIDERS", "LLMGenerator", "ProviderError"]
