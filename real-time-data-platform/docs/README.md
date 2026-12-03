# Verification results

Measured 2026-12-03 11:00–11:05 CST (America/Resolute) on the 8-vCPU / 15 GiB
verification host, by `HOST_GATEWAY=1 scripts/evidence.sh`: a fresh reset
(project databases, replication slot, bucket contents and volumes dropped),
seed 42 (2,000 customers, 20,000 orders, 20,000 payments, fingerprint
`cacb2a78…3d9015`), then every step below. Raw output is in `evidence/`.
Shared services (Postgres, MinIO) ran alongside; the stack is one Kafka
broker and one Connect worker, so these are single-node lab numbers.

| Criterion | Result | Command | Evidence |
|---|---|---|---|
| CDC lag, source commit to warehouse-visible row | **p95 0.695 s** (p50 0.606, p99 0.776, max 1.333; 300 probes under 50 tx/s background load, 185 s). Sink-side commit-to-landed over 16,688 change rows: p95 0.697 s. | `scripts/local.sh run python -m dataplatform.bench.cdc_lag --probes 300 --load-rate 50` | `evidence/05-cdc-lag.txt`, `.json` |
| dbt suite green on a fresh seed | **PASS=33 ERROR=0**: 3 source freshness checks pass, then 3 views, 2 tables, 28 data tests (not_null, unique, accepted_values, relationships, revenue reconciliation, no deleted keys) in 1.15 s | `dbt source freshness && dbt-ol build` (inside `scripts/local.sh run`) | `evidence/04-dbt-fresh-seed.txt` |
| Lineage: mart column to source table | `mart_daily_revenue.currency` → `stg_orders` → `raw.orders` → `s3://rtdp-lake raw/orders` → Kafka `commerce.shop.orders` → Postgres `commerce.shop.orders` (export from Marquez, with Mermaid diagram; no screenshot) | `python -m dataplatform.lineage_export` | `evidence/07-lineage-mart_daily_revenue.currency.md`, `.json` |
| Retention run on an aged dataset | **PASS**: 2,298 payments and 2,322 orders deleted, 138 customers anonymized (source tx 23864); CDC landed that transaction in 0.74 s; lake files rewritten; 10 verification checks, all 0 remaining; 24 s end to end | `generator age --share 0.08 --days 900`, then `python -m dataplatform.governance.retention` | `evidence/10-retention.txt`, `retention-*.md/.json` |
| Erasure of one subject (customer 1234) | **PASS**: 1 customer, 16 orders, 16 payments deleted; 23 verification checks across source, lake, every warehouse relation and all three role files, all 0; API returns 404 afterwards; 16 s | `python -m dataplatform.governance.erasure --subject 1234 --request-id REQ-EVIDENCE-001` | `evidence/11-erasure.txt`, `erasure-*.md/.json`, `12-api.txt` |
| Masking: reader masked, admin raw | Reader `m***@example.com` / `M*** N***` / `***-***-0101`; admin raw; analyst `h_…` pseudonyms; reader credential refused (HTTP 403) on the admin file. Same split through the API. | `python -m dataplatform.governance.masking_proof` | `evidence/08-masking-proof.txt`, `12-api.txt` |

Other measurements: read API p50 5.3 ms / p95 7.1 ms / p99 7.9 ms over 200
requests (`evidence/12-api.txt`); 14 unit tests pass (`evidence/13-unit-tests.txt`);
container memory and CPU in `evidence/14-resources.txt`.

## Reading notes and limits

- Side project, single node. Lag numbers are on one host with the poller and
  the pipeline sharing CPU; the query cost (about 13 ms) is included in the lag.
- Kafka topics keep change records 7 days (`retention.ms`). Retention and
  erasure rewrite the lake and rebuild the warehouse, not Kafka; each report
  says so.
- Lineage: Debezium reports table-level lineage only, so the export follows
  columns by name across the Debezium and dbt `select * exclude` hops.
- Phase 2 (Snowflake) is not connected; see `../snowflake/README.md`.
- The Kubernetes manifests are rendered and schema-validated (kubeconform,
  23 objects per target, in CI), not deployed to a live k3s cluster.
