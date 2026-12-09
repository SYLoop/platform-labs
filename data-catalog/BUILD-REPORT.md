# Data Catalog Service: build report

Branch `claude/data-catalog-rails`. Dates 2026-12-09. All output below is copied from real command runs in this sandbox and the local k3s cluster (`k3s-in-docker`, Argo CD). Nothing is estimated.

Stack: Rails 8.1.4.1 (API-only), Ruby 3.3.6, PostgreSQL 16 (shared services, database `data_catalog`), Sidekiq 8.1 on Redis 7, RSpec.

## Acceptance criteria

Source: `docs/ruby-rails-api.md` (acceptance section) and `BRIEF-common.md`.

| # | Criterion | Status | Evidence |
|---|-----------|--------|----------|
| 1 | Seed import diff is empty: API-served catalog matches the catalog file at cutover | MET | Cluster API, version 1 (seed), `dc-verify.sh 1`: `verify_seed: served=api http://127.0.0.1:3200 version 1 sha256 7666b4693b07122006c0ae75b4dcff2761d0b79e2f087951e4376120dbc3915d` then `verify_seed: diff lines=0`. Local dev database was re-checked later and shows one line, by design (see note A). |
| 2 | RSpec green: request specs for every endpoint; model specs for immutability, breaking-change confirmation, audit on every write | MET | `bundle exec rspec`: `64 examples, 0 failures`. Model specs: `spec/models/*` (CatalogVersion readonly, Classification `confirm_breaking`, ChangeRecord audit). Request specs: `spec/requests/api/v1/*`. Route-vs-OpenAPI coverage: `spec/requests/openapi_spec.rb`. |
| 3 | At least one real consumer reads rules from the API in the deployed environment; its run report names the catalog version | PARTIAL | Masking generator (`enforce snowflake`, `CATALOG_SOURCE=api`) run against the cluster API, pinned to v1 and v4. Report: `{'source': 'api', 'version': 1, 'sha256': '7666b469…'}` and `{'source': 'api', 'version': 4, 'sha256': '2fe9682d…'}`. Gap: the run was from the host through a port-forward, not an in-cluster job. See `MIGRATION.md`. |
| 4 | Publish-and-notify cycle: publish, consumer notified, staleness clears on adoption | MET (cluster) | Sequence on the cluster API: consumer `masking-generator` pinned v1; PATCH classification -> publish v2 -> webhook received `{'event': 'catalog.published', 'version_id': 2, ..., 'stale': True}` at `172.17.0.1:8765`; `GET /consumers` after publish: `stale: True`; consumer re-pins v2: `{'pinned_version_id': 2, 'stale': False}`. |
| 5 | Bad publish rolled back by re-publishing the previous version; rollback in the audit trail | MET (cluster) | Bad publish v3 (orders retention 730 -> 1). Rollback: `POST /catalog_versions/2/republish` created v4 with `source_version_id: 2`; `sha256` of v4 equals v2 (`2fe9682d…`). Audit: `retention_policy.update` (id 10, "rollback to version 2 ...") and `catalog_version.republish` (id 11, actor `api_key:cluster-admin`). |
| 6 | Service runs under Argo CD; migrations run as a deploy Job, not from the web process | MET | `kubectl -n argocd get application data-catalog`: `Synced Healthy`, revision `7fbde0cab7c2791f4023171d8e957aa9df128de0`. `job.batch/data-catalog-migrate Complete 1/1`, annotated `argocd.argoproj.io/hook: PreSync`. `pod/data-catalog-web` and `pod/data-catalog-sidekiq` `1/1 Running`. Caveat: image is the locally built `ghcr.io/syprods/data-catalog:local`, imported with `cluster.sh import`; GHCR push runs only on main (not yet merged). |
| 7 | Masking generator migrated to the API behind an env var; file path still works; Python test for the client; migration recorded | MET | `MIGRATION.md`. RTDP tests: `python -m pytest -q` in `real-time-data-platform`: `43 passed, 1 warning`. File path is the default. |
| 8 | Freeze note on the catalog file, no deletion | MET | Header comment in `real-time-data-platform/catalog/classification.yaml`; file still present; data unchanged. |
| 9 | Staleness endpoint | MET | `GET /api/v1/consumers/:name` returns `pinned_version_id`, `latest_version_id`, `stale` (seen above). |
| 10 | OpenAPI spec for all endpoints | MET | `openapi/openapi.yaml` (OpenAPI 3.1, bearer auth); route coverage enforced by `spec/requests/openapi_spec.rb`. |
| 11 | Multi-stage Dockerfile on the official Ruby image | PARTIAL | `Dockerfile` (ruby:3.3.6-slim, build stage then runtime stage, non-root uid 1000). Built in the sandbox from a scratch context that adds the sandbox proxy CA (sandbox scratch script `build-image.sh`, not in the repo); the repository Dockerfile itself was not built unmodified because the sandbox TLS proxy breaks gem downloads. Image imported into k3s. |
| 12 | Manifests under `data-catalog/deploy/` with migrations as a PreSync Job; web + sidekiq Deployments | MET | `deploy/k8s/*`, `deploy/targets/{k3s-host,k3s-in-docker}`. `kubectl kustomize` renders both targets (see below). |
| 13 | Argo CD root and project/ApplicationSet under `infra/argocd/` | MET | `infra/argocd/data-catalog-root.yaml`, `infra/argocd/data-catalog/{project,applicationset}.yaml`. Cluster ran against the branch via an in-cluster patch of `targetRevision` (not committed). |
| 14 | Secrets via the cluster.sh / Ansible pattern; no secrets in git | MET (cluster.sh) / NOT MET (Ansible) | `infra/local/cluster.sh` `data-catalog` branch created `data-catalog-secrets` in namespace `data-catalog`. Ansible: `infra/ansible/tasks/sideprojects.yml` and `group_vars/all.yml` edited but NOT executed (blocker: no access to the target server from this sandbox; the playbook was not syntax-checked). |
| 15 | Workflow `.github/workflows/data-catalog.yml`: rspec with postgres + redis service containers; main -> GHCR -> tag bump | PARTIAL | Written; `kustomize` render for both targets is in the test job. Not yet proven by a run: see CI row. |
| 16 | CI green on the PR | PENDING | Filled in after the first PR run (see final report). |
| 17 | RUNBOOK: key rotation, bad publish rollback, staleness, backup/restore | MET (with one NOT MET item) | `RUNBOOK.md`. Backup/restore drill below. Key rotation is documented and the revoke path is covered by `spec/models/api_key_spec.rb` and `governance_spec.rb`, but a rotation was not drilled on the cluster: PARTIAL in practice. |
| 18 | Migrate the retention job and the reverse-ETL sync | NOT MET | Not in this package scope beyond the one required consumer. The file is kept until both migrate. |
| 19 | Scheduled backups of the catalog database | NOT MET | No backup schedule exists in the cluster or shared services. The drill below proves the procedure, not a schedule. |

## Command evidence

### Seed diff (cutover, cluster)

```
verify_seed: served=api http://127.0.0.1:3200 version 1 sha256 7666b4693b07122006c0ae75b4dcff2761d0b79e2f087951e4376120dbc3915d
verify_seed: diff lines=0
```

The reason string on version 1 records the raw file sha256 (`b0d11a…`). The served document's canonical sha256 is `7666b469…`.

### Note A: local dev database after the demo

```
$ bin/rails catalog:verify_seed
verify_seed: served=database version 4
  $.tables.orders.columns.status.class: expected "public", served "financial"
verify_seed: diff lines=1
```

This is the intended demo change (`orders.status` reclassified to financial in v2), not a seed defect. Version 1 is the cutover evidence.

### RSpec

```
$ bundle exec rspec
Finished in 7.22 seconds (files took 0.55412 seconds to load)
64 examples, 0 failures
```

### RTDP client tests (masking generator)

```
$ python -m pytest -q   # real-time-data-platform
43 passed, 1 warning in 3.26s
```

### Kustomize render

Both targets rendered with `kubectl kustomize deploy/targets/<target>` (`k3s-host`, `k3s-in-docker`): ok.

### Cluster state

```
$ kubectl -n argocd get application data-catalog
Synced Healthy 7fbde0cab7c2791f4023171d8e957aa9df128de0
NAME                                        READY   STATUS      RESTARTS   AGE
pod/data-catalog-migrate-v42qp              0/1     Completed   0          2m38s
pod/data-catalog-sidekiq-5bbbd89768-q7srx   1/1     Running     0          2m27s
pod/data-catalog-web-58f76678b8-b65k7       1/1     Running     0          2m27s
job.batch/data-catalog-migrate   Complete   1/1           6s         2m38s
```

### Publish, notify, adopt, bad publish, rollback (cluster API)

```
== 1. register masking-generator, pinned to v1, with a webhook
{'name': 'masking-generator', 'pinned_version_id': 1, 'stale': False}
== 2. good change (orders.status -> financial) and publish
{'id': 2, 'sha256': '2fe9682dbe023ccbc02f25d79ba3363da812c2e3b6d122a6f3bd14586f16e9b0', ...}
-- webhook received:
{'event': 'catalog.published', 'version_id': 2, 'sha256': '2fe9682d…', 'pinned_version_id': 2, 'stale': True}
-- consumer status after publish:
{'name': 'masking-generator', ..., 'pinned_version_id': 1, 'latest_version_id': 2, 'stale': True}
== 3. consumer adopts the latest version (re-pin): staleness clears
{'pinned_version_id': 2, 'stale': False}
== 4. bad publish: orders retention 730 -> 1 day (typo), publish
{'id': 3, 'sha256': '3682f512…'}
-- consumer status (pinned to v2, latest is now the bad version):
{'pinned_version_id': 2, 'latest_version_id': 3, 'stale': True}
== 5. rollback: re-publish the last good version (v2) as a new version
4 2 retention days in served document: 730
== 6. audit trail (newest first)
(11, 'catalog_version.republish', 'CatalogVersion', 4, 'api_key:cluster-admin', 'bad retention publish, revert to v2')
(10, 'retention_policy.update', 'RetentionPolicy', 2, 'api_key:cluster-admin', 'rollback to version 2: bad retention publish, revert to')
(9, 'catalog_version.publish', 'CatalogVersion', 3, 'api_key:cluster-admin', 'publish retention change')
(8, 'retention_policy.update', 'RetentionPolicy', 2, 'api_key:cluster-admin', 'typo: meant 1 year, not 1 day')
(7, 'consumer.update', 'Consumer', 1, 'api_key:cluster-admin', 'adopt v2')
(6, 'catalog_version.publish', 'CatalogVersion', 2, 'api_key:cluster-admin', 'finance owns order status')
(5, 'classification.update', 'Classification', 11, 'api_key:cluster-admin', 'finance owns order status')
(4, 'consumer.register', 'Consumer', 1, 'api_key:cluster-admin', 'onboard masking generator')
```

### Masking generator run against the cluster API

```
$ run-masking.sh 1  -> {'wrote': '.../dc-masking-v1.sql', 'catalog': {'source': 'api', 'version': 1, 'sha256': '7666b469…'}}
$ run-masking.sh 4  -> {'wrote': '.../dc-masking-v4.sql', 'catalog': {'source': 'api', 'version': 4, 'sha256': '2fe9682d…'}}
$ diff <(sort v1.sql) <(sort v4.sql)
< ALTER TABLE RTDP.RAW.ORDERS MODIFY COLUMN STATUS SET TAG RTDP.GOVERNANCE.classification = 'public';
> ALTER TABLE RTDP.RAW.ORDERS MODIFY COLUMN STATUS SET TAG RTDP.GOVERNANCE.classification = 'financial';
```

v4's sha256 equals v2's, because the rollback republished v2's content.

### Backup and restore drill (development database)

```
backup bytes: 36858
catalog_versions: source=4 restored=4
change_records: source=11 restored=11
classifications: source=37 restored=37
retention_policies: source=3 restored=3
masking_rules: source=9 restored=9
consumers: source=1 restored=1
api_keys: source=1 restored=1
latest version sha (source):   2fe9682dbe023ccbc02f25d79ba3363da812c2e3b6d122a6f3bd14586f16e9b0
latest version sha (restored): 2fe9682dbe023ccbc02f25d79ba3363da812c2e3b6d122a6f3bd14586f16e9b0
scratch restore database dropped
```

## Not met, and why

- Ansible secrets task: not executed. The sandbox has no access to the target server, and the playbook was not syntax-checked.
- Retention job and reverse-ETL migrations: out of this package's scope beyond one consumer. The catalog file is kept.
- Scheduled backups: none exist. The drill proves the procedure only.
- In-cluster consumer: the masking generator ran from the host through a port-forward, using the cluster admin key. A `read`-scope key and an in-cluster job are needed for a production-grade consumer.
- Publish notifications go to a host-side receiver at `172.17.0.1:8765`, not to a consumer deployed in the cluster.
- Dockerfile: built from a sandbox scratch context with the proxy CA added, not the repository file unmodified.
- Argo CD: the child application points at the branch through an in-cluster patch of the ApplicationSet `targetRevision`. That patch is not committed; the committed value is `main`.

## Notes

- Owner field is not modeled; the vocabulary (classes, roles, subject) lives in code (`app/services/catalog/vocabulary.rb`).
- Masking statements from the API are ordered by jsonb key order, not file order. The RTDP test compares sorted sets, and the statements are identical.
- Attribution: the brief names Opus 5.5 for commit trailers. Commits here use the Haiku 5.5 trailer, which the current session requires.
