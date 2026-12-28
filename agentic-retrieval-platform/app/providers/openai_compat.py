"""OpenAI-compatible Chat Completions adapter (vLLM, llama.cpp server, ...).

Used for the self-hosted model on the GPU host (vLLM `serve`), so the
traced path runs at zero API cost. Any server that speaks
POST /v1/chat/completions and returns `usage` works.

Config (env):
  OPENAI_BASE_URL   e.g. http://vllm:8000/v1   (required)
  OPENAI_MODEL      served model name           (required)
  OPENAI_API_KEY    optional bearer token (vLLM without --api-key needs none)
`transport` is injectable for tests.
"""
from __future__ import annotations

import json
import os
import urllib.error
import urllib.parse
import urllib.request

from .base import Completion, LLMGenerator, ProviderError

RETRYABLE_HTTP = {408, 429, 500, 502, 503, 504}


def _urllib_transport(url: str, headers: dict, body: bytes, timeout: float = 120.0) -> tuple[int, bytes]:
    req = urllib.request.Request(url, data=body, headers=headers, method="POST")
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            return r.status, r.read()
    except urllib.error.HTTPError as exc:
        return exc.code, exc.read()


class OpenAICompatGenerator(LLMGenerator):
    name = "openai-compat"
    provider_name = "openai"  # gen_ai.provider.name for the OpenAI wire protocol

    def __init__(self, base_url: str | None = None, model: str | None = None,
                 api_key: str | None = None, transport=None, **kw):
        super().__init__(**kw)
        self.base_url = (base_url or os.environ.get("OPENAI_BASE_URL", "")).rstrip("/")
        self.model_id = model or os.environ.get("OPENAI_MODEL", "")
        if not self.base_url or not self.model_id:
            raise ProviderError(self.name, "OPENAI_BASE_URL and OPENAI_MODEL must be set")
        self._api_key = api_key if api_key is not None else os.environ.get("OPENAI_API_KEY", "")
        self._transport = transport or _urllib_transport
        self.server_address = urllib.parse.urlparse(self.base_url).hostname

    def _complete(self, system: str, prompt: str) -> Completion:
        headers = {"Content-Type": "application/json"}
        if self._api_key:
            headers["Authorization"] = f"Bearer {self._api_key}"
        body = json.dumps({
            "model": self.model_id,
            "messages": [{"role": "system", "content": system},
                         {"role": "user", "content": prompt}],
            "max_tokens": self.max_tokens,
            "temperature": self.temperature,
        }).encode()
        try:
            status, raw = self._transport(f"{self.base_url}/chat/completions", headers, body)
        except (urllib.error.URLError, OSError) as exc:
            raise ProviderError(self.name, f"transport: {type(exc).__name__}: {exc}", retryable=True) from None
        if status != 200:
            raise ProviderError(self.name, f"HTTP {status}: {raw[:200]!r}", retryable=status in RETRYABLE_HTTP)
        try:
            data = json.loads(raw)
            choice = data["choices"][0]
            text = choice["message"].get("content") or ""
        except (ValueError, KeyError, IndexError, TypeError) as exc:
            raise ProviderError(self.name, f"malformed response: {exc}") from None
        usage = data.get("usage") or {}
        return Completion(text, usage.get("prompt_tokens"), usage.get("completion_tokens"),
                          choice.get("finish_reason"), data.get("model"), data.get("id"))
