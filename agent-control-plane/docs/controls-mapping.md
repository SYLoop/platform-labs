# Controls mapping (SOC 2-style)

Agent Control Plane is a side project. This is **not** an audited SOC 2 report.
It maps the controls the code implements to SOC 2 Trust Services Criteria (TSC)
categories, in the style of an auditor evidence binder. Each row names:

- the code or config that implements the control;
- the test or report that evidences it.

All paths are relative to `agent-control-plane/`. Test evidence is in
`reports/tests/unit.txt` and `reports/tests/integration.txt`. Those files are
the `go test -v` output of `scripts/test-integration.sh` and are rerun in CI by
`.github/workflows/agent-control-plane.yml`.

Criteria are listed only where the mapping is honest. Privacy (P-series) is
out of scope: the project stores no end-user personal data beyond what
redaction removes. Availability (A1) is covered only by the engineering
controls that exist (draining, replication, capacity evidence). There is no
SLA or DR site.

## CC6: Logical and physical access

| ID | Control | Implementation | Evidence |
|---|---|---|---|
| CC6-01 | **Tenant isolation at the repository layer.** Every tenant-data query runs inside `InTenant(tenant)`. That transaction binds `app.tenant_id` with transaction-local `set_config(..., true)`, so the binding cannot leak across PgBouncer transaction-mode connections. | `internal/db/db.go` (`InTenant`, `InTenantPool`), `internal/store/*.go` | `TestCrossTenantAccessDenied_RepositoryLayer`, `TestCrossTenantAccessDenied_HTTP` (integration.txt) |
| CC6-02 | **Row-level security as defence in depth.** RLS is `ENABLE` and `FORCE` on every tenant table, using the policy `tenant_id = acp_current_tenant()`. The app role `acp_app` is `NOBYPASSRLS` and not the owner. | `internal/db/migrations/0002_rls.sql`, `0004_tuning.sql` (rollup table), `internal/db/bootstrap.go` | `TestCrossTenantAccessDenied_RowLevelSecurity` (raw SQL with a wrong or empty tenant returns 0 rows, and a forged insert is rejected), `TestRLSFlagsOnEveryTenantTable` (catalog check) |
| CC6-03 | **Least-privilege database roles.** Four roles: `acp_owner` (DDL), `acp_app` (DML on tenant tables only, no DELETE on audit_log), `acp_platform` (BYPASSRLS, used only for platform jobs such as retention, erasure and partitions), and `acp_replicator` (REPLICATION only). | `internal/db/bootstrap.go`, `0002_rls.sql` grants | `TestRLSFlagsOnEveryTenantTable`, `TestAuditAppendOnlyAndTamperEvident` (acp_app DELETE/UPDATE refused) |
| CC6-04 | **RBAC.** The roles are tenant_admin, operator, viewer and auditor. A permission matrix is checked on every tenant route, and unknown roles are denied. | `internal/auth/rbac.go`, `internal/api/api.go` (`tenant(route, perm, h)`) | `TestRBACMatrix`, `TestUnknownRoleDenied`, `TestSeparationOfDuties` (unit.txt); `TestRBACOverHTTP` (integration.txt) |
| CC6-05 | **Credential handling.** API keys, enrollment tokens and agent tokens are 256-bit random secrets. Only their SHA-256 is stored, and comparison is constant-time. Each token embeds its tenant, so even authentication runs under RLS. Enrollment tokens have a TTL and a max-uses limit. | `internal/auth/auth.go`, `internal/store/store.go` (`AgentAuth`, enrollment) | `TestTokenRoundTrip`, `TestParseRejects`, `TestVerify`, `TestBearer` (unit.txt) |
| CC6-06 | **Platform-operator separation.** Tenant creation, erasure and retention sit behind a separate platform token, on separate routes. A tenant key cannot reach them. | `internal/api/api.go` (`platform(...)`), `cmd/control-plane/main.go` (`ACP_PLATFORM_TOKEN`) | `TestRBACOverHTTP` (tenant key against platform routes returns 401/403) |
| CC6-07 | **Session supersession and erasure revocation.** A second connection from the same agent supersedes the first with code 4003. Erasing a tenant closes all of its live connections with code 4004 (`tenant_erased`, broadcast to every gateway). | `internal/gateway/gateway.go`, `internal/service/service.go` | Code path. The superseded and erased close paths are not asserted by a dedicated test; the drain and half-open close codes are (`TestDrainReconnectsElsewhere`, `TestHalfOpenDetected`). |
| CC6-08 | **Secrets are kept out of the repository.** Runtime secrets live in `~/.config/platform-labs/agent-control-plane.env` (mode 600) locally, and in a Kubernetes Secret created out-of-band in cluster. CI holds no server credentials (GitOps pull model). | `scripts/env.sh`, `deploy/k8s/`, `infra/argocd/agent-control-plane/` | CI workflow has no deploy credentials: `.github/workflows/agent-control-plane.yml` |

## CC7: System operations (monitoring, anomaly detection, incident handling)

| ID | Control | Implementation | Evidence |
|---|---|---|---|
| CC7-01 | **Append-only, tamper-evident audit log.** Every mutating API action and every policy change writes an audit row in the same transaction. Rows are hash-chained per tenant (`sha256(prev_hash ‖ canonical row)`) under a per-tenant advisory lock. Triggers reject UPDATE and DELETE, except tenant erasure by the platform role with `acp.erasure=on`. | `internal/db/migrations/0003_audit.sql`, `internal/store/audit.go`, `internal/compliance/chain.go` | `TestAuditAppendOnlyAndTamperEvident`: UPDATE and DELETE refused; a tampered row is detected as "audit entry N: hash mismatch" |
| CC7-02 | **Per-tenant audit export with verification.** `GET /v1/audit/export` streams NDJSON and verifies the chain, appending a verification trailer. It requires `audit.export` (auditor, tenant_admin). | `internal/api/handlers.go` (`auditExport`), `internal/compliance/chain.go` | `TestAuditAppendOnlyAndTamperEvident`, `TestRBACOverHTTP` |
| CC7-03 | **Governance findings as security events.** Five finding kinds are recorded with severity and are queryable per tenant: shadow AI, allowlist violation, sensitive data, injection in tool results, and tool definition changed. | `internal/governance/policy.go`, `internal/store/telemetry.go` (`InsertToolCalls`) | `TestGovernanceEndToEnd` (integration.txt), `TestEvaluateVerdicts` (unit.txt), load report `governance_findings_by_kind` |
| CC7-04 | **Operational monitoring.** Prometheus metrics cover connections, connects and disconnects by reason, ingest queue depth and errors, cache hit/miss, DB latency by operation, and policy propagation. pprof runs on a separate admin listener that is not exposed through the ingress. | `internal/metrics/metrics.go`, `cmd/control-plane/main.go` (admin listener) | `reports/load/README.md`, `reports/load/cpu-under-load.pb.gz` |
| CC7-05 | **Liveness and half-open detection.** A connection with no frames for 3× the heartbeat interval is closed with code 4001 and the agent is marked offline. | `internal/gateway/gateway.go` | `TestHalfOpenDetected`; load report "Half-open detection" |
| CC7-06 | **Failover procedure.** A documented promote procedure exists for the streaming replica. | `docs/runbook-failover.md`, `scripts/replica.sh`, `deploy/replica/` | runbook; `reports/replication/` |

## CC8: Change management

| ID | Control | Implementation | Evidence |
|---|---|---|---|
| CC8-01 | **Versioned, audited policy changes.** Policies are immutable versions. A push (or an allowlist change) creates a new version and writes an audit row. Agents acknowledge the applied version, which gives per-version rollout status. | `internal/store/policy.go`, `internal/service/service.go` (`PushPolicy`), `GET /v1/policies/rollout` | `TestPolicyPushAndCacheCoherence` (acks persisted, cache not stale); load report "Fleet-wide policy push" |
| CC8-02 | **Schema changes are versioned migrations.** Migrations are applied once under an advisory lock and recorded in `schema_migrations`. | `internal/db/db.go` (`Migrate`), `internal/db/migrations/` | `reports/tuning/README.md` (0004 applied and measured), integration suite bootstrap |
| CC8-03 | **CI gate before deploy.** vet, unit, integration (real Postgres and Redis) and a benchmark smoke must pass before the image is built and pushed. Argo CD pulls the tag bumped in git. | `.github/workflows/agent-control-plane.yml`, `deploy/k8s/kustomization.yaml`, `infra/argocd/agent-control-plane/` | GitHub Actions run IDs (README) |
| CC8-04 | **Zero-drop deploys.** On SIGTERM the gateway drains: readiness goes to 503, each agent receives a drain frame with a jittered `reconnect_after_ms`, and the rest are force-closed only after `ACP_DRAIN_TIMEOUT`. | `internal/gateway/gateway.go` (`Drain`), `cmd/control-plane/main.go` | `TestDrainReconnectsElsewhere`; load report "Gateway restart" (abnormal disconnects) |

## Confidentiality (C1)

| ID | Control | Implementation | Evidence |
|---|---|---|---|
| C1-01 | **Redaction before storage.** Tool-call arguments and results pass through the detectors before they are persisted: private keys, JWTs, GitHub/AWS/Slack tokens, platform credentials, bearer tokens, `secret=` assignments, emails and user paths. A redaction event (detector, count, field; never the value) is logged per match. | `internal/governance/redact.go`, `internal/store/telemetry.go` | `TestRedactionDetectors`, `TestNoFalsePositivesOnCleanText`, `TestRedactJSONStructured`, `TestStoredPayloadBounded` (unit.txt); `TestGovernanceEndToEnd` (stored args contain `[REDACTED:aws_access_key]`) |
| C1-02 | **Retention.** Each tenant has a retention window (1–365 days). The purge job deletes expired rows per tenant, drops whole partitions older than the longest retention, and writes an evidence record for each. | `internal/store/platform.go` (`PurgeRetention`), `cmd/control-plane retention`, `deploy/k8s/` CronJob | `TestRetentionPurgeEvidence` |
| C1-03 | **Tenant erasure with evidence.** `DELETE /v1/platform/tenants/{id}` removes all of the tenant's rows, including its audit chain, in one transaction. It writes a platform evidence record (row counts per table and the final audit head hash) and broadcasts `tenant_erased`, which closes the tenant's connections and drops its cache. | `internal/store/platform.go` (`EraseTenant`), `internal/service/service.go` | `TestTenantErasureEvidence` (the other tenant is untouched) |

## Processing integrity (PI1)

| ID | Control | Implementation | Evidence |
|---|---|---|---|
| PI1-01 | **Bounded ingest with backpressure and retries.** Bounded queues apply backpressure to the gateway reader rather than dropping. Batches are written in one statement and retried up to 3 times. A failed batch is counted. | `internal/ingest/ingest.go` | `TestBackpressureHonorsContext`, `TestRetriesTransientFailure`, `TestCloseFlushesEverything`; load report `ingest_errors`, and `telemetry_rows_committed` = sent |

## Availability (A1), engineering evidence only

| ID | Control | Implementation | Evidence |
|---|---|---|---|
| A1-01 | **Capacity evidence.** A load test at 1,000+ concurrent agents measures throughput, PgBouncer pool usage and replica lag. | `cmd/acp-loadtest`, `deploy/k8s/pgbouncer/pgbouncer.ini` | `reports/load/README.md` |
| A1-02 | **Streaming replica.** A physical slot keeps WAL for the replica, whose lag is measured under load. | `deploy/replica/`, `scripts/replica.sh` | `reports/load/summary.json` (`replica_replay_lag_*`), `reports/replication/` |
