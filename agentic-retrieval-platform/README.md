# Agentic Retrieval Platform

A small agent-platform proof of concept: hybrid retrieval over a
document corpus, a LangGraph orchestration pipeline, and a two-layer
evaluation harness. Built to demonstrate RAG, agent orchestration and
AI evaluation skills with real, runnable code.

## Architecture

```
POST /query
    |
    v
LangGraph state graph (app/graph.py)
    retrieve -> generate -> evaluate --(score too low, 1 retry)--> retrieve
    |              |             |
    v              v             v
hybrid search   Generator     groundedness proxy
(pgvector +     interface     (token coverage;
 Postgres FTS,  (extractive   Jev layer 2 is the
 RRF re-rank)   stub default) strict version)
```

- `app/retrieval.py` — dense vector search (pgvector cosine) plus
  Postgres full-text search, merged and re-ranked with reciprocal rank
  fusion. The same scoring also runs in pure Python (`hybrid_search_local`)
  so the eval harness needs no database.
- `app/graph.py` — LangGraph `retrieve -> generate -> evaluate` graph
  with a conditional retry loop. Generation sits behind a `Generator`
  interface; the default implementation is extractive (no external
  model), an LLM generator drops in behind the same method.
- `app/embedder.py` — `Embedder` interface with a deterministic
  hashing-based stub, so the service runs with no model downloads. Swap in
  sentence-transformers or a hosted embedder behind the interface.
- `app/db.py` — connects to the **shared** Postgres from the
  shared-services stack (`DATABASE_URL`); this project never runs its
  own database.
- `app/seed.py` — creates the pgvector extension + `documents` table
  and inserts the sample corpus (~11 documents, stub embeddings).

## LLM tracing and token cost (WP3b)

With `OTEL_EXPORTER_OTLP_ENDPOINT` set, each `/query` is one trace:
`invoke_agent agentic-retrieval` → graph-node spans → one `chat <model>`
span per model call with OpenTelemetry GenAI attributes (model, tokens,
finish reason, latency). With `GOVERNANCE_SPEND_URL` set, each call is
gated and priced by agent-governance `services/spend`; the cost lands on
the span and in `llm.cost`. Evaluation scores are attached to the trace
as `gen_ai.evaluation.result` events. Prompts and answers are not
recorded unless `OTEL_INSTRUMENTATION_GENAI_CAPTURE_MESSAGE_CONTENT=true`.
`LLM_PROVIDER=openai-compat` + `OPENAI_BASE_URL`/`OPENAI_MODEL` points the
generator at a self-hosted vLLM. Run and evidence: [`BUILD-REPORT.md`](BUILD-REPORT.md).

## Evaluation: two layers

`eval/run_evals.py` runs both layers and appends results to
`eval/results.jsonl`.

**Layer 1 — deterministic retrieval metrics (always runs).**
Hit rate@5 and MRR of the hybrid retriever against judged relevant
documents in a built-in case set. No network, no database, no keys.

**Layer 2 — Jev claim verdicts (`eval/jev_eval.py`).**
Each sampled answer is decomposed into atomic claims (sentence-level;
the generator is extractive) and verified by jev-1.14 through the
OpenCode Go route (`POST https://opencode.ai/zen/go/v1/systemone`,
`x-opencode-session` header), following the same pattern as the
job-hunt pipeline's Jev evaluator: one atomic question per judgment,
verdicts aggregated in code.

- groundedness: one Choice per claim — supports / contradicts /
  says_nothing against the retrieved context (pass = supports at
  confidence >= 0.8)
- relevance: one Noul per retrieved document against the query
  (pass = P(true) >= 0.7)
- completeness: one Noul per sub-question of the query against the
  answer

The API key comes only from the `OPENCODE_API_KEY` environment
variable. **If it is unset, layer 2 skips cleanly with a log line and
layer 1 still runs.** Transport failure reports layer 2 as
"unavailable" (fail closed, no invented verdicts).

## Run locally (Docker Compose)

```sh
# once: shared infrastructure
../infra/local/shared-services.sh up   # creates shared-net (fixed subnet) + starts the ONE shared stack
# seed the corpus (set DATABASE_URL to match the shared stack's credentials)
docker compose run --rm api python -m app.seed
# serve
docker compose up -d --build
curl localhost:8000/health
curl -X POST localhost:8000/query -H 'Content-Type: application/json' \
  -d '{"question": "How do canary rollouts reduce deployment risk?"}'
# evals
docker compose run --rm api python eval/run_evals.py
```

## Deployment: GitOps (Argo CD, target-agnostic)

Deployment is pull-based GitOps; GitHub never holds cluster
credentials.

```
push to main (agentic-retrieval-platform/**)
  -> GitHub Actions: build image, push ghcr.io/syprods/agentic-retrieval-platform:<sha>
  -> CI commits newTag=<sha> to deploy/k8s/kustomization.yaml [skip ci]
  -> Argo CD (agentic-retrieval-platform Application) syncs deploy/targets/<target>/
       wave -2/-1: ConfigMap + forwarder Deployment + Service `postgres` (bridge to shared Postgres)
       wave  0: Sync-hook Job agentic-retrieval-platform-seed (schema + corpus upsert into shared Postgres)
       wave  1: Deployment + Service agentic-retrieval-platform
```

Layout:

| Path | What |
|---|---|
| `deploy/k8s/` | Target-agnostic base: Deployment (non-root, read-only rootfs, requests/limits), Service, Sync-hook seed Job, image tag (CI bumps it here) |
| `deploy/targets/<target>/` | Base + the shared-services address for that kind of host (forwarder upstream) (`k3s-host`, `k3s-in-docker`; see `deploy/targets/README.md`) |
| `../infra/argocd/agentic-retrieval-platform-root.yaml` | App-of-apps, the one root object the bootstrap applies |
| `../infra/argocd/agentic-retrieval-platform/` | AppProject `agentic-retrieval-platform` + ApplicationSet `agentic-retrieval-platform` (one Application per registered cluster, path chosen by the cluster's `platform-labs.dev/target` label) |
| `../infra/argocd/clusters/<target>.yaml` | Cluster registration (in-cluster, no credentials) carrying the target label |

Bootstrap per cluster (the only imperative step, codified twice):
install Argo CD, apply the cluster registration for the host's target,
create the `agentic-retrieval-platform-secrets` Secret (`database-url`, optional
`opencode-api-key`) from values outside git, apply `agentic-retrieval-platform-root`.

- Server: `infra/ansible` (`platform_target`, secret values from Vault
  or the environment).
- Local: `infra/local/agentic-retrieval-platform.sh up` (k3s in Docker,
  target `k3s-in-docker`); `infra/local/agentic-retrieval-platform.sh down` removes it.

LLM providers: `LLM_PROVIDER=extractive|bedrock|vertex` selects the
`Generator` (default `extractive`, no model). Bedrock (Converse API) and
Vertex AI adapters live in `app/providers/`; contract tests in `tests/`,
provider-parity eval in `eval/provider_parity.py`, IaC in `infra/tofu/`,
evidence in `docs/evidence/llm-provider-expansion/`. Live calls are gated
on account setup: `docs/runbook-live-providers.md`.

The service itself needs no LLM key: embeddings and generation default
to deterministic local stubs. `OPENCODE_API_KEY` is only used by eval
layer 2. Verification output: `docs/`. CI: `.github/workflows/agentic-retrieval-platform.yml`
(build -> read-only smoke test -> push -> tag bump; manifest/doc-only
commits do not rebuild).
