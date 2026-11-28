# POC-A — Agent Platform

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
  hashing-based stub, so the POC runs with no model downloads. Swap in
  sentence-transformers or a hosted embedder behind the interface.
- `app/db.py` — connects to the **shared** Postgres from the
  shared-services stack (`DATABASE_URL`); this project never runs its
  own database.
- `app/seed.py` — creates the pgvector extension + `documents` table
  and inserts the sample corpus (~11 documents, stub embeddings).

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
cd ../shared-services && docker network create shared-net && docker compose up -d
# seed the corpus
docker compose run --rm api python -m app.seed
# serve
docker compose up -d --build
curl localhost:8000/health
curl -X POST localhost:8000/query -H 'Content-Type: application/json' \
  -d '{"question": "How do canary rollouts reduce deployment risk?"}'
# evals
docker compose run --rm api python eval/run_evals.py
```

## Deployment: GitOps (server)

Deployment is pull-based GitOps. GitHub never holds server
credentials.

1. Push to the poc-a GitHub repo's `main`.
2. GitHub Actions builds the image and pushes it to GHCR
   (`ghcr.io/yansigit/poc-a:<sha>`), using the built-in `GITHUB_TOKEN`.
   A draft of that workflow is in `build.yml.draft` (move it to
   `.github/workflows/build.yml` to activate).
3. The image tag in the GitOps repo (the kustomization under
   `deploy/k8s/`) is bumped to the new SHA.
4. Argo CD on the server's k3s cluster detects the GitOps change and
   syncs: it pulls the manifests and the GHCR image and rolls out the
   new version.

The shared services (Postgres, Redis, MinIO, Traefik) run on the
server under the same k3s/Argo CD setup from the GitOps repo; the
`DATABASE_URL` in `deploy/k8s/deployment.yaml` points at their
in-cluster Service names, and secrets (DB password, `OPENCODE_API_KEY`)
live in a cluster Secret created out of band, never in Git.

**One-time bootstrap (separate step, done later):** installing k3s and
Argo CD on the server and creating the Argo CD Application that points
at the GitOps repo. That is the only step that needs direct server
access; everything after it is push-to-deploy.

<!-- ci trigger check -->

<!-- CI re-trigger after repo went public, 2026-11-28 -->

<!-- CI verification on renamed repo platform-labs, 2026-11-28 -->
