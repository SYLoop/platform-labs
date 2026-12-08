# Hadoop concepts on this stack

The Capgemini wording asks for the Hadoop ecosystem (Hive, Parquet, HDFS). This platform implements those concepts on the stack it already runs. It does not run a Hadoop cluster.

| Hadoop component | What this platform runs | Why |
|---|---|---|
| HDFS | MinIO, S3-compatible object storage, bucket `rtdp-lake`. A lab run can use the same prefixes on a local filesystem when MinIO is not started. | The lake's durability is the object store. A second distributed filesystem would add a storage system and no capability the jobs use. |
| Hive / Hive Metastore | Hive-style partition keys (`table`, `date`, `hour`, `run_id`) documented in `LAKE-LAYOUT.md`, plus `catalog/classification.yaml` (table, columns, class, owner role) and the compaction snapshot manifest. dbt is the modeling layer. | The catalog the jobs consult is the classification file and the manifest, not a HiveServer. |
| MapReduce | Apache Spark. The compaction job is `batch-processing/jobs/compact_lake.py` (PySpark). The existing batch mart is `batch-processing/jobs/mart_daily_revenue.py` (PySpark). There is no Scala source in this amendment. | Spark is the MapReduce successor this stack already uses for batch. |
| YARN | Kubernetes: the spark-operator, the Flink Kubernetes operator, and Airflow's KubernetesExecutor, in namespace `rtdp-processing`. | Scheduling is the cluster the platform already deploys with Argo CD. |

## What is not run

- HDFS is not run.
- HiveServer2 is not run.
- YARN is not run.
- No Hadoop distribution is installed.

The claim this note supports is that the Hadoop concepts above are implemented on MinIO, Hive-style Parquet, Spark, and Kubernetes. It is not a claim that a Hadoop cluster was operated.

Parquet is the lake format in every zone in `LAKE-LAYOUT.md`.
