"""OpenTelemetry for the RAG graph: GenAI spans, token and cost metrics.

One request is one trace:

    invoke_agent agentic-retrieval          (session root, gen_ai.conversation.id)
      retrieve                              (graph node, attempt N)
      generate
        chat <model>                        (one span per model call attempt)
      evaluate                              (event gen_ai.evaluation.result)

Model-call spans follow the OpenTelemetry GenAI semantic conventions
(gen_ai.operation.name, gen_ai.provider.name, gen_ai.request.model,
gen_ai.response.model, gen_ai.usage.input_tokens/output_tokens,
gen_ai.response.finish_reasons). Prompts and completions are NOT recorded
unless OTEL_INSTRUMENTATION_GENAI_CAPTURE_MESSAGE_CONTENT=true, and then
only to the OTLP endpoint this process is configured with.

Export is on only when OTEL_EXPORTER_OTLP_ENDPOINT is set (OTLP/HTTP,
e.g. http://otel-collector:4318). Without it the OpenTelemetry API stays
a no-op, so tests and the plain service behave exactly as before.
"""
from __future__ import annotations

import os
import threading

from opentelemetry import metrics, trace

SERVICE_NAME = "agentic-retrieval-platform"
AGENT_NAME = "agentic-retrieval"

_lock = threading.Lock()
_configured = False


def configure() -> bool:
    """Install OTLP/HTTP trace + metric exporters once. Returns True when
    export is on."""
    global _configured
    with _lock:
        if _configured:
            return True
        endpoint = os.environ.get("OTEL_EXPORTER_OTLP_ENDPOINT", "").strip()
        if not endpoint:
            return False
        from opentelemetry.exporter.otlp.proto.http.metric_exporter import OTLPMetricExporter
        from opentelemetry.exporter.otlp.proto.http.trace_exporter import OTLPSpanExporter
        from opentelemetry.sdk.metrics import MeterProvider
        from opentelemetry.sdk.metrics.export import PeriodicExportingMetricReader
        from opentelemetry.sdk.resources import Resource
        from opentelemetry.sdk.trace import TracerProvider
        from opentelemetry.sdk.trace.export import BatchSpanProcessor

        resource = Resource.create({
            "service.name": os.environ.get("OTEL_SERVICE_NAME", SERVICE_NAME),
            "deployment.environment.name": os.environ.get("DEPLOY_ENV", "local"),
        })
        tp = TracerProvider(resource=resource)
        tp.add_span_processor(BatchSpanProcessor(OTLPSpanExporter()))
        trace.set_tracer_provider(tp)
        interval = int(os.environ.get("OTEL_METRIC_EXPORT_INTERVAL", "10000"))
        reader = PeriodicExportingMetricReader(OTLPMetricExporter(), export_interval_millis=interval)
        metrics.set_meter_provider(MeterProvider(resource=resource, metric_readers=[reader]))
        _configured = True
        return True


def shutdown() -> None:
    """Flush exporters (used by short-lived scripts such as the eval run)."""
    for provider in (trace.get_tracer_provider(), metrics.get_meter_provider()):
        fn = getattr(provider, "shutdown", None)
        if fn:
            fn()


def capture_content() -> bool:
    return os.environ.get("OTEL_INSTRUMENTATION_GENAI_CAPTURE_MESSAGE_CONTENT", "").strip().lower() in ("1", "true", "yes")


def tracer() -> trace.Tracer:
    return trace.get_tracer("agentic_retrieval", "0.2.0")


class _Instruments:
    """Created lazily so they bind to whichever MeterProvider is current."""

    def __init__(self) -> None:
        m = metrics.get_meter("agentic_retrieval", "0.2.0")
        # GenAI semantic-convention client metrics.
        self.token_usage = m.create_histogram(
            "gen_ai.client.token.usage", unit="{token}",
            description="Tokens per model call, by gen_ai.token.type (input/output).",
            explicit_bucket_boundaries_advisory=[1, 4, 16, 64, 256, 1024, 4096, 16384, 65536],
        )
        self.duration = m.create_histogram(
            "gen_ai.client.operation.duration", unit="s",
            description="Model call latency.",
            explicit_bucket_boundaries_advisory=[0.01, 0.02, 0.04, 0.08, 0.16, 0.32, 0.64, 1.28, 2.56, 5.12, 10.24, 20.48],
        )
        # Cost, priced by agent-governance services/spend.
        self.cost = m.create_counter(
            "llm.cost", unit="USD", description="Priced cost of model calls (spend service quote).")
        self.session_cost = m.create_histogram(
            "llm.session.cost", unit="USD", description="Priced cost of one agent session.",
            explicit_bucket_boundaries_advisory=[0.00001, 0.0001, 0.0005, 0.001, 0.005, 0.01, 0.05, 0.1, 0.5, 1],
        )
        self.budget_actions = m.create_counter(
            "llm.budget.decisions", description="Spend-service decisions seen before model calls.")
        self.evaluation = m.create_histogram(
            "gen_ai.evaluation.score", description="Evaluation scores linked to agent traces.",
            explicit_bucket_boundaries_advisory=[0.1, 0.2, 0.3, 0.4, 0.5, 0.6, 0.7, 0.8, 0.9, 1.0],
        )


_inst: _Instruments | None = None


def instruments() -> _Instruments:
    global _inst
    if _inst is None:
        _inst = _Instruments()
    return _inst


def reset_instruments() -> None:
    """Tests swap MeterProviders; drop the cached instruments."""
    global _inst
    _inst = None


def record_evaluation(span: trace.Span, name: str, score: float, *,
                      label: str | None = None, explanation: str | None = None,
                      source: str = "inline") -> None:
    """Attach one evaluation result to `span` as the GenAI
    `gen_ai.evaluation.result` event and record it as a metric, so a bad
    score can be followed to the trace (and model call) that produced it."""
    attrs = {
        "gen_ai.evaluation.name": name,
        "gen_ai.evaluation.score.value": float(score),
        "evaluation.source": source,
    }
    if label:
        attrs["gen_ai.evaluation.score.label"] = label
    if explanation:
        attrs["gen_ai.evaluation.explanation"] = explanation[:500]
    span.add_event("gen_ai.evaluation.result", attrs)
    instruments().evaluation.record(float(score), {
        "gen_ai.evaluation.name": name, "evaluation.source": source})


# ------------------------------------------------------------ session state
import contextvars  # noqa: E402
from dataclasses import dataclass, field  # noqa: E402


@dataclass
class Session:
    """Per-request accounting the model-call spans add to and the session
    root span reports at the end."""
    session_id: str
    user_id: str = "anonymous"
    input_tokens: int = 0
    output_tokens: int = 0
    cost_usd: float = 0.0
    priced: bool = True
    model_calls: int = 0
    budget_actions: list[str] = field(default_factory=list)


_session: contextvars.ContextVar[Session | None] = contextvars.ContextVar("rag_session", default=None)


def current_session() -> Session | None:
    return _session.get()


def bind_session(s: Session):
    return _session.set(s)


def unbind_session(token) -> None:
    _session.reset(token)


def evaluation_span(trace_id: str, span_id: str, name: str = "evaluate rag-eval"):
    """Start a span that is a child of an earlier agent-session span
    (identified by the hex ids run_rag returns), so offline evaluation
    results land in the same trace as the answer they judge."""
    from opentelemetry.trace import NonRecordingSpan, SpanContext, TraceFlags, set_span_in_context

    parent = SpanContext(trace_id=int(trace_id, 16), span_id=int(span_id, 16),
                         is_remote=True, trace_flags=TraceFlags(TraceFlags.SAMPLED))
    ctx = set_span_in_context(NonRecordingSpan(parent))
    return tracer().start_as_current_span(
        name, context=ctx, attributes={"gen_ai.operation.name": "evaluate"})
