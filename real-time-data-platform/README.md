# Real-Time Data Platform

Side project in [platform-labs](../README.md). It captures changes from a
transactional PostgreSQL database with Debezium, streams them through
Kafka into a parquet lake on MinIO, and models them with dbt in a DuckDB
warehouse. OpenLineage reports every hop to Marquez. Governance is driven
by classification: one catalog file generates the masking, access,
retention and erasure enforcement, and every retention or erasure run
emits evidence an auditor can check. A FastAPI service serves warehouse
marts back to a product surface, with the caller's role applied.

Phase 1 runs end to end on open-source components and the shared
services. Phase 2 (Snowflake) is code-complete but **gated on a Snowflake
account**; see [`snowflake/README.md`](snowflake/README.md).

```
shared Postgres (commerce.shop.*)            shared MinIO
   │ WAL (pgoutput, publication rtdp_cdc)       ▲  s3://rtdp-lake/raw/<table>/date=…/*.parquet
   ▼                                            │  (change log: row + _op/_lsn/_tx_id/_source_ts_ms)
Debezium (Kafka Connect) ──► Kafka (KRaft) ──► lake sink (micro-batch 500 ms, commit after upload)
   │  Avro, schemas in Apicurio                 │
   └──────────── OpenLineage ───► Marquez ◄─────┤
                                                ▼
                     DuckDB warehouse: raw.* views over the lake ─► dbt staging (current state) ─► marts
                                                │      governed views gov_<role>.* generated from
                                                │      catalog/classification.yaml
                                                ▼
                     serving/<role>/warehouse.duckdb on MinIO (per-role credential) ─► read API
```

## Layout

```
real-time-data-platform/
├── dataplatform/               one Python package, one image
│   ├── bootstrap.py            project footprint on the shared services (dbs, roles, publication, buckets, MinIO users)
│   ├── source/                 commerce schema + seeded generator (seed / stream / age / fingerprint)
│   ├── cdc/register.py         Debezium connector registration (connectors/*.json)
│   ├── sink/                   Kafka -> parquet lake sink, Apicurio Avro decoding
│   ├── warehouse/duck.py       DuckDB over the lake (raw.* views)
│   ├── governance/             catalog, enforce (views, serving files, Snowflake SQL), retention, erasure, masking proof
│   ├── api/main.py             read API
│   ├── bench/cdc_lag.py        commit -> warehouse-visible lag benchmark
│   ├── lineage.py              OpenLineage events for this project's jobs
│   └── lineage_export.py       column lineage export from Marquez
├── catalog/classification.yaml the governance source of truth
├── dbt/                        staging + marts + tests; targets duckdb (default) and snowflake
├── connect/                    Kafka Connect image: Debezium 3.7 + OpenLineage integration
├── connectors/                 connector config (secrets via ${env:...} config provider)
├── deploy/k8s, deploy/targets  Argo CD-synced manifests (CI bumps image tags in deploy/k8s)
├── infra/tofu/snowflake        phase 2 account objects (validated, not applied)
├── snowflake/                  phase 2 gate: sink config, generated masking policies, unblock steps
├── scripts/local.sh            local stack on top of shared-services
├── scripts/evidence.sh         fresh-seed evidence run -> docs/evidence/
├── tests/                      unit tests (no services needed)
├── orchestration/              Airflow DAGs (lake_ingest, dbt_batch, retention), Helm values, RUNS.md
├── stream-processing/          Flink job (Java), FlinkDeployment, scale-test harness, SCALE-TEST.md
├── batch-processing/           Spark jobs (PySpark), image, SparkApplication runner, SCALE-REPORT.md
├── processing/                 processing-layer workloads (bridge, bootstrap, PVC) + per-target overlays
└── docs/                       results + raw evidence
```

## Design decisions

- **Shared services, not copies.** The source database, the Marquez
  metadata store and the Apicurio registry storage are databases in the
  shared PostgreSQL. The lake, the serving files and the evidence are
  buckets in the shared MinIO. Kafka is the only stateful service the
  project runs itself, following the Real-Time Decisioning Platform. The
  shared Postgres now starts with `wal_level=logical`, which is a superset
  of the previous `replica` level.
- **Lake = change log, warehouse = current state.** The sink appends every
  change event; dbt staging rebuilds current state with the latest change
  per key, ordered by LSN and then Kafka offset, and drops deletes. Sink
  delivery is at least once (offsets are committed after the upload), and
  that ordering makes replays harmless.
- **Access control is physical.** DuckDB has no users or grants. Governed
  views are generated per role, then materialized into one DuckDB file per
  role under `serving/<role>/`. MinIO policies let each role's credential
  read only its own prefix, and the API reads each role's file with that
  role's credential. A reader request therefore cannot reach unmasked
  data, even through a query bug. In phase 2, Snowflake enforces the same
  rules natively with roles and masking policies generated from the same
  catalog.
- **Retention and erasure cover every store.** The source transaction
  comes first. The job then waits until CDC has landed exactly that
  transaction (`_tx_id`) in the lake and rewrites the affected lake files.
  For deleted keys it drops every change record; for anonymized keys it
  drops the records older than the anonymizing change. It then rebuilds
  the warehouse and serving files, verifies each store, and writes a
  JSON + markdown report (S3 and `docs/evidence/`). Kafka keeps change
  records for 7 days (`retention.ms`); the reports state that limit
  instead of hiding it.
- **Lineage joins across producers.** Debezium reports
  postgres table → topic. The sink reports topic → lake with column
  lineage. Warehouse registration reports lake → `raw.*`, and dbt-ol
  reports `raw.*` → staging → marts. All four use the same OpenLineage
  dataset names, so Marquez shows one graph.

## Run locally

```sh
infra/local/shared-services.sh up                     # once: the shared stack
cd real-time-data-platform
HOST_GATEWAY=1 scripts/evidence.sh                    # fresh seed -> every acceptance criterion -> docs/evidence/
# or step by step:
scripts/local.sh up                                   # kafka, apicurio, connect, marquez, sink
scripts/local.sh run python -m dataplatform.source.generator seed
scripts/local.sh run sh -c "python -m dataplatform.warehouse.duck init && cd /app/dbt && dbt-ol build"
scripts/local.sh run python -m dataplatform.governance.enforce publish
scripts/local.sh api && curl -H "X-API-Key: <reader key>" localhost:18010/v1/daily-revenue
```

`HOST_GATEWAY=1` is for hosts where containers on user-defined Docker
networks cannot reach each other; see `docker-compose.host-gateway.yml`.
Secrets are generated into `~/.config/platform-labs/real-time-data-platform.env`
(mode 600, outside the repo).

## Deploy (GitOps)

On a push to `main`, CI runs unit tests, `dbt parse`, a drift check of the
generated Snowflake SQL against the catalog, `tofu validate`, and a
render + kubeconform of every target. It then builds the app and Connect
images, pushes them to GHCR and bumps the tags in `deploy/k8s`. Argo CD
syncs `deploy/targets/<target>` through
`infra/argocd/real-time-data-platform-root.yaml`. The Secret
`real-time-data-platform-secrets` is created out of band: by
`infra/local/cluster.sh apply real-time-data-platform` locally, or by
Ansible from `RTDP_SECRETS_ENV_FILE` on a server. Its keys are
`admin-pg-dsn`, `minio-root-user`, `minio-root-password`,
`commerce-db-password`, `debezium-db-password`, `marquez-db-password`,
`registry-db-password`, `pipeline-s3-secret`, `governance-hash-salt`,
`serving-{admin,analyst,reader}-secret` and `api-keys`.

## Batch & stream processing (side project extension)

A compute layer on top of the same substrate, in namespace `rtdp-processing`. It reuses
the shared PostgreSQL (Airflow metadata DB), the shared MinIO (Airflow logs, Flink state,
Spark data) and the platform's Kafka, Apicurio and Marquez, and bundles none of them.

- **Airflow 3.2 (Helm chart 1.22, KubernetesExecutor)**, every task a KubernetesPodOperator
  pod running the platform image. `lake_ingest_dag` (daily, curated layer by business
  date, idempotent manifest) → `dbt_batch_dag` (refresh → dbt run → **dbt test as the
  quality gate** → publish) → `retention_dag`. The retry, 7-day backfill and gate-failure
  demonstrations, with run IDs and logs, are in [`orchestration/RUNS.md`](orchestration/RUNS.md).
- **Flink 2.2 (Kubernetes Operator 1.16)**: 1-minute payment aggregates over the Debezium
  topic. Event time with watermarks and allowed lateness, a transactional exactly-once
  Kafka sink, checkpoints and savepoints on MinIO, and OpenLineage events to Marquez.
  Throughput at p=1/2/4, a TaskManager-kill exactly-once check, latency and a savepoint
  restore: [`stream-processing/SCALE-TEST.md`](stream-processing/SCALE-TEST.md).
- **Spark 4.0 (kubeflow spark-operator 2.6)**: `mart_daily_revenue` over a seeded
  47.2M-row change log, with executor and shuffle tuning, and an exact match against the
  same dbt model: [`batch-processing/SCALE-REPORT.md`](batch-processing/SCALE-REPORT.md).
- **Lineage**: Airflow tasks (and dbt runs as their children), the curate jobs and the
  Flink job appear in the same Marquez graph as CDC and dbt:
  [`docs/evidence/lineage/`](docs/evidence/lineage/README.md).

**GitOps / IaC.** The three operators are Argo CD Applications rendered from their Helm
charts (`infra/argocd/real-time-data-platform/processing-operators.yaml`, an
ApplicationSet over clusters × charts in the AppProject `rtdp-processing`).
`processing-workloads.yaml` syncs `processing/targets/<target>`:

- **k3s-in-docker:** reaches the compose substrate through a socat bridge.
- **k3s-host:** reaches the in-cluster substrate and the shared services on the host.

CI checks the processing layer: DAG files compile, the Flink jar builds with Maven, the
kustomize targets and all three Helm charts render and pass kubeconform. CI then builds and
pushes the Flink and Spark job images and bumps the Airflow task image and the k3s-host
job-image tags. **OpenTofu is not used for this layer:** it creates no cloud or account
resources. The Airflow database and role are created by an Argo sync-hook Job on the
shared Postgres, and no new MinIO buckets or users are added.

Out-of-band Secrets in `rtdp-processing` (never in git):

- **Locally:** created by `infra/local/cluster.sh processing`.
- **On a server:** created by Ansible (`infra/ansible/tasks/sideprojects.yml`) from the
  KEY=value file named by `RTDP_PROCESSING_SECRETS_ENV_FILE`. It needs the keys
  `admin-pg-dsn`, `airflow-db-password`, `commerce-db-password`, `pipeline-s3-secret`,
  `governance-hash-salt`, `airflow-conn-lake-s3`, `airflow-metadata-connection`,
  `fernet-key`, `api-secret-key` and `jwt-secret`.

**Run it locally:**

1. `infra/local/cluster.sh up` (k3s-in-docker with Argo CD).
2. `infra/local/cluster.sh processing`.
3. Build and import the job images: `cluster.sh import ghcr.io/yansigit/rtdp-flink-job:dev`
   and `cluster.sh import ghcr.io/yansigit/rtdp-spark-job:dev`.
4. Unpause the DAGs:
   `kubectl -n rtdp-processing exec deploy/airflow-scheduler -c scheduler -- airflow dags unpause <dag>`.

The Airflow UI and API have no ingress; reach them with `kubectl port-forward`.

## Reverse ETL and the Parquet lakehouse

An amendment, not a second platform. The layout is `lake/LAKE-LAYOUT.md`.
`lake_ingest_dag` still curates `curated/<table>/date=`, then runs the PySpark
compaction job (`batch-processing/jobs/compact_lake.py`) into
`curated/table=<table>/date=`. dbt publish also copies marts to
`marts/<mart>/run_id=<id>/`. Reverse ETL
(`python -m dataplatform.reverse_etl`) upserts `mart_customer_risk` into
`product.account_risk`, which `GET /v1/accounts/{id}/activation` serves.
The Hadoop mapping and the Iceberg decision are `lake/HADOOP-MAPPING.md` and
`lake/ICEBERG-NOTE.md`. Measured runs: `BUILD-REPORT.md`.

## Results

Measured on the verification host; see [`docs/README.md`](docs/README.md)
for the numbers and the raw evidence.
