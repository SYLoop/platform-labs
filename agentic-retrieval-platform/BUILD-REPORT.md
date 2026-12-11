# BUILD-REPORT — WP3b: LLM tracing and token cost

Package: `agentic-retrieval-platform/` (LangGraph RAG service, FastAPI, eval harness)
Design: SYLoop/agent-governance `docs/design-unified-product-build.md`, "WP3b — LLM tracing and token cost"
Companion change: SYLoop/agent-governance branch `feat/wp3b-llm-cost` (pricing, SDK harness id, dashboard, alert rules, Datadog collector overlay)
Date: 2026-12-11. Host: gpu-server (RTX 3090), everything in containers.

## What was built

| File | What |
|---|---|
| `app/telemetry.py` | OTLP/HTTP trace + metric export (on only when `OTEL_EXPORTER_OTLP_ENDPOINT` is set), GenAI metric instruments, per-request session accounting, `record_evaluation()` (`gen_ai.evaluation.result` event + `gen_ai.evaluation.score` metric), `evaluation_span()` to attach later scores to an earlier session trace |
| `app/providers/base.py` | Every model call attempt is one `chat <model>` CLIENT span with GenAI semconv attributes (`gen_ai.operation.name`, `gen_ai.provider.name`, `gen_ai.request.model`, `gen_ai.response.model`, `gen_ai.response.id`, `gen_ai.response.finish_reasons`, `gen_ai.usage.input_tokens/output_tokens`, `gen_ai.conversation.id`, `error.type` on failure). Before the call: budget decision from agent-governance spend (`POST /v1/decisions`); a `hold` skips the model call and the graph answers extractively. After the call: usage reported to spend (`POST /v1/usage`), the returned priced `cost_usd` goes on the span (`llm.cost.usd`) and into metrics |
| `app/spend.py` | Spend-service client. Sends the control-plane tenant header and W3C `traceparent`, so the control plane's `spend.decide` / `spend.ingest` spans are in the same trace. Fails open (action `unknown`, unpriced) if the service is down |
| `app/providers/openai_compat.py` | OpenAI-compatible adapter (`LLM_PROVIDER=openai-compat`) for the self-hosted vLLM model, so the traced path runs at $0 API cost |
| `app/graph.py` | Session root span `invoke_agent agentic-retrieval` (conversation id, user, total tokens, cost, model calls, budget actions); one span per graph node (`retrieve`, `generate`, `evaluate`, retries visible as `rag.attempt`); the groundedness proxy recorded as an evaluation event on the `evaluate` span and the root |
| `app/main.py` | `/query` accepts optional `session_id`, `user_id`; response adds `session_id`, `trace_id`, `usage` |
| `eval/run_evals.py --live` | Runs each eval case end to end and attaches hit@5, reciprocal rank (and Jev groundedness when layer 2 runs) to that session's trace on an `evaluate rag-eval` child span |
| `tests/test_tracing.py` | 11 offline tests: span tree and parentage, semconv attributes, content off by default / opt-in, spend identity, budget hold skips the call, one span per retry attempt, evaluation event + metric, token/cost metrics, spend outage fails open, eval span joins the trace |

Prompt and completion text are not recorded. `OTEL_INSTRUMENTATION_GENAI_CAPTURE_MESSAGE_CONTENT=true` opts in (events `gen_ai.user.message`, `gen_ai.choice`); the Datadog collector overlay deletes them again before export.

## What was actually run

Tests (container `python:3.12-slim`):

```
python -m pytest -q   ->  56 passed, 10 skipped   (skips = live Bedrock/Vertex variants, gated on cloud credentials)
```

Live stack, all containers on gpu-server:

- Model: vLLM 0.33.0 serving `Qwen/Qwen2.5-0.5B-Instruct` on the RTX 3090 (from the existing `muse-box:26.04` image, `--enforce-eager --attention-backend FLASH_ATTN`, FlashInfer JIT off because the image has no nvcc).
- agent-governance `deploy/compose.yaml` (branch `feat/wp3b-llm-cost`): postgres, api (control plane + spend ledger), otel-collector, Tempo, Loki, Prometheus, Grafana. Pricing table `deploy/pricing/llm-pricing.json`: the self-hosted model at a **shadow price** of $0.10 / $0.40 per M input/output tokens (what the same tokens would cost on a small hosted model; the real API bill is $0).
- This service built from this branch, `LLM_PROVIDER=openai-compat`, `GOVERNANCE_SPEND_URL=http://api:8080`, `OTEL_EXPORTER_OTLP_ENDPOINT=http://otel-collector:4318`.

Results (command output in `docs/evidence/wp3b-llm-tracing/`):

| Step | Output |
|---|---|
| `eval/run_evals.py --live` | 6 sessions, each a trace with `chat` span, tokens (e.g. 470+33) and priced cost ($0.00006); hit@5 1.00, MRR 0.917 attached to the traces (`eval-live.txt`) |
| End-to-end trace | `trace-eval-session.txt` / `.json`: `invoke_agent` → `retrieve`, `generate` → `spend.decide` (control plane) → `chat qwen2.5-0.5b-instruct` → `spend.ingest` → `evaluate` (+ `evaluate rag-eval` with harness scores) |
| Budget gate | Budget on harness `langgraph`, cap $0.005, warn 50 %: 130 requests → 38 allow, 41 warn, 51 hold (no model call on hold) (`burst.txt`); hold trace has no `chat` span (`trace-hold-session.json`) |
| Cost spike | 3.5 min of load, 862 sessions, $0.0514 shadow cost (`spike.txt`) |
| Alerts | Prometheus: `LLMCostRateSpike` firing from 17:25:02Z (value 0.57 USD/h), `LLMBudgetWarn` and `LLMBudgetHold` firing from 17:28:32Z (`alerts-firing.json`) |
| Dashboard | Grafana "LLM tracing and token cost" (`grafana-llm-cost.png`): cost, calls, tokens, firing alerts, cost/h by model, cost by user, tokens/min, p50/p95 model latency, cost per session p50/p95, budget decisions, evaluation scores, Tempo session table |

Datadog (14-day trial, site datadoghq.com): the overlay collector (`deploy/compose.datadog.yaml` in agent-governance) exported the same OTLP stream; checked afterwards through the Datadog API with a read-only application key (`datadog-check.txt`):

| What we send | What Datadog shows |
|---|---|
| All spans (both services) | **APM**: 43 spans found by `spans/events/search`, including `invoke_agent`, node spans and `chat qwen2.5-0.5b-instruct`, with every `gen_ai.*`, `llm.cost.*` and `governance.spend.action` attribute as span tags |
| `chat` span (CLIENT) | APM `operation_name=client.request`; `server.address` → `peer.hostname`; `gen_ai.response.finish_reasons` array arrives as a JSON string |
| `invoke_agent` root, `chat`, `evaluate rag-eval` of the eval run | **LLM Observability** (`llm-obs/v1/spans/events/search`): span kinds `agent`, `llm`, `workflow`; `ml_app` = service name; llm span has `model_name`, `model_provider=openai`, `input/output/total_tokens`, `max_tokens`/`temperature` as metadata; `gen_ai.conversation.id` → `session_id` / `conversation_id` tags |
| Node spans without `gen_ai.*` (`retrieve`, `generate`, `evaluate`) | Not in LLM Observability (only GenAI spans are kept), still in APM |
| `gen_ai.evaluation.result` span events | **Not mapped** to LLM Observability evaluations (`num_evaluations_*` = 0); they stay as span events in APM. Sending them as LLM Obs evaluations needs the evaluations API |
| `llm.cost.usd` (our priced cost) | Not used as LLM Obs cost (no cost shown for a self-hosted model); it is in APM tags and as the `llm.cost` metric (`sum:llm.cost{*}` = 0.00029 for the window) |
| Sessions served by the API (root span = FastAPI `POST /query`) | 3 traces sent (`dd-demo.txt`); **0** spans in LLM Observability for `ml_app:agentic-retrieval-platform`, while the eval traces (root = `invoke_agent`) converted. Observed only; the cause is not confirmed (likely the non-GenAI HTTP server root) |

5 of the 6 eval sessions were found in LLM Observability at check time.

## Not done / limits

- Datadog: API sessions (FastAPI root span) did not show in LLM Observability; not fixed in this change. Evaluation events were not sent through the LLM Obs evaluations API. Nothing was checked in the Datadog web UI (API only).
- Jev groundedness (eval layer 2) did not run: `OPENCODE_API_KEY` was not set. The scores on the traces are the graph's token-coverage groundedness proxy and the deterministic retrieval metrics.
- No Alertmanager: "fired" means Prometheus alert state `firing`; no notification channel was configured.
- The retrieval DB was not running, so retrieval used the in-process fallback (`rag.retrieval_backend=local-fallback`); this does not affect the LLM path.
- Cost is a shadow price for a self-hosted model, not a provider invoice.
- Dashboard quirk: a short-lived process (the eval run) exports its cost counter once, so `increase()` shows $0 for user `eval-harness`; the per-call cost is on its spans.
- The k8s manifests (`deploy/k8s/`) were not changed to set the OTel env; the Helm side of agent-governance carries the dashboard and rules.
