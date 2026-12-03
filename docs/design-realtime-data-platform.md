# Design — Real-Time Data Platform

Status: design handed to grokbot 2026-12-03. Build order 1 of 4.
Repo home: platform-labs, new top-level dir `real-time-data-platform/`.

## Why

Gap source: Mercury 346624 ideal-gaps (2026-12-03, 6 of 9 gaps are this cluster) and Fidelity Canada 343012 ideal-gaps (Snowflake, 2026-11-30). The candidate's streaming experience (Kafka, IBM MQ) is backed, but warehouse, CDC/replication, lineage, and data-governance work is not evidenced anywhere. This project closes that cluster with one build.

## Gap coverage

- Cloud data warehouse experience (Snowflake named ideal by both JDs)
- Near real-time replication and change data capture (CDC) pipelines
- Warehouse data and model output connected back to product-facing services
- Data classification driving automated enforcement
- Privacy, retention, deletion, and auditor-ready evidence
- Data lineage: tracing warehouse decisions back to source records
- Warehouse access control and regulated-industry style controls

## Architecture

Open-source first, containerized, reuses the shared-services stack (PostgreSQL+pgvector, Redis, MinIO, Traefik) and the Kafka patterns from real-time-decisioning-platform. Nothing duplicated that shared-services already runs.

1. Source: a small transactional app schema in the shared PostgreSQL (orders/payments-style tables, synthetic data generator with a seeded, reproducible dataset).
2. CDC: Debezium (Kafka Connect) streams row changes from PostgreSQL WAL to Kafka topics, one topic per table, with schema registry (Apicurio or Confluent OSS build).
3. Warehouse sink, two phases:
   - Phase 1 (no external account needed): sink to DuckDB on MinIO-backed parquet (lakehouse layout), so the full pipeline runs end to end today.
   - Phase 2 (gated on the user creating a Snowflake trial account): Kafka Connect Snowflake sink (or scheduled COPY from the parquet lake) into Snowflake; the dbt project targets both warehouses from one codebase via profiles.
4. Modeling: dbt project (staging → marts) with tests (not_null, unique, accepted_values, freshness).
5. Lineage: OpenLineage events from dbt + the sink jobs into Marquez, so every mart column traces to source tables.
6. Governance layer (the Mercury differentiator):
   - Classification tags on columns (PII / financial / public) in a catalog file that is the single source of truth.
   - Enforcement generated FROM the tags: Snowflake masking policies (phase 2) and DuckDB views that mask PII for the reader role (phase 1); role-based access (admin / analyst / reader) mirroring the Agentic Retrieval Platform RBAC pattern.
   - Retention job: per-table retention windows from the catalog; expired rows are deleted/anonymized and the run emits an evidence report (JSON + markdown) an auditor could check: what was deleted, when, under which rule.
   - Deletion (right-to-erasure) job: given a subject id, deletes/anonymizes across source, lake, and warehouse, then emits the same evidence format.
7. Product read-back: a small FastAPI read API serving one mart (e.g., daily revenue + risk flags) to prove warehouse data flows back into a product surface, with the reader role's masking applied.

## Build order

1. Source schema + data generator + Debezium/Kafka Connect wiring (compose first, k8s manifests after).
2. Phase 1 sink (parquet/DuckDB) + dbt project + tests green.
3. Lineage (Marquez) wired to dbt runs.
4. Governance: catalog, masking views, retention + erasure jobs with evidence reports.
5. Read API.
6. GitOps path: GitHub Actions build → GHCR → Argo CD app for the k3s target, same pattern as the other platforms.
7. Phase 2 Snowflake sink, only after the user confirms the trial account exists; do not block phases 1–6 on it.

## Acceptance criteria (all must be evidenced, numbers reported)

- CDC lag from source commit to warehouse-visible row measured and reported (target: seconds, report the actual p95).
- dbt test suite fully green on a fresh seed.
- A lineage screenshot/export showing one mart column traced to its source table.
- Retention run evidence report produced for an artificially aged dataset.
- Erasure run for one synthetic subject leaves zero rows for that subject in source, lake, and warehouse, with the evidence report attached.
- Masking proof: reader-role query on a PII column returns masked values; admin query returns raw.

## CV framing (draft, finalize only from measured results)

"Real-Time Data Platform (side project) — Debezium CDC from PostgreSQL through Kafka into a columnar warehouse, dbt modeling with lineage (Marquez), and classification-driven governance: masking, retention, and erasure jobs that emit auditor-checkable evidence."

Rules: no "POC" wording in any user-visible name or doc title inside the project; side-project labeling stays honest; the builder reports final results only, with the evidence above.
