# Data Catalog Service runbook

Service: Rails 8 API-only app in `data-catalog/`, namespace `data-catalog` (k3s, Argo CD app `data-catalog`).
Pods: `web` (Puma, port 3000, Service port 80), `sidekiq` (publish notifications), `migrate` (PreSync hook Job).
Data: PostgreSQL database `data_catalog` on shared services (172.17.0.1:5432 from the cluster); Redis for Sidekiq.

All write endpoints need a Bearer API key with `manage` scope (`admin` for key management) and a `reason` field.
Every write is audited in `change_records` with the acting key, before/after, and the reason.

## Key rotation

Keys are shown once at creation and stored as SHA-256 digests. Scopes: `read` < `manage` < `admin`.

1. Create the replacement key with an admin key (the response carries the token once; store it in the consumer's secret path, never in git):
   `POST /api/v1/api_keys` with `{"name": "<consumer>-2026-12", "scope": "read", "reason": "rotate <consumer> key"}`.
2. Update the consumer's secret (`cluster.sh` / Ansible secret path) and roll the consumer.
3. Confirm the consumer works with the new key (its run report shows the catalog version it used).
4. Revoke the old key: `POST /api/v1/api_keys/:id/revoke` with `{"reason": "rotated"}`. A revoked key returns 401 on its next request.
5. Check `GET /api/v1/change_records?limit=20`: create and revoke entries name the acting key.

Emergency (suspected leak): revoke first (step 4), then issue and deploy a new key.

## Bad publish rollback

Publishing snapshots the current state. A bad publish is undone by re-publishing an earlier good version. The rollback is itself a new immutable version and is audited.

1. Find the last good version: `GET /api/v1/catalog_versions` (note its `id`).
2. Re-publish it: `POST /api/v1/catalog_versions/<good_id>/republish` with `{"reason": "bad publish <bad_id>: <why>"}`.
   This restores the rows to that version's state (audited per row as `*.update`, reason prefixed with the source version) and publishes a new version whose `sha256` equals the good version's.
3. Verify: `GET /api/v1/catalog_versions/latest` has the good `sha256`; `GET /api/v1/change_records` shows `catalog_version.republish` with `source_version_id`.
4. Consumers pinned to the bad version are flagged stale; they re-pin to the new version (see below).

Demonstrated on the cluster: v3 (retention 730 -> 1, bad) rolled back by v4, a republish of v2 with the same sha256 (BUILD-REPORT.md, rollback evidence).

## Consumer staleness

A consumer is stale when its `pinned_version_id` is not the latest version id.

- Status: `GET /api/v1/consumers/<name>` returns `pinned_version_id`, `latest_version_id`, `stale`.
- Notification: each publish enqueues `CatalogPublishedJob`, which POSTs `{event: "catalog.published", version_id, sha256, pinned_version_id, stale}` to the consumer's `webhook_url`. A non-2xx response fails the job, so Sidekiq retries it. A failed enqueue after commit is logged and does not roll back the publish; the status endpoint is the fallback (poll it).
- Adoption: the consumer re-pins with `PATCH /api/v1/consumers/<name>` `{"pinned_version_id": <id>, "reason": "adopt"}`. `stale` clears.
- A consumer that stays stale is not blocked: it keeps running against its pinned version. Investigate the consumer, not the catalog.

## Backup and restore

The database is the only state. Published versions are rows in `catalog_versions` (immutable); the served document is rebuilt from them.

Backup (run from a host with access to shared Postgres):

```sh
pg_dump -Fc -f data_catalog-$(date +%Y%m%d%H%M).dump data_catalog
```

Restore into a new database and check:

```sh
createdb data_catalog_restore
pg_restore --no-owner -d data_catalog_restore data_catalog-<stamp>.dump
psql -d data_catalog_restore -c "select id, sha256 from catalog_versions order by id desc limit 1"
```

Drill result (2026-12-09, development database, BUILD-REPORT.md): every table's row count matched and the latest version sha256 matched.

Restore into production: stop `web` and `sidekiq`, restore into a new database, point `DATABASE_URL` at it, start `web` and `sidekiq`. The PreSync migrate Job runs `db:prepare` on the next sync; it is a no-op on a restored, already-migrated database. Do not restore over the live database while pods run.

Schedule: backups are not yet scheduled in the cluster. Until they are, run the command above before any schema change or key-related incident.

## Deploy and migrations

- Argo CD syncs `data-catalog/deploy/targets/<target>` (targets `k3s-host`, `k3s-in-docker`).
- The `migrate` Job is a PreSync hook (`BeforeHookCreation` delete policy). It runs `rails db:prepare && rails catalog:import_seed`. Web and sidekiq never run migrations.
- Migration failure blocks the sync; web keeps the previous image. Check with `kubectl -n data-catalog logs job/data-catalog-migrate`.
- Seed import is idempotent: it does nothing when datasets already exist.

## Quick checks

```sh
kubectl -n data-catalog get pods,jobs
kubectl -n argocd get application data-catalog
curl -s -H "Authorization: Bearer $KEY" https://<host>/api/v1/catalog_versions/latest
```
