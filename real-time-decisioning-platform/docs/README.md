# Verification output (raw)

Captured on 2026-11-29 between 01:03 and 01:10 America/Resolute (CST) on
a throwaway local cluster: `infra/local/shared-services.sh up`, then
`infra/local/cluster.sh up observability` and
`infra/local/cluster.sh apply real-time-decisioning-platform`
(k3s v1.37.2 in Docker, Argo CD v3.6.3, deploy target `k3s-in-docker`).
Nothing was applied by hand beyond those roots; every workload object
came from git through Argo CD, at image
`ghcr.io/yansigit/real-time-decisioning-platform:31bbfa907ac0df60d64439d3e6e13b494f3fddb8`
(built and tag-bumped by CI). Output is trimmed only where marked.

| File | Shows |
|---|---|
| `01-argocd-and-workload.txt` | Argo CD apps Synced/Healthy; Kafka, gate, producer, exporter, bridge, topics Job |
| `02-kafka-topics-and-lag.txt` | KRaft quorum (no ZooKeeper), topics as code, consumer-group lag (CLI and kafka-exporter), the gate's transactional id |
| `03-verdict-samples.txt` | 6000 committed verdicts: APPROVE / REVIEW / DECLINE with reason codes and details; one verdict per event_id despite re-sends |
| `04-prometheus-slo.txt` | rules loaded, throughput, latency p50/p99, SLIs, burn rates, error budget remaining |
| `05-grafana-dashboards.txt` | Grafana API: provisioned datasource, dashboard `rtdp-slo` (provisioned from the ConfigMap) and its 17 panels |
| `07-recovery-fresh-cluster.txt` | full drill on a new cluster (01:29–01:43): inject → fast burn firing → revert → SLI back to 1.0, 5m burn 0, fast-burn alert inactive; what a fresh Prometheus can and cannot show about the budget |
| `06-fault-drill.txt` | 50% injected errors via a git commit: SLI drops, burn rates 30-80x, budget goes negative, `DecisioningAvailabilityBudgetFastBurn` firing |

Reading notes:

- Offsets on `decisions.verdicts` advance faster than the event rate:
  every committed transaction also writes a commit marker per partition
  it touched (Kafka control records), which occupy offsets.
- The first verdicts were decided ~1.6s after creation while the gate
  drained the events produced before it joined the group; those few
  slow decisions are why the latency budget shows ~60% remaining after
  a short run, while the steady-state p99 is ~44ms.
- With only minutes of data in Prometheus, the 30m/1h/6h windows cover
  the same samples, so their burn rates are equal; the fast-burn alert
  waits for both the 1h and 5m windows to exceed 14.4x, then `for: 2m`.
- The first drill was ended by commit `bf70289` (faults back to 0). The
  verification host was recycled shortly after that commit was pushed,
  so the recovery was proven by repeating the drill on a fresh cluster
  (`07-recovery-fresh-cluster.txt`, commits `3e5e53f` / `d17cbe1`).
