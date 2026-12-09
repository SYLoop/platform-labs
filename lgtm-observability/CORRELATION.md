# Correlation drill — 2026-12-09, induced incident

One run of the flow in `RUNBOOK.md#correlation-flow` (alert → trace → logs → flamegraph) against
an induced incident on the **local k3s-in-docker target** (`infra/local/cluster.sh`, k3s v1.37.2,
Argo CD v3.6.3, everything deployed by Argo CD from branch `claude/lgtm-observability-addon`).
Raw exports are in [`evidence/`](evidence/); every number below is copied from them.

## Incident

Driver: a loop of `GET /v1/platform/tenants` plus every tenth request a `POST` (platform API,
real control plane `control-plane` ×2 pods behind PgBouncer and the shared PostgreSQL).

| Phase (UTC) | What | Requests 2xx / non-2xx |
|---|---|---|
| 02:00:53–02:05:53 | healthy | 2326 / 0 |
| 02:05:53–02:12:53 | **PgBouncer scaled to 0** (database unreachable) | 244 / 377 |
| 02:12:53–02:15:58 | PgBouncer back | 1412 / 3 |

## 1. Alert (Mimir)

The Mimir ruler (tenant `agent-control-plane`, rules `deploy/base/rules/agent-control-plane/slo.yaml`,
data from Prometheus `remote_write`, not Prometheus itself) fired both burn-rate alerts:

| Alert | Fired (activeAt) | Value at firing |
|---|---|---|
| `ACPApiErrorBudgetSlowBurn` (6×, 6h/30m) | 02:08:48Z | 1h…30m ratio 0.0313 |
| `ACPApiErrorBudgetFastBurn` (14.4×, 1h/5m, `severity=page`) | 02:11:18Z | 1h ratio 0.0816 (threshold 0.072) |

- `acp:api_error_ratio:rate5m` peaked at **1.0** (`evidence/mimir-error-ratio-range.json`).
- The fast-burn condition was true at 12 of the 30 s steps of the window (`evidence/mimir-burn-rate-condition.json`).
- `ALERTS{alertname="ACPApiErrorBudgetFastBurn"}` reached `alertstate="firing"` (`evidence/mimir-alerts-range.json`).
- Dashboard: `evidence/1-dashboard.png` (error ratio, span-metrics error ratio, firing alerts, p95 with exemplars, logs). Explore: `evidence/5-mimir-burn-rate.png`.

## 2. Exemplar → trace (Tempo)

Tempo's metrics-generator writes span metrics with exemplars into Mimir tenant `tempo`.
`query_exemplars` for `traces_spanmetrics_latency_bucket{service="control-plane",status_code="STATUS_CODE_ERROR"}`
over the window returned **113 error exemplars** (`evidence/mimir-exemplars-error-spans.json`).
The last one, trace **`dc43a8655eb5a35f29926416da9fb1c8`**, opened in Tempo
(`evidence/tempo-trace.json`, `evidence/2-tempo-trace.png`):

```
control-plane  GET /v1/platform/tenants  500   2.05 s  STATUS_CODE_ERROR  (server span, otelhttp)
└─ pool.acquire                                2.05 s  STATUS_CODE_ERROR  (otelpgx)
   └─ connect                                  2.05 s  STATUS_CODE_ERROR  (otelpgx)
```

## 3. Span → logs (Loki)

`{namespace="agent-control-plane", app="control-plane"} | trace_id="dc43a8655eb5a35f29926416da9fb1c8"`
returns exactly one line — the error log of that request (`evidence/loki-logs-for-trace.json`,
`evidence/3-loki-logs-by-trace.png`):

```json
{"time":"2026-12-09T02:11:33.073746515Z","level":"ERROR","msg":"request failed","path":"/v1/platform/tenants",
 "request_id":"d9d8c77b-4877-4980-aa5a-956800d9b371",
 "err":"failed to connect to `user=acp_platform database=agent_control_plane`: 10.43.159.65:6432 (pgbouncer): dial error: dial tcp 10.43.159.65:6432: connect: connection refused",
 "trace_id":"dc43a8655eb5a35f29926416da9fb1c8","span_id":"2a868d7db7d2aaf1"}
```

Stream labels: `namespace, app, container, pod, node` (+ Loki's `service_name`); `trace_id` is
structured metadata, not a label. The trace view's *Logs for this trace* button issues the same
query (Tempo datasource `tracesToLogsV2`).

Root cause, read off the logs: the database pooler is unreachable — which is the induced fault.

## 4. Flamegraph (Pyroscope)

`process_cpu{service_name="control-plane"}` over the drill window, scraped from the pods' pprof
endpoints by Alloy (`evidence/pyroscope-cpu-flamegraph.json`, `evidence/4-pyroscope-flamegraph.png`):
6.71 s CPU total across both pods over 15 min.

Cumulative share of process CPU, application frames:

| Function | Cumulative |
|---|---|
| `otelhttp` middleware (incl. the handler below it) | 32.2 % |
| `api.(*API).wrap` | 28.0 % |
| `api.(*API).listTenants` | **21.9 %** |
| `store.(*Store).ListTenants` | 14.9 % |
| `pgx.CollectRows` / `AppendRows` | 8.0 % |
| `api.writeJSON` | 6.7 % |

**Finding (a real hot path):** `GET /v1/platform/tenants` is the dominant application cost, and it
grows with the tenant count: the endpoint is unpaginated and returns every tenant, so each call
scans, decodes and encodes the whole table (the drill itself created 256 tenants, so per-call cost
rose during the run). Self time is otherwise syscalls/futex (network I/O, 15.8 % + 10.1 %) and GC.
Tracing overhead is visible but small: otelhttp minus the wrapped handler ≈ 4 %. Not fixed here
(control-plane API change, out of this add-on's scope); the fix is pagination with a cursor.

## Notes

- Target is the local k3s-in-docker deploy target, not the k3s VPS: this session has no access to
  the server. The same root applies there through Ansible (`platform_gitops_roots`).
- The incident was induced by hand (`kubectl scale deploy/pgbouncer --replicas=0`) with Argo CD
  self-heal paused on that one Application for the 7 minutes, then restored.
