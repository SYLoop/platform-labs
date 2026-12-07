# Design — Ruby on Rails API: Data Catalog Service

Status: DRAFT, 2026-12-07.
Repo home: platform-labs, new top-level dir `data-catalog/` (Rails API-only application). It serves the Real-Time Data Platform as its classification catalog — the catalog file that is currently the single source of truth becomes a versioned API — so the Rails service is load-bearing for a real consumer instead of a standalone exercise.

## Goal

Build one real Rails API service that owns the data platform's governance catalog: column classifications, retention windows, and masking rules, versioned and auditable, consumed by the platform's masking generator, retention job, and reverse-ETL sync service. The experience being built is Ruby on Rails as a production-shaped API — ActiveRecord modeling, versioned data, API authentication, background jobs, and tests — on a service a real system depends on.

## Gap coverage

| Theme | Job | Gap (JD wording, condensed) | Component that covers it |
|---|---|---|---|
| Ruby (Ruby on Rails) | GitLab 362383, Clarity 360195 | Ruby on Rails experience | The whole service (§1–§3) |
| Data classification driving enforcement (partial, supporting) | Mercury 346624 | Classification tags as the single source of truth | §1: the catalog API replaces the static catalog file |
| Privacy, retention, deletion, auditor evidence (partial, supporting) | Mercury 346624 | Retention windows and erasure driven from the catalog | §1: retention windows served by the API; every catalog change audited |
| Lineage (partial, supporting) | Mercury 346624 | Catalog changes traced | §2: versioned catalog with a change history |

## Architecture

- **What it is**: a Rails API-only application (no views, no frontend) exposing a JSON API for the governance catalog. Resources: `Classification` (column → tag: PII / financial / public, with the tagging rule and owner), `RetentionPolicy` (table → retention window, erasure action), `MaskingRule` (column → masking function for the reader role), and `CatalogVersion` (a snapshot of the whole catalog, immutable once published). Every write creates a versioned change record — the catalog is never mutated in place without history.
- **Why this service**: the Real-Time Data Platform's governance layer is driven by a catalog file in the repo. A file is fine for one platform, but it cannot be queried by running services, cannot be changed without a deploy, and has no audit trail of who changed what. The catalog API fixes all three, and it is the natural Rails service: it is data-heavy (ActiveRecord modeling, validations, versioning), it has real consumers (the masking generator, the retention job, the reverse-ETL sync service), and its correctness matters (a wrong masking rule leaks PII). It is also deliberately not a CRUD toy: the versioning and the consumer contract are the hard parts.
- **Stack**: Rails 7+ API-only mode, Ruby 3.x, PostgreSQL (shared-services instance, its own database), RSpec for tests (request specs for every endpoint, model specs for the versioning rules), Sidekiq for the one background job (publishing a new catalog version notifies consumers — see below), Redis (shared-services) as the Sidekiq backend. Authentication: API keys per consumer service (issued, stored, and revocable through the API itself, admin-only), with per-key scopes (read catalog / manage catalog). No user-facing login; this is a service-to-service API.
- **Versioning and the consumer contract (the load-bearing design point).** Consumers never read "the current catalog" ambiguously. A catalog version is published explicitly (an immutable snapshot with an id); consumers pin the version they run against and declare it in their run reports. Publishing a new version enqueues a Sidekiq job that notifies consumers (webhook or a version-check endpoint they poll — pick one and document it). A consumer that has not yet adopted the new version keeps running against the old one and is flagged as stale in the catalog dashboard (a simple status endpoint, not a UI). Breaking changes — a column reclassified from public to PII — require an explicit confirmation flag on publish, and the confirmation is recorded in the change history. This is the mechanism that makes the reverse-ETL acceptance criterion possible (a reclassified PII column fails the sync instead of writing).
- **Audit trail.** Every catalog change records who (which API key), what (before/after), when, and why (a required reason field on write endpoints). The audit trail is itself queryable through the API, so the platform's evidence reports can cite catalog changes by id.
- **Migration from the file.** The existing catalog file is the seed: the first catalog version is imported from it, verbatim, and the import is verified by a diff (API-served catalog vs. file, identical). After cutover, the file is frozen (marked read-only in-repo with a pointer to the API) and the API is the source of truth. The masking generator, retention job, and reverse-ETL sync are migrated one by one to read from the API, each migration recorded; the file is removed only after the last consumer migrates.
- **Deployment.** Containerized (official Ruby image, multi-stage build); GitHub Actions build → GHCR → Argo CD to the k3s target, same pattern as the other platforms. Migrations run as a Kubernetes Job on deploy (not from the web process). Config from environment; secrets from the shared secret path.

## Build order

1. Data model + versioning rules first, with model specs proving the invariants (immutable published versions, reclassification requires confirmation, every change audited) before any endpoint exists.
2. Read endpoints (catalog, version, audit trail) + API-key auth; seed import from the catalog file with the diff verification.
3. Write endpoints (classify, set retention, set masking rule, publish version) + Sidekiq publish notification.
4. Migrate the first consumer (masking generator) to the API; then the retention job; then the reverse-ETL sync — one at a time, each recorded.
5. Freeze the catalog file; remove it only after the last consumer migrates.
6. GitOps path; runbook.

## Deliverables

- `data-catalog/` — Rails API-only app, migrations, RSpec suite, OpenAPI spec.
- `data-catalog/MIGRATION.md` — the per-consumer migration log (file → API).
- `data-catalog/RUNBOOK.md` — key rotation, bad publish rollback (re-publish the previous version), consumer-staleness handling, database backup/restore.
- BUILD-REPORT with the seed-diff evidence and the first consumer migration.

## Acceptance criteria (all must be evidenced)

- The seed import diff is empty: the API-served catalog matches the catalog file exactly at cutover.
- RSpec suite green: request specs for every endpoint, model specs proving the versioning invariants (a published version cannot be mutated; a reclassification without confirmation is rejected; every write has an audit record).
- At least one real consumer (masking generator, retention job, or reverse-ETL sync) reads its rules from the API in the deployed environment, and its run report names the catalog version it used.
- A publish-and-notify cycle is demonstrated: publish a new version, the consumer is notified, and the consumer's staleness flag clears when it adopts the new version.
- A bad publish is rolled back by re-publishing the previous version, and the rollback is in the audit trail.
- The service runs under Argo CD; migrations run as a deploy Job, not from the web process.

## CV framing (draft, finalize only from measured results)

"Data Catalog API (side project, Ruby on Rails) — a versioned, audited catalog service for a real-time data platform: column classifications, retention windows, and masking rules served to the platform's governance jobs, with immutable published versions and a staged migration from a static catalog file."

Rules: no "POC" wording in any user-visible name or doc title inside the project; side-project labeling stays honest; the builder reports final results only, with the evidence above.

## What this deliberately does NOT cover

- Any user-facing UI — API only; a catalog UI is a separate project.
- Replacing the governance enforcement itself — the API serves the rules; the masking views, retention job, and sync service still enforce them.
- Rails frontend features (ActionView, Turbo, Hotwire) — this is an API-only service by design.
- User authentication (Auth0) — service-to-service API keys are the auth model here; human login is the Auth0 add-on's scope.
