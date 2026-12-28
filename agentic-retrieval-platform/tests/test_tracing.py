"""WP3b: GenAI spans, token/cost metrics, budget gate, evaluation link.

Runs fully offline: an in-memory span exporter and metric reader, a
fake OpenAI-compatible transport and a fake spend service.
"""
import json

import pytest
from opentelemetry import metrics, trace
from opentelemetry.sdk.metrics import MeterProvider
from opentelemetry.sdk.metrics.export import InMemoryMetricReader
from opentelemetry.sdk.trace import TracerProvider
from opentelemetry.sdk.trace.export import SimpleSpanProcessor
from opentelemetry.sdk.trace.export.in_memory_span_exporter import InMemorySpanExporter

from app import graph, telemetry
from app.providers.base import ProviderError
from app.providers.openai_compat import OpenAICompatGenerator
from app.spend import SpendClient

_EXPORTER = InMemorySpanExporter()
_READER = InMemoryMetricReader()
_tp = TracerProvider()
_tp.add_span_processor(SimpleSpanProcessor(_EXPORTER))
trace.set_tracer_provider(_tp)
metrics.set_meter_provider(MeterProvider(metric_readers=[_READER]))
telemetry.reset_instruments()

Q = "How does pgvector store embeddings and search them?"


def fake_llm(status=200, usage=(321, 45), finish="stop", text="pgvector stores embeddings in a vector column."):
    calls = []

    def transport(url, headers, body):
        calls.append(json.loads(body))
        if callable(status):
            code = status(len(calls))
        else:
            code = status
        if code != 200:
            return code, b'{"error":"busy"}'
        return 200, json.dumps({
            "id": "cmpl-1", "model": "qwen2.5-0.5b-instruct",
            "choices": [{"message": {"content": text}, "finish_reason": finish}],
            "usage": {"prompt_tokens": usage[0], "completion_tokens": usage[1]},
        }).encode()
    return transport, calls


class FakeSpend:
    def __init__(self, action="allow", cost="0.000123"):
        self.action, self.cost = action, cost
        self.posts = []

    def __call__(self, url, body, timeout=5.0):
        self.posts.append((url.rsplit("/", 1)[-1], body))
        if url.endswith("/v1/decisions"):
            return {"action": self.action, "reason": "test"}
        return {"priced": True, "cost_usd": self.cost, "duplicate": False}


@pytest.fixture(autouse=True)
def _clean():
    _EXPORTER.clear()
    yield
    graph.set_generator(None)


def _gen(spend, **kw):
    transport, calls = fake_llm(**kw)
    g = OpenAICompatGenerator(base_url="http://vllm:8000/v1", model="qwen2.5-0.5b-instruct",
                              transport=transport, spend=SpendClient("http://api:8080", transport=spend),
                              sleep=lambda s: None)
    return g, calls


def _spans():
    return {s.name: s for s in _EXPORTER.get_finished_spans()}


def _metric(name):
    data = _READER.get_metrics_data()
    out = []
    for rm in data.resource_metrics if data else []:
        for sm in rm.scope_metrics:
            for m in sm.metrics:
                if m.name == name:
                    out.extend(m.data.data_points)
    return out


def test_session_trace_has_genai_chat_span_as_child():
    spend = FakeSpend()
    g, _ = _gen(spend)
    graph.set_generator(g)
    out = graph.run_rag(Q, session_id="sess-1", user_id="u1")

    spans = _spans()
    root = spans["invoke_agent agentic-retrieval"]
    chat = spans["chat qwen2.5-0.5b-instruct"]
    gen = spans["generate"]
    assert chat.parent.span_id == gen.context.span_id
    assert gen.parent.span_id == root.context.span_id
    assert chat.context.trace_id == root.context.trace_id
    assert format(root.context.trace_id, "032x") == out["trace_id"]

    a = chat.attributes
    assert a["gen_ai.operation.name"] == "chat"
    assert a["gen_ai.provider.name"] == "openai"
    assert a["gen_ai.request.model"] == "qwen2.5-0.5b-instruct"
    assert a["gen_ai.response.model"] == "qwen2.5-0.5b-instruct"
    assert a["gen_ai.usage.input_tokens"] == 321
    assert a["gen_ai.usage.output_tokens"] == 45
    assert tuple(a["gen_ai.response.finish_reasons"]) == ("stop",)
    assert a["gen_ai.conversation.id"] == "sess-1"
    assert a["llm.cost.usd"] == pytest.approx(0.000123)
    assert a["server.address"] == "vllm"

    r = root.attributes
    assert r["gen_ai.operation.name"] == "invoke_agent"
    assert r["gen_ai.conversation.id"] == "sess-1"
    assert r["gen_ai.usage.input_tokens"] == 321
    assert r["llm.cost.usd"] == pytest.approx(0.000123)
    assert out["usage"]["cost_usd"] == pytest.approx(0.000123)


def test_prompt_and_completion_not_recorded_by_default(monkeypatch):
    monkeypatch.delenv("OTEL_INSTRUMENTATION_GENAI_CAPTURE_MESSAGE_CONTENT", raising=False)
    g, _ = _gen(FakeSpend())
    graph.set_generator(g)
    graph.run_rag(Q)
    for span in _EXPORTER.get_finished_spans():
        blob = json.dumps({k: str(v) for k, v in span.attributes.items()})
        blob += json.dumps([dict(e.attributes) for e in span.events], default=str)
        assert "Context:" not in blob and "vector column" not in blob


def test_content_capture_is_opt_in(monkeypatch):
    monkeypatch.setenv("OTEL_INSTRUMENTATION_GENAI_CAPTURE_MESSAGE_CONTENT", "true")
    g, _ = _gen(FakeSpend())
    graph.set_generator(g)
    graph.run_rag(Q)
    chat = _spans()["chat qwen2.5-0.5b-instruct"]
    assert [e.name for e in chat.events] == ["gen_ai.user.message", "gen_ai.choice"]


def test_usage_reported_to_spend_with_governance_identity():
    spend = FakeSpend()
    g, _ = _gen(spend)
    graph.set_generator(g)
    graph.run_rag(Q, session_id="sess-2", user_id="alice")
    kinds = [k for k, _ in spend.posts]
    assert kinds == ["decisions", "usage"]
    usage = spend.posts[1][1]
    assert usage["harness_id"] == "langgraph" and usage["metering"] == "api_key"
    assert (usage["input_tokens"], usage["output_tokens"]) == (321, 45)
    assert usage["session_id"] == "sess-2" and usage["user_id"] == "alice"


def test_budget_hold_skips_model_call_and_falls_back():
    spend = FakeSpend(action="hold")
    g, calls = _gen(spend)
    graph.set_generator(g)
    out = graph.run_rag(Q)
    assert calls == []
    assert out["answer"]  # extractive fallback answered
    assert out["usage"]["budget_actions"] == ["hold"]
    assert "chat qwen2.5-0.5b-instruct" not in _spans()


def test_retry_is_one_span_per_attempt():
    g, calls = _gen(FakeSpend(), status=lambda n: 503 if n == 1 else 200)
    graph.set_generator(g)
    graph.run_rag(Q)
    chats = [s for s in _EXPORTER.get_finished_spans() if s.name.startswith("chat ")]
    assert [s.attributes["llm.attempt"] for s in chats] == [1, 2]
    assert chats[0].attributes["error.type"] == "retryable"
    assert chats[0].status.status_code.name == "ERROR"
    assert len(calls) == 2


def test_evaluation_score_is_on_the_trace_and_a_metric():
    g, _ = _gen(FakeSpend())
    graph.set_generator(g)
    out = graph.run_rag(Q)
    ev = _spans()["evaluate"].events
    assert ev and ev[0].name == "gen_ai.evaluation.result"
    assert ev[0].attributes["gen_ai.evaluation.name"] == "groundedness_proxy"
    assert ev[0].attributes["gen_ai.evaluation.score.value"] == out["eval_score"]
    assert _metric("gen_ai.evaluation.score")


def test_token_and_cost_metrics():
    g, _ = _gen(FakeSpend(cost="0.5"))
    graph.set_generator(g)
    graph.run_rag(Q)
    types = {dp.attributes["gen_ai.token.type"] for dp in _metric("gen_ai.client.token.usage")}
    assert types == {"input", "output"}
    assert _metric("gen_ai.client.operation.duration")
    assert sum(dp.value for dp in _metric("llm.cost")) >= 0.5


def test_spend_outage_fails_open_and_unpriced():
    def down(url, body, timeout=5.0):
        raise OSError("connection refused")
    g, calls = _gen(down)
    graph.set_generator(g)
    out = graph.run_rag(Q)
    assert len(calls) == 1
    assert out["usage"]["budget_actions"] == ["unknown"]
    assert _spans()["chat qwen2.5-0.5b-instruct"].attributes["llm.cost.priced"] is False


def test_openai_compat_requires_config(monkeypatch):
    monkeypatch.delenv("OPENAI_BASE_URL", raising=False)
    monkeypatch.delenv("OPENAI_MODEL", raising=False)
    with pytest.raises(ProviderError):
        OpenAICompatGenerator()


def test_offline_eval_scores_join_the_session_trace():
    g, _ = _gen(FakeSpend())
    graph.set_generator(g)
    out = graph.run_rag(Q, session_id="sess-eval")
    with telemetry.evaluation_span(out["trace_id"], out["span_id"]) as span:
        telemetry.record_evaluation(span, "retrieval_hit_at_5", 1.0, source="eval-harness")
    ev = _spans()["evaluate rag-eval"]
    root = _spans()["invoke_agent agentic-retrieval"]
    assert ev.context.trace_id == root.context.trace_id
    assert ev.parent.span_id == root.context.span_id
    assert ev.events[0].attributes["gen_ai.evaluation.name"] == "retrieval_hit_at_5"
