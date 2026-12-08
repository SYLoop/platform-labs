# Amendment — Real-Time Data Platform: Reverse ETL + Parquet Lake Layer + Lakehouse Contract

Status: DRAFT amendment, 2026-12-07. Amends `design-realtime-data-platform.md` (handed to grokbot 2026-12-03, build order 1 of 4). This amendment does NOT rewrite that design and does NOT change its phases 1–7. It adds three scope items the base design left open, and records the Hadoop-concepts decision the base design never made explicit.

Repo home: platform-labs, inside `real-time-data-platform/` (new subdirs `reverse-etl/`, `lake/`; the lake-layout standard lives in `lake/LAKE-LAYOUT.md`).

## Goal

Close the three data-platform gaps the base design left uncovered on the same substrate: warehouse data flowing back into product services (reverse ETL), the Hadoop ecosystem (Parquet/Hive/HDFS concepts), and the data lake / lakehouse pattern. One amendment, three closures, no second data platform.

## Gap coverage

| Theme | Job | Gap (JD wording, condensed) | Component that covers it |
|---|---|---|---|
| Warehouse data back into the product | Mercury 346624 | Warehouse data and model output connected back to product-facing services | §1 Reverse ETL sync service |
| Hadoop ecosystem (Hive / Parquet / HDFS) | Capgemini 369641 | Hadoop ecosystem experience, Parquet named in the JD | §2 Parquet lake layer + Hadoop-concepts mapping note |
| Data lake / lakehouse architectures | Capgemini 369641 | Data lake and lakehouse design and operation | §3 Lakehouse contract (one copy of data, three engines) |
| Data modeling, partitioning, storage layouts (partial) | Capgemini 369641 | Modeling and physical layout decisions at scale | §2 lake layout standard (partitioning, file sizing, compaction) |
| ETL pipelines on large-scale datasets (partial) | Capgemini 369641 | Large-scale ETL with quality evidence | §1 sync reports + §2 compaction job quality gates |
| Data quality practices (partial) | Capgemini 369641 | Quality checks enforced on data movement | §1 sync validation + §2 lake quality gates |

## Architecture

Everything reuses the base platform's existing pieces (Debezium CDC into Kafka, MinIO-backed parquet lake, dbt project, Marquez lineage, shared-services PostgreSQL/Redis/MinIO). No second Kafka, no second lake, no Hadoop cluster.

### 1. Reverse ETL — warehouse marts back into product services

The base design's §7 (a FastAPI read API serving one mart) proves warehouse data can be read. It does not prove warehouse data can be written back into the product's own operational tables, which is what the Mercury JD asks for (activation: risk flags, segments, and scores landing back on the entities the product serves). This adds a sync service that does the write-back.

- **Sync service** (`reverse-etl/`): a small Python service (FastAPI for control + a worker loop) that reads marts from DuckDB (phase 1) or Snowflake (phase 2, same dbt models, same SQL) and upserts the results into the source PostgreSQL product tables (e.g., risk flags and churn segments onto accounts, daily revenue rollups onto a reporting table the product API already serves).
- **Change detection**: per-sync watermark (max `updated_at` of the mart) plus a content hash per target row, so re-runs are idempotent and a sync that changes nothing writes nothing. No full-table overwrite.
- **Modes**: `dry-run` (report what would change, write nothing) is the default for testing; `apply` writes and emits a sync report. Every apply run writes a sync record: mart version (dbt run id), rows read, rows inserted/updated/skipped, duration, and any rejected rows with reasons.
- **Governance, load-bearing**: the write-back runs under the service role, never the reader role, so the platform's masking rules are not bypassed; PII columns are written only where the classification catalog allows it, and the catalog is consulted at sync time (a column reclassified to PII after the sync was written must fail the sync, not silently write). The sync emits OpenLineage events into Marquez, so activation appears in the same lineage graph as CDC and dbt — one mart column now traces from source table, through the warehouse, and back into the product table.
- **Failure handling**: per-row errors are quarantined (dead-letter table in PostgreSQL with the row payload and error), never retried blindly in the same run; a run report lists quarantined rows. A failed sync leaves the previous good state in place (upserts are transactional per batch).

### 2. Parquet lake layer — the lake, stated as a standard

The base design sinks CDC into "parquet on MinIO" without defining the layout. This amendment defines the layout standard and names the Hadoop concepts it implements, so the experience is claimable as lake engineering rather than "files in a bucket".

- **Layout** (`lake/LAKE-LAYOUT.md` is the standard): three zones, all Parquet on MinIO.
  - `landing/`: raw CDC events, one object per Kafka batch, immutable, Hive-style partition keys (`table=.../date=.../hour=...`), Snappy compression.
  - `curated/`: compacted, de-duplicated, partitioned by `table` and `date`, Zstd compression, target file size 128–256 MB, written by the compaction job.
  - `marts/`: dbt outputs, one dataset per mart, versioned by dbt run id.
- **Compaction job**: merges small landing files into curated files on a schedule (this is the job the Batch & Stream extension's `lake_ingest_dag` orchestrates — the amendment defines the layout, the DAG implements the schedule; the two docs must agree on partition keys and file-size targets, and the DAG does not invent its own layout).
- **Parquet specifics, demonstrated not just configured**: row-group sizing, dictionary encoding on low-cardinality columns, predicate pushdown shown with a before/after query (DuckDB `EXPLAIN` on a partitioned vs. unpartitioned scan), and a schema-evolution rule (additive columns only; renames go through a versioned mart, never an in-place rename).
- **Hadoop concepts, mapped explicitly** (`lake/HADOOP-MAPPING.md`): one page mapping each Hadoop component the Capgemini JD names to its counterpart in this stack, with the reason stated.
  - HDFS → MinIO (S3-compatible object store). No HDFS is run: a second distributed filesystem adds an entire storage system for zero JD value, since the lake's durability and scale come from object storage and the compute is Kubernetes.
  - Hive / Hive Metastore → Hive-style partitioning + a catalog manifest (table, columns, partition keys, owner) kept in the repo and served by the Data Catalog API (see the Ruby Rails API design); dbt is the modeling layer on top.
  - MapReduce → Apache Spark (Batch & Stream extension), which is the MapReduce successor the JD's own stack implies.
  - YARN → Kubernetes (spark-operator, Flink operator, Airflow KubernetesExecutor).
  - The note states plainly what is NOT run (HDFS, HiveServer2, YARN) and why, so the claim is "Hadoop ecosystem concepts implemented on a modern equivalent stack", never "operated a Hadoop cluster".

### 3. Lakehouse contract — one copy of data, three engines

- **Contract**: the curated Parquet lake is the single copy of record. DuckDB queries it interactively, Spark processes it in batch, dbt models it. No engine keeps a private copy; a mart that disagrees with the lake is a bug, and the cross-check in the Batch extension (Spark output vs. dbt output) is the standing proof.
- **ACID-ish guarantees, by write discipline**: landing is append-only and immutable; curated writes are atomic per partition (write to a temp prefix, then rename); every curated write records a snapshot manifest (partition → file list → dbt run id), so a mart can be reproduced from its manifest. This is deliberately not a full table format: Apache Iceberg is evaluated in a short note (`lake/ICEBERG-NOTE.md`, one page: what Iceberg would add — true ACID, time travel, schema evolution — and what it costs — a catalog service and a second write path) and adopted only if a concrete need appears. The default is the manifest scheme, because the gap is lakehouse architecture, not Iceberg operation.
- **Schema evolution and retention**: the manifest scheme plus the platform's governance catalog (retention windows, erasure) apply to the lake the same way they apply to the warehouse — the erasure job in the base design must delete from the lake too, and the acceptance criteria below test that.

## Build order

1. Write `lake/LAKE-LAYOUT.md` and `lake/HADOOP-MAPPING.md` first; the layout standard is agreed before any code, so the compaction job, the dbt project, and the sync service all target the same layout.
2. Compaction job (landing → curated) with the partition/file-size targets from the standard; wire its schedule into the Batch extension's `lake_ingest_dag` (or a standalone schedule if the extension is not yet built — do not block on it, and do not build a second scheduler).
3. Reverse ETL sync service: dry-run mode first, then apply mode against one mart (risk flags onto accounts), with sync reports and quarantine table.
4. Marquez: lineage events from the sync service and the compaction job.
5. Iceberg evaluation note; adopt only on a documented need.
6. GitOps: the sync service and compaction job fold into the platform's existing Argo CD application set.

## Deliverables

- `lake/LAKE-LAYOUT.md`, `lake/HADOOP-MAPPING.md`, `lake/ICEBERG-NOTE.md`.
- `reverse-etl/` service (control API + worker), sync reports, quarantine table, OpenLineage emission.
- Compaction job implementing the layout standard.
- `reverse-etl/RUNS.md` with the dry-run and apply evidence.
- Runbook: `reverse-etl/RUNBOOK.md` (sync failure, quarantine replay, rollback of a bad sync by re-running from the previous mart version).

## Acceptance criteria (all must be evidenced, numbers reported)

- One mart's output is written back into the product PostgreSQL by the sync service, and the product API serves the written-back values; a dry-run report and an apply report exist for the same mart, with matching row counts.
- Re-running the sync with no mart change writes zero rows (idempotency proven by the sync report, not asserted).
- A PII column reclassified in the catalog after the sync was written fails the sync (or skips the column) instead of writing masked/raw data incorrectly; the failure is in the run report.
- Marquez shows lineage for one column from source table → warehouse mart → product table (the full loop).
- Partition pruning proven: DuckDB `EXPLAIN` on a partitioned scan vs. an unpartitioned scan, with the scanned-file counts reported.
- Erasure run for one synthetic subject leaves zero rows for that subject in source, lake, and warehouse (extends the base design's erasure criterion to the lake).
- The Hadoop mapping note exists and states what is not run and why.

## CV framing (draft, finalize only from measured results)

"Real-Time Data Platform (side project) — extended with reverse ETL: warehouse marts synced back into product services with idempotent, audited writes and lineage through Marquez; and a Parquet lakehouse on object storage (Hive-style partitioning, compaction, manifest-versioned snapshots) implementing Hadoop-ecosystem concepts on a modern stack."

Rules: no "POC" wording in any user-visible name or doc title inside the project; side-project labeling stays honest; the builder reports final results only, with the evidence above.

## What this deliberately does NOT cover

- Snowflake phase 2 is still gated on the user creating a trial account; nothing here blocks on it, and nothing here claims Snowflake experience before it lands.
- No real Hadoop cluster (no HDFS, HiveServer2, YARN) — the mapping note is the honest boundary.
- No Iceberg adoption unless the evaluation note documents a concrete need.
- Petabyte scale is not claimed; the dataset is tens of millions of rows, stated with its real size.
