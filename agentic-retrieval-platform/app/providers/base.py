"""Shared pieces for LLM-backed generators.

`Generator` (app/graph.py) stays the single interface. `LLMGenerator`
implements it once - prompt construction, the no-documents guard, retry
with backoff, error normalisation, usage capture - and each provider
adapter only implements `_complete()` (one request/response round trip
against that provider's API). Adapters therefore cannot drift on the
behaviour the contract tests pin down.
"""
from __future__ import annotations

import time
from dataclasses import dataclass

from ..graph import Generator

NO_DOCS_ANSWER = "No relevant documents were retrieved for this question."

SYSTEM_PROMPT = (
    "You answer questions strictly from the numbered context passages. "
    "If the context does not contain the answer, say so. Be concise "
    "(at most four sentences) and do not add facts that are not in the context."
)


class ProviderError(RuntimeError):
    """Any provider failure, normalised. `retryable` marks throttling /
    transient server errors; `provider` names the adapter."""

    def __init__(self, provider: str, message: str, retryable: bool = False):
        super().__init__(f"[{provider}] {message}")
        self.provider = provider
        self.retryable = retryable


@dataclass
class Completion:
    text: str
    input_tokens: int | None = None
    output_tokens: int | None = None
    stop_reason: str | None = None


def build_prompt(question: str, documents: list[dict]) -> str:
    parts = []
    for i, doc in enumerate(documents, start=1):
        parts.append(f"[{i}] {doc['title']}\n{doc['content']}")
    return "Context:\n" + "\n\n".join(parts) + f"\n\nQuestion: {question}\nAnswer:"


class LLMGenerator(Generator):
    name = "llm"

    def __init__(self, max_tokens: int = 400, temperature: float = 0.0,
                 max_attempts: int = 3, backoff_s: float = 0.5, sleep=time.sleep):
        self.max_tokens = max_tokens
        self.temperature = temperature
        self.max_attempts = max_attempts
        self.backoff_s = backoff_s
        self._sleep = sleep
        self.last_usage: dict | None = None
        self.calls = 0

    def _complete(self, system: str, prompt: str) -> Completion:  # pragma: no cover
        raise NotImplementedError

    def generate(self, question: str, documents: list[dict]) -> str:
        if not documents:
            return NO_DOCS_ANSWER
        prompt = build_prompt(question, documents)
        last: ProviderError | None = None
        for attempt in range(1, self.max_attempts + 1):
            self.calls += 1
            try:
                out = self._complete(SYSTEM_PROMPT, prompt)
            except ProviderError as exc:
                last = exc
                if not exc.retryable or attempt == self.max_attempts:
                    raise
                self._sleep(self.backoff_s * 2 ** (attempt - 1))
                continue
            text = (out.text or "").strip()
            if not text:
                raise ProviderError(self.name, "model returned an empty answer")
            self.last_usage = {
                "input_tokens": out.input_tokens,
                "output_tokens": out.output_tokens,
                "stop_reason": out.stop_reason,
            }
            return text
        raise last  # pragma: no cover
