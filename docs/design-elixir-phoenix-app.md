# Design — Elixir Phoenix App: Fleet Telemetry Live Dashboard

Status: DRAFT, 2026-12-07. Short design — low priority by the mapping (Clarity teaches Elixir on the job; this exists to evidence the language, not to anchor the estate).
Repo home: platform-labs, new top-level dir `fleet-live/` (Phoenix application).

## Goal

Build one small Phoenix application that shows fleet telemetry live in the browser with Phoenix LiveView — the Elixir/functional-language evidence, attached to a real data source (the Fleet Lab's device telemetry) instead of a counter demo.

## Gap coverage

| Theme | Job | Gap (JD wording, condensed) | Component that covers it |
|---|---|---|---|
| Elixir / functional languages | Clarity 360195 | Elixir or another functional language | The whole app: Elixir, OTP, LiveView |

## Architecture

- **What it is**: a Phoenix 1.8+ app with one LiveView page: a fleet telemetry dashboard. It subscribes to the Fleet Lab's telemetry stream (NATS subject from WP1c, or the device registry API's events if NATS is not yet live — the design names the fallback explicitly and the build uses whichever is available, not a fake stream) and renders live per-device rows (battery, position, error state) plus a fleet summary (devices online, error rate, ingest rate). Updates arrive over the LiveView websocket; the page never polls.
- **Elixir specifics, demonstrated**: a GenServer holding the fleet view state (one process per fleet, supervised), PubSub broadcasting telemetry into LiveView processes, immutable data transformations in the view layer (no mutable state in the render path), and an Ecto schema for the one persisted table (device snapshots, PostgreSQL shared-services instance) so Ecto is genuinely used, not just installed.
- **Deployment**: containerized; GitHub Actions build → GHCR → Argo CD to the k3s target, same pattern as the other platforms. The LiveView websocket works behind Traefik (websocket upgrade documented in the deploy config — the known gotcha, handled up front).

## Deliverables

- `fleet-live/` — Phoenix app, LiveView page, GenServer + PubSub, Ecto schema, tests (LiveView tests for the live updates).
- `fleet-live/RUNBOOK.md` — deploy, websocket troubleshooting, stream-outage behavior (dashboard shows last-known state with a staleness banner, never fake-live data).

## Acceptance criteria (all must be evidenced)

- The dashboard page updates live when a device publishes telemetry (demonstrated with the Fleet Lab simulator or the registry API events — real source, not a timer generating fake data in the app).
- `mix test` green, including a LiveView test proving a telemetry event changes the rendered page.
- The app runs under Argo CD with the websocket working through Traefik.
- A stream outage is demonstrated: with the telemetry source down, the page shows a staleness banner and last-known values.

## CV framing (draft, finalize only from measured results)

"Fleet Telemetry Live Dashboard (side project, Elixir/Phoenix) — a LiveView dashboard streaming device telemetry over websockets, with OTP GenServer state, PubSub fan-out, and Ecto persistence."

Rules: no "POC" wording in any user-visible name or doc title inside the project; side-project labeling stays honest; the builder reports final results only, with the evidence above.

## What this deliberately does NOT cover

- Replacing Grafana — Grafana stays the fleet's metrics/alerting UI; this is a live device-state view, not an observability replacement.
- The Fleet Lab itself — simulators, edge layer, and reliability platform are WP5's scope; this app only consumes their telemetry.
- Full OTP patterns (supervision trees beyond one GenServer, distributed Erlang) — one supervised GenServer proves the model; a distributed cluster is a different project.
