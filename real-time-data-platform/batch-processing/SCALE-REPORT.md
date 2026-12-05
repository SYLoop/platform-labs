# Spark scale report: mart_daily_revenue over a 47.2M-row change log

Side project, measured on 2026-12-05 UTC (2026-12-04 evening CST). Spark 4.0.1 ran through
the **kubeflow spark-operator 2.6.0** (`SparkApplication`, cluster mode) in namespace
`rtdp-processing` on the k3s-in-docker cluster: a single node with 8 vCPU / 15 GiB, shared
with Kafka, Airflow, the production Flink job and the rest of the platform. Every number
below comes from [`docs/evidence/batch-processing/`](../docs/evidence/batch-processing/)
(`spark-<run>.json` plus the full driver log for each run).

## Dataset

`jobs/generate_dataset.py` (run as SparkApplication `rtdp-gen`: 3 executors × 2 cores, 92.3 s)
writes a seeded synthetic commerce change log, seed **20261205**, to
`s3://rtdp-lake/scale/raw/<table>/date=D/*.parquet` on the shared MinIO. It uses exactly
the shape the CDC lake sink lands: business columns plus `_op`, `_lsn`, `_tx_id`,
`_source_ts_ms`, `_snapshot`, `_kafka_partition`, `_kafka_offset` and `_landed_at_ms`.
Every value is `xxhash64(row id, seed, salt)`, so the data is identical for any executor
count or partitioning.

| Table | Rows | Change mix | Files | On disk (parquet, zstd) |
|---|---|---|---|---|
| orders | 24,198,661 | 20M snapshot rows, 20% status updates, 1% deletes | 90 | 693.6 MiB |
| payments | 22,000,791 | 20M snapshot rows (one per order), 10% status updates | 90 | 637.0 MiB |
| customers | 1,000,000 | snapshot rows | 90 | 35.6 MiB |
| **Total** | **47,199,452** | | 270 | **1,366.3 MiB** |

Order and payment timestamps span 90 days starting 2026-09-01, in 4 currencies (the files
are partitioned by order date).

## Job

`jobs/mart_daily_revenue.py` is the dbt model `mart_daily_revenue` written for Spark:

1. **Staging:** keep the latest change per key, ordered by `_lsn desc, _kafka_offset desc`
   (`row_number` over a window), and drop keys whose latest change is a delete. This
   matches `stg_orders` and `stg_payments`.
2. **Mart:** `orders LEFT JOIN payments ON order_id`, grouped by (UTC order date, currency),
   computing orders, captured revenue, refunded amount, failed payments, high-risk payments
   and average order value. The output (360 rows) is written to
   `s3://rtdp-lake/scale/marts/mart_daily_revenue_spark/`.

`runtime_seconds` is measured inside the driver, from session start to the mart written.
`submit_to_finish_seconds` adds operator submission and pod scheduling.

## Configurations and runtimes

Each executor runs 2 cores with 1 GiB heap. The driver gets 1 core and 1 GiB. Kubernetes
requests and limits come from these values: memory request equals limit = heap + overhead,
with a CPU request of 2 per executor.

| Run | Executors | Executor memory (heap + overhead) | Shuffle partitions / AQE | **Runtime (s)** | Submit to finish (s) | Executors lost (OOM-killed, exit 137) |
|---|---|---|---|---|---|---|
| e1 | 1 | 1 GiB + 384 MiB (default) | 200 / on | **112.79** | 136.4 | **2** (replaced, stages retried) |
| e2 | 2 | 1 GiB + 384 MiB (default) | 200 / on | **41.13** | 55.6 | 0 |
| e3 | 3 | 1 GiB + 384 MiB (default) | 200 / on | **41.79** | 86.0 | **1** |
| t1 | 1 | 1 GiB + 768 MiB | 200 / on | **62.11** | 80.8 | 0 |
| t2 | 2 | 1 GiB + 768 MiB | 200 / on | **43.04** | 60.8 | 0 |
| t3 | 3 | 1 GiB + 768 MiB | 200 / on | **42.59** | 86.1 | 0 |
| t2-noaqe-200 | 2 | 1 GiB + 768 MiB | 200 / off | **40.98** | 60.8 | 0 |
| t2-noaqe-16 | 2 | 1 GiB + 768 MiB | **16 / off** | **35.84** | 50.6 | 0 |

Every run read 24,198,661 order rows and 22,000,791 payment rows and produced 360 mart rows.
Each configuration was run once, so run-to-run variance was not measured.

## Tuning notes: what changed and what it did

1. **Executor memory overhead, 384 MiB → 768 MiB.** At the default overhead, Kubernetes
   OOM-killed executors (exit code 137) during the window and sort stage of the dedupe:
   twice with 1 executor and once with 3. The heap was not the problem. The extra
   container memory went to off-heap use (Netty shuffle buffers, zstd and parquet
   decompression), which the default overhead did not cover.
   - After raising the overhead, no executor was lost in any run.
   - Single-executor runtime fell from 112.79 s to **62.11 s** (−45%), because no stages
     were retried after lost executors.
2. **Executor scaling (tuned memory): 1 → 2 executors = 62.11 s → 43.04 s, 1.44× faster.**
   - 2 → 3 executors brought no further gain (42.59 s).
   - With 3 executors × 2 cores plus the driver, the job asks for 7 of the node's 8 vCPU,
     which Kafka, Airflow and the production Flink job also use. The third executor
     competes for the same cores rather than adding capacity, and its pod also took longer
     to schedule (submit to finish 86 s, against 61 s at 2 executors).
   - On this single node, 2 executors is the efficient configuration. More executors only
     help on a cluster with more real cores.
3. **Shuffle partitions.**
   - With AQE on and the default 200 partitions, AQE coalesces small shuffle partitions at
     runtime (t2: 43.04 s).
   - Turning AQE off at 200 partitions was about the same (40.98 s): with 4 task slots, the
     cost of 200 tiny tasks per shuffle is roughly what AQE's coalescing saves.
   - **16 partitions with AQE off was fastest: 35.84 s** (−17% against t2). 16 is 4× the
     task slots (2 executors × 2 cores); each window or aggregate shuffle partition then
     holds about 1.5M rows, which fits comfortably in the executor's memory, and per-task
     scheduling overhead falls.
4. **Kept as-is:**
   - `spark.sql.session.timeZone=UTC`, so `date_trunc('day')` matches the dbt/DuckDB result.
   - The s3a magic committer and path-style access to MinIO, with credentials from a
     Kubernetes Secret as environment variables (never in the SparkApplication spec).

## Result validated against dbt

`scale-test/crosscheck_dbt.sh` runs the platform's **unchanged dbt project** (dbt 1.12.8 with
dbt-duckdb) over the same dataset: `LAKE_RAW_PREFIX=scale/raw`, a separate DuckDB warehouse,
`dbt run --select +mart_daily_revenue`. `compare.py` then full-outer-joins the dbt mart with
the Spark output on (order_date, currency) and compares every metric column.

| Check | Result |
|---|---|
| Rows only in Spark / only in dbt / differing | **0 / 0 / 0** (360 rows each) |
| Total orders | 19,800,033 in both |
| Captured revenue | 8,076,394,113.03 in both |
| Refunded amount | 941,057,113.61 in both |
| Failed payments / high-risk payments | 1,782,535 / 3,957,586 in both |

Evidence: `crosscheck-spark-vs-dbt.json` and `dbt-crosscheck-run.txt` (dbt
`PASS=3 ERROR=0`; the mart model took 6.67 s, and the whole dbt run 11.8 s of wall time).

**Honest comparison.** On this single node, single-process DuckDB built the same mart faster
(about 7 s for the mart model) than Spark's best configuration (35.8 s). Spark pays for JVM
and pod start-up, a distributed shuffle and parquet over the network to MinIO. Its advantage
is horizontal scale-out beyond one machine's memory and disk, which this box cannot show.
The numbers here demonstrate the operator workflow, executor and partition tuning, and
result parity with dbt. They do not show Spark beating DuckDB at 47M rows.

## Reproduce

```bash
cd real-time-data-platform/batch-processing
docker build -t ghcr.io/yansigit/rtdp-spark-job:dev . && ../../infra/local/cluster.sh import ghcr.io/yansigit/rtdp-spark-job:dev
cd scale-test && export KUBECONFIG=~/.kube/platform-labs.yaml
python run_spark.py --name gen --main generate_dataset.py --executors 3 -- --orders 20000000 --seed 20261205
python run_spark.py --name e1 --main mart_daily_revenue.py --executors 1 -- --label e1          # e2, e3: --executors 2 / 3
python run_spark.py --name t1 --main mart_daily_revenue.py --executors 1 --conf spark.executor.memoryOverhead=768m -- --label t1
python run_spark.py --name t2-noaqe-16 --main mart_daily_revenue.py --executors 2 --conf spark.executor.memoryOverhead=768m \
  --conf spark.sql.adaptive.enabled=false --conf spark.sql.shuffle.partitions=16 -- --label t2-noaqe-16
./crosscheck_dbt.sh
```
