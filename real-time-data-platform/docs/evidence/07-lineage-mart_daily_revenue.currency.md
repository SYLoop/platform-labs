# Column lineage: `warehouse.marts.mart_daily_revenue.currency`

Exported from Marquez (http://marquez:5000) at 2026-12-03T17:04:13.931394+00:00.

| Dataset.field | Derived via | From |
|---|---|---|
| `duckdb:///data/warehouse.duckdb:warehouse.marts.mart_daily_revenue` `.currency` | columnLineage facet | `duckdb:///data/warehouse.duckdb:warehouse.staging.stg_orders` `.currency` |
| `duckdb:///data/warehouse.duckdb:warehouse.staging.stg_orders` `.currency` | job dbt:dbt-run-real_time_data_platform.warehouse.staging.real_time_data_platform.stg_orders.build.run (column passed through by name) | `duckdb:///data/warehouse.duckdb:warehouse.raw.orders` `.currency` |
| `duckdb:///data/warehouse.duckdb:warehouse.raw.orders` `.currency` | job real-time-data-platform:warehouse.register_raw.orders (column passed through by name) | `s3://rtdp-lake:raw/orders` `.currency` |
| `s3://rtdp-lake:raw/orders` `.currency` | columnLineage facet | `kafka://kafka:9092:commerce.shop.orders` `.currency` |
| `kafka://kafka:9092:commerce.shop.orders` `.currency` | source (no upstream job) | — |

```mermaid
flowchart RL
  n0["duckdb:///data/warehouse.duckdb:warehouse.marts.mart_daily_revenue.currency"]
  n1["duckdb:///data/warehouse.duckdb:warehouse.staging.stg_orders.currency"]
  n0 --> n1
  n2["duckdb:///data/warehouse.duckdb:warehouse.raw.orders.currency"]
  n1 --> n2
  n3["s3://rtdp-lake:raw/orders.currency"]
  n2 --> n3
  n4["kafka://kafka:9092:commerce.shop.orders.currency"]
  n3 --> n4
```
