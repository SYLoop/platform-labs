# Lake layout

This is the layout standard for the Real-Time Data Platform lake. The compaction job, the dbt mart publisher, and `lake_ingest_dag` all use the prefixes below. None of them invents a third layout.

Bucket: `s3://rtdp-lake/` (local evidence uses the same relative prefixes on a filesystem).

## Zones

| Zone | Prefix | Writer | Compression | Partition keys | Mutability |
|---|---|---|---|---|---|
| Landing, CDC change log | `raw/<table>/date=<YYYY-MM-DD>/` | `dataplatform.sink.lake_sink` (unchanged) | zstd, as the sink already writes | table (directory), `date` | append-only, one object per Kafka batch |
| Landing, Hive-style | `landing/table=<table>/date=<YYYY-MM-DD>/hour=<HH>/` | batch landing writers | Snappy | `table`, `date`, `hour` | append-only, immutable objects |
| Curated, business-date current state | `curated/<table>/date=<YYYY-MM-DD>/data.parquet` | `lake_ingest_dag` task `curate` (`dataplatform.orchestration.lake_ingest`) | zstd | table (directory), `date` | overwritten per business date; idempotent |
| Curated, compacted | `curated/table=<table>/date=<YYYY-MM-DD>/` | `lake_ingest_dag` task `compact` (`batch-processing/jobs/compact_lake.py`) | zstd, dictionary encoding, row group target 128 MB | `table`, `date` | replaced per partition via a temp prefix, then a manifest |
| Marts | `marts/<mart>/run_id=<dbt_run_id>/data.parquet` | `dataplatform.lake.publish_mart`, after dbt tests pass | zstd | mart (directory), `run_id` | one dataset per mart, versioned by the dbt run id |
| Snapshot manifests | `curated/_manifests/<run_id>.json` | the compaction job | JSON | — | one manifest per compaction run |

`raw/<table>/date=` is the landing zone the CDC sink has always written. This amendment does not move it. `landing/table=` is the same zone in explicit Hive keys, which the compaction job also reads. Both are landing.

The two curated prefixes are both specified here. `curated/<table>/date=` stays the current-state slice `lake_ingest` already publishes. `curated/table=` is the compacted, de-duplicated Parquet the Spark job writes. A reader uses the manifest, not a directory listing, to see a compaction snapshot.

## File size

Compacted files target 128–256 MB.

- A file over 256 MB fails the compaction quality gate.
- A file under 128 MB is recorded with its measured size. It does not fail the gate when the partition has too few rows to fill 128 MB. The report says so. Padding a small partition would fake the target.

## Parquet

- Row groups: `parquet.block.size` 128 MB (134217728 bytes). A partition smaller than that is one row group; the job records the measured row-group bytes.
- Dictionary encoding is on (`parquet.enable.dictionary=true`). Low-cardinality columns such as `status` are checked after the write: a column with a dictionary page has `dictionary_page_offset` set in the Parquet footer.
- Predicate pushdown is demonstrated with DuckDB `EXPLAIN ANALYZE` on a Hive-partitioned scan and on the same files laid out without partition directories. The partitioned scan reports `Scanning Files`. The unpartitioned scan reports `Total Files Read` for every file. See `python -m dataplatform.lake.prune`.

## Schema evolution

Additive columns are allowed. A compaction whose output drops or renames a column that the previous manifest listed fails before the new files replace the partition. Renames go through a new mart `run_id`, not an in-place rename of a curated column.

## Writes

Landing objects are not updated in place. A compacted partition is written under `curated/_tmp/<run_id>/` and moved into `curated/table=<table>/date=<date>/` only after the file-size and schema gates pass. The manifest is written after that move and records `run_id`, the column list, and each partition's file list and byte sizes. A mart is reproduced by reading the manifest's file list, not by scanning whatever happens to sit in the prefix.

## Erasure

Retention and erasure cover `raw/`, `landing/`, both `curated/` prefixes, and `marts/`. A file that does not contain the subject key is left as it is.
