# Design — LGTM+ Observability Add-on (Loki, Tempo, Mimir, Pyroscope, Alloy)

Status: DRAFT, 2026-12-07. Add-on to the existing observability in WP3 (OpenTelemetry) and the Real-Time Data Platform / agent-governance deployments. Build after WP3's OTel Collector deployment exists, so this extends a working pipeline instead of replacing it.

Repo home: platform-labs, `lgtm-observability/` for the shared Helm values, dashboards, and runbooks; deployed into the same k3s target the other platforms use. The EKS drill is a second deployment target (same charts, different values file), not the first.

## Goal

Give the side-project estate the full Grafana LGTM+ observability stack — logs (Loki), traces (Tempo), metrics (Mimir), profiles (Pyroscope) — collected by Alloy, correlated in Grafana, so that a request can be followed from a trace to its logs to its metrics to a flamegraph in one UI. One add-on, one correlation story, no second observability silo.

## Gap coverage

| Theme | Job | Gap (JD wording, condensed) | Component that covers it |
|---|---|---|---|
| LGTM+ observability stack (Loki, Mimir, Tempo, Pyroscope, Alloy) (partial) | Grafana Labs 369639 | Hands-on LGTM+ stack experience; observability tooling, OpenTelemetry, structured logging, distributed tracing | All five components below (§1–§5) |
| OpenTelemetry (partial, supporting) | Serve 360194, Hatch 360197, Grafana 369639 | OTel traces/metrics/logs end to end | Alloy as the OTel-native collector; Tempo as the OTel trace backend |
| Distributed systems fundamentals (partial, supporting) | Grafana 369639 | Observability of a distributed system as evidence of operating one | The correlation story (§6) across the real multi-service estate |

## Architecture

Home decision: the first deployment target is the existing k3s cluster where the Real-Time Data Platform and the agent-governance product already run under Argo CD — that deployment is ungated and already has WP3's OTel Collector, Prometheus, and Grafana. The EKS drill cluster (WP1b) is the second target, using the same Helm charts with an EKS values file, once its live apply lands. Building on k3s first means this add-on is not blocked by the user's AWS session.

1. **Alloy — collection (replaces nothing, adds the log path).** WP3's OTel Collector stays as the trace/metric pipeline. Alloy is added as the log collector and the OTel-compatible agent on each node: it tails container logs from the k3s nodes, enriches them with Kubernetes metadata (namespace, pod, container, app labels), and ships them to Loki. Alloy is chosen over Promtail because it speaks OTel natively, so the log pipeline and the WP3 trace pipeline share one protocol and one configuration language; Promtail would be a second, legacy path. Alloy also forwards OTel traces to Tempo, so traces and logs flow through one agent per node. Deployment: Alloy as a DaemonSet via the official Helm chart, config in-repo.
2. **Loki — logs.** Single-binary (monolithic) Loki first, backed by MinIO (S3-compatible) for chunk storage — the shared-services MinIO is already there, so no new storage system. Retention and compaction configured in-repo; log labels kept minimal (namespace, app, container) to control cardinality, with a written note on what was deliberately not labeled. Loki is the query backend for Grafana Explore log queries and for log-based alerting rules.
3. **Tempo — traces.** Tempo (monolithic) receiving OTLP traces from Alloy and from WP3's OTel Collector, backed by MinIO for trace storage. Trace-to-log correlation is the load-bearing feature: Tempo returns the trace ID, and Grafana links each span to the Loki logs carrying that trace ID. No separate Jaeger is kept — Tempo replaces it as the trace backend, and WP3's "Tempo or Jaeger" choice is settled here as Tempo, with the reason recorded (Tempo is the LGTM-native backend and the JD names the LGTM stack).
4. **Mimir — metrics, long-term.** Prometheus stays as the scrape engine (WP3 already runs it). Mimir is added behind it as the long-term metrics store: Prometheus remote-writes to Mimir (monolithic mode), Mimir stores in MinIO, Grafana queries Mimir for dashboards and for the multi-window burn-rate alerts the Fleet Lab's error budgets need. Mimir is chosen over plain Prometheus retention because the Grafana JD's multi-tenant theme is served by Mimir's tenant model (one tenant per platform in the estate), and because long retention is what makes SLO burn-downs over weeks actually queryable. HA/distributed Mimir is explicitly out of scope (see below); monolithic mode is the honest scale.
5. **Pyroscope — continuous profiling.** Pyroscope (single binary) collecting profiles from the Go services in the estate — the Agent Control Plane and the Wire DI service first, since Go's `pprof` endpoints make them the cheapest profiling targets. Profiles are linked from Grafana to the services' traces and metrics, so a slow trace can be followed to a flamegraph. One profiling story is documented end to end (a real hot path found and fixed, or an honest "no hot path found" note with the profile evidence).
6. **Correlation in Grafana (the deliverable that matters).** Dashboards and Explore links wired so one investigation flows: a burn-rate alert (Mimir) → the exemplar trace (Tempo) → the span's logs (Loki, filtered by trace ID) → the service's flamegraph (Pyroscope). The runbook documents this flow against a real incident or game-day, with screenshots/exports. If the correlation is not wired, the stack is five installed tools, not an observability story — the acceptance criteria below test the wiring, not the installation.

## Build order

1. Alloy DaemonSet shipping node/pod logs to Loki; verify in Grafana Explore that a real service's logs are queryable by app label.
2. Tempo receiving traces from the OTel pipeline; verify trace-to-log linking on one real trace.
3. Prometheus remote-write to Mimir; Grafana dashboards re-pointed to Mimir as the metrics source; verify a dashboard and one burn-rate alert query against Mimir.
4. Pyroscope profiling the Go control plane; one documented profiling story.
5. Correlation runbook: run the alert → trace → logs → flamegraph flow against a real or induced incident and capture the evidence.
6. GitOps: all five components as Argo CD applications (or one application with five charts — pick one and document why); EKS values file prepared for the drill cluster, applied only when WP1b lands.

## Deliverables

- `lgtm-observability/` — Helm values per component, Alloy config, Grafana dashboards (as code), alerting rules, retention/compaction config.
- `lgtm-observability/RUNBOOK.md` — the correlation flow, retention and cardinality policy, and the per-component failure runbooks.
- `lgtm-observability/CORRELATION.md` — the evidence capture for the acceptance flow (alert → trace → logs → flamegraph).
- EKS values file for the drill cluster (prepared, not applied until WP1b).

## Acceptance criteria (all must be evidenced)

- A real service's logs are queryable in Grafana by app label, with Kubernetes metadata attached, for at least 7 days of retention.
- One real trace opens from Grafana to its spans in Tempo and from a span to its logs in Loki by trace ID (screenshot/export of the linked view).
- One Grafana dashboard and one burn-rate alert query run against Mimir (not direct Prometheus), with the query and its result captured.
- One Pyroscope flamegraph of a real Go service exists, and the profiling story names a real finding (a hot path, or an explicit "no hot path found" with the profile attached).
- The correlation flow (alert → trace → logs → flamegraph) is executed once against a real or induced incident and documented with evidence in `CORRELATION.md`.
- All components deploy through Argo CD (no manual `kubectl apply` left as the deployment method).

## CV framing (draft, finalize only from measured results)

"LGTM+ observability (side project) — Grafana Loki, Tempo, Mimir, and Pyroscope deployed on Kubernetes with Alloy collection, correlated in Grafana so an alert traces to its logs and flamegraph; long-term metrics retention and multi-tenant metrics storage."

Rules: no "POC" wording in any user-visible name or doc title inside the project; side-project labeling stays honest; the builder reports final results only, with the evidence above.

## What this deliberately does NOT cover

- Distributed/HA mode for Loki, Tempo, or Mimir — monolithic mode is the honest scale for this estate; HA is a different project.
- Replacing WP3's OTel Collector or Prometheus — Alloy adds the log path, Mimir adds long-term storage; neither replaces a working component.
- Datadog comparison — WP3 owns that note; this add-on does not re-litigate it.
- Loki multi-tenant authentication beyond the basic tenant-per-platform separation; enterprise auth is out of scope.
- Log-based alerting beyond one documented rule; the alerting story stays metric-led.
