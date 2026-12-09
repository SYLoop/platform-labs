# Build report: Fleet Device Registry API (Wire DI)

Branch `claude/device-registry-wire`, PR #6. Every result below is real command
output from this sandbox, the local k3s cluster (`device-registry` namespace,
deployed by Argo CD from the branch), or GitHub Actions. Nothing is estimated.

## Acceptance criteria

| # | Criterion | Status | Evidence |
|---|---|---|---|
| 1 | `wire` generates `wire_gen.go` cleanly; CI fails on drift | MET | `wire gen ./cmd/device-registry` rewrote the file with no diff (`git status` clean after regeneration). CI step "Wire drift check" runs `wire gen`, then `git diff --exit-code` and `git status --porcelain`. CI result: see the check table below. |
| 2 | `go test ./...` green; unit tests on fakes only; integration against real Postgres/Redis/NATS | MET | Unit: `go test -race -count=1 ./...` → `ok internal/httpapi`, `ok internal/registry` (fakes in `service_test.go`, `handler_test.go`). Integration: `go test -tags integration -race -count=1 -v ./internal/itest/` → `--- PASS: TestRegisterCachedReadAndEvents (0.04s)`, with real Postgres 16 (shared-services), Redis 7 and NATS 2.10. CI runs the same commands on service containers. |
| 3 | Service runs under Argo CD on k3s; e2e demonstrated against the deployed service | MET | `kubectl -n argocd get application device-registry` → `Synced`, `Healthy`, revision `1471c92` (branch). Pods `device-registry-*` 1/1 ×2. `device-registry/scripts/e2e.sh` against the cluster (run 2): `PASS register e2e-781491 -> 201`, `PASS cached read: second GET served from Redis (cache hits 1 -> 2)`, `PASS state change -> read returns battery 42 (cache invalidated on write)`, `PASS NATS subscriber received registered and state-changed on fleet.v1.sim-fleet.e2e-781491.events`, `E2E OK`. Full output: `/tmp/claude-0/s/392520477904/scratchpad/e2e-run2.txt`. |
| 4 | Cache: read after write returns new state; hit ratio reported from metrics | MET | The e2e reads back `battery 42` after the PUT. Hit ratio from the cluster's `/metrics` (the run-2 pods, cumulative over both e2e runs): `cache hits=2 misses=4 hit ratio=0.333`. |
| 5 | NATS subscriber receives registration and state-change events; schema matches the documented contract | MET | e2e subscriber output (`fleet.v1.sim-fleet.<dev>.events`) has `event_type` `registered` and `state-changed`. `schema_version`, `fleet_id`, `device_id`, `ts`, `data`, `traceparent` match `contracts/events/device-event-v1.schema.json`. The integration test asserts `schema_version==1`, `event_type`, `device_id` and the battery in `data`. |
| 6 | `DI-GRAPH.md` names every injected dependency and its lifetime | MET | `device-registry/DI-GRAPH.md`: 11 dependencies, each marked singleton, with cleanup. Per-request state is listed as non-injected. |
| 7 | OTel: spans for store/cache/publish; OTLP exporter only when `OTEL_EXPORTER_OTLP_ENDPOINT` is set | PARTIAL | Spans `store.get/insert/update/list`, `cache.get/set/delete`, `events.publish` are created (`trace_id` appears in logs). `NewTracer` attaches the OTLP batch exporter only when the variable is set. Not verified against a collector: no OTLP receiver is deployed in the cluster or in the sandbox, so the exporter was not exercised. |
| 8 | Prometheus: latency histogram, cache hits/misses, publish failures | MET | `/metrics` on 9090 exposes `device_registry_request_duration_seconds`, `device_registry_cache_hits_total`, `device_registry_cache_misses_total`, `device_registry_publish_failures_total`, `device_registry_cache_invalidation_failures_total` (values in criterion 4). |
| 9 | pprof on the internal admin port | MET | `kubectl port-forward svc/device-registry-admin 19091:9090`, then `/debug/pprof/heap` → 200 (8143 bytes); `go tool pprof -top` read the profile (`runtime.mallocgc` top). `/debug/pprof/goroutine?debug=1` → 200. |
| 10 | slog JSON logs with `trace_id` | MET | Local log line: `{"level":"INFO","msg":"request","method":"POST","route":"/v1/fleets/{fleet}/devices","status":401,"duration_ms":0,"trace_id":"814be6a2b4887262c670e7b2c19dbe26","span_id":"2f2ae2fde6afa2fb"}`. Errors also carry `trace_id` (see criterion 12). |
| 11 | Pod annotations for Alloy/Pyroscope (`profiles.grafana.com/{cpu,memory,goroutine}.scrape` + `port_name: admin`) | PARTIAL | Present on the running pod: `profiles.grafana.com/cpu.port_name: admin`, `cpu.scrape: true`, `goroutine.*`, `memory.*`. Not verified: no Alloy or Pyroscope is deployed in this cluster, so no scrape was observed. |
| 12 | NATS outage behavior chosen, documented and observed | MET | `RUNBOOK.md`: writes succeed, events dropped and counted. Measured with the NATS container stopped: `put-with-nats-down 200`, `device_registry_publish_failures_total 1`, log `event publish failed, write already committed` with `err: nats: not connected` and `trace_id`. |
| 13 | Cache invalidation failure behavior documented and tested | MET | `RUNBOOK.md` (write succeeds, stale reads bounded by `CACHE_TTL`). Unit test `TestInvalidationFailureKeepsWriteAndCountsError` passes. Not run against a real Redis outage: the shared Redis is used by other agents and was not stopped. |
| 14 | Redis outage degrades to store reads | MET (unit) | `TestCacheReadErrorFallsBackToStore` passes. |
| 15 | Argo CD layout mirrors agent-control-plane (root, AppProject, ApplicationSet) | MET | `infra/argocd/device-registry-root.yaml`, `infra/argocd/device-registry/{project,applicationset}.yaml`. Manifests render with `kubectl kustomize` for both targets (`k3s-in-docker`: 11 objects). CI runs kubeconform as well. |
| 16 | Secrets through the cluster.sh/Ansible pattern, never in git | MET (local) / PARTIAL (server) | `cluster.sh apply device-registry` created `device-registry-secrets` (keys `database-url`, `api-keys`); values were not printed. Ansible task added (`infra/ansible/tasks/sideprojects.yml`); not executed on a server. |
| 17 | Workflow: PR runs wire drift, vet, unit, integration; push to main builds GHCR image and bumps tag | MET (PR side, see CI table) / NOT RUN (push side) | `.github/workflows/device-registry.yml` mirrors agent-control-plane. The push-side build and tag bump run only after the merge to main. |
| 18 | Dockerfile builds a working image | MET (local) | `docker build` with the sandbox proxy CA added to a scratch context (the committed Dockerfile has no CA step; CI has direct egress). The image runs `serve`/`migrate` and refuses to start without `DATABASE_URL`. |

## CI (PR #6, head `5e5acc1`)

| Check (PR #6, head `5e5acc1`) | Result |
|---|---|
| `device-registry` / `test` (wire drift, gofmt+vet, unit `-race`, integration `-tags integration`, manifest kubeconform) | success |
| `device-registry` / `build` (GHCR push, tag bump) | skipped on pull_request, by design (runs only on push to main) |
| GitGuardian Security Checks | neutral (completed) |

## Notes and deviations

- **Image tag.** The committed tag is `newTag: local`. CI replaces it with the commit SHA on push to main, after the image is pushed. Until the merge, the cluster runs a locally imported `ghcr.io/syprods/device-registry:local`.
- **Argo CD in-cluster patch (not committed).** To run the unmerged branch, the root Application's `targetRevision` was set to `claude/device-registry-wire`, and the root's `automated` sync was removed so Argo CD would not revert the ApplicationSet. The ApplicationSet template's `targetRevision` was also set to the branch. After merge, re-apply `infra/local/cluster.sh apply device-registry` to restore the main-based root.
- **Migration Job.** The first Sync-hook Job failed on the named distroless user (`runAsNonRoot` could not verify `nonroot`). Fixed with `runAsUser: 65532`. Argo CD's hook finalizer deadlocked the replacement while the hook was stuck, so the finalizer was removed by hand. This is a cluster workaround, not a manifest change.
- **Wire toolchain.** The `wire` CLI must be built with the module's Go toolchain (1.27.3). Built with Go 1.24 it fails on `package requires newer Go version`. CI builds it with `setup-go` at the module's version.
- **Shared database.** A database `device_registry` was created on the shared PostgreSQL. Other agents' databases were not touched.
- **Local e2e.** The e2e script uses port-forwards, so it runs from a workstation with `KUBECONFIG` set and needs no other tools besides `kubectl`, `go`, `curl` and `bc`.
- **Known limits** (`RUNBOOK.md` "Known limits"): the list endpoint is capped at 500 and uncached; events are at-most-once; state updates have no version check; cache refill can race with invalidation (bounded by TTL).
