# Dependency graph (Google Wire)

The graph is assembled in `cmd/device-registry/wire.go` (the injectors) and
generated into `cmd/device-registry/wire_gen.go`. CI regenerates it and fails
on any diff.

## Provider sets

| Set | Package | Providers | Depends on |
|---|---|---|---|
| `config.ProviderSet` | `internal/config` | `Load` | environment |
| `telemetry.ProviderSet` | `internal/telemetry` | `NewLogger`, `NewMetrics`, `NewTracer`, `NewAdminMux` | config (tracer only), metrics (admin mux) |
| `postgres.ProviderSet` | `internal/store/postgres` | `Open` | config |
| `rediscache.ProviderSet` | `internal/cache/rediscache` | `Open` | config |
| `natsbus.ProviderSet` | `internal/events/natsbus` | `Open` | config |
| `registry.ProviderSet` | `internal/registry` | `NewService` | store, cache, publisher (interfaces), metrics, tracer, logger |
| `httpapi.ProviderSet` | `internal/httpapi` | `New` | registry (interface), config, metrics, tracer, logger |

`NewApp` (in `cmd/device-registry/main.go`) builds the two HTTP servers from
the config addresses, the API router and the admin mux.

## Interface bindings (composition root only)

Each interface is defined by the package that consumes it. The implementation
packages do not import the consumer, and no package imports another's
implementation. The bindings are declared once, in `wire.go`:

| Interface (owner, consumer) | Bound to |
|---|---|
| `registry.Store` (registry) | `*postgres.Store` |
| `registry.Cache` (registry) | `*rediscache.Cache` |
| `registry.Publisher` (registry) | `*natsbus.Publisher` |
| `httpapi.Registry` (httpapi) | `*registry.Service` |

## Every injected dependency and its lifetime

Wire has no request scope. Each value below is built once, when the process
starts (`InitializeApp`), and shared by every request. Cleanup functions run in
reverse order at shutdown.

| Dependency | Type | Lifetime | Who gets it | Cleanup |
|---|---|---|---|---|
| Configuration | `config.Config` | singleton | tracer, store, cache, publisher, API router, app | none |
| Logger | `*slog.Logger` | singleton | service, API router, app | none |
| Metrics | `*telemetry.Metrics` (own Prometheus registry) | singleton | service, API router, admin mux | none |
| Tracer | `trace.Tracer` (SDK provider; OTLP exporter only if `OTEL_EXPORTER_OTLP_ENDPOINT` is set) | singleton | service, API router | flushes and shuts down the provider |
| Store | `*postgres.Store` (pgx pool) | singleton | service (as `registry.Store`), migrate command | closes the pool |
| Cache | `*rediscache.Cache` (go-redis client) | singleton | service (as `registry.Cache`) | closes the client |
| Publisher | `*natsbus.Publisher` (NATS connection) | singleton | service (as `registry.Publisher`) | closes the connection |
| Service | `*registry.Service` | singleton | API router (as `httpapi.Registry`) | none |
| API router | `*chi.Mux` | singleton | app (API server) | none |
| Admin mux | `*http.ServeMux` (`/metrics`, `/debug/pprof/*`) | singleton | app (admin server) | none |
| App | `*App` (two `*http.Server`) | singleton | `main` | none |

## Per-request state (not injected)

Per-request values are created in code, not by Wire, and travel in
`context.Context`:

- the request span (`http.request`), started by the `observe` middleware;
- the chi route context, which provides the route pattern used as a metric
  label;
- the `trace_id` and `span_id` that the logger adds for any record logged with
  that context;
- the decoded request body and the status recorder.

A handler receives its collaborators through the constructor, so none of them
reads a package-level variable or constructs its own dependency.

## Why the boundaries sit where they do

- **Interfaces in the consumer.** The registry needs "a store that can insert,
  get, list and update", not "PostgreSQL". Its tests use in-memory fakes, and
  the store could move to another database without changing the service.
- **Small sets per layer.** A reviewer can read one set and know what that layer
  needs. The composition root composes the sets and declares the four bindings.
  The root's `appSet` is the one place where the layers meet.
- **Two injectors.** `InitializeStore` builds only config and the Postgres pool,
  so `migrate` does not open Redis, NATS or an HTTP port. `InitializeApp` builds
  the whole service.
- **Optional infrastructure does not block startup.** Redis and NATS connect
  lazily (no ping at startup). A Redis or NATS outage degrades behavior (see
  `RUNBOOK.md`); it does not stop the process.
- **No `init()` and no globals.** The Prometheus default registry and the OTel
  global provider are not used. Every metric and tracer is created by a provider
  and passed in.
