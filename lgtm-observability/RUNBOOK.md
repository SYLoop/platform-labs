# LGTM+ runbook

Namespace `monitoring`. Grafana is the shared one (`infra/argocd/observability/grafana.yaml`);
admin credentials in Secret `monitoring/grafana-admin`.

```sh
kubectl -n monitoring port-forward svc/grafana 3000:80          # UI
kubectl -n monitoring port-forward svc/mimir 8080:8080          # Mimir API (send X-Scope-OrgID)
kubectl -n monitoring port-forward svc/loki 3100:3100
kubectl -n monitoring port-forward svc/tempo 3200:3200
kubectl -n monitoring port-forward svc/pyroscope 4040:4040
```

## Correlation flow

The investigation path for "an SLO is burning", in Grafana:

1. **Alert (Mimir).** Dashboard *LGTM / LGTM correlation — Agent Control Plane*, or
   Explore → Mimir: `ALERTS{alertstate="firing"}`. `ACPApiErrorBudgetFastBurn`
   (tenant `agent-control-plane`) and `ServiceErrorBudgetFastBurn` (tenant `tempo`,
   from span metrics) are evaluated by the Mimir ruler. Ruler API:
   `curl -H 'X-Scope-OrgID: agent-control-plane' localhost:8080/prometheus/api/v1/alerts`.
2. **Exemplar → trace (Tempo).** On the dashboard's p95 latency panel (span metrics, tenant
   `tempo`) the exemplar dots carry `traceID`; clicking one opens the trace in Tempo. API:
   `curl -H 'X-Scope-OrgID: tempo' 'localhost:8080/prometheus/api/v1/query_exemplars?query=traces_spanmetrics_latency_bucket{service="control-plane"}&start=…&end=…'`.
3. **Span → logs (Loki).** In the trace view, *Logs for this span* runs
   `{app="control-plane"} |= "<trace id>"` against Loki (Tempo datasource `tracesToLogsV2`,
   tag `service.name` → label `app`). The control plane writes `trace_id` on every error log
   line; Alloy stores it as structured metadata, and the Loki datasource turns it back into a
   link to the trace (derived field).
4. **Span → flamegraph (Pyroscope).** *Profiles for this span* opens
   `process_cpu{service_name="control-plane"}` over the span's time range
   (`tracesToProfiles`). The dashboard's flamegraph panel shows the same profile.

The executed run with evidence is in `CORRELATION.md`.

## Per-component failure runbooks

**Alloy (DaemonSet) down / not shipping.** Symptoms: no new lines in
`{namespace="…"}`, no new traces, Pyroscope series stop. Check
`kubectl -n monitoring logs ds/alloy -c alloy`, UI at port 12345 (component health:
`loki.write.default`, `otelcol.exporter.otlp.tempo`, `pyroscope.write.default`). Logs are
read from the Kubernetes API (`loki.source.kubernetes`), so a restarted Alloy resumes from
its positions in `/tmp/alloy`; lines written while it was down are read on restart as
long as the container logs still exist on the node. Spans sent while it was down are lost
(the services' batch exporters drop after their retry budget).

**Loki down.** Alloy retries and buffers (`loki.write` WAL-less: in-memory, bounded),
so a long outage loses logs. Readiness: `curl localhost:3100/ready`. Storage errors in its
log (`failed to get s3 object … 403`) mean the `lgtm-s3` credentials or the MinIO user
policy are wrong: re-run the init hook (`argocd app sync lgtm-core`, or delete the
`lgtm-storage-init` Job and sync).

**Tempo down.** OTLP exports from Alloy fail and are retried then dropped. Traces in
MinIO are unaffected; the WAL (`/var/tempo/wal` on its PVC) is replayed on start.
"Access Key Id … does not exist" at start = the init Job has not created the user yet;
it recovers on the next restart.

**Mimir down.** Prometheus keeps scraping and queues remote-write in its WAL (Prometheus
keeps 6h locally, so an outage shorter than that loses nothing); Tempo's
metrics-generator queues the same way. Burn-rate alerts are not evaluated while Mimir
is down — Prometheus's own rules (Real-Time Decisioning Platform) still are. A pod stuck
in CrashLoopBackOff after a config fix needs `kubectl -n monitoring delete pod mimir-0`
(StatefulSets do not replace a pod that never became ready).

**Pyroscope down.** Alloy's `pyroscope.write` drops profiles; profiling has no backfill.
"invalid S3 bucket lookup type" = config uses Mimir's spelling; Pyroscope wants
`path-style` / `virtual-hosted-style` / `auto`.

**MinIO (shared services) down.** All four backends fail their object-store calls; Loki,
Tempo and Mimir keep accepting writes into their WAL/local blocks until disk or memory
pressure; flush resumes when MinIO is back. Fix MinIO first (`shared-services/`).

**Cardinality blow-up.** Loki: `sum by (app) (rate({namespace=~".+"}[5m]))` and the
`/loki/api/v1/index/volume` endpoint; never add a label for an id. Mimir:
`curl -H 'X-Scope-OrgID: <tenant>' localhost:8080/api/v1/cardinality/label_names`; the
per-tenant series limit is `max_global_series_per_user` in `deploy/base/mimir.config.yaml`.

## Retention

Logs 7 days, traces 7 days, metrics 90 days in Mimir (6h in Prometheus), profiles at
Pyroscope's defaults — see README.md. Retention is enforced by each component's compactor
(Loki `retention_enabled`, Tempo backend scheduler/worker `block_retention`, Mimir
`compactor_blocks_retention_period`); deleting objects in MinIO by hand corrupts indexes.

## EKS drill target

`values/eks-drill/*.yaml` and `deploy/targets/eks-drill/` are prepared for the WP1b drill
cluster (`multi-region-gitops-platform/eks-drill`). They apply automatically when that
cluster is registered in Argo CD with `platform-labs.dev/target: eks-drill`, after
`monitoring/lgtm-s3` is created there with the drill's S3 endpoint and credentials and
the six buckets exist (the init Job is MinIO-specific: on S3 create the buckets in the
drill's OpenTofu instead and delete the hook from that target). Not applied yet.
