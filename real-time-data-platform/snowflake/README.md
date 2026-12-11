# Phase 2: Snowflake warehouse (GATED)

Status: **run on a Snowflake trial account on 2026-12-11** (Enterprise
trial, AWS ca-central-1). What ran and what did not is below; command
output is in [`evidence/`](evidence/). The trial objects were left in
place (warehouse suspended, 10-credit resource monitor).

## Run on 2026-12-11

| Step | Command | Result |
|---|---|---|
| Account objects | `tofu apply` in `../infra/tofu/snowflake` (password auth for the trial's bootstrap user via `TF_VAR_admin_password`) | 70 resources: `RTDP_WH` (XSMALL, auto-suspend 60 s, resource monitor `RTDP_MONITOR` 10 credits), database `RTDP`, 4 schemas, 7 roles, grants (`evidence/tofu-apply.txt`) |
| Load | `python -m dataplatform.warehouse.snowflake_load` as `RTDP_LOADER` | Seeded change log (same generator as phase 1) written to parquet, `PUT` to table stages, `COPY INTO RAW.*` with `MATCH_BY_COLUMN_NAME`: customers 2,000 `r`; orders 20,000 `r` + 608 `u` + 20 `d`; payments 20,000 `r` + 20 `d` (`evidence/load.txt`) |
| Masking + tags | `generated/governance.sql` as `RTDP_GOVERNANCE` | 35/35 statements; policies on EMAIL / FULL_NAME / PHONE / CARD_LAST4, classification tags on every column (`evidence/governance.txt`) |
| Marts | `DBT_TARGET=snowflake_password dbt build` as `RTDP_TRANSFORMER` | PASS=33 ERROR=0: 3 staging views, `mart_customer_risk` 2,000 rows, `mart_daily_revenue` 358 rows, 28 tests incl. no-deleted-keys and revenue reconciliation (`evidence/dbt-build.txt`) |
| Access + masking proof | queries per role | ADMIN clear, ANALYST hashed (`h_…`), READER partial (`m***@example.com`, `****`); READER refused on RAW, ACTIVATION refused on STAGING (`evidence/masking-proof.txt`) |
| Reverse ETL | `MART_SOURCE=snowflake python -m dataplatform.reverse_etl dry-run / apply / apply` as `RTDP_ACTIVATION` into a throwaway Postgres | 2,000 inserted, re-run skipped unchanged, reader role refused; target has no PII columns (`evidence/reverse-etl.txt`) |
| Cost | `SHOW RESOURCE MONITORS` | 0.18 credits used of 10; warehouse suspended (`evidence/credits.txt`) |

What the real run changed in the code:

- The module's grants were too thin to run anything (no database/schema
  USAGE, no create rights for loader/transformer, no APPLY rights for
  governance, roles not granted to anyone). Added, plus `RTDP_ACTIVATION`
  for reverse ETL and the resource monitor.
- `count(*) filter (where …)` in both marts is DuckDB/Postgres-only;
  rewritten as `count(case when … then 1 end)` (same result on DuckDB).
- Snowflake trial users default to `DEFAULT_SECONDARY_ROLES = ('ALL')`.
  With that, every session also carried ACCOUNTADMIN: masking policies saw
  `IS_ROLE_IN_SESSION('RTDP_ADMIN')` as true, every role read clear PII,
  and READER could read RAW. Fixed per session (`USE SECONDARY ROLES
  NONE` in the loader, the reverse-ETL source and a Snowflake-only dbt
  pre-hook), not by changing the user.
- A reload with `CREATE OR REPLACE TABLE` silently dropped the masking
  policies; the loader now uses `CREATE TABLE IF NOT EXISTS` + `TRUNCATE`.
- Because dbt builds as RTDP_TRANSFORMER, the PII columns copied into
  `mart_customer_risk` are stored already masked (`m***@…`), even for
  ADMIN. Reverse ETL does not sync those columns.

Not done: the Kafka Connect Snowpipe Streaming sink (needs the full CDC
stack; the load above is a batch load of the same change-log shape),
key-pair auth for a service user (the run used the trial's bootstrap
user with secondary roles off), OpenLineage events for the Snowflake
source.

## What is here

| Piece | File | Status |
|---|---|---|
| Account objects: warehouse `RTDP_WH`, database `RTDP`, schemas RAW/STAGING/MARTS/GOVERNANCE, roles admin/analyst/reader/loader/transformer/governance/activation, grants, resource monitor | `../infra/tofu/snowflake/` | applied 2026-12-11 |
| CDC into Snowflake: Kafka Connect Snowflake sink (Snowpipe Streaming) from the same Debezium topics | `commerce-snowflake-sink.json` | not registered |
| Masking policies + classification tags generated from `catalog/classification.yaml` (the same source as the DuckDB views) | `generated/governance.sql` | applied 2026-12-11; regenerate with `python -m dataplatform.governance.enforce snowflake` |
| dbt targets `snowflake` (key pair) and `snowflake_password` (same models as DuckDB) | `../dbt/profiles.yml` | `snowflake_password` built 2026-12-11 |

## Unblock: exact steps (owner)

1. Create a Snowflake trial account at https://signup.snowflake.com/
   (Standard edition, any AWS region). Note the account URL
   `https://<org>-<account>.snowflakecomputing.com`.
2. Create a key pair for the bootstrap user and register its public key:
   `openssl genrsa 2048 | openssl pkcs8 -topk8 -nocrypt -out rtdp_admin.p8`,
   then in a Snowflake worksheet:
   `ALTER USER <your user> SET RSA_PUBLIC_KEY='<public key body>';`
3. Hand the agent `organization_name`, `account_name` and the user name,
   and keep `rtdp_admin.p8` on the box outside the repo. That is the only
   hand-off needed.

The agent then runs `tofu apply` in `infra/tofu/snowflake` (with
`TF_VAR_admin_private_key` from the file), applies
`generated/governance.sql`, adds the Snowflake connector jar to the
Connect image, registers `commerce-snowflake-sink.json`, and runs
`DBT_TARGET=snowflake dbt build`. It then re-measures the acceptance
criteria against Snowflake.
