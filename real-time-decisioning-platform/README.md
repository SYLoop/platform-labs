# Real-Time Decisioning Platform

A streaming decision service for card payments and equity orders: a
synthetic feed goes through Apache Kafka (KRaft mode, no ZooKeeper) to a
decision gate that applies deterministic, explainable rules and
publishes an `APPROVE` / `REVIEW` / `DECLINE` verdict with reason codes
for every event. It is operated against SLOs: Prometheus recording rules
for availability and latency, multi-window burn-rate alerts and a
Grafana dashboard, all provisioned as code and delivered by Argo CD.

```
feed-producer ──► payments.events ─┐                       ┌─► decisions.verdicts
 (seeded synthetic  orders.events ─┴─► decision-gate ──────┤
  payments+orders)                     rules engine        └─► decisions.dlq
                                       Redis dedup (shared)
                       one Kafka transaction per batch: verdicts + consumer offsets
```

## Layout

```
real-time-decisioning-platform/
├── app/                          Go module (one image, two binaries)
│   ├── cmd/feed-producer/        synthetic feed -> Kafka
│   ├── cmd/decision-gate/        Kafka -> rules -> verdicts (transactional)
│   ├── internal/rules/           rules engine + reference data (unit-tested)
│   ├── internal/gate/            per-event processing: decode, dedup, decide, faults
│   ├── internal/feed/            seeded event generator
│   ├── internal/event/           wire types (events, verdicts, failures)
│   └── internal/metrics/         /metrics, /healthz, /readyz
├── deploy/k8s/                   target-agnostic base (CI bumps the image tag here)
│   ├── kafka.yaml                Kafka 4.4 KRaft StatefulSet (single node)
│   ├── kafka-topics-job.yaml     topics as code (Sync hook)
│   ├── kafka-exporter.yaml       consumer-group lag metrics
│   ├── redis-bridge.yaml         forwarder to the shared Redis
│   ├── feed-producer.yaml, decision-gate.yaml
│   ├── faults.env                fault-injection switches (SLO drills, via git)
│   └── dashboards/               Grafana dashboard JSON (sidecar-loaded)
├── deploy/monitoring/            SLO recording rules + burn-rate alerts
│                                 (Helm values merged into the shared Prometheus)
├── deploy/targets/<target>/      per-target overlay (shared-services address)
└── docs/                         raw verification output
```

## Decision rules

Every rule is a pure function of the event, static reference data
(`internal/rules/refdata.go`, versioned as `rules_version`) and the
event-time velocity window. The strictest outcome wins; every rule that
fired contributes a reason code, so each verdict explains itself. Same
input sequence → byte-identical verdicts (tested).

| Event | Code | Outcome |
|---|---|---|
| payment | `AMOUNT_OVER_REVIEW_LIMIT` (> 2,000.00) | REVIEW |
| payment | `AMOUNT_OVER_HARD_LIMIT` (> 10,000.00) | DECLINE |
| payment | `BLOCKLISTED_CARD`, `BLOCKLISTED_MERCHANT` | DECLINE |
| payment | `VELOCITY_REVIEW` (≥ 6 per card in 60s) / `VELOCITY_DECLINE` (≥ 11) | REVIEW / DECLINE |
| payment | `CROSS_BORDER_HIGH_VALUE` (cross-border > 500.00) | REVIEW |
| payment | `HIGH_RISK_MCC` (7995, 6051, 4829) | REVIEW |
| order | `PRICE_BAND_REVIEW` (limit > 5% off reference) | REVIEW |
| order | `PRICE_BAND_FAT_FINGER` (> 10% off reference) | DECLINE |
| order | `NOTIONAL_OVER_REVIEW_LIMIT` (> 1,000,000.00) | REVIEW |
| order | `QUANTITY_OVER_HARD_LIMIT` (> 100,000) | DECLINE |
| order | `RESTRICTED_SYMBOL`, `UNKNOWN_SYMBOL` | DECLINE |
| any | `MALFORMED_EVENT` | DECLINE |

Velocity is counted on **event time**, not wall-clock time, so a replay
of the same stream gives the same verdicts.

## Processing guarantees

- **Exactly-once consume → produce.** The gate uses a Kafka
  transactional session (franz-go `GroupTransactSession`, read-committed
  fetches): the verdicts of a batch and the consumer-group offsets
  commit atomically, or the batch is aborted and re-read.
- **Idempotent on event id.** Upstream re-sends (the feed re-publishes
  ~1% of events) are suppressed with a Redis `SET NX` claim per
  `event_id` (24h TTL) on the shared Redis. Claims of an aborted batch
  are released so its events are decided on re-read. If Redis is down
  the batch fails closed (aborts and retries) instead of deciding
  without dedup.
- **Errors are data.** Undecodable events and processing failures go
  to `decisions.dlq` with the error; they count against the
  availability SLO.

## SLOs, burn rates and the dashboard

| SLO | SLI | Objective (30d) |
|---|---|---|
| decision-availability | non-duplicate events that got a verdict (not DLQ'd) | 99.5% |
| decision-latency | verdicts within 250ms of event creation | 99% |

Recording rules (`deploy/monitoring/prometheus-rules.values.yaml`)
compute SLI error ratios and burn rates over 5m/30m/1h/6h, plus error
budget remaining. Alerts follow the multi-window, multi-burn-rate
pattern (Google SRE workbook; what Sloth generates):

| Alert | Condition | Severity |
|---|---|---|
| `Decisioning{Availability,Latency}BudgetFastBurn` | burn > 14.4x over 1h **and** 5m, for 2m | page |
| `Decisioning{Availability,Latency}BudgetSlowBurn` | burn > 6x over 6h **and** 30m, for 15m | ticket |
| `DecisioningConsumerLagHigh` | decision-gate lag > 1000 for 5m | ticket |
| `DecisionGateDown` | no healthy gate target for 2m | page |

The Grafana dashboard "Real-Time Decisioning Platform — SLOs" (uid
`rtdp-slo`) is a ConfigMap in this project's namespace; the shared
Grafana's sidecar loads it. Alerts are visible in Prometheus; there is
no Alertmanager/notifier in the lab.

**Fault drills** go through git like any change: set
`FAULT_ERROR_PERCENT` (and/or `FAULT_DELAY_MS`) in `deploy/k8s/faults.env`,
push, and Argo CD rolls the gate. Faulted events are chosen by a hash of
`event_id`, so a drill is reproducible.

## Platform decisions

- **Kafka is project-specific, not a shared service.** The shared stack
  (`shared-services/`) holds stateful services that several projects
  consume through stable, generic interfaces (Postgres, Redis, MinIO).
  Kafka here is part of this project's design: topic layout, retention,
  transactions and the exactly-once contract with the gate are owned by
  the project, and its sizing (one KRaft node, RF 1, 6h retention) is a
  lab choice the project can change without coordinating with others.
  Running it in the project namespace also keeps a fault drill or a
  topic reset from touching anything else. If a second project needs
  streaming, the same manifests move to `shared-services`/a shared
  namespace with per-project topic prefixes and ACLs.
- **Plain StatefulSet instead of Strimzi.** One broker does not justify
  a cluster-wide operator and its CRDs on a small box; the official
  `apache/kafka` image in KRaft combined mode is ~1 container with
  `KAFKA_*` env config. Strimzi becomes worth it at multiple brokers or
  when topic/user CRDs are needed.
- **Redis comes from the shared stack** through a per-target forwarder
  (`redis-bridge.yaml`, same pattern as the Agentic Retrieval Platform's
  Postgres bridge).
- **Prometheus and Grafana are shared** (`infra/argocd/observability/`,
  one each per cluster). This project contributes its rules as a values
  file and its dashboard as a labelled ConfigMap; it does not run its
  own monitoring stack.

## Known limitations

- Velocity windows are in-process. They are not rolled back when a
  batch aborts (a re-read can count an event twice in the window, which
  can only make a verdict stricter), and with more than one gate replica
  a partition reassignment would start that card's window empty. The
  gate therefore runs as one replica with `Recreate`; scaling out needs
  the window state in Redis or Kafka Streams-style state stores.
- Single Kafka node with RF 1: a broker restart pauses the pipeline
  (the gate resumes from committed offsets; nothing is lost on the PV).
- The error-budget panels use `increase(...[30d])`, but the lab
  Prometheus keeps 6h; budget remaining is over the retained data.

## Verified

On a throwaway local k3s, deployed only through Argo CD (raw output in
`docs/`): ~20 events/s, every event decided exactly once (6000 of 6000
verdicts with distinct event ids while the feed re-sent ~1%), steady
state p50 18ms / p99 44ms from event creation to verdict, consumer lag
0-1. A git-driven drill with 50% injected errors drove the availability
burn rate to 30-80x and fired `DecisioningAvailabilityBudgetFastBurn`
about 5 minutes after the commit.

## Run it

Tests: `cd app && go test ./...`.

Locally on the throwaway cluster (deployed by Argo CD from this repo):

```sh
infra/local/shared-services.sh up
infra/local/cluster.sh up observability real-time-decisioning-platform
# ... see docs/ for the verification commands and raw output
infra/local/cluster.sh down && infra/local/shared-services.sh down
```

On a server, Ansible applies the same roots
(`platform_gitops_roots` in `infra/ansible/group_vars/all.yml`).
