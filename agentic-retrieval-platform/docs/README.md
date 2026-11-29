# Agentic Retrieval Platform — GitOps verification (local k3s, 2026-11-29 UTC)

Raw, unedited command output from a from-scratch bootstrap on a
throwaway single-node k3s v1.37.2 running in Docker
(`infra/local/agentic-retrieval-platform.sh up`, deploy target
`k3s-in-docker`) with Argo CD v3.6.3. Everything inside the cluster
was created by Argo CD from this repository at `e945493`; the image
`ghcr.io/yansigit/agentic-retrieval-platform:b32de36…` was built by
GitHub Actions and its tag committed by CI (`c302691`), then pulled
anonymously from GHCR. The shared-services stack (PostgreSQL 16 +
pgvector, Redis, MinIO, Traefik) ran once in Docker; the cluster
consumed it over the network. No LLM key was configured: the service
runs on its deterministic local embedder/generator, and eval layer 2
(Jev) is the only consumer of `OPENCODE_API_KEY`. The cluster, the
shared stack, its volumes and generated credentials were deleted
afterwards.

| File | What it shows |
|---|---|
| `01-bootstrap.txt` | the whole bootstrap: shared stack up, k3s + Argo CD install, cluster registration (`platform-labs.dev/target=k3s-in-docker`), Secret applied with values hidden, `agentic-retrieval-platform-root` applied |
| `02-argocd-sync-status.txt` | ApplicationSet -> Application `agentic-retrieval-platform` (project `agentic-retrieval-platform`, path `deploy/targets/k3s-in-docker`) **Synced / Healthy**, root Synced / Healthy; seed Job `seeded 11 documents`; pods non-root, read-only rootfs, requests/limits |
| `03-health-and-query.txt` | `/health` -> `{"status":"ok","db":true}`; `/query` answered with `retrieval_backend: "postgres"` (hybrid pgvector + FTS + RRF in the shared DB, not the in-process fallback); 11 rows with embeddings, tsvectors, HNSW + GIN indexes in the shared Postgres; Secret key names only |
| `04-self-heal.txt` | drift correction: manual scale to 3 reverted to 1, deleted `postgres` Service re-created; Argo CD events for the initial wave-ordered sync |
| `05-resource-usage.txt` | `kubectl top` and shared-services usage against their limits |

Found and fixed during verification (see git history):
- `e945493`: Argo CD excludes Endpoints/EndpointSlice by default, so the
  old selectorless Service + EndpointSlice bridge in git was never
  applied; replaced with a small health-checked forwarder.
- `4b4ea5f`: a PreSync seed hook ran before the bridge existed; the sync
  is now ordered by waves (ConfigMap -2, bridge -1, seed Job 0, API 1).

Timestamps in the files are UTC.
