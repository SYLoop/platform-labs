# Design — Wire Dependency-Injection Service: Fleet Device Registry API

Status: DRAFT, 2026-12-07.
Repo home: platform-labs, new top-level dir `device-registry/` (Go service). It serves the Fleet Reliability Lab (WP5, Serve plan) as its device registry, so the service is load-bearing for a real consumer instead of a standalone exercise.

## Goal

Build one real Go service whose entire dependency graph is assembled with Google Wire, so that dependency injection, interface-based design, and testability are demonstrated in production-shaped code rather than in a toy example. The service is the device registry for the Fleet Lab: it owns device identity, registration, and state — the exact seam the Fleet Lab's simulators, edge layer, and reliability platform all need.

## Gap coverage

| Theme | Job | Gap (JD wording, condensed) | Component that covers it |
|---|---|---|---|
| Dependency injection patterns (Google Wire) | Grafana Labs 369639 | DI patterns, Google Wire named in the JD | The whole service (§1): Wire provider sets, generated wiring, interface-based stores |
| Production-scale Go (supporting, depth half) | Omnissa 358657 | Concurrency, context management, performance profiling | §2: context-propagated handlers, pprof endpoints, profiling note |
| Distributed systems fundamentals (partial, supporting) | Grafana Labs 369639 | Component boundaries and contracts in a distributed system | §3: the registry's contracts with the Fleet Lab (NATS events, cached reads) |

## Architecture

- **What it is**: a small HTTP JSON API (Go, `net/http` + Chi router) for fleet devices. Endpoints: register a device, get a device, list devices (filtered by fleet/status), update device state (battery, position, error state), decommission a device. Every write publishes a device event to NATS (the Fleet Lab's in-cluster messaging from WP1c); every read is served from PostgreSQL with a Redis read-through cache.
- **Why this service**: the Fleet Lab needs a registry — its simulators register virtual devices, EdgeX normalizes telemetry against registered devices, and the reliability platform queries device state. A registry built as a throwaway would be rewritten later; building it with Wire now means the Fleet Lab consumes a real, tested service, and the Wire experience is attached to a real dependency graph (HTTP server, Postgres store, Redis cache, NATS publisher, OTel tracer, config, logger) instead of a two-dependency demo.
- **Wire, load-bearing**:
  - Provider sets per layer: `config`, `store` (Postgres implementation + interface), `cache` (Redis implementation + interface), `events` (NATS publisher + interface), `http` (handlers + router + server). Each set is a small, named set — one giant set is a smell and is called out in the design review.
  - Interfaces live in the consuming package, implementations in their own packages; the HTTP handlers depend only on interfaces, never on concrete stores.
  - `wire_gen.go` is generated and committed; CI runs `wire check` (or regenerates and diffs) so a drifted generated file fails the build.
  - No global state, no `init()` singletons, no package-level database handle: everything a handler needs arrives through its constructor, which is the point of the exercise and is enforced by review.
- **Stores**: PostgreSQL (shared-services instance) for device records — one table, migrations in-repo, row-level tenant column (fleet id) so the registry is multi-tenant from day one; Redis for read-through caching with explicit invalidation on write (not TTL-only); NATS for device events (registered, state-changed, decommissioned) on the topic contract WP1c defines — if WP1c is not yet built, the service runs against a local NATS in compose and the contract is documented, not invented.
- **Observability**: OTel tracing on every handler (spans for store, cache, and publish), Prometheus metrics (request latency histogram, cache hit ratio, publish failures), structured logs, `pprof` endpoints behind the internal port. The Pyroscope story in the LGTM+ add-on uses this service as its second profiling target after the control plane.
- **Deployment**: containerized; GitHub Actions build → GHCR → Argo CD to the k3s target, same pattern as the other platforms. Config from environment only; secrets (DB password, NATS credentials) from the shared secret path, never in the repo.

## Build order

1. Contracts first: the API spec (OpenAPI) and the NATS event schema, agreed in-repo before code, so the Fleet Lab simulators can build against them.
2. Store + cache + events packages with interfaces and fakes; unit tests against the fakes.
3. Wire provider sets + `wire_gen.go`; `wire check` green in CI.
4. HTTP handlers + router; integration tests against the shared PostgreSQL and Redis (compose) and a local NATS.
5. OTel, metrics, pprof; one profiling note (a real pprof capture, even if it shows nothing interesting).
6. GitOps path; one end-to-end run: register a device → cached read → NATS event observed by a subscriber.
7. Handover note to the Fleet Lab build: how its simulators register devices and subscribe to events.

## Deliverables

- `device-registry/` — Go service, `wire_gen.go`, migrations, OpenAPI spec, NATS event schema.
- Tests: unit (fakes), integration (real Postgres/Redis/NATS in compose), one e2e script.
- `device-registry/DI-GRAPH.md` — a diagram/explanation of the provider sets and why each boundary sits where it does (this is the document a reviewer reads to judge the DI experience).
- `device-registry/RUNBOOK.md` — deploy, cache-invalidation failure, NATS outage behavior (writes still succeed, events queued or dropped — pick one and document it).
- BUILD-REPORT with the e2e evidence.

## Acceptance criteria (all must be evidenced)

- `wire` generates `wire_gen.go` cleanly and CI fails on drift (regenerate-and-diff).
- `go test ./...` green: unit tests run only against fakes (no database), integration tests run against real Postgres/Redis/NATS.
- The service runs under Argo CD on the k3s target; the e2e flow (register → cached read → NATS event observed) is demonstrated against the deployed service, not only in compose.
- Cache behavior proven: a read after a write returns the new state (invalidation works); cache hit ratio is reported from metrics over the e2e run.
- A NATS subscriber receives the device events for a registration and a state change, with the event schema matching the documented contract.
- `DI-GRAPH.md` exists and names every injected dependency and its lifetime (per-request vs. singleton).

## CV framing (draft, finalize only from measured results)

"Fleet Device Registry API (side project, Go) — a device registry service for a simulated robot fleet, built with Google Wire dependency injection: interface-based stores, generated wiring verified in CI, PostgreSQL with a Redis read-through cache, and NATS event publishing."

Rules: no "POC" wording in any user-visible name or doc title inside the project; side-project labeling stays honest; the builder reports final results only, with the evidence above.

## What this deliberately does NOT cover

- The Fleet Lab itself — this is its registry, not the simulators, the edge layer, or the reliability platform.
- Replacing the Agent Control Plane — the registry is a separate service with its own API; it does not re-implement control-plane concerns.
- Wire for the whole governance product — one service proves the pattern; migrating the control plane to Wire is a separate decision, not smuggled in here.
- Authentication/authorization beyond API-key auth for service clients; Auth0 integration belongs to the Auth0 add-on design.
