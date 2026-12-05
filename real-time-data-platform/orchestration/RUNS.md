# Orchestration runs: scheduled, retry, backfill and gate failure

Side project. Every run below was executed on 2026-12-05 UTC (2026-12-04 evening CST) by
Airflow 3.2.2 (Helm chart 1.22.0, **KubernetesExecutor**) in the `rtdp-processing`
namespace of the k3s-in-docker cluster, deployed by Argo CD (`rtdp-airflow` app).
Each task runs as a KubernetesPodOperator pod using the RTDP app image. Task logs are
written by Airflow remote logging to `s3://rtdp-evidence/airflow-logs/` (shared MinIO)
and copied into `docs/evidence/orchestration/` with:

```bash
export KUBECONFIG=~/.kube/platform-labs.yaml S3_ENDPOINT=http://localhost:9000 S3_ACCESS_KEY=rtdp-pipeline S3_SECRET_KEY=...
python orchestration/scripts/export_evidence.py <label> <dag_id> <run_id> [...]
```

`runs.json` in each evidence folder holds the run and task-instance records returned by
the Airflow CLI; the `*.log` files are the untouched remote task logs (JSON lines).

Shorthand used below: `S="kubectl -n rtdp-processing exec deploy/airflow-scheduler -c scheduler --"`.

## 1. All three DAGs green on schedule

| DAG | Schedule | Run ID | State | Tasks |
|---|---|---|---|---|
| `lake_ingest_dag` | `@daily` | `scheduled__2026-12-05T00:00:00+00:00` | success | curate |
| `dbt_batch_dag` | `*/30 * * * *` | `scheduled__2026-12-05T02:00:00+00:00` | success | refresh_raw → dbt_run → dbt_test → publish |
| `retention_dag` | `@daily` | `scheduled__2026-12-05T00:00:00+00:00` | success | apply_retention |

Evidence: `docs/evidence/orchestration/scheduled-green/` (runs.json and 6 task logs).
The `lake_ingest_dag` run succeeded on attempt 4. Its first three attempts failed before
the fix in commit `f0651af`: the API server was crash-looping (auth-manager
misconfiguration), so the workers could not reach the execution API. After the fix the
run was cleared and succeeded.

To save resources, `dbt_batch_dag` (every 30 minutes) is **paused** between
demonstrations (`$S airflow dags pause dbt_batch_dag`). It was unpaused only for the
scheduled run above and for the gate-failure demonstration.

## 2. Retry

`lake_ingest_dag` has `retries=2`, a 20 s `retry_delay` and exponential backoff. The
`curate` task passes `--fail-on-try {{ dag_run.conf.fail_on_try }}`, which makes the
job exit 75 on the chosen attempt.

```bash
$S airflow dags trigger lake_ingest_dag --run-id demo_retry_2026-12-03 \
   --logical-date 2026-12-03T00:00:00+00:00 -c '{"fail_on_try": 1}'
```

| Attempt | Pod | Result (log line) |
|---|---|---|
| 1 (started 02:10:50 UTC) | `curate-mxktckgz` | `injected transient failure on try 1 (retry demonstration)` → `Task failed with exception`, OpenLineage `FAIL` event emitted |
| 2 (started 02:11:33 UTC) | `curate-11m1mdlk` | curated 2026-12-03: customers 22, orders 457, payments rows/checksums in the log; run **success** at 02:11:43 |

Run `demo_retry_2026-12-03`: success, 60 s end to end. Evidence:
`docs/evidence/orchestration/retry/` (`…attempt=1.log`, `…attempt=2.log`, runs.json).

## 3. Backfill (7 historical days) and idempotent re-run

```bash
$S airflow backfill create --dag-id lake_ingest_dag --from-date 2026-11-24 --to-date 2026-11-30 --max-active-runs 4
```

This created 7 `backfill__2026-11-2{4..9,30}` runs. They ran 4 at a time and all 7 were
**success** between 02:11:38 and 02:12:16 UTC (37 s for the whole week). Each run wrote
`s3://rtdp-lake/curated/<table>/date=D/data.parquet` and the manifest
`curated/_manifests/date=D.json`.

Idempotency: one day was re-run in place:

```bash
$S airflow backfill create --dag-id lake_ingest_dag --from-date 2026-11-27 --to-date 2026-11-27 --reprocess-behavior completed
```

Run `backfill__2026-11-27T00:00:00+00:00` ran again as attempt 2 (02:13:28 → 02:13:47 UTC).
The manifest was rewritten (LastModified 02:13:42 UTC) **byte-identical** to the first
run (`diff` empty):

| Table | Rows | Checksum (`bit_xor(hash(row))`) |
|---|---|---|
| customers | 24 | 16749220018309471698 |
| orders | 410 | 3534941284418468006 |
| payments | 410 | 10078842391945790229 |

Evidence: `docs/evidence/orchestration/backfill/` (runs.json, 8 task logs including both
11-27 attempts, `manifest-2026-11-27-first.json`, `manifest-2026-11-27-rerun.json`).

## 4. Quality gate failure blocks publish

`dbt_test` (`retries=0`) is the quality gate. `publish` only runs if it passes, and it
rewrites the per-role serving DuckDB files in `s3://rtdp-warehouse/serving/<role>/`.

1. Recorded the serving objects (`serving-before.json`).
2. Injected one orphan payment (payment_id 99999901 → order_id 99999901, which does not
   exist) into the landing zone as
   `raw/payments/date=2026-12-05/payments-p0-gatedemo-orphan.parquet` (file kept as
   `injected-orphan-payment.parquet`).
3. `$S airflow dags unpause dbt_batch_dag && $S airflow dags trigger dbt_batch_dag --run-id demo_gate_failure`

Result for run `demo_gate_failure` (state **failed**): refresh_raw success, dbt_run
success, **dbt_test failed**, **publish upstream_failed**. From the dbt_test log:

```
24 of 28 FAIL 1 relationships_stg_payments_order_id__order_id__ref_stg_orders_
 9 of 28 FAIL 1 assert_revenue_reconciles_with_payments
Done. PASS=26 WARN=0 ERROR=2 SKIP=0 NO-OP=0 REUSED=0 TOTAL=28
```

The serving files were untouched: `serving-after-gate-failure.json` is identical to
`serving-before.json` (same ETags and LastModified 02:07:27 UTC for admin, analyst and reader).

4. Removed the orphan file and triggered `demo_gate_recovered`. State **success**,
   dbt_test `PASS=28 WARN=0 ERROR=0 TOTAL=28`, and publish rewrote all three serving files
   (new ETags in `serving-after-recovery.json`).
5. `$S airflow dags pause dbt_batch_dag`

Evidence: `docs/evidence/orchestration/gate-failure/`.

## Lineage

Every task emits OpenLineage events to Marquez: the Airflow provider through the http
transport, and the `lake_ingest` job, which sends child-run events that carry the
Airflow `ParentRunFacet`. See `docs/evidence/lineage/` for the Marquez API exports.
