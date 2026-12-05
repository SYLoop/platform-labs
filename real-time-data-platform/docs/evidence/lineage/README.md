# Lineage evidence: Airflow and Flink in the platform's Marquez

Exported from the existing Marquez 0.51.1 API (`http://<host>:5000/api/v1`) on 2026-12-05 UTC.
Namespace for jobs: `real-time-data-platform`.

| File | What it shows |
|---|---|
| `marquez-jobs.json` | All 40 jobs. Airflow DAG/task jobs (`lake_ingest_dag`, `lake_ingest_dag.curate`, `dbt_batch_dag.{refresh_raw,dbt_run,dbt_test,publish}`, `retention_dag.apply_retention`, emitted by the Airflow OpenLineage provider over the http transport), the Flink job `flink.payments-window-agg` (type STREAM, state RUNNING, input `commerce.shop.payments`, output `rtdp.agg.payments_1m`), the Debezium CDC job `commerce.0`, the lake sinks and the dbt models |
| `marquez-lineage-graph-from-flink-job.json` | `GET /lineage?nodeId=job:real-time-data-platform:flink.payments-window-agg&depth=10`: **one connected graph of 57 nodes** that contains the Flink job and its output topic next to the CDC topics, the lake (`raw/*`), the Airflow-orchestrated curated layer (`curated/*`), and the dbt staging and mart models |
| `marquez-lineage-graph-from-dbt-mart.json` | The same 57-node graph reached from the dbt `mart_daily_revenue` job |
| `marquez-runs-dbt_batch_dag.dbt_run.dbt-run.json` | dbt runs started by Airflow carry a `parent` run facet pointing at the Airflow task run `dbt_batch_dag.dbt_run` (`dbt-ol` gets `OPENLINEAGE_PARENT_ID` from the DAG) |
| `marquez-runs-lake_ingest.curate.<table>.json` | The `lake_ingest` child jobs (parent `lake_ingest_dag.curate`). The 02:13 UTC run shows the bug found here: all three tables' events shared one run id, so Marquez merged them into one run. The fixed run (`lineage_check_2026-11-23`, 03:49 UTC) has one run per table, each with exactly its own input (`raw/<table>`) and output (`curated/<table>`) |

Reproduce, for example: `curl -s "http://172.17.0.1:5000/api/v1/lineage?nodeId=job:real-time-data-platform:flink.payments-window-agg&depth=10"`.
