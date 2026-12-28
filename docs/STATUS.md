# Platform Labs Status

Verified 2026-12-27.

- **License:** AGPL-3.0-only with commercial dual licensing (commit `1b74b19`).
- **Main CI:** last success 2026-12-15.
- **Open PRs:**
  - **#17** — `agentic-retrieval-platform`: LLM tracing/token cost; high-risk, billing-adjacent; manual review required.
  - **#18** — `real-time-data-platform`: Snowflake trial; high-risk, deploy/ACCOUNTADMIN; manual review required.
  - Both branches were updated with `main` on 2026-12-27. Merge is pending the orchestrator/owner.

## Subprojects

| Project | Last commit | README | Report files | CI workflow | Purpose |
|---|---|---|---|---|---|
| `agent-control-plane/` | 2026-12-15 | Yes | `BUILD-REPORT.md`, `COMPLETION-REPORT.md` | `.github/workflows/agent-control-plane.yml` | Go control plane for fleets of endpoint agents, with a persistent WebSocket gateway, shared Postgres/Redis state, and MCP tool-call governance. |
| `agentic-retrieval-platform/` | 2026-12-15 | Yes | None | `.github/workflows/agentic-retrieval-platform.yml` | Proof-of-concept agent platform with hybrid retrieval over a document corpus, a LangGraph orchestration pipeline, and a two-layer evaluation harness. |
| `applied-ml-platform/` | 2026-12-15 | Yes | None | `.github/workflows/applied-ml-platform.yml` | Classical ML pipeline with scheduled retraining and MLflow champion/challenger promotion, plus CPU LoRA fine-tuning of a small open model. |
| `build-infra/` | 2026-12-09 | No | None | None dedicated (`.github/workflows/bazel.yml` covers `agent-control-plane`) | No README. |
| `data-catalog/` | 2026-12-15 | Yes | `BUILD-REPORT.md` | `.github/workflows/data-catalog.yml` | Rails 8 API-only service that is the source of truth for the Real-Time Data Platform's column classifications, retention windows, and masking rules. |
| `device-registry/` | 2026-12-15 | No | `BUILD-REPORT.md` | `.github/workflows/device-registry.yml` | No README. |
| `fleet-live/` | 2026-12-15 | No | `BUILD-REPORT.md` | `.github/workflows/fleet-live.yml` | No README. |
| `fleet-reliability-lab/` | 2026-12-15 | Yes | `BUILD-REPORT.md`, `TEST-REPORT.md` | `.github/workflows/fleet-reliability-lab.yml` | Self-hosted lab for a simulated fleet: virtual MQTT devices, one ingest path into NATS JetStream, OpenSLO rules converted to Pyrra burn-rate rules, and a local PagerDuty stand-in. |
| `golden-image-factory/` | 2026-12-15 | Yes | `BUILD-REPORT.md`, `COMPLIANCE.md` | `.github/workflows/golden-image-factory.yml` | Image pipeline on Packer, Ansible, and PowerShell that builds hardened Ubuntu Server 24.04 and Windows Server 2022 images on local QEMU/KVM with security gates and a versioned manifest. |
| `infra/` | 2026-12-15 | Yes | None | None dedicated | Infrastructure as code split by tool: Terraform/OpenTofu for provider-backed resources, Ansible for server configuration, and Argo CD for in-cluster workloads. |
| `lgtm-observability/` | 2026-12-15 | Yes | `BUILD-REPORT.md` | `.github/workflows/lgtm-observability.yml` | LGTM+ observability add-on layering Grafana Loki, Tempo, Mimir, Pyroscope, and Alloy over the shared observability root with cross-signal correlation. |
| `multi-region-gitops-platform/` | 2026-12-15 | Yes | None | `.github/workflows/multi-region-gitops-platform.yml` | One Argo CD fleet running a multi-tenant platform across two regions (AKS and EKS), with cloud IaC validated but not applied and disaster recovery exercised locally. |
| `progressive-delivery-platform/` | 2026-12-15 | Yes | None | `.github/workflows/progressive-delivery-platform.yml` | Canary releases with Argo Rollouts, server-side feature flags via OpenFeature + flagd, and automatic rollback when Prometheus metrics go bad. |
| `real-time-data-platform/` | 2026-12-15 | Yes | `BUILD-REPORT.md`, `COMPLETION-REPORT.md` | `.github/workflows/real-time-data-platform.yml` | CDC from PostgreSQL through Kafka into a parquet lake on MinIO, modeled with dbt/DuckDB, with OpenLineage lineage and classification-driven governance. |
| `real-time-decisioning-platform/` | 2026-12-15 | Yes | None | `.github/workflows/real-time-decisioning-platform.yml` | Streaming decision service for card payments and equity orders, applying deterministic explainable rules to Kafka events and operating against SLOs. |
| `service-mesh-governance-platform/` | 2026-12-15 | Yes | None | `.github/workflows/service-mesh-governance-platform.yml` | Zero-trust networking and policy-as-code for Kubernetes via Istio mTLS and authorization, OPA Gatekeeper constraints, and a Trivy CI gate, all reconciled by Argo CD. |
| `shared-services/` | 2026-12-03 | Yes | None | None | Shared infrastructure for every side project: PostgreSQL with pgvector, Redis, MinIO, and Traefik run once per host on a shared Docker network. |

## Cleanup notes

- `build-infra/`, `device-registry/`, and `fleet-live/` lack a README.
- `shared-services/` is untouched since 2026-12-03.
- `docs/` has no index.
