# Data Catalog Service

Rails 8 API-only service that is the source of truth for the Real-Time Data Platform's column classifications, retention windows, and masking rules. Catalog versions are immutable published snapshots. Every write is audited.

- API: `openapi/openapi.yaml` (OpenAPI 3.1, bearer auth)
- Operations: `RUNBOOK.md` (key rotation, rollback, staleness, backup/restore)
- Consumer migration: `MIGRATION.md`
- Build and acceptance evidence: `BUILD-REPORT.md`

## Local development

```sh
bundle install
bin/rails db:prepare
bin/rails catalog:import_seed       # first version from the frozen catalog file
bin/rails catalog:verify_seed       # prints the diff between served document and file; empty = match
bundle exec rspec
```

Environment: `PGHOST`, `PGPORT`, `PGUSER`, `PGPASSWORD` (development and test), `DATABASE_URL` (production), `REDIS_URL`, `SECRET_KEY_BASE`.

## Layout

- `app/models`: Classification, RetentionPolicy, MaskingRule, CatalogVersion (immutable), ChangeRecord (audit), ApiKey, Consumer, Dataset
- `app/services/catalog`: snapshot, canonical JSON, restore (rollback), seed importer, diff
- `app/jobs/catalog_published_job.rb`: publish notification to consumer webhooks
- `deploy/`: Kubernetes manifests (`k8s/`), per-target kustomize overlays (`targets/`)
- `infra/argocd/data-catalog*`: Argo CD root and ApplicationSet (repository root)
