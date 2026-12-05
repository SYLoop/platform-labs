# Flink scale test: throughput, exactly-once under failure, latency, savepoint restore

Side project, measured on 2026-12-05 UTC (2026-12-04 evening CST) on the k3s-in-docker
cluster (single node; 8 vCPU / 15 GiB box shared with Kafka, Airflow and the rest of the
platform). Everything below comes from the JSON files in
[`docs/evidence/stream-processing/`](../docs/evidence/stream-processing/). Nothing in this
file is a design target.

## What runs

| Item | Value |
|---|---|
| Job | `dev.platformlabs.rtdp.stream.PaymentWindowJob` (Java, Flink 2.2.1, flink-connector-kafka 5.1.0-2.2) |
| Deployment | Flink Kubernetes Operator 1.16.1, `FlinkDeployment` in namespace `rtdp-processing` (application mode) |
| Source | Debezium payment envelopes, Apicurio Avro wire format (decoded via the registry, same path as `commerce.shop.payments`) |
| Logic | Inserts only (`op` c/r); event-time tumbling windows keyed by (method, status); bounded out-of-orderness watermarks of 5 s with per-partition watermarking; 30 s allowed lateness with a side output for later events; a per-window firing counter in window state |
| Sink | `KafkaSink`, `DeliveryGuarantee.EXACTLY_ONCE` (Kafka transactions committed on checkpoint completion) |
| State | HashMap state backend; checkpoints every 10 s, EXACTLY_ONCE mode, to `s3://rtdp-warehouse/flink/checkpoints/<deployment>/` on the shared MinIO; savepoints to `s3://rtdp-warehouse/flink/savepoints/<deployment>/` |
| Resources per run | JobManager 1024 MiB / 0.5 CPU; TaskManagers 1536 MiB / 2 CPU with 2 slots each (p=1 and p=2: 1 TM; p=4: 2 TMs) |

**Why Java rather than PyFlink:** the transactional `KafkaSink`, a custom Apicurio
deserializer and window state are first-class in the Java DataStream API. PyFlink would add
a Python worker process per slot plus serialization between the JVM and Python on the hot
path, and that cost would end up in the throughput numbers.

The production deployment (`stream-processing/k8s/payments-window-agg.yaml`, synced by
Argo CD) runs the same jar against the real CDC topic `commerce.shop.payments` (p=1, 1-minute
windows) into `rtdp.agg.payments_1m`. Evidence: `production-checkpoints.json` (109
checkpoints completed, e.g. `chk-109`: 6,942 B, 24 ms), `production-checkpoint-config.json`
and `minio-checkpoint-objects.txt`.

## Method

The harness is `stream-processing/scale-test/harness.py`; the verifier is `verify.py`.

1. **Backlog:** the seeded generator (`ScaleGenerator`, seed 20261205) wrote **40,000,000**
   payment events to `rtdp.scale.payments` (4 partitions) at 423,355 events/s, with
   synthetic event time advancing 25 µs per event. One end marker per partition pushes the
   watermark past the last window. The generator records the expected count and amount for
   every (window, method, status) pane (`expected-backlog.json`, 153 panes).

   It writes to a dedicated topic rather than `commerce.shop.payments`: the lake sink
   consumes that topic, and 40M synthetic rows would end up in the lake and dbt. The
   envelopes use the registered `commerce.shop.payments-value` schema, so the decoding work
   is identical to the real topic.
2. **Throughput:** for each parallelism a fresh FlinkDeployment reads the backlog from the
   earliest offset. The harness samples the source vertex's `numRecordsOut` (summed over
   subtasks) through the Flink REST API (`metrics.fetcher.update-interval` 1 s). Throughput
   = 40M / (time from all vertices RUNNING to all 40M records emitted). This is
   conservative: it includes source start-up and split assignment.
3. **Exactly-once:** after each run, `verify.py` reads the whole output topic with
   `isolation.level=read_committed`. It counts duplicates (the same pane and firing number
   seen twice) and compares the final pane values with the generator's expectation (losses
   or mismatches).
4. **Latency:** the live phase runs the generator rate-limited to 5,000 events/s with event
   time set to wall-clock time, and 10 s windows. A verifier started *before* the generator
   follows the output with read_committed and records when each pane becomes visible.

Reproduce:

```bash
cd real-time-data-platform/stream-processing/scale-test
export KUBECONFIG=~/.kube/platform-labs.yaml
python harness.py backlog --events 40000000 --step-us 25
python harness.py run --label p1 --parallelism 1
python harness.py run --label p2 --parallelism 2
python harness.py run --label p4 --parallelism 4
python harness.py run --label p4kill --parallelism 4 --kill-at 20000000
python harness.py live --label livep1 --parallelism 1
python harness.py live --label livep4 --parallelism 4
python harness.py savepoint            # p=2, suspend with savepoint after 60 s, resume after 20 s
```

## Results: throughput vs parallelism (40M-event backlog)

| Parallelism | TMs × slots | Drain time (s) | **Throughput (events/s)** | Interval rate p50 / max (events/s) | Checkpoints completed / failed | Checkpoint duration p50 / max (ms) | Checkpoint size p50 / max (bytes) | Exactly-once check |
|---|---|---|---|---|---|---|---|---|
| 1 | 1 × 2 | 83.73 | **477,729** | 452,833 / 494,010 | 12 / 1 | 31 / 105 | 9,883 / 9,919 | 153/153 panes, 0 dup, 0 lost |
| 2 | 1 × 2 | 60.60 | **660,091** | 641,229 / 684,616 | 10 / 0 | 49 / 363 | 12,379 / 14,548 | 153/153 panes, 0 dup, 0 lost |
| 4 | 2 × 2 | 31.87 | **1,255,258** | 1,164,736 / 1,294,258 | 7 / 0 | 71 / 314 | 16,624 / 20,998 | 153/153 panes, 0 dup, 0 lost |

Speed-up versus p=1: 1.38× at p=2 and 2.63× at p=4.

- p=1 → p=2 stays on a single TaskManager JVM with 2 CPUs, so the two slots share the
  container's CPU limit.
- p=4 adds a second TaskManager (2 more CPUs) and matches the topic's 4 partitions.
- The work is dominated by Avro decoding in the source. The keyed window stage only has 9
  keys (3 methods × 3 statuses) and is not the bottleneck at these rates. With more
  parallelism than keys some window subtasks would sit idle; a per-account key would spread
  that stage.
- Checkpoint state is small (windows hold incremental aggregates, not events), so
  checkpoints take tens of milliseconds even at 1.2M events/s.
- The single failed checkpoint in the p=1 and live runs is the first trigger, which fires
  before all tasks are RUNNING. The JobManager log says "Not all required tasks are
  currently running".

## Results: exactly-once with a TaskManager killed mid-stream

Run `p4kill` (p=4, 2 TaskManagers). When the source had emitted 22,403,668 of the 40M
events, the harness force-deleted pod `scale-p4kill-taskmanager-1-1`
(`kubectl delete pod --grace-period=0 --force`).

| Measure | Value |
|---|---|
| Job restarts (exception history) | 1 |
| Restored from | checkpoint `chk-3` (`s3://rtdp-warehouse/flink/checkpoints/scale-p4kill/215248fe…/chk-3`, not a savepoint) |
| Source reporting again after the kill | 4.83 s (measured by the harness; the replacement TaskManager is created by the operator) |
| End-to-end drain time including recovery | 55.05 s (726,597 events/s average, against 1,255,258 without the kill) |
| **read_committed: duplicates / lost events / mismatched panes** | **0 / 0 / 0** (153 of 153 panes; 40,000,000 events and 1,001,983,981,613 cents, both exact) |
| read_uncommitted: records / duplicate panes | 162 / **9** |

The read_uncommitted view shows 9 pane outputs that were written by the transaction open at
the moment of the kill and then aborted. After restoring from `chk-3`, Flink recomputed
those panes and committed them exactly once. A read_committed consumer sees each pane once
with the correct totals: no duplicates and no losses. Evidence: `run-p4kill.json`,
`verify-p4kill.json`, `samples-p4kill.json`.

## Results: end-to-end latency (live 5,000 events/s, 10 s windows, 600,000 events)

| Parallelism | Panes | Pane fired after window close p50 / p95 / max (ms) | **Visible to a read_committed consumer after window close p50 / p95 / max (ms)** | Checkpoint duration p50 / max (ms) | Checkpoint size (bytes) |
|---|---|---|---|---|---|
| 1 | 117 | 5,123 / 5,285 / 5,286 | **13,149 / 13,423 / 13,423** | 29 / 65 | 14,211 |
| 4 | 117 | 5,211 / 5,287 / 5,288 | **11,909 / 12,078 / 12,081** | 34.5 / 101 | 23,874 |

Both runs counted 117/117 panes with 0 duplicates and 0 lost events. "Fired" is the 5 s
watermark bound plus processing. "Visible" adds the wait for the next checkpoint to commit
the Kafka transaction (interval 10 s). This is the price of transactional exactly-once: a
smaller checkpoint interval trades checkpoint overhead for latency. Evidence:
`live-livep1.json`, `live-livep4.json`, `verify-livep*-live.json`.

## Results: savepoint taken and restored under load

Run `savepoint` (p=2, `upgradeMode: savepoint`, live generator at 5,000 events/s, 900,000
events):

1. After 60 s the deployment was patched to `job.state: suspended`. The operator took the
   savepoint `s3://rtdp-warehouse/flink/savepoints/scale-savepoint/savepoint-2af041-8998445d45b0`
   and stopped the job (3.15 s to SUSPENDED).
2. The job stayed down for 20 s while events kept arriving.
3. It was patched back to `running`. The new job `6f0c9102…` restored from the savepoint:
   the REST `latest.restored` shows `is_savepoint: true` and that path. It was RUNNING
   40.63 s after the resume patch, including JobManager and TaskManager pod start-up.
4. Verification: 171/171 panes; 900,000 events and 22,539,505,329 cents, both exact.
   0 duplicates, and 0 duplicate panes even in read_uncommitted, because stop-with-savepoint
   commits the open transaction.

Panes whose windows closed during the downtime were emitted after the restore, which is why
this run's visible-latency maximum is 207 s. Evidence: `savepoint-savepoint.json`,
`verify-savepoint.json`.

## Limits of this test

- It is a single-node cluster with a single Kafka broker (replication factor 1). Throughput
  is bounded by the box's CPUs, which Kafka and the other platform services also use.
- p=8 was not run: the topic has 4 partitions, and a third TaskManager would not fit next to
  Airflow and the rest of the platform in the memory available.
- The source scale topic is synthetic (seeded). The production job runs on the real CDC
  topic, but at the commerce generator's low event rate.
