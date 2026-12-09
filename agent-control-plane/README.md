# Agent Control Plane

A side project: a Go control plane for fleets of endpoint agents. Agents
hold persistent WebSocket connections to a gateway. The gateway sends
heartbeats and policy, and governs the MCP tool calls the agents report:
tool inventory, shadow-AI findings, redaction before storage, allowlists,
and injection and rug-pull findings. State lives in the shared PostgreSQL
(behind PgBouncer, with a streaming replica) and the shared Redis.

Spec: [`../docs/design-agent-control-plane.md`](../docs/design-agent-control-plane.md).
Every number below comes from a report in [`reports/`](reports/), measured
on one box (8 vCPU, shared PostgreSQL limited to 1 CPU / 1 GiB).

## Measured results

| What | Result | Evidence |
|---|---|---|
| Concurrent agent connections | 3,000 across 2 gateways (10 tenants) held for a 180 s steady window, 0 abnormal disconnects; connect p50 1.9 ms / p99 4.6 ms | `reports/load/README.md` |
| Heartbeat health | 54,204 sent / 54,204 acknowledged in the window; RTT p50 0.16 ms, p99 0.56 ms | same |
| Telemetry ingest | 2,858 rows/s sustained (516k events, 0 ingest errors, 0 backpressure waits) + 92 tool-call rows/s through governance | same |
| Policy push to the whole fleet | 3,000/3,000 agents in 0.228 s; pushed_at→agent p50 31 ms, p95 55 ms | same |
| Gateway restart (SIGTERM) | 1,500 drain notices, 0 abnormal disconnects, fleet back to 3,000 in 5.1 s (jittered 0–5 s reconnect window by design) | same |
| Half-open detection | 50/50 frozen agents detected in 30.0 s (3 × 10 s heartbeat) | same |
| Redis cache, 1,000-agent reconnect storm | cache on: connect p50 74 ms, 0 auth/policy DB queries; cache off: p50 387 ms, 2,000 DB queries | same |
| Replica lag under that load | replay_lag p50 0.13 ms, max 2.0 ms; bytes behind max 7 KB (36 samples) | same, `reports/replication/` |
| Query tuning | Q1 4.0×, Q2 104×, Q3 ~11,000×, Q4 ~1,540×, Q5 ~1,760× (before/after plans) | `reports/tuning/` |
| Tests | 103 unit + 64 integration PASS (isolation, RBAC, audit tamper, retention/erasure evidence, governance e2e, drain, half-open) | `reports/tests/` |
| Benchmarks / profiles | `go test -bench` results; CPU + heap profiles of cp-a under the 3,000-agent load | `reports/bench/`, `reports/load/*.pb.gz` |

Negative results are kept in the reports:

- The BRIN index in 0004 is not chosen by the planner at this partition
  size.
- The new indexes cost about a third of batched insert throughput
  (275k → 183k rows/s).
- During a restart the fleet dips to about half connected for up to 5 s.
  That is the jittered reconnect window working as designed, not dropped
  connections.

## Architecture

```
agents (WebSocket) ─► cp-a / cp-b  (Go: API + gateway + ingest workers)
                        │  Redis: auth/policy/tenant cache, pub/sub (policy, tenant_erased), presence
                        ▼
                     PgBouncer (transaction mode)
                        ▼
                     shared PostgreSQL 16 ──WAL (slot acp_replica)──► streaming replica
```

- `cmd/control-plane` provides serve | migrate | bootstrap | retention | partitions.
- `cmd/agent-sim` is the agent simulator.
- `cmd/acp-loadtest` is the load test.
- `cmd/acp-tune` is the tuning pass.
- `internal/gateway`: registry sharded by tenant, liveness, drain, presence batching.
- `internal/ingest`: bounded per-shard queues with backpressure and batched writes.
- `internal/governance`: redaction, allowlist, risk classification, injection rules.
- `internal/auth`: credentials and the RBAC matrix.
- `internal/store`: tenant-scoped repositories.
- `internal/db/migrations`: schema, RLS, audit chain, tuning.
- The protocol uses WebSocket rather than gRPC streaming. JSON frames make
  the simulator and debugging simple, and one long-lived connection per agent
  is all the design needs.

## Scalability: partitioning, pooling, replication, caching

**Partitioning.** `telemetry_events` and `tool_call_events` are partitioned
by day.

- Partitions are created ahead by `acp_ensure_partitions`, called at migrate
  time and hourly by each replica.
- Retention drops whole partitions older than the longest tenant retention
  window, which is a metadata operation rather than a delete. Expired rows
  inside retained partitions are deleted per tenant.
- Hot queries carry an explicit time lower bound, so the planner prunes to a
  few partitions. Q3 went from 483 ms to 0.04 ms partly because of that
  rewrite.
- Writes are one `INSERT … SELECT FROM unnest(...)` per batch. COPY is not
  allowed on tables with RLS.

**Connection pooling.** PgBouncer runs in transaction mode. Tenant context is
bound with transaction-local `set_config('app.tenant_id', …, true)`, which is
what makes transaction pooling safe with row-level security.
`max_prepared_statements` lets pgx keep its prepared statements.

- Sizing: 2 replicas × up to 40 client connections are multiplexed onto at
  most 20 server connections per user, capped at 30 for the database. That
  is under a third of the shared instance's 100 slots.
- At 3,000 agents the pool never queued: `cl_waiting` 0, `maxwait` 0. Ingest
  batching keeps the statement rate low (about 3 statements per second per
  shard).

**Replication.** A physical streaming replica uses its own slot
(`scripts/replica.sh`).

- Lag is sampled during the load test.
- Failover is manual: [`docs/runbook-failover.md`](docs/runbook-failover.md).
  The promote procedure was rehearsed on throwaway containers, so the shared
  primary was never touched.
- Because the database is shared, the replica copies the whole instance.
- The replica is intended for read scaling of the dashboard and API queries
  and for disaster recovery. The service does not route reads to it yet.

**Caching.** Redis caches the agent auth record, effective policy and tenant
config with cache-aside.

- Policy is keyed by a per-tenant generation (`acp:pgen:{t}`) that every
  policy or allowlist change increments, so a stale policy can never be read.
  Explicit deletes and pub/sub invalidate the cache across replicas.
- Reconnect storms are what the cache is for. With 1,000 agents reconnecting
  at once, the cache removed 2,000 PostgreSQL queries and cut connect p50
  from 387 ms to 74 ms.
- `POST /admin/cache?enabled=false` turns the cache off on the admin
  listener, for that comparison.

**Gateway scale-out.** Gateways are stateless apart from their connections.

- Presence goes to Redis (`acp:gw:*`) and is flushed to PostgreSQL in sorted
  batches. That turned 2,000 per-row updates (529 ms) into one statement
  (25 ms).
- Policy push fans out over pub/sub to every gateway.
- Draining spreads reconnects over `ACP_DRAIN_SPREAD`, so the surviving
  replica sees a ramp rather than a spike.

## Security and compliance

- **Controls mapping:** [`docs/controls-mapping.md`](docs/controls-mapping.md).
- **Governance risk register:** [`docs/governance-risk-register.md`](docs/governance-risk-register.md).
- **Database roles:**
  - `acp_owner` handles DDL.
  - `acp_app` handles DML, is NOBYPASSRLS and never deletes from the audit
    log.
  - `acp_platform` (BYPASSRLS) runs retention, erasure and partitions.
  - `acp_replicator` is used for replication.
- **Credentials:** they embed their tenant, and only their SHA-256 is stored.

## Running locally

Prerequisites: the shared services (`infra/local/shared-services.sh up`).
Run Docker through `sg docker -c` if needed.

```bash
cd agent-control-plane
. scripts/env.sh                          # generates ~/.config/platform-labs/agent-control-plane.env once (mode 600)
HOST_GATEWAY=1 scripts/local.sh up        # bootstrap + migrate, PgBouncer, cp-a, cp-b
go test ./...                             # unit tests
scripts/test-integration.sh               # integration suites on throwaway pg/redis containers
go test -bench . -benchmem ./internal/... # benchmarks
go run ./cmd/acp-tune                     # tuning pass (scratch DB acp_tuning) -> reports/tuning/
scripts/replica.sh up                     # streaming replica
PGB_HOST=172.17.0.1 go run ./cmd/acp-loadtest -n 3000 -tenants 10 -ramp 60s -steady 180s   # -> reports/load/
scripts/promote-demo.sh                   # failover rehearsal on throwaway containers
```

### Bazel build

The Go code also builds with Bazel (`bazelisk` reads `.bazelversion`; the Go SDK is pinned and hermetic, so the host Go is not used). The `go build` and `go test` flow above is unchanged.

```bash
cd agent-control-plane
bazel build //...                         # binaries, image layout
bazel test //...                          # unit tests (internal/itest is tagged "integration" and excluded)
bazel run //:image_tarball                # load the image into local Docker
bazel run //:gazelle                      # after changing imports or go.mod: regenerate BUILD files
bazel build --config=remote-cache //...   # optional cache (build-infra/); see build-infra/RUNBOOK.md
```

## Deployment (GitOps)

1. GitHub Actions (`.github/workflows/agent-control-plane.yml`) runs vet,
   unit tests, integration tests against Postgres and Redis service
   containers, and a bench smoke.
2. It then builds `ghcr.io/syprods/agent-control-plane`, smoke-runs the
   image read-only, pushes it, and bumps `deploy/k8s/kustomization.yaml`.
3. Argo CD (`infra/argocd/agent-control-plane-root.yaml`, then AppProject and
   ApplicationSet) syncs `deploy/targets/<target>/`. That includes the bridge
   to the shared PostgreSQL and Redis, PgBouncer, the bootstrap/migrate hook
   Job, 2 control-plane replicas with a PDB, and the retention CronJob.
4. GitHub holds no server credentials.

Secret `agent-control-plane-secrets` is created out of band by
`infra/local/cluster.sh` or Ansible (`ACP_SECRETS_ENV_FILE`). Its keys:

- `admin-pg-dsn`
- `owner-password`
- `app-password`
- `platform-password`
- `replicator-password`
- `platform-token`
