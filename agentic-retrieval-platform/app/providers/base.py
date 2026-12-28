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

from opentelemetry.trace import SpanKind, Status, StatusCode

from .. import telemetry
from ..graph import Generator
from ..spend import SpendClient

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
    response_model: str | None = None
    response_id: str | None = None


def build_prompt(question: str, documents: list[dict]) -> str:
    parts = []
    for i, doc in enumerate(documents, start=1):
        parts.append(f"[{i}] {doc['title']}\n{doc['content']}")
    return "Context:\n" + "\n\n".join(parts) + f"\n\nQuestion: {question}\nAnswer:"


class LLMGenerator(Generator):
    name = "llm"
    # OpenTelemetry GenAI `gen_ai.provider.name` value for this adapter.
    provider_name = "unknown"
    server_address: str | None = None

    def __init__(self, max_tokens: int = 400, temperature: float = 0.0,
                 max_attempts: int = 3, backoff_s: float = 0.5, sleep=time.sleep,
                 spend: SpendClient | None = None):
        self.max_tokens = max_tokens
        self.temperature = temperature
        self.max_attempts = max_attempts
        self.backoff_s = backoff_s
        self._sleep = sleep
        self.last_usage: dict | None = None
        self.calls = 0
        self.spend = spend if spend is not None else SpendClient()

    @property
    def request_model(self) -> str:
        """Model id sent to the provider (`gen_ai.request.model`)."""
        return (getattr(self, "model_id", None) or self.__dict__.get("model")
                or getattr(self, "model_name", None) or self.name)

    def _complete(self, system: str, prompt: str) -> Completion:  # pragma: no cover
        raise NotImplementedError

    def generate(self, question: str, documents: list[dict]) -> str:
        if not documents:
            return NO_DOCS_ANSWER
        prompt = build_prompt(question, documents)
        session = telemetry.current_session()
        sid = session.session_id if session else "no-session"
        uid = session.user_id if session else "anonymous"

        # Budget gate (agent-governance services/spend). A hold stops the
        # model call; graph.generate_node falls back to the extractive answer.
        decision = self.spend.decide(session_id=sid, user_id=uid, model=self.request_model)
        telemetry.instruments().budget_actions.add(1, {"action": decision.action, "gen_ai.request.model": self.request_model})
        if session:
            session.budget_actions.append(decision.action)
        if decision.action == "hold":
            raise ProviderError(self.name, f"budget hold: {decision.reason}", retryable=False)

        last: ProviderError | None = None
        for attempt in range(1, self.max_attempts + 1):
            self.calls += 1
            try:
                out = self._traced_call(prompt, attempt, decision.action, sid, uid)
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

    def _traced_call(self, prompt: str, attempt: int, budget_action: str,
                     session_id: str, user_id: str) -> Completion:
        """One provider round trip as one GenAI `chat` span plus metrics."""
        base_attrs = {
            "gen_ai.operation.name": "chat",
            "gen_ai.provider.name": self.provider_name,
            "gen_ai.request.model": self.request_model,
        }
        span_attrs = dict(base_attrs)
        span_attrs.update({
            "gen_ai.request.max_tokens": self.max_tokens,
            "gen_ai.request.temperature": self.temperature,
            "gen_ai.conversation.id": session_id,
            "llm.attempt": attempt,
            "governance.spend.action": budget_action,
        })
        if self.server_address:
            span_attrs["server.address"] = self.server_address
        inst = telemetry.instruments()
        tracer = telemetry.tracer()
        with tracer.start_as_current_span(f"chat {self.request_model}", kind=SpanKind.CLIENT,
                                          attributes=span_attrs, record_exception=False,
                                          set_status_on_exception=False) as span:
            if telemetry.capture_content():
                span.add_event("gen_ai.user.message", {"content": prompt})
            t0 = time.perf_counter()
            try:
                out = self._complete(SYSTEM_PROMPT, prompt)
            except ProviderError as exc:
                elapsed = time.perf_counter() - t0
                err = "retryable" if exc.retryable else "provider_error"
                span.set_attribute("error.type", err)
                span.set_status(Status(StatusCode.ERROR, str(exc)[:200]))
                inst.duration.record(elapsed, {**base_attrs, "error.type": err})
                raise
            elapsed = time.perf_counter() - t0
            resp_model = out.response_model or self.request_model
            attrs = {**base_attrs, "gen_ai.response.model": resp_model}
            span.set_attribute("gen_ai.response.model", resp_model)
            if out.response_id:
                span.set_attribute("gen_ai.response.id", out.response_id)
            if out.stop_reason:
                span.set_attribute("gen_ai.response.finish_reasons", [out.stop_reason])
            inst.duration.record(elapsed, attrs)
            in_tok, out_tok = out.input_tokens or 0, out.output_tokens or 0
            if out.input_tokens is not None:
                span.set_attribute("gen_ai.usage.input_tokens", in_tok)
                inst.token_usage.record(in_tok, {**attrs, "gen_ai.token.type": "input"})
            if out.output_tokens is not None:
                span.set_attribute("gen_ai.usage.output_tokens", out_tok)
                inst.token_usage.record(out_tok, {**attrs, "gen_ai.token.type": "output"})
            if telemetry.capture_content():
                span.add_event("gen_ai.choice", {"content": out.text or ""})

            priced = self.spend.report(session_id=session_id, user_id=user_id, model=self.request_model,
                                       input_tokens=in_tok, output_tokens=out_tok)
            span.set_attribute("llm.cost.priced", priced.priced)
            span.set_attribute("llm.cost.usd", priced.cost_usd)
            if priced.priced and priced.cost_usd > 0:
                inst.cost.add(priced.cost_usd, {**attrs, "enduser.id": user_id})
            session = telemetry.current_session()
            if session:
                session.model_calls += 1
                session.input_tokens += in_tok
                session.output_tokens += out_tok
                session.cost_usd += priced.cost_usd
                session.priced = session.priced and priced.priced
            return out
