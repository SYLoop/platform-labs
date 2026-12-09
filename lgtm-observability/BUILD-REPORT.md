# Build report — LGTM+ observability add-on

Design: `docs/design-lgtm-observability-addon.md` (branch `docs/gap-addons-2026-12-07`).
Verified 2026-12-09 on the **local k3s-in-docker target** (`infra/local/cluster.sh`: k3s v1.37.2,
Argo CD v3.6.3, shared services from `shared-services/`), every component deployed by Argo CD
from this branch. Chart versions: loki 21.6.6 (Loki 3.7.11), tempo 3.2.1 (Tempo 3.1.1), pyroscope
2.5.1, alloy 1.16.0 (Alloy 1.22.0); Mimir 3.2.7 (in-repo manifests).

## Acceptance criteria

| # | Criterion | Status | Evidence |
|---|---|---|---|
| 1 | A real service's logs queryable in Grafana by app label, with Kubernetes metadata, ≥7 days retention | **MET** (retention: configured, not yet aged) | `app` label values include `control-plane`, `device-registry`, `pgbouncer`… (Loki `/label/app/values`); stream labels `namespace, app, container, pod, node` (`evidence/loki-logs-for-trace.json`); live Loki config `retention_period: 1w`, `retention_enabled: true` (`evidence/loki-retention-config.txt`). Seven days of data cannot exist yet on a cluster that is hours old. |
| 2 | A real trace opens in Tempo, and a span leads to its logs in Loki by trace id (screenshot/export) | **MET** | trace `dc43a865…` (3 spans) `evidence/tempo-trace.json`, `2-tempo-trace.png`; its log line by `trace_id` `evidence/loki-logs-for-trace.json`, `3-loki-logs-by-trace.png` |
| 3 | One Grafana dashboard and one burn-rate alert query run against Mimir (not Prometheus), query + result captured | **MET** | dashboard `LGTM correlation — Agent Control Plane` (datasource `mimir`) `evidence/1-dashboard.png`; Mimir ruler alert `ACPApiErrorBudgetFastBurn` fired 02:11:18Z, value 0.0816 `evidence/mimir-alerts-range.json`, `mimir-burn-rate-condition.json`, `mimir-ruler-rules.json` |
| 4 | Pyroscope flamegraph of a real Go service with a named finding | **MET** | `evidence/pyroscope-cpu-flamegraph.json`, `4-pyroscope-flamegraph.png`; finding: unpaginated `GET /v1/platform/tenants` is 21.9 % of process CPU and grows with tenant count (`CORRELATION.md` §4). `device-registry` (Wire service) is also profiled by the same Alloy scrape. |
| 5 | Correlation flow executed once against a real or induced incident, documented in `CORRELATION.md` | **MET** | `CORRELATION.md`: PgBouncer outage → fast-burn alert → 113 error exemplars → trace → log line → flamegraph |
| 6 | All components deploy through Argo CD (no manual `kubectl apply` as deployment method) | **MET** | `evidence/argocd-apps.txt`: `loki tempo pyroscope alloy lgtm-core grafana prometheus` Synced/Healthy; the only manual objects are the bootstrap Secret `monitoring/lgtm-s3` and the root Application (same pattern as every other root) |

Deliverables: `lgtm-observability/` (values per component, Alloy config, dashboard as code,
Mimir ruler rules, retention config), `RUNBOOK.md`, `CORRELATION.md`, EKS values
(`values/eks-drill/`, `deploy/targets/eks-drill/` — prepared, **not applied**; WP1b cluster does not exist).

## Not done / limits (honest)

- **Live k3s VPS not deployed.** This session cannot reach the server. After merge, running the
  Ansible bootstrap with `LGTM_S3_SECRETS_ENV_FILE` set applies the Secret and the root
  (`platform_gitops_roots`). Until then the Grafana datasources and the Prometheus `remote_write`
  added to the shared observability root point at services that do not exist on that cluster:
  datasources error when used, Prometheus logs remote-write retries (scraping and its own rules
  are unaffected).
- **7-day retention** is configured and visible in the running config, not observed over 7 days.
- **EKS drill**: values prepared and rendered in CI; never applied (no cluster, no AWS access by design).
- Probe requests (`/healthz`, `/readyz`) are traced too and count in Tempo span metrics; they are
  not in `acp_http_request_seconds` (the alert's source).

## Changes outside `lgtm-observability/`

- `agent-control-plane`: OTLP tracing when `OTEL_EXPORTER_OTLP_ENDPOINT` is set (`cmd/control-plane/tracing.go`, unit test `tracing_test.go`), route-named server spans, pgx spans via `otelpgx`, `trace_id`/`span_id` on error logs, Pyroscope annotations + OTEL env in `deploy/k8s/control-plane.yaml`.
- **Bug fix found while deploying:** the generated `pgbouncer` ConfigMap had no sync wave (0) while its Deployment is wave −1, so on a fresh cluster Argo CD waited forever for the Deployment (`MountVolume.SetUp failed … configmap "pgbouncer-…" not found`, then progress deadline). ConfigMap now wave −2.
- `infra/argocd/observability/`: Loki/Tempo/Mimir/Pyroscope datasources with correlation links; Prometheus `remote_write` to Mimir, one tenant per platform.
- Bootstrap: `infra/local/cluster.sh apply lgtm-observability` creates `monitoring/lgtm-s3`; Ansible task + `lgtm-observability` in `platform_gitops_roots`.

## Commands (reproduce)

```sh
infra/local/shared-services.sh up
infra/local/cluster.sh up observability agent-control-plane lgtm-observability
# drill + evidence: see CORRELATION.md
```

Sandbox notes (this verification only, not in the repo): the host is cgroup v1 and forbids negative
`oom_score_adj`, so k3s ran with `--kubelet-arg=fail-cgroupv1=false` and containerd
`restrict_oom_score_adj = true`; egress went through the session proxy relay. None of this is
needed on a normal Docker host.

## CI

`.github/workflows/lgtm-observability.yml`: renders the four charts at the pinned versions with
the k3s and eks-drill values, builds every kustomize target, kubeconform (strict), `alloy fmt`,
`promtool check rules`, dashboard JSON. `agent-control-plane.yml` covers the Go changes
(vet, unit, integration). Results: see the PR checks.
