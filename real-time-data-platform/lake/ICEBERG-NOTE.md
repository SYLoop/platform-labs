# Iceberg evaluation

Decision: do not adopt Apache Iceberg. The curated zone uses the manifest scheme in `LAKE-LAYOUT.md`.

## What Iceberg would add

- Row-level ACID transactions and a single table snapshot that writers commit atomically.
- Time travel by snapshot id.
- In-place schema evolution (add, rename, reorder) tracked by the table metadata.
- Hidden partitioning, so queries do not depend on directory names.

## What it costs here

- A catalog service (REST, JDBC, or a Hive metastore) beside `catalog/classification.yaml` and the compaction manifest.
- A second write path. The CDC sink, `lake_ingest`, and the PySpark compaction job would all have to commit through Iceberg or the lake would have two sources of truth.

## Why the manifest is enough for this gap

Landing is append-only. A curated partition is written to a temp prefix and moved only after the quality gates pass. The manifest records the file list and the run id, so a mart can be rebuilt from that list. Schema changes are additive, and a rename is a new mart `run_id`. Nothing in the current jobs needs a snapshot that readers pin across concurrent writers: the sink, the daily compaction, and the dbt publish do not write the same partition at the same time.

No concrete need for Iceberg's catalog or time travel has shown up in this platform. Until one does, Iceberg stays unevaluated as an operation and unused as a dependency.
