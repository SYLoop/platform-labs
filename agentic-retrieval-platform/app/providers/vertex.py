"""Google Vertex AI adapter (publisher models, generateContent REST API).

Config (env, see .env.example):
  VERTEX_PROJECT   GCP project id
  VERTEX_LOCATION  region (default us-central1)
  VERTEX_MODEL     model id, e.g. a Gemini model enabled in that project
Auth: Application Default Credentials via google-auth (in-cluster:
Workload Identity Federation / attached service account). Nothing is
read or stored here. `transport` is injectable for tests.
"""
from __future__ import annotations

import json
import os
import urllib.error
import urllib.request

from .base import Completion, LLMGenerator, ProviderError

RETRYABLE_HTTP = {408, 429, 500, 502, 503, 504}


def _default_token() -> str:
    import google.auth
    import google.auth.transport.requests

    creds, _ = google.auth.default(scopes=["https://www.googleapis.com/auth/cloud-platform"])
    creds.refresh(google.auth.transport.requests.Request())
    return creds.token


def _urllib_transport(url: str, headers: dict, body: bytes, timeout: float = 60.0) -> tuple[int, bytes]:
    req = urllib.request.Request(url, data=body, headers=headers, method="POST")
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            return r.status, r.read()
    except urllib.error.HTTPError as exc:
        return exc.code, exc.read()


class VertexGenerator(LLMGenerator):
    name = "vertex"
    provider_name = "gcp.vertex_ai"

    def __init__(self, project: str | None = None, location: str | None = None,
                 model: str | None = None, transport=None, token_provider=None, **kw):
        super().__init__(**kw)
        self.project = project or os.environ.get("VERTEX_PROJECT", "")
        self.location = location or os.environ.get("VERTEX_LOCATION", "us-central1")
        self.model = model or os.environ.get("VERTEX_MODEL", "")
        if not self.project or not self.model:
            raise ProviderError(self.name, "VERTEX_PROJECT and VERTEX_MODEL must be set")
        self._transport = transport or _urllib_transport
        self._token = token_provider or _default_token

    @property
    def url(self) -> str:
        host = ("aiplatform.googleapis.com" if self.location == "global"
                else f"{self.location}-aiplatform.googleapis.com")
        return (f"https://{host}/v1/projects/{self.project}/locations/{self.location}"
                f"/publishers/google/models/{self.model}:generateContent")

    def _complete(self, system: str, prompt: str) -> Completion:
        body = {
            "systemInstruction": {"parts": [{"text": system}]},
            "contents": [{"role": "user", "parts": [{"text": prompt}]}],
            "generationConfig": {"maxOutputTokens": self.max_tokens, "temperature": self.temperature},
        }
        try:
            headers = {"Authorization": f"Bearer {self._token()}", "Content-Type": "application/json"}
            status, raw = self._transport(self.url, headers, json.dumps(body).encode())
        except ProviderError:
            raise
        except Exception as exc:  # auth or network failure
            raise ProviderError(self.name, f"{type(exc).__name__}: {exc}", retryable=False) from None
        if status != 200:
            try:
                msg = json.loads(raw)["error"]["message"]
            except Exception:
                msg = raw[:200].decode("utf-8", "replace")
            raise ProviderError(self.name, f"HTTP {status}: {msg}", retryable=status in RETRYABLE_HTTP)
        data = json.loads(raw)
        cands = data.get("candidates") or []
        if not cands:
            raise ProviderError(self.name, f"no candidates (promptFeedback={data.get('promptFeedback')})")
        parts = cands[0].get("content", {}).get("parts", [])
        text = "".join(p.get("text", "") for p in parts)
        usage = data.get("usageMetadata", {})
        return Completion(text, usage.get("promptTokenCount"), usage.get("candidatesTokenCount"),
                          cands[0].get("finishReason"))
