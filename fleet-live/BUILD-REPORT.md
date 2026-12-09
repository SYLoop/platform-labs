# fleet-live build report

Branch `claude/fleet-live-phoenix`. Elixir 1.18.6 / OTP 27.3.4, Phoenix 1.8.17,
LiveView 1.2, Gnat 1.20, Postgres 16 (shared services).

## What was built

- Phoenix LiveView app with one page (`/`): per-device rows (battery, position,
  error flags, live or last-known status) and a fleet summary (devices online,
  error rate, ingest rate).
- `FleetLive.Fleet`: supervised GenServer per site (Registry + DynamicSupervisor).
  It coalesces ingest, ticks for staleness, broadcasts only on change over
  `Phoenix.PubSub`, and writes per-device last-known values to Postgres.
- `FleetLive.NatsSubscriber`: Gnat subscription to `fleet.v1.telemetry.>`, with
  reconnect. Data is the Fleet Lab's real telemetry; there is no fake-data timer.
- Ecto schema and migration for `device_snapshots` in its own database
  `fleet_live`.
- Release Dockerfile, k8s manifests under `fleet-live/deploy/` (base plus
  `k3s-in-docker` and `k3s-host` targets), Argo CD root and ApplicationSet under
  `infra/argocd/`, secrets through `infra/local/cluster.sh` and the Ansible
  side-project task.
- GitHub workflow `.github/workflows/fleet-live.yml`: format check,
  warnings-as-errors compile, `mix test` with a Postgres service, and on push to
  `main` an image push to GHCR plus a tag bump.

## Defects found and fixed during evidence

- Device reboot froze the page. The reboot restarted `seq` at 1 while the DB held
  `seq` 227, and the `seq <= last` guard dropped every new reading. Fixed in
  memory and in the SQL upsert: a reading is stale only when it is not newer on
  both device timestamp and seq. Covered by a reboot regression test.
- The Phoenix `force_ssl` redirect in generated prod config broke local and
  readiness access. Removed; TLS terminates at the edge.
- The WebSocket origin check now uses the host only, `//host`.

## Acceptance criteria

| Criterion | Status | Evidence |
| --- | --- | --- |
| Phoenix 1.8+ app, one LiveView page with per-device rows and fleet summary | MET | `lib/fleet_live_web/live/fleet_live.ex`; `evidence/live-1.png` |
| Supervised GenServer per fleet holding view state, Phoenix.PubSub fan-out | MET | `lib/fleet_live/fleet.ex`, `application.ex` |
| Ecto schema and migration for device snapshots in shared Postgres | MET | `lib/fleet_live/devices/snapshot.ex`, `priv/repo/migrations/` |
| Staleness banner with last-known values when the stream is silent | MET | `evidence/stale.png` ("Stream stale. No telemetry for 21 s. Showing last-known values.", 0 / 6 online) |
| `mix test` green, including LiveView tests for a telemetry event and the staleness banner | MET | 17 tests, 0 failures (local run) |
| Data from the Fleet Lab's real NATS telemetry, no fake timer | MET | NATS `fleet.v1.telemetry.lab.*` via simulator, EMQX and ingest-bridge; live page shows 6 / 6 online |
| Release Dockerfile | MET (built locally) | `docker build` with proxy CA secret; image `local-3` |
| k8s manifests with websocket / Traefik notes | MET | `deploy/base/ingress.yaml`, `RUNBOOK.md` |
| Argo CD root and ApplicationSet | PARTIAL | Argo app syncs in local k3s; the in-cluster patches (targetRevision branch, image tag `local-3`, NATS port 4223) are not committed |
| Deploy under Argo CD in local k3s, namespace `fleet-live` | MET | pod 1/1 Running; live page via port-forward shows real telemetry |
| Secrets via cluster.sh and Ansible pattern | MET | `infra/local/cluster.sh`, `infra/ansible/tasks/sideprojects.yml`; no values in git |
| Workflow: format, warnings-as-errors, test with Postgres, GHCR push and tag bump | MET in file, PARTIAL in run | see PR checks; GHCR image push was not run from here |
| Playwright screenshots live and after stopping the source | MET | `evidence/live-1.png`, `live-2.png`, `stale.png` |
| Websocket upgrade through Traefik | MET | Traefik v3.8.0 (chart 43.1.0, installed by helm in the local k3s because k3s-in-docker runs with its bundled Traefik disabled) serving the committed `deploy/base/ingress.yaml` unchanged. A raw upgrade to `/live/websocket` returns `101 Switching Protocols` (`evidence/traefik-ws-101.txt`). Chromium through Traefik opens `ws://fleet-live.localhost/live/websocket` and reaches `.phx-connected` with no long-poll fallback (`evidence/traefik-ws.png`). |
| RUNBOOK.md and BUILD-REPORT.md | MET | this directory |

## Known limits and follow-ups

- GHCR publish of the image is not verified from this environment. The cluster
  runs a locally imported image tag.
- The local ApplicationSet patch sets the NATS URL to `nats://172.17.0.1:4223`
  because the lab's NATS is on 4223. The committed targets use 4222.
- Observed in the lab (not investigated): after the simulator was SIGKILLed and
  restarted, ingest-bridge stopped consuming from MQTT until it was restarted.
  This is outside fleet-live and should be looked at separately.
