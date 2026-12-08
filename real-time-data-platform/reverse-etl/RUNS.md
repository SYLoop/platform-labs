# Reverse ETL runs

Measured by `scripts/amendment_evidence.py` on 2026-12-08 against local
PostgreSQL `commerce` (role `rtdp_lab`, no password in the DSN) and DuckDB
file `/tmp/rtdp-amendment/warehouse.duckdb`. Mart run id `dbt-evidence-1`.
Raw JSON is in `docs/evidence/amendment/`.

| Run | run id | mode | status | read | inserted | updated | skipped | quarantined | writes_applied |
|---|---|---|---|---|---|---|---|---|---|
| dry-run | `sync-20261208T030024Z-dd3885c0` | dry-run | ok | 4 | 3 | 0 | 0 | 1 | false |
| apply | `sync-20261208T030024Z-544a0ae4` | apply | ok | 4 | 3 | 0 | 0 | 1 | true |
| re-apply, mart unchanged | `sync-20261208T030024Z-d787ba10` | apply | ok | 4 | 0 | 0 | 4 | 0 | true |
| `risk_flag` reclassified to pii | `sync-20261208T030024Z-5e8eaa12` | apply | failed | 0 | 0 | 0 | 0 | 0 | false |

Dry-run duration 0.0002 s. Apply duration 0.002 s. Re-apply duration 0.0003 s.
PII failure duration 0.0001 s. Reason:
`risk_flag: class pii is not in allow_classes ['financial', 'public']`.

The quarantined key on the first two runs is customer 4, `risk_flag 'bogus'`.
After apply, `product.account_risk` held customers 1 (`high`), 2 (`none`),
and 3 (`watch`). The PII failure left those three rows and their content
hashes unchanged.

`GET http://127.0.0.1:18011/v1/accounts/1/activation` returned HTTP 200.
`source` was `product.account_risk` and `risk_flag` was `high`
(`lifetime_captured` `40.00`, `mart_run_id` `dbt-evidence-1`).
