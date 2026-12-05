# Design — Batch & Stream Processing Extension (Real-Time Data Platform)

Status: design handed to grokbot 2026-12-04. Build order 2 of 2 (this batch).
Repo home: platform-labs, extension of `real-time-data-platform/` (new subdirs `orchestration/`, `stream-processing/`, `batch-processing/` inside it).

## Why

Gap source: Affirm 358656 ideal-gaps (2026-12-04), 2 of the 6 gaps: (2) workflow orchestration frameworks (Airflow/Flyte/Prefect/Temporal/Luigi) — the candidate's "workflow orchestration" is LangGraph agent orchestration, not batch frameworks; (3) Spark/Flink at scale on Kubernetes for extremely large datasets — no Spark or Flink anywhere in the CV. The Real-Time Data Platform (design 2026-12-03) already provides the substrate this extension needs: Debezium CDC into Kafka topics, a parquet/DuckDB lakehouse on MinIO, dbt modeling, and Marquez lineage. This extension adds the missing batch-orchestration and stream/batch compute layer on top of that substrate instead of standing up a second data platform.

## Gap coverage (Affirm 358656 → component)

| # | Gap (JD wording, condensed) | Component that covers it | Claimable artifact |
|---|---|---|---|
| 2 | Building and managing workflow orchestration frameworks (Airflow named first in the JD) | Airflow DAGs orchestrating the platform's batch layer end to end (§1) | DAG code in repo + a run report demonstrating retries, a backfill, and quality-gate failure handling |
| 3a | Scaling Flink for large-scale datasets on Kubernetes | Flink streaming job on the platform's existing Kafka topics, deployed on Kubernetes (§2) | Scale-test report: throughput at stated parallelism, checkpoint/exactly-once evidence |
| 3b | Scaling Spark for large-scale datasets on Kubernetes | Spark batch job via spark-operator on Kubernetes over a large generated dataset (§3) | Scaling/resource report: dataset size, executor scaling behavior, runtime vs. configuration |

## Architecture

Everything reuses the Real-Time Data Platform's existing pieces (Kafka topics from the Debezium CDC wiring, MinIO-backed parquet lake, dbt project, Marquez lineage) and the shared-services stack. No second Kafka, no second lake. Containerized throughout; the GitOps deploy path is the platform's existing one (GitHub Actions → GHCR → Argo CD → k3s), extended with the new components.

1. **Workflow orchestration — Apache Airflow.** Choice justification: the Affirm JD names Airflow first among its example frameworks; the workload here is scheduled batch ELT (ingest → transform → load → quality checks), which is Airflow's home ground — DAG scheduling, retries with backoff, backfills/catchup, and data-interval semantics are native concepts, whereas Temporal is optimized for long-running transactional workflows and would be the weaker fit and the weaker JD match. Deployment: Airflow on Kubernetes (KubernetesExecutor so each task runs as its own pod), DAGs in the repo, deployed through the existing GitOps path. DAGs to build:
   - `lake_ingest_dag`: scheduled compaction/organization of the CDC parquet landing zone into the curated lake layout (partition by date/table), idempotent per data interval.
   - `dbt_batch_dag`: runs the platform's existing dbt project (staging → marts) as orchestrated tasks with the dbt test suite as a downstream quality gate — a failed test fails the DAG run and blocks the publish step.
   - `retention_dag`: drives the data platform's retention windows (from its governance catalog) as a scheduled orchestrated job, emitting the same evidence-report format the platform already uses.
   Demonstrations required (this is what makes the experience claimable, not just installed): a task failure retried to success; a multi-day backfill over a historical interval with correct per-interval idempotency; a quality-gate failure halting downstream publication. Each demonstration is captured in a run report (screenshots or exported run logs + a short write-up in `orchestration/RUNS.md`).
2. **Stream processing — Apache Flink on the CDC Kafka topics.** A Flink job (Java or PyFlink; pick one and document why) consuming the platform's existing per-table CDC topics and computing a windowed streaming aggregate with real state — e.g., tumbling-window payment/order aggregates per account with late-event handling via watermarks and allowed lateness. Requirements: checkpointing to MinIO (S3-compatible state backend), exactly-once end-to-end semantics into the sink (transactional/2PC sink or idempotent upsert keyed by window), savepoint taken and restored as a demonstrated operation. Deployment on Kubernetes via the Flink Kubernetes Operator. Scale test: replay a generated high-volume event stream through the source topics at increasing parallelism (e.g., 1 → 2 → 4) and report sustained throughput (events/sec), end-to-end latency, and checkpoint duration/size at each level in `stream-processing/SCALE-TEST.md`.
3. **Batch processing at scale — Apache Spark on Kubernetes.** A Spark job (spark-operator `SparkApplication`, or `spark-submit` on k8s with the operator preferred) that processes a large generated dataset — target: tens of millions of rows of synthetic transaction data generated reproducibly (seeded generator, dataset described in the report) — performing a non-trivial batch computation over the lake (e.g., a large join + group-by aggregation producing the same marts the dbt layer produces, so results can be cross-checked). Requirements: dynamic allocation or explicit executor scaling across at least two configurations, shuffle/partition tuning notes (what was changed and what it did to runtime), and results validated against the dbt-produced equivalent. Report in `batch-processing/SCALE-REPORT.md`: dataset size, both configurations, runtimes, executor counts, and the resource requests/limits used.

## Build order

1. Confirm the Real-Time Data Platform substrate is in place (Kafka topics, lake layout, dbt project). If phases of the base platform are still outstanding, build against its compose environment; do not fork the substrate.
2. Airflow on Kubernetes (KubernetesExecutor) + `lake_ingest_dag` green end to end.
3. `dbt_batch_dag` with the dbt test quality gate; then the three orchestration demonstrations (retry, backfill, gate failure) captured in `orchestration/RUNS.md`.
4. `retention_dag` wired to the platform's governance catalog.
5. Flink job with checkpointing to MinIO and exactly-once sink; savepoint/restore demonstrated; scale test at increasing parallelism, `SCALE-TEST.md` written.
6. Spark job via spark-operator; generated dataset; two executor configurations run and compared; results cross-checked against dbt output; `SCALE-REPORT.md` written.
7. Lineage: Airflow and Flink emit OpenLineage events into the platform's existing Marquez, so orchestrated batch and streaming runs appear in the same lineage graph as the CDC/dbt layer.
8. GitOps: all new components folded into the platform's existing Argo CD application set.

## Acceptance criteria (all must be evidenced, numbers reported)

- All three DAGs run green on schedule in the Kubernetes deployment (not only a local standalone Airflow).
- `orchestration/RUNS.md` documents, with run evidence: one retried-to-success task failure, one multi-day backfill, one quality-gate failure that blocked publication.
- Flink: checkpointing enabled with state on MinIO; a savepoint restore demonstrated; exactly-once sink behavior stated and evidenced (no duplicate window outputs after a task-manager kill/restart during the scale test).
- `stream-processing/SCALE-TEST.md` reports throughput and latency at a minimum of two parallelism levels, with checkpoint duration/size.
- Spark: `batch-processing/SCALE-REPORT.md` reports dataset size (rows + on-disk size), runtimes under two executor configurations, and the tuning changes made; job output matches the dbt-produced equivalent on the checked aggregates.
- Marquez shows lineage for at least one Airflow-orchestrated run and the Flink job alongside the existing CDC/dbt lineage.

## CV framing (draft, finalize only from measured results)

"Batch & Stream Processing (side project, extension of the Real-Time Data Platform) — Apache Airflow DAGs on Kubernetes orchestrating batch ingest, dbt transformation, quality gates, and retention, with demonstrated retries and backfills; an Apache Flink streaming job over Kafka CDC topics with checkpointed state and exactly-once windowed aggregation, scale-tested at multiple parallelism levels; and Apache Spark batch jobs on Kubernetes (spark-operator) processing tens of millions of rows with documented executor scaling and partition tuning."

Rules: no "POC" wording in any user-visible name or doc title inside the project; side-project labeling stays honest; the builder reports final results only, with the evidence above. Numbers in the CV line get replaced by the measured ones from the scale reports, never the targets.
