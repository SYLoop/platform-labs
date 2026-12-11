# BUILD-REPORT — reverse ETL, Parquet lake, lakehouse

Amendment: `docs/design-realtime-data-platform-amendment-reverse-etl-lakehouse.md`.
This extends the existing Real-Time Data Platform. It does not replace phases 1–7.

Command that produced the numbers below, from `real-time-data-platform/`:

```sh
SOURCE_DSN=postgresql://rtdp_lab@/commerce \
JAVA_HOME=/usr/lib/jvm/java-21-openjdk-amd64 \
python3 scripts/amendment_evidence.py
```

Exit code 0. PostgreSQL 16 was local. The DSN has no password (`rtdp_lab` is trust on the local socket). The lake was a directory, `/tmp/rtdp-amendment`, not MinIO. Raw output: `docs/evidence/amendment/`.

Unit tests, same tree, after the evidence run:

```sh
python3 -m pytest -q tests
```

`39 passed` in 1.19s. `dbt parse --project-dir dbt --profiles-dir dbt` exited 0 (dbt 1.12.8, duckdb adapter 1.11.1). `kubectl kustomize deploy/targets/k3s-in-docker | kubeconform -strict -summary` reported `Valid: 26, Invalid: 0, Errors: 0, Skipped: 0`.

## Acceptance criteria

| Criterion | Result | Command and measured output |
|---|---|---|
| One mart written back to product PostgreSQL; the product API serves it; dry-run and apply row counts match | Verified | The command above. Dry-run `sync-20261208T030024Z-dd3885c0`: read 4, inserted 3, updated 0, skipped 0, quarantined 1, `writes_applied` false. Apply `sync-20261208T030024Z-544a0ae4`: the same counts, `writes_applied` true. `GET /v1/accounts/1/activation` on `127.0.0.1:18011` returned HTTP 200, `source` `product.account_risk`, `risk_flag` `high`, `lifetime_captured` `40.00`, `mart_run_id` `dbt-evidence-1`. |
| Re-run with no mart change writes zero rows | Verified | Same command. Re-apply `sync-20261208T030024Z-d787ba10`: read 4, inserted 0, updated 0, skipped 4, quarantined 0. |
| PII reclassification fails the sync and does not write | Verified | Same command, with a copy of the catalog that sets `mart_customer_risk.risk_flag` to `pii`. Run `sync-20261208T030024Z-5e8eaa12` status `failed`, reason `risk_flag: class pii is not in allow_classes ['financial', 'public']`, inserted 0. The three `account_risk` content hashes were unchanged. |
| Marquez shows one column from source table through the warehouse mart to the product table | Not run | See below. |
| DuckDB `EXPLAIN` partitioned vs unpartitioned, with scanned-file counts | Verified | Same command. Partitioned `EXPLAIN ANALYZE`: `Scanning Files: 2/8`, `Total Files Read: 2`, 100 rows, data read 2.1 kB. Flat copy of the same eight files: `Total Files Read: 8`, 100 rows, data read 8.4 kB. Text: `docs/evidence/amendment/prune-explain.txt`. |
| Erasure of one synthetic subject leaves zero rows in source, lake, and warehouse | Verified | Same command, `run_local` for subject 1, request `REQ-AMENDMENT-1`, run `erasure-20261208T030049Z-b2700e`, `verified` true. Remaining 0 in `shop.customers`, `shop.orders`, `shop.payments`, filesystem parquet `customer_id`, filesystem parquet `order_id`, and `marts.mart_customer_risk`. Customer 2 remained: source 1, lake `customer_id` 5, lake `order_id` 200 count 1, warehouse 1. |
| Hadoop mapping note states what is not run and why | Verified | `lake/HADOOP-MAPPING.md` says HDFS, HiveServer2, and YARN are not run, and why each counterpart is MinIO, Hive-style partitions plus the classification catalog, Spark, and Kubernetes. |

## Compaction (PySpark)

`batch-processing/jobs/compact_lake.py`, Spark 4.0.1, `local[2]`, run `compact-evidence-1`. Landing rows in 505, curated rows out 502 (payment 2's latest change was a delete). Two files, 4892 bytes and 3382 bytes. `over_max` empty, `pass` true. Both are under the 128 MB target because the partitions are small. The gate does not pad them.

A second run, `compact-evidence-add`, added column `note` and exited 0 (503 rows out, files 5124, 3605, and 3638 bytes). A third run whose landing dropped `status` and `note` exited 2 with `refusing in-place drop or rename of: status, note`. Manifest names were unchanged: `compact-evidence-1.json`, `compact-evidence-add.json`.

Parquet footer on the 501-row `date=2026-12-01` file after the additive run: compression `ZSTD`, `status.dictionary_pages` true, `method.dictionary_pages` true, one row group, `row_group_bytes` 8820, file 5124 bytes. `parquet.block.size` was set to 134217728. The measured row group is 8820 bytes because the partition is not 128 MB.

## Scala

No Scala job was written. The compaction job and the existing `mart_daily_revenue` job are PySpark. A Scala port of the compaction job is a gap.

## What was not run

- **Marquez.** Docker is not available on this host. `https://github.com/MarquezProject/marquez/releases/download/0.51.1/marquez-0.51.1.tar.gz` returned HTTP 404, and `https://repo1.maven.org/maven2/io/github/marquezproject/marquez-api/0.51.1/marquez-api-0.51.1.jar` returned HTTP 404. OpenLineage events for `warehouse.build.mart_customer_risk` (column `risk_flag` aggregated from `commerce.shop.payments.risk_score`) and `reverse-etl.mart_customer_risk` (column `risk_flag` identity from `warehouse.marts.mart_customer_risk` to `product.account_risk`) were written to `docs/evidence/amendment/lineage-events.json`. They were not posted. `OPENLINEAGE_URL` was unset. The summary field is `marquez.posted: false`.
- **MinIO / s3a compaction.** The job can upload a staged tree to `s3a://` (`upload_partitions`). This run did not start MinIO and did not pass an `s3a://` path. The lake was the local filesystem, which the amendment allows as the stand-in. The daily DAG task `compact` is wired to `s3a://rtdp-lake/landing` and `s3a://rtdp-lake/raw`, and that cluster path was not executed.
- **CDC wait inside erasure.** `python -m dataplatform.governance.erasure` without `--lake-root` waits for Debezium and rewrites MinIO. Kafka, Debezium, and MinIO were not running. The verified erasure is `run_local` on the filesystem lake. `ops.rewrite_lake` now scans `raw/`, `landing/`, both `curated/` prefixes, and `marts/` when MinIO is the lake; that MinIO path was not executed here.
- **128–256 MB compacted files.** Not produced. Largest curated file in the additive run was 5124 bytes.
- **Tens of millions of rows.** Not produced. Compaction input was 505 landing rows. The amendment's scale sentence is not claimed.
- **Snowflake phase 2.** Still gated on an account. This amendment does not change that. (Update 2026-12-11: run on a Snowflake trial account — Tofu apply, change-log load, masking and tags, dbt build 33/33, reverse ETL from the Snowflake mart; see `snowflake/README.md` and `snowflake/evidence/`.)
- **Iceberg.** Not adopted. `lake/ICEBERG-NOTE.md` records the decision. No Iceberg dependency was added.
