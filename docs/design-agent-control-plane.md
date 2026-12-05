# Design — Agent Control Plane

Status: design handed to grokbot 2026-12-04. Build order 1 of 2 (this batch).
Repo home: platform-labs, new top-level dir `agent-control-plane/`.

## Why

Gap source: Omnissa 358657 ideal-gaps (2026-12-04) — all 7 gaps for the Senior Software Engineer, Backend / Distributed Systems role on the Elara AI Agent Security and Control team. The candidate's Go is limited to a 2022 internship telemetry platform and a small CLI tool; PostgreSQL is used and migrated but never tuned on the record; there is no endpoint-management product work, no persistent-connection fleet management, no partitioning/replication/pooling evidence, no enterprise compliance work for multi-tenant SaaS, and no AI-governance evidence beyond MCP server building and hallucination checks. This project is a Go control plane for fleets of endpoint agents — thematically the same product shape as Elara — designed so every one of those gaps is exercised for real and leaves a measurable artifact behind.

## Gap coverage (Omnissa 358657 → component)

| # | Gap (JD wording, condensed) | Component that covers it | Claimable artifact |
|---|---|---|---|
| 1 | Go expertise at production scale: concurrency, context management, performance profiling | The control plane service itself, written in Go with deliberate concurrency architecture (§1) | Benchmark suite + pprof profiles + load-test report committed under `reports/` |
| 2 | PostgreSQL: schema design, query optimization, indexing, transactions, performance tuning | Telemetry + inventory schema with a documented tuning pass (§4) | Before/after `EXPLAIN ANALYZE` reports for the hot queries, indexing strategy doc |
| 3 | Endpoint management systems / cybersecurity products / high-volume telemetry | Enrollment, remote config/policy push, version inventory, telemetry ingest (§3) | Working management surface + ingest throughput numbers from the load test |
| 4 | Persistent connections with large numbers of distributed clients | Agent gateway holding WebSocket/gRPC-streaming connections from simulated agents (§2) | Load test at 1,000+ concurrent connections with heartbeat/reconnect/drain metrics |
| 5 | Distributed caching and DB scalability: partitioning, replication, connection pooling | Redis cache layer, PgBouncer pooling, declarative partitioning of telemetry, streaming-replication setup (§4, §5) | Pool/partition configuration in repo + replication setup notes + cache hit-rate report |
| 6 | Enterprise security and compliance for multi-tenant SaaS | Tenant isolation model, RBAC, audit log, retention/deletion controls (§6) | SOC 2-style controls mapping document (`docs/controls-mapping.md`) |
| 7 | AI-governance risks: shadow AI, sensitive-data exposure, MCP tool security | MCP tool-call gateway/policy layer with tool inventory, redaction, allowlists (§7) | Governance risk register (`docs/governance-risk-register.md`) + policy test suite results |

## Architecture

Go throughout for the service code (the point of the project). Open-source first, containerized, reuses the shared-services stack (PostgreSQL+pgvector, Redis, MinIO, Traefik) instead of bundling its own copies; the project's own PostgreSQL tuning work happens against a project-scoped database on the shared instance plus a dedicated replica container where replication needs a second node. Deploy path is the platform-labs standard: GitHub Actions build → GHCR → Argo CD app for the k3s target.

1. **Control plane service (Go).** A single Go module, layered: HTTP/gRPC API (chi or stdlib mux + grpc-go), domain services, repositories. Deliberate concurrency design, not incidental: worker pools with bounded queues for telemetry ingest, errgroup-based fan-out for fleet queries, context propagation from API entry to DB query with deadlines and cancellation honored end to end, graceful shutdown that drains in-flight work. `net/http/pprof` endpoints exposed on an admin listener, plus runtime metrics (goroutines, GC, connection counts) on `/metrics` (Prometheus format). Benchmarks (`go test -bench`) for the ingest path and the policy evaluator, with results committed.
2. **Agent gateway (persistent connections).** Agents connect over WebSocket (gRPC server-streaming is an acceptable alternative; pick one and document why). The gateway tracks live connections in a registry sharded by tenant, sends heartbeats, detects half-open connections, and supports reconnect with jittered backoff on the agent side and connection draining on the server side (on shutdown or deploy, agents are told to reconnect elsewhere/standby rather than being dropped). A connection is the unit of presence: last-seen, agent version, applied policy version.
3. **Simulated endpoint agents (Go).** A load-generation binary that runs N agent instances (target: 1,000+ concurrent connections in the load test) with realistic behavior: enroll, heartbeat, stream telemetry at a configurable rate, receive config/policy pushes, report tool-call events to the governance layer. This simulator is what makes the fleet-scale claims measurable rather than asserted.
4. **PostgreSQL depth.** Schema: tenants, agents, policies, policy_assignments, telemetry_events (high-volume), tool_call_events, audit_log. Telemetry tables use declarative range partitioning by day with a retention-driven partition-drop path. The tuning pass is a first-class deliverable: pick the 3–5 hot queries (fleet status rollup, telemetry window aggregation, tool-call inventory), capture baseline `EXPLAIN ANALYZE` plans, then apply indexing (composite/partial/BRIN where justified), query rewrites, and transaction-boundary fixes, and commit before/after plans with timings. PgBouncer in transaction mode in front of PostgreSQL, with pool sizing notes tied to the load test. Streaming replication: a replica container with documented setup, lag measurement during the load test, and a short failover runbook (setup + notes count as the evidence; a managed failover demo is a stretch goal, not a blocker).
5. **Distributed caching.** Redis caches the hot read paths: agent inventory lookups, effective-policy resolution per agent, tenant config. Cache-aside with explicit invalidation on policy push (a policy change must reach connected agents and the cache coherently). Report cache hit rates from the load test, and document the partitioning/replication/pooling story as one scalability section in the README tying §4 and §5 together.
6. **Multi-tenant SaaS security & compliance.** Tenant isolation enforced at the repository layer (every query tenant-scoped; row-level security in PostgreSQL as defense in depth, with a test that proves cross-tenant reads fail). RBAC roles (tenant admin / operator / viewer / auditor) with a policy test suite. Append-only audit log for every mutating action and every policy change, exportable per tenant. Data controls: per-tenant retention windows for telemetry with an automated purge job, and a tenant data-deletion (erasure) endpoint/job that removes a tenant's data and emits an evidence record. `docs/controls-mapping.md` maps these controls to SOC 2 Trust Services Criteria categories (CC6/CC7/CC8, availability/confidentiality processing-integrity where honestly applicable) in the style of the Real-Time Data Platform's auditor-evidence approach: each control names the code/config that implements it and the test or report that evidences it.
7. **AI governance layer (MCP tool-call gateway).** Simulated agents emit MCP-style tool-call events (tool name, arguments, result metadata). The control plane acts as the governance point: (a) tool inventory — every distinct tool observed per tenant/agent is catalogued, and tools not on the tenant allowlist are flagged as shadow-AI findings; (b) sensitive-data redaction — tool inputs/outputs pass through a redaction stage (pattern-based detectors for secrets, tokens, emails, file paths) before storage, with redaction events themselves logged; (c) allowlist policies — per-tenant MCP tool allowlists enforced at event ingest (violations recorded as governance findings, with severity); (d) `docs/governance-risk-register.md` — a risk register covering shadow AI, sensitive-data exposure, tool poisoning/prompt-injection via tool results, and over-privileged tools, each with the mitigation implemented in this project and its residual risk. Policy behavior is covered by a test suite (table-driven Go tests), results committed.
8. **Load and performance evidence.** A scripted load run (simulator + `reports/` output): ramp to 1,000+ concurrent agent connections, sustained telemetry ingest, a policy push to the full fleet (measure propagation time), pprof CPU/heap profiles captured under load, and a tuning summary. All numbers reported as measured; targets below are goals, not claims.

## Build order

1. Repo scaffold: Go module layout, compose wiring against shared-services, CI (build, vet, test, bench smoke).
2. Core service: tenant/agent/policy schema + migrations, enrollment and inventory APIs, RBAC + tenant isolation tests.
3. Agent gateway + simulator: connections, heartbeats, reconnect/backoff, draining; first load run at modest scale (100 connections) to shake out the design.
4. Telemetry ingest + partitioning + PgBouncer; PostgreSQL tuning pass with before/after `EXPLAIN ANALYZE` reports.
5. Redis caching layer with invalidation on policy push; hit-rate instrumentation.
6. Governance layer: tool-call ingest, inventory, redaction, allowlists, policy test suite, risk register.
7. Compliance artifacts: audit log export, retention purge + tenant erasure with evidence records, controls-mapping document.
8. Full load test (1,000+ connections) + pprof under load + final reports committed.
9. GitOps path: GitHub Actions build → GHCR → Argo CD app for the k3s target, same pattern as the other platforms.
10. Replication setup + lag measurement + failover runbook (can land any time after step 4; do not block 5–9 on it).

## Acceptance criteria (all must be evidenced, numbers reported)

- Load report shows 1,000+ concurrent agent connections sustained, with heartbeat health, reconnect behavior after a gateway restart (draining, not drops), and policy-push propagation time to the full fleet.
- Telemetry ingest throughput (events/sec sustained) reported from the same run.
- PostgreSQL tuning report: for each hot query, before/after `EXPLAIN ANALYZE` output and the index/schema change that produced the improvement.
- Tenant isolation test suite green, including an explicit cross-tenant access denial test; RBAC policy tests green.
- Governance: a simulated agent using a non-allowlisted tool produces a shadow-AI finding; a tool call containing a seeded secret is stored redacted, with the redaction event logged; policy test suite green.
- Retention purge and tenant erasure runs each produce an evidence record (what was removed, when, under which rule).
- `docs/controls-mapping.md` and `docs/governance-risk-register.md` present, each control/risk tied to implementing code and an evidencing test or report.
- Replication lag measured under load and recorded; failover runbook present.
- Benchmark results (`go test -bench`) and at least one pprof profile captured under load committed under `reports/`.

## CV framing (draft, finalize only from measured results)

"Agent Control Plane (side project) — Go control plane for fleets of endpoint agents: 1,000+ concurrent persistent agent connections with heartbeat, draining, and policy push; PostgreSQL telemetry partitioning with a documented query-tuning pass (before/after execution plans) behind PgBouncer pooling and Redis caching; multi-tenant isolation with RBAC and audit logging mapped to SOC 2-style controls; and an MCP tool-call governance layer with tool inventory (shadow-AI detection), sensitive-data redaction, and allowlist policies."

Rules: no "POC" wording in any user-visible name or doc title inside the project; side-project labeling stays honest; the builder reports final results only, with the evidence above. Numbers in the CV line get replaced by the measured ones from the load report, never the targets.
