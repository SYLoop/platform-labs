# Reverse ETL runbook

The sync reads `marts.mart_customer_risk` and upserts `product.account_risk`.
The service role is `activation` (`REVERSE_ETL_ROLE`). The reader role is refused.
`product` is outside the CDC publication `rtdp_cdc`, so these writes do not
flow back into the lake.

Commands:

```sh
python -m dataplatform.reverse_etl dry-run --mart-run-id <dbt run id>
python -m dataplatform.reverse_etl apply --mart-run-id <dbt run id>
```

`SOURCE_DSN` is the service role's connection string, from the environment or
a file the process loads. It is not passed as a command-line argument.

## Sync failure

A catalog refusal (a mapped column reclassified to a class outside
`allow_classes`, or `REVERSE_ETL_ROLE=reader`) returns before any upsert.
`product.account_risk` keeps the previous rows. `product.sync_run.status` is
`failed` and `reason` names the column. Fix the catalog or the column list,
then run `apply` again.

A database error on one row rolls that row back to a savepoint and inserts
`product.sync_quarantine`. The rest of the batch commits. The run stays
`ok` and lists the rejected keys.

## Quarantine replay

Quarantine rows are history. They are not retried inside the same run.
Correct the mart (the evidence case is `risk_flag` outside `none`, `watch`,
and `high`), then `apply` again. A row whose content hash is unchanged is
skipped. A corrected hash is updated.

## Rollback of a bad sync

The mart zone keeps one directory per dbt run id:
`marts/<mart>/run_id=<id>/data.parquet`.

Load the previous run's parquet into the warehouse mart (or point
`MART_DUCKDB` at a warehouse file built from that run) and `apply` with that
run id. The sync upserts by `customer_id`. Rows whose hash differs are
updated; rows whose hash matches are skipped. There is no separate undo log.
The previous mart version is the rollback source.
