# LGTM+ observability add-on

Grafana Loki (logs), Tempo (traces), Mimir (long-term metrics), Pyroscope
(continuous profiling) and Alloy (per-node collection), layered on the shared
observability root (one Prometheus, one Grafana per cluster) and correlated in
Grafana: burn-rate alert (Mimir) → exemplar trace (Tempo) → the span's logs
(Loki, by trace id) → the service's flamegraph (Pyroscope).

Design: `docs/design-lgtm-observability-addon.md` (branch `docs/gap-addons-2026-12-07`).
Evidence: [`BUILD-REPORT.md`](BUILD-REPORT.md), [`CORRELATION.md`](CORRELATION.md).
Operations: [`RUNBOOK.md`](RUNBOOK.md).

## Layout

| Path | What |
|---|---|
| `infra/argocd/lgtm-observability-root.yaml` | App-of-apps, applied once per cluster by the bootstrap |
| `infra/argocd/lgtm-observability/charts.yaml` | ApplicationSet: registered clusters × {loki, tempo, pyroscope, alloy} Helm charts |
| `infra/argocd/lgtm-observability/core.yaml` | ApplicationSet: `deploy/targets/<target>` (Mimir, bucket init, ruler rules, dashboard) |
| `values/<component>.yaml` | Helm values shared by every target |
| `values/<target>/<component>.yaml` | Optional per-target override (`eks-drill/` prepared for the EKS drill cluster) |
| `deploy/base/` | Mimir monolithic StatefulSet + config, `lgtm-storage-init` PreSync Job, Mimir ruler rules per tenant, Grafana dashboard |
| `infra/argocd/observability/{grafana,prometheus}.yaml` | Datasources + correlation links; Prometheus `remote_write` to Mimir (one tenant per platform) |

All five components run monolithic (single binary, one replica) — the honest
scale for this estate; HA mode is out of scope.

Why one Argo CD Application per component (not one Application with five
charts): each component syncs, fails and rolls back on its own, and the Argo CD
UI shows which one is broken. The ApplicationSet keeps that from costing five
hand-written files per target.

## Storage

Everything is stored in the shared-services MinIO (`shared-services/`), buckets
`loki-chunks loki-ruler loki-admin tempo mimir-blocks pyroscope`, created by
the `lgtm-storage-init` PreSync Job together with a MinIO user restricted to
those buckets. Credentials come from Secret `monitoring/lgtm-s3` (never in git):

| Key | Value |
|---|---|
| `S3_ENDPOINT` | shared MinIO as seen from pods: `172.17.0.1:9000` (k3s-in-docker), `10.42.0.1:9000` (k3s-host) |
| `S3_ACCESS_KEY` / `S3_SECRET_KEY` | the LGTM MinIO user (created by the init Job) |
| `MINIO_ROOT_USER` / `MINIO_ROOT_PASSWORD` | MinIO root, used only by the init Job |

`infra/local/cluster.sh apply lgtm-observability` generates it locally; on the
server Ansible applies it from the file in `LGTM_S3_SECRETS_ENV_FILE`
(`infra/ansible/tasks/sideprojects.yml`) and then applies the root
(`platform_gitops_roots`).

## Retention and cardinality

| Signal | Retention | Where |
|---|---|---|
| Logs | 7 days (`limits_config.retention_period: 168h`, compactor deletes) | `values/loki.yaml` |
| Traces | 7 days (`tempo.retention`) | `values/tempo.yaml` |
| Metrics | 90 days in Mimir (`compactor_blocks_retention_period`); Prometheus keeps 6h | `deploy/base/mimir.config.yaml` |
| Profiles | Pyroscope defaults (no explicit retention) | `values/pyroscope.yaml` |

Loki labels are deliberately limited to `namespace, app, container, pod, node`
(plus Loki's `service_name`/`stream`). **Not labels, on purpose:** `trace_id`
(structured metadata instead), request ids, tenant/agent/user ids, log level,
URL paths — all unbounded or high-cardinality; query them with LogQL filters
(`| json | level="ERROR"`, `| trace_id="…"`).

## Tenants (Mimir)

| Tenant | Writer |
|---|---|
| `agent-control-plane` | Prometheus `remote_write`, series with `namespace="agent-control-plane"` |
| `real-time-decisioning-platform` | Prometheus `remote_write`, that namespace |
| `platform-labs` | Prometheus `remote_write`, everything else |
| `tempo` | Tempo metrics-generator (span metrics + service graph, with exemplars) |

Grafana's Mimir datasource reads all four with tenant federation
(`X-Scope-OrgID: a|b|c|d`). Ruler rules live per tenant in
`deploy/base/rules/<tenant>/`.

## Instrumented services

- **Agent Control Plane** (`agent-control-plane/`): OTLP traces when
  `OTEL_EXPORTER_OTLP_ENDPOINT` is set (the manifest points it at
  `alloy.monitoring:4318`), server span per API route, pgx query spans,
  `trace_id` on error logs, pprof scraped by Alloy
  (`profiles.grafana.com/cpu.scrape` annotations).
- New Go services opt in the same way: the three OTEL env vars and the two
  `profiles.grafana.com/*` pod annotations.
