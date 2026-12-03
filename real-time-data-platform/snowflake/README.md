# Phase 2: Snowflake warehouse (GATED)

Status: **code ready, not connected.** Phase 2 needs a Snowflake account,
which only the owner can create. Phases 1 to 6 (CDC, lake, DuckDB
warehouse, dbt, lineage, governance, read API, GitOps) run without it.
Nothing in this directory has been applied or connected.

## What is here

| Piece | File | Status |
|---|---|---|
| Account objects: warehouse `RTDP_WH`, database `RTDP`, schemas RAW/STAGING/MARTS/GOVERNANCE, roles admin/analyst/reader/loader/transformer/governance | `../infra/tofu/snowflake/` | `tofu fmt` + `tofu validate` pass offline; never applied |
| CDC into Snowflake: Kafka Connect Snowflake sink (Snowpipe Streaming) from the same Debezium topics | `commerce-snowflake-sink.json` | not registered |
| Masking policies + classification tags generated from `catalog/classification.yaml` (the same source as the DuckDB views) | `generated/governance.sql` | generated, not applied; regenerate with `python -m dataplatform.governance.enforce snowflake` |
| dbt target `snowflake` (same models as DuckDB) | `../dbt/profiles.yml` | needs `pip install dbt-snowflake` |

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
