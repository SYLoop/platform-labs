# Device Registry runbook

## Deploy

Path: push to `main` (`device-registry/**`) → `.github/workflows/device-registry.yml`
runs the test job, builds `ghcr.io/syprods/device-registry:<sha>`, pushes it,
and commits `newTag: <sha>` to `device-registry/deploy/k8s/kustomization.yaml`
with `[skip ci]` → Argo CD (`infra/argocd/device-registry/`) syncs
`device-registry/deploy/targets/<target>/`.

Sync order: the shared-services bridge (wave -1) → NATS and the migration Sync
hook (wave 0) → the registry Deployment (wave 1). Migrations are idempotent SQL
(`internal/store/postgres/migrations/`), so the hook can run on every sync.

Prerequisites on a new cluster (bootstrap, never in git):

- Database `device_registry` on the shared PostgreSQL. `infra/local/cluster.sh apply device-registry`
  creates it; on a server, create it by hand.
- Secret `device-registry-secrets` in namespace `device-registry`. Keys:
  - `database-url`: `postgres://<user>:<password>@postgres:5432/device_registry?sslmode=disable`
    (`postgres` is the in-namespace bridge Service)
  - `api-keys`: comma-separated `fleet:key` pairs. A key is bound to one fleet.
- Locally, `cluster.sh apply device-registry` generates both (`api-keys` gets
  `sim-fleet:<random>`). On a server, `DRG_SECRETS_ENV_FILE` points at a KEY=value
  file with the same two keys (`infra/ansible`, `device_registry_secrets_file`).

Verify after a deploy:

```bash
kubectl -n device-registry get pods,jobs
kubectl -n device-registry port-forward svc/device-registry 18080:8080 &
curl -s localhost:18080/healthz
```

Rollback: revert the `newTag` commit on `main` (or `argocd app rollback`). The
migrations are not reversed. They are additive, so an older binary can run
against the newer schema.

Rotate an API key: change the value in `device-registry-secrets`, then restart
the Deployment (`kubectl -n device-registry rollout restart deploy/device-registry`).
Clients with the old key get 401 after the rollout.

## Health and signals

| Signal | Where |
|---|---|
| Liveness/readiness | `GET /healthz` on the API port (8080). Does not check the database. |
| Metrics | `GET /metrics` on the admin port (9090), internal only |
| Profiles | `/debug/pprof/*` on 9090. Grafana Alloy/Pyroscope scrapes CPU, memory and goroutine profiles from the `admin` port (pod annotations). |
| Logs | JSON on stdout. Each request has `route`, `status`, `duration_ms`, and `trace_id` / `span_id` when traced. |

Metrics:

- `device_registry_request_duration_seconds{method,route,status}`: latency. `route` is the pattern, not the path.
- `device_registry_cache_hits_total`, `device_registry_cache_misses_total`: hit ratio = hits / (hits + misses). A Redis error counts as a miss.
- `device_registry_publish_failures_total`: events NATS did not acknowledge.
- `device_registry_cache_invalidation_failures_total`: Redis deletes that failed after a committed write.

Useful queries: `sum(rate(device_registry_publish_failures_total[5m])) > 0` and
`sum(rate(device_registry_cache_invalidation_failures_total[5m])) > 0`. Page on
either. These are signals to investigate, not user-facing outages.

## Cache invalidation failure

Symptom: `device_registry_cache_invalidation_failures_total` rises, and the logs contain
`cache invalidation failed, reads may be stale until cache TTL`.

Behavior (chosen): the write has already committed, so the API still returns
200/201. A read of that device can return the previous state until its cache
key expires. The window is bounded by `CACHE_TTL` (30s in the cluster). The
next write to the device invalidates the key again.

Response:

1. Check Redis: `redis-cli -u "$REDIS_URL" ping`. Check the bridge and the
   `REDIS_URL` in the Deployment (`redis://redis:6379/5`).
2. If Redis is down, reads already bypass the cache. The
   `cache read failed, reading store` warnings show it. Nothing needs to be
   done to the registry beyond restoring Redis.
3. If Redis is up but deletes fail (timeouts), check Redis latency. Deletes use
   a 500 ms timeout.
4. To clear stale entries immediately: `redis-cli -u "$REDIS_URL" --scan --pattern 'device:*' | xargs -r redis-cli -u "$REDIS_URL" del`.
   The next reads refill from PostgreSQL.

A known race remains even without failures: a read that started before a write
can refill the cache with the old row after the write's invalidation. The TTL
bounds it. Closing it fully needs versioned cache entries, which this service
does not do.

## NATS outage

Behavior (chosen): best effort. Writes succeed. Events that cannot be published
are dropped and counted, not queued.

- The service starts and serves writes while NATS is down. The client retries
  in the background (unlimited reconnects).
- A publish made while disconnected returns immediately with `nats: not connected`.
  The write is still returned to the client. The error is logged with `trace_id`,
  and `device_registry_publish_failures_total` increments.
- A publish that is sent but not acknowledged within 2 seconds is also a failure.

Evidence (local run, NATS container stopped, then one state update):

```
put-with-nats-down 200
device_registry_publish_failures_total 1
{"level":"ERROR","msg":"event publish failed, write already committed","err":"nats: not connected","event":"state-changed","device_id":"amr-001","trace_id":"74e3a3078263779758e6600255103cd6",...}
```

Consequence for consumers: an event can be missing, and no replay happens when
NATS returns. Subscribers must not treat events as a complete log. To resync a
consumer, list the fleet (`GET /v1/fleets/{fleet}/devices`) or get each device.

Why not a transactional outbox: it needs a table, a relay and its own failure
modes. The Fleet Lab's use is to react to state, and the registry is still
readable, so best-effort delivery with explicit resync is the smallest correct
option for now.

## Redis or PostgreSQL outage

- Redis down: reads go to PostgreSQL (WARN logs, misses counted). Writes still
  work. Invalidation failures are counted.
- PostgreSQL down: reads and writes return 500 (`internal error`, logged with
  the error). Readiness does not check the database, so pods stay Ready and
  clients see 500s. Fix PostgreSQL first (`shared-services`).

## Known limits (shortcuts)

- `GET /v1/fleets/{fleet}/devices` returns at most 500 devices. It has no
  cursor and no cache.
- Migrations are idempotent SQL files applied in name order, with no version table.
- Decommissioning and state updates read, modify and write the row without a
  version check. Last writer wins for concurrent updates to one device.
- Event delivery is at most once (see NATS outage above).
