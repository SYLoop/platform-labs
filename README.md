# Platform Labs

A platform engineering lab: small, complete proof-of-concept services
that are designed, built, and delivered the way production platform
work is done — everything as code, deployed by GitOps onto a k3s
cluster, with shared infrastructure services consumed by every project
instead of reinvented per project.

The lab exists to build and demonstrate platform skills end to end:
container platforms, GitOps delivery, retrieval-augmented agent
services, and formal evaluation of AI components. Every project is real,
runnable code with a measured baseline, not a slide deck.

## Delivery architecture

```
push to main
    |
    v
GitHub Actions  ---- build image ---->  GHCR (public package)
    |                                        |
    |  bump image tag in kustomization       | anonymous pull
    v                                        v
git (source of truth)  ------------>  Argo CD  --->  k3s cluster
                                          sync + self-heal
```

- A push to `main` triggers a GitHub Actions build. The image is
  pushed to GHCR with the commit SHA as its tag, and CI commits the
  new tag back into the kustomize overlay (`[skip ci]`, so no loop).
- Argo CD watches this repository and continuously reconciles the
  cluster to it. Git is the only deployment interface: no server
  credentials live in CI, and Argo CD pulls rather than being pushed
  to.
- Shared services run once per host as Docker containers on a shared
  network — PostgreSQL 16 with pgvector, Redis, MinIO, and Traefik —
  and projects join that network and consume them by name. Cluster
  workloads reach the same stack through a per-target bridge Service
  (`agentic-retrieval-platform/deploy/targets/`), never through a per-project copy.
- Deployment targets are a property of the cluster: the bootstrap
  registers each cluster with a `platform-labs.dev/target` label and
  ApplicationSets render the matching overlay, so the same repo serves
  a single k3s host, a local k3s-in-Docker, or new servers later.

## Projects

### Agentic Retrieval Platform (`agentic-retrieval-platform/`)

A LangGraph agent service with a retrieve → generate → evaluate
state graph (with a conditional retry loop), served by FastAPI.

- **Hybrid retrieval** — dense vector search (pgvector cosine
  similarity) plus PostgreSQL full-text search, merged and re-ranked
  with reciprocal rank fusion (RRF). Embeddings and generation sit
  behind interfaces, so the service runs with deterministic local stubs
  and a real model drops in without code changes.
- **Two-layer evaluation harness** — layer 1 is deterministic
  retrieval metrics (hit rate, MRR) over a judged case set; layer 2
  decomposes each answer into atomic claims and scores them for
  groundedness, relevance, and completeness with a Jev-style claim
  verifier (one verdict per claim, pass rates aggregated in code).
- **GitOps** — `agentic-retrieval-platform-root` app-of-apps -> AppProject + ApplicationSet
  -> `agentic-retrieval-platform` Application per registered cluster; a Sync-hook Job (wave 0, after the bridge Service) seeds
  the shared Postgres. Verified end to end on a throwaway local k3s;
  raw output in `agentic-retrieval-platform/docs/`.
- **Measured baseline** (seed corpus, 6 judged cases):
  hit rate@5 **1.00**, MRR **0.917**, Jev groundedness pass rate
  **1.00**. The full eval, including the stricter claim-level
  relevance and completeness scores, is reproducible from
  `agentic-retrieval-platform/eval/`.

### Progressive Delivery Platform (`progressive-delivery-platform/`)

A small Go service released with Argo Rollouts canaries and gated by
Prometheus metrics, with server-side feature flags.

- **Canary** — 20% -> 50% -> 100% with pauses; a background analysis
  queries Prometheus for the canary pods' success rate and aborts the
  update on failure, automatically rolling back to the stable version.
- **Feature flags** — OpenFeature Go SDK with the flagd provider; flags
  live in git and a flip changes behavior without a redeploy.
- **Add-ons by GitOps** — Argo Rollouts is an Argo CD Application
  (`infra/argocd/progressive-delivery-platform/`); canary analysis uses
  the shared Prometheus (`infra/argocd/observability/`). Verified end to end on a
  throwaway local k3s; raw output in `progressive-delivery-platform/docs/`.

### Real-Time Decisioning Platform (`real-time-decisioning-platform/`)

A streaming decision service: a synthetic card-payment and equity-order
feed flows through Apache Kafka (KRaft, no ZooKeeper) into a Go decision
gate that returns `APPROVE` / `REVIEW` / `DECLINE` with reason codes.

- **Explainable rules** — amount limits, blocklists, event-time
  velocity, cross-border/high-risk MCC, price-band / fat-finger and
  quantity checks; deterministic (replay gives identical verdicts) and
  unit-tested.
- **Exactly-once** — verdicts and consumer offsets commit in one Kafka
  transaction; duplicate events are suppressed with claims on the shared
  Redis.
- **Operated against SLOs** — 99.5% availability and 99% of decisions
  under 250ms, with multi-window burn-rate alerts (Prometheus rules) and
  a Grafana dashboard, all as code on the shared observability stack.
  A git-driven fault drill demonstrates the error budget burning and the
  fast-burn alert firing; raw output in
  `real-time-decisioning-platform/docs/`.

### Real-Time Data Platform (`real-time-data-platform/`)

Change data capture into a lakehouse with classification-driven
governance (side project). Debezium streams PostgreSQL changes through
Kafka into a parquet lake on the shared MinIO; dbt models them in DuckDB.

- **Lineage** — OpenLineage events from Debezium, the sink and dbt land
  in Marquez, so a mart column traces back to its source table.
- **Governance** — one classification catalog generates role-based
  masking views and per-role serving files; retention and erasure jobs
  verify zero remaining rows in source, lake and warehouse and emit
  JSON + markdown evidence.
- **Read API** — FastAPI serves a mart with the caller's role applied.
- **Batch & stream processing** — Airflow (KubernetesExecutor) orchestrates
  ingest → dbt → quality gate → retention, with retry, backfill and
  gate-failure runs documented. A Flink job keeps exactly-once windowed
  aggregates over the CDC topic (1.26M events/s at p=4 on one node; no
  duplicates after a TaskManager kill). Spark on spark-operator rebuilds a
  dbt mart over 47.2M rows with an exact match. Reports are in
  `orchestration/RUNS.md`, `stream-processing/SCALE-TEST.md` and
  `batch-processing/SCALE-REPORT.md`.
- **Gated** — the Snowflake phase is code-complete but not connected
  (needs an account; see `real-time-data-platform/snowflake/README.md`).
  Measured results: `real-time-data-platform/docs/`.

### Applied ML Platform (`applied-ml-platform/`)

Classical ML with scheduled retraining and MLflow champion/challenger
promotion, plus LoRA fine-tuning of a small open model (side project).

- **Pipeline** — versioned features, scikit-learn baseline vs XGBoost on
  UCI Bank Marketing, split by real calendar time; ROC/PR AUC,
  precision/recall, Brier and calibration in a model-comparison report.
- **Retraining** — a CronJob releases the next time slice, registers a
  challenger and moves the `champion` alias only when a paired bootstrap
  shows a significant AUC win; every decision is an MLflow run. MLflow
  uses the shared PostgreSQL and MinIO.
- **Serving** — FastAPI prediction API with API-key RBAC and strict input
  validation, following the registry alias without redeploys.
- **LoRA** — PEFT fine-tune of Qwen2.5-0.5B-Instruct on CPU (no GPU on the
  verification box) for BANKING77 intent routing, with a before/after
  table and documented negative results.
  Measured results: `applied-ml-platform/docs/`.

### Agent Control Plane (`agent-control-plane/`)

Go control plane for fleets of endpoint agents, with an MCP tool-call
governance layer (side project).

- **Persistent connections** — WebSocket gateway with a tenant-sharded
  registry, heartbeats, half-open detection, policy push and draining on
  deploy. Measured: 3,000 concurrent agents on two gateways, 0 abnormal
  disconnects, policy push reached 100% of the fleet in 0.228 s, and a
  gateway restart drained 1,500 agents to the other replica with no drops.
- **PostgreSQL** — daily telemetry partitions, PgBouncer (transaction
  mode), a streaming replica, and a tuning pass with before/after
  `EXPLAIN ANALYZE` reports. Redis caches the hot reads.
- **Multi-tenant compliance** — repository-layer isolation plus row-level
  security, RBAC, a hash-chained append-only audit log, retention and
  erasure with evidence records, and a SOC 2-style controls mapping.
- **AI governance** — tool inventory (shadow-AI findings), redaction before
  storage, per-tenant allowlists, injection and rug-pull findings, and a
  risk register.
  Measured results: `agent-control-plane/reports/`.

### Golden Image Factory (`golden-image-factory/`)

A side project: an image pipeline on Packer, Ansible and PowerShell for Ubuntu
Server 24.04 and Windows Server 2022, built on local QEMU/KVM.

- **Images as code** — Packer HCL2 QEMU templates (Ubuntu autoinstall, Windows
  Autounattend with WinRM over HTTPS only), one command per image, a versioned
  and checksummed `images/manifest.json`.
- **Hardening roles** — Ansible `linux-baseline` (nftables default-deny as
  code, key-only SSH, auditd, sysctl) and `windows-baseline` over WinRM
  (firewall, SMB/TLS/LLMNR, services, account and audit policy). A second apply
  on each booted image reports 0 changed.
- **PowerShell** — provisioning scripts plus a `WinAutomation` module;
  PSScriptAnalyzer clean, Pester unit 28/28, smoke 16/16 inside the image.
- **Gated pipeline** — `azure-pipelines.yml` (Validate, SecurityScan with
  Semgrep + Trivy, BuildImages, SmokeTest, Publish) for a self-hosted agent, also
  run locally. A seeded vulnerable fixture fails the gate; the main tree passes.
- **Compliance** — the roles in check mode report manual drift on a booted image
  (`COMPLIANCE.md`). Cloud variants (azure-arm, amazon-ebs) are validate-clean
  only and have never been built live (`CLOUD-BUILDS.md`).

### Multi-Region GitOps Platform (`multi-region-gitops-platform/`)

A multi-tenant platform across two regions (AKS and EKS) driven by one
Argo CD fleet.

- **Cloud IaC, validated not applied**: OpenTofu modules for AKS
  (azurerm) and EKS (terraform-aws-modules), live roots per region with
  remote state, examples. CI runs `tofu validate`, tflint and trivy on
  them. No cloud account was used.
- **Tenants as data**: one directory per tenant. ApplicationSets over
  clusters × tenants render a Namespace (PSS restricted), ResourceQuota,
  LimitRange, NetworkPolicies, RBAC and an Argo CD AppProject per
  tenant.
- **Executed DR**: on a local two-region fleet (k3s in Docker, Velero to
  the shared MinIO, HAProxy global entry), two failover drills measured
  stateful RTO at 12 min 40 s on the first run, then 40 s with the fixed
  runbook. RPO was 26–30 s, and stateless traffic lost ≤ 1 sample.
  Runbook and raw evidence are in `multi-region-gitops-platform/docs/`.
- **EKS Operations Drill package** (`multi-region-gitops-platform/eks-drill/`):
  a scripted, short-lived EKS cluster (2 nodes, TTL-tagged) with IRSA, VPC
  CNI network policy, EBS CSI and ALB checks, a timed node-loss drill,
  scripted teardown with a residual-resource checklist, and a cost estimate.
  **Gated:** it has not been applied (needs an AWS login session); it is
  validated offline, including a `tofu plan` against a local mock.

### Service Mesh Governance Platform (`service-mesh-governance-platform/`)

Zero-trust networking and policy-as-code for the cluster, all through
Argo CD.

- **Istio**: mesh-wide STRICT mTLS. AuthorizationPolicies deny by
  default and then allow by SPIFFE identity, method and path. A
  plaintext client is refused, and an unauthorized meshed caller gets
  `403 RBAC: access denied`.
- **OPA Gatekeeper**: five ConstraintTemplates (owner labels, no
  floating tags, limits required, no privileged containers, allowed
  registries). They are enforced in the workload namespaces and run
  audit-only cluster-wide.
- **Trivy gate in CI**: fixable HIGH/CRITICAL image vulnerabilities and
  HIGH/CRITICAL misconfigurations fail the build before anything is
  pushed. A deliberately vulnerable base was shown failing. Raw output
  is in `service-mesh-governance-platform/docs/`.

## Infrastructure layers

Infrastructure is managed as code in three layers, split by what
each tool can actually manage:

| Layer | Tool | Manages |
|---|---|---|
| Provider-backed resources | OpenTofu (`infra/terraform/`) | GitHub repositories and configuration, Cloudflare DNS |
| Server configuration | Ansible (`infra/ansible/`) | OS hardening, Docker, k3s and Argo CD bootstrap on each server |
| In-cluster workloads | Argo CD | Everything running inside k3s, from this repository |

The VPS provider has no Terraform provider, so OpenTofu stops at the
provider APIs that exist and Ansible owns the servers from first SSH
login onward. After bootstrap, Ansible changes are rare; day-to-day
deployment is Argo CD's job.

## Repository layout

```
.
├── .github/workflows/                CI: image build -> GHCR -> kustomize tag bump
├── agentic-retrieval-platform/       FastAPI + LangGraph retrieval service
│   ├── app/                          Retrieval, graph, API, seeding
│   ├── eval/                         Two-layer eval harness (metrics + Jev claims)
│   ├── deploy/k8s/                   Target-agnostic base (CI bumps the image tag here)
│   ├── deploy/targets/               Per-target overlays (shared-services bridge)
│   └── docs/                         Raw verification output
├── progressive-delivery-platform/    Rollouts + flagd progressive delivery
│   ├── app/                          Go service (OpenFeature, Prometheus metrics)
│   ├── deploy/k8s/                   Rollout, AnalysisTemplate, flagd (Argo CD syncs)
│   └── docs/                         Raw verification output
├── multi-region-gitops-platform/     AKS + EKS fleet: tenants, ApplicationSets, DR
│   ├── infra/tofu/                   OpenTofu modules/live roots (validated, not applied)
│   ├── deploy/                       Tenant records, charts, stateful primary region
│   ├── global-entry/                 HAProxy global entry (local)
│   └── docs/                         DR runbook, drill results, raw proofs
├── service-mesh-governance-platform/ Istio mTLS/AuthZ, Gatekeeper policies, Trivy gate
│   ├── app/                          Go sample service (storefront / inventory)
│   ├── deploy/                       mesh/, gatekeeper/, workload/ (Argo CD syncs)
│   ├── policy-tests/                 gator verify suite
│   └── docs/                         Raw verification output
├── real-time-decisioning-platform/   Kafka (KRaft) decision pipeline with SLOs
│   ├── app/                          Go feed producer + decision gate (rules engine)
│   ├── deploy/k8s/                   Kafka, topics, gate, producer, dashboard
│   ├── deploy/monitoring/            SLO recording rules + burn-rate alerts
│   ├── deploy/targets/               Per-target overlays (shared Redis bridge)
│   └── docs/                         Raw verification output
├── real-time-data-platform/          CDC -> Kafka -> parquet lake -> dbt/DuckDB, lineage, governance
├── applied-ml-platform/              sklearn/XGBoost + MLflow champion/challenger retraining; LoRA track
├── agent-control-plane/              Go control plane: agent gateway, PgBouncer/replica/Redis, RBAC+audit, MCP governance
├── fleet-reliability-lab/            WP5 fleet reliability lab (design stage; build not started)
├── shared-services/                  Postgres+pgvector, Redis, MinIO, Traefik
│                                     (one shared Docker stack for all projects)
└── infra/                            OpenTofu (provider APIs) + Ansible (servers)
    ├── argocd/                       Argo CD roots, AppProjects, ApplicationSets,
    │                                 cluster registrations
    └── local/                        Throwaway local k3s + shared services for verification
```

## Running Agentic Retrieval Platform locally

```sh
# once: shared infrastructure (the one stack every project uses)
cd shared-services
docker network create shared-net
cp .env.example .env               # then change the passwords
docker compose up -d

# seed the corpus, then serve (DATABASE_URL must match .env)
cd ../agentic-retrieval-platform
docker compose run --rm api python -m app.seed
docker compose up -d --build
curl localhost:8000/health
curl -X POST localhost:8000/query \
  -H 'Content-Type: application/json' \
  -d '{"question": "What is the GitOps deployment flow?"}'
```

On a cluster, the same service is deployed by Argo CD — locally:

```sh
infra/local/agentic-retrieval-platform.sh up      # shared services + k3s + Argo CD + agentic-retrieval-platform-root
infra/local/agentic-retrieval-platform.sh down    # remove the cluster
infra/local/shared-services.sh down   # remove the shared stack + volumes
```

## Status

See [docs/STATUS.md](docs/STATUS.md) for the verified status of all subprojects, open PRs, and cleanup notes (verified 2026-12-27).

## License

Platform Labs is licensed under the [GNU Affero General Public License v3.0](LICENSE)
(AGPL-3.0-only). If the AGPL does not fit your use — for example, offering it as
a hosted service without publishing your modifications, or incorporating it into
proprietary software — a commercial license is available from SYLoop; see
[LICENSING.md](LICENSING.md) for details.

The Platform Labs name and logo are trademarks of Seongbin Yoon and are not
licensed under the AGPL. Forks must use a different name.

Contributions are accepted under the [Contributor License Agreement](CLA.md).
