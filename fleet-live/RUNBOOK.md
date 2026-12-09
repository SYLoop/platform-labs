# fleet-live runbook

Fleet Telemetry Live Dashboard: a Phoenix LiveView page that shows per-device
battery, position and error state for one site, fed by the Fleet Lab NATS
telemetry stream (`fleet.v1.telemetry.<site>.<device>`).

## Components

- `FleetLive.NatsSubscriber` subscribes to `fleet.v1.telemetry.>` with Gnat and
  reconnects every 2 s if the connection drops.
- `FleetLive.Fleet` is one supervised GenServer per site. It holds view state,
  coalesces updates, marks staleness, and publishes snapshots on
  `Phoenix.PubSub` topic `fleet:<site>`. It persists per-device last-known values
  to Postgres (`device_snapshots`) and reloads them on start.
- `FleetLiveWeb.FleetLive` renders at `/`. The stale banner appears when no
  telemetry has arrived for `stream_silent_after_ms` (10 s); device rows then show
  last-known values.

## Configuration

| Variable | Purpose | Default |
| --- | --- | --- |
| `DATABASE_URL` | Ecto URL (prod) | required in prod |
| `SECRET_KEY_BASE` | Phoenix secret | required in prod |
| `PHX_HOST` | public host; WebSocket origin check | `example.com` |
| `PORT` | HTTP port | `4000` |
| `NATS_URL` | `nats://host:port` | `nats://127.0.0.1:4222` |
| `FLEET_SITE` | site whose stream the page shows | `lab` |
| `DB_*` | dev/test Postgres (`DB_USER`, `DB_PASSWORD`, `DB_HOST`, `DB_PORT`) | local |

## Local run

```sh
cd fleet-live
docker run --rm --network host -v "$PWD":/work -w /work hexpm/elixir:1.18.6-erlang-27.3.4.20-debian-bookworm-20261123 \
  sh -c 'mix deps.get && mix assets.vendor && mix ecto.setup && mix phx.server'
```

Point `NATS_URL` at the Fleet Lab NATS (`nats://127.0.0.1:4223` in the lab
compose override). Open `http://localhost:4000/`.

## Tests

```sh
mix format --check-formatted
mix compile --warnings-as-errors --force
mix test
```

Tests need Postgres (`DB_*` variables). CI runs them against a `postgres:16`
service container. `start_nats` is false in test, so the subscriber is not started.

## Container image

```sh
docker build --network host \
  --secret id=proxy_ca,src=/root/.ccr/ca-bundle.crt \
  --build-arg HTTPS_PROXY="$HTTPS_PROXY" \
  -t ghcr.io/syprods/fleet-live:dev fleet-live
```

The image runs `bin/fleet_live start` as uid 10001. The migration runs through
`FleetLive.Release.migrate/0`, used by the Kubernetes init container.

## Deploy (Argo CD)

- Root application: `infra/argocd/fleet-live-root.yaml` (path
  `infra/argocd/fleet-live`).
- ApplicationSet `fleet-live` (`infra/argocd/fleet-live/applicationset.yaml`)
  deploys `fleet-live/deploy/targets/<target>` to every in-cluster cluster labelled
  `platform-labs.dev/target`, into namespace `fleet-live`.
- Secret `fleet-live-secrets` (keys `database-url`, `secret-key-base`) is created
  by `infra/local/cluster.sh` (`apply_root` fleet-live branch) and, for the
  shared lab, by `infra/ansible/tasks/sideprojects.yml` from
  `FLEET_LIVE_SECRETS_ENV_FILE`. Never commit the values.
- Image tag: `fleet-live/deploy/base/kustomization.yaml` `images[].newTag`. The
  `fleet-live` workflow bumps it on push to `main`.

Check the rollout:

```sh
kubectl -n argocd get application fleet-live-root fleet-live
kubectl -n fleet-live rollout status deploy/fleet-live
kubectl -n fleet-live port-forward svc/fleet-live 14000:80
```

## Ingress and WebSockets

`fleet-live/deploy/base/ingress.yaml` is a Traefik `Ingress` for host
`fleet-live.localhost`. LiveView uses a WebSocket at `/live/websocket`.
Traefik upgrades it automatically; no extra middleware is needed. Keep response
buffering off for the path. The WebSocket origin is checked against `PHX_HOST`
(`check_origin` in `config/runtime.exs`), so the host name in the ingress must
match `PHX_HOST`.

Note: the local k3s cluster has Traefik disabled, so this Ingress is not served
there. The WebSocket upgrade was verified against a standalone Traefik container
(see BUILD-REPORT.md), not through the cluster ingress.

## Troubleshooting

- Page loads but never updates: check the NATS connection (`NATS_URL`) and that
  the simulator/ingest-bridge is publishing. The page shows `Stream stale` after
  10 s of silence.
- `Could not check origin` in logs: `PHX_HOST` does not match the browser host.
- Device stuck on old `seq` after a device reboot: fixed. A reading is stale
  only when it is older on both device timestamp and `seq`. Older images will
  drop the rebooted device's readings until they are redeployed.
- Pod in CrashLoopBackOff: check the `migrate` init container logs and the
  `fleet-live-secrets` values (`database-url` must point at Postgres reachable
  from the cluster, `172.17.0.1:5432` on the local k3s).
