# Consumer migration log (catalog file -> API)

The catalog file `real-time-data-platform/catalog/classification.yaml` is frozen (header comment points here). It is not deleted until the last consumer migrates.

| # | Consumer | Status | Date | Version pinned | Notes |
|---|----------|--------|------|----------------|-------|
| 1 | Masking generator (`dataplatform/governance/enforce.py snowflake`) | Migrated, behind `CATALOG_SOURCE=api` | 2026-12-09 | v1 (seed), then v2 after adoption demo | File path still the default. Reads the served document from `GET /api/v1/catalog_versions/<id>` with Bearer token; run report prints source, version and sha256. |
| 2 | Retention job (`dataplatform/governance/retention.py`) | Not migrated | - | - | Out of scope for this package. |
| 3 | Reverse-ETL sync (`dataplatform/reverse_etl/`) | Not migrated | - | - | Out of scope for this package. |

## Migration 1: masking generator

Switch (per run):

```sh
CATALOG_SOURCE=api CATALOG_API_URL=<base url> CATALOG_API_TOKEN=<read key> CATALOG_API_VERSION=<id> \
  python -m dataplatform.governance.enforce snowflake out.sql
```

Without `CATALOG_SOURCE=api` the generator reads the file exactly as before.

Client: `real-time-data-platform/dataplatform/governance/catalog.py` (`Catalog.from_api`, `Catalog.report()`). Test: `real-time-data-platform/tests/test_catalog_api.py` (stub HTTP server; pinned version load, wrong token 401, env switch, generated statements equal to the file output as a sorted set).

Behavior difference to know: API-generated statements are ordered by jsonb key order, not file order. The test compares sorted statement sets. The statements themselves are identical.

Evidence (cluster API, `127.0.0.1:3200` via port-forward):

- Pinned v1 (seed): run report `{'source': 'api', 'version': 1, 'sha256': '7666b4693b07122006c0ae75b4dcff2761d0b79e2f087951e4376120dbc3915d'}`.
- Pinned v4 (after the demo change): `{'source': 'api', 'version': 4, 'sha256': '2fe9682dbe023ccbc02f25d79ba3363da812c2e3b6d122a6f3bd14586f16e9b0'}`. The only statement difference is `ORDERS.STATUS` tag `public` -> `financial`, the intended change.

Caveat: this run was from the host through a port-forward, not an in-cluster job. The consumer has no in-cluster deployment yet. It used the cluster admin key; a `read`-scope key should be issued for the consumer before it is deployed.
