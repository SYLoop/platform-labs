# Multi-Region GitOps Platform

A personal platform-engineering project: one Argo CD fleet that runs a
multi-tenant platform across two regions, an AKS region and an EKS region,
with documented and drilled disaster recovery.

* **Cloud layer (validated, not applied).** These are production-grade
  OpenTofu modules for AKS (azurerm) and EKS (terraform-aws-modules/eks),
  with live roots per region, remote state and examples. No cloud account
  was used and nothing was planned or applied.
* **Fleet layer (exercised locally).** Two k3s-in-Docker clusters,
  `region-east` and `region-west`, are registered to one Argo CD.
  ApplicationSets fan tenants out over clusters × tenants. Velero backs
  up to the one shared MinIO, and HAProxy acts as the global entry.
* **DR (executed twice).** Each drill killed a region, failed traffic and
  state over, and measured RTO and RPO. The runbook in
  [docs/dr-runbook.md](docs/dr-runbook.md) was written from those drills.

## What was validated vs. exercised

| Area | Cloud (AKS + EKS) | Local fleet (k3s-in-Docker) | Evidence |
|---|---|---|---|
| Cluster IaC | **validated, not applied**: `tofu init -backend=false && tofu validate` on 2 modules, 2 live roots and 2 examples; tflint (azurerm 0.33 / aws 0.50 rulesets); trivy config with no HIGH/CRITICAL findings | n/a (`infra/local/cluster.sh`) | [docs/proofs/tofu-validate.txt](docs/proofs/tofu-validate.txt), CI `iac` job |
| Remote state | azurerm backend (partial config) / S3 backend with `use_lockfile`, `backend.hcl.example` only | n/a | `infra/tofu/live/*` |
| Cluster registration | example Secrets with AKS workload identity (`execProviderConfig`) and EKS `awsAuthConfig`, **not applied** | Argo cluster Secrets from `multi-region.sh register`, **exercised** | `infra/argocd/multi-region-gitops-platform/clusters/examples/` |
| Tenant fan-out (ApplicationSets: clusters × tenants) | same manifests | **exercised**: 2 tenants × 2 regions, Synced/Healthy | [docs/proofs/isolation.txt](docs/proofs/isolation.txt) |
| AppProject per tenant | same | **exercised**: an out-of-scope destination is refused | isolation proof |
| ResourceQuota / LimitRange | same | **exercised**: defaults injected, oversized pod refused | isolation proof |
| RBAC (tenant groups) | AAD groups / EKS access entries map to the same group names | **exercised** (`kubectl auth can-i --as-group`) | isolation proof |
| Pod Security (restricted) | same | **exercised**: privileged pod refused | isolation proof |
| NetworkPolicy | **enforced by the dataplane**: Cilium (AKS `network_policy = "cilium"`), VPC CNI `enableNetworkPolicy` (EKS) | **rendered, applied and CI-checked, NOT enforced** (local kernel gap, see below) | isolation proof, CI guard rails |
| Global entry | Azure Front Door or Route 53 failover records (design only) | **exercised**: HAProxy health-checked active-active web and active-passive ledger | drill proofs |
| Backup / restore | Velero with native plugins and a geo-redundant bucket (design only) | **exercised**: Velero 1.18 + kopia FS backup to the shared MinIO, cross-region restore | drill proofs |
| DR drill (RTO/RPO) | not executed | **executed twice** | [docs/dr-drill-results.md](docs/dr-drill-results.md) |

### EKS Operations Drill package (live run gated on an AWS login session)

[eks-drill/](eks-drill/README.md) turns "EKS module validated" into a
ready-to-run, short-lived live drill (OpenTofu cluster, Argo CD app-of-apps
reusing this platform's charts, four EKS surface checks, a timed node-loss
drill, scripted teardown and verification, cost estimate). Nothing in it has
been applied; the offline evidence is in
[eks-drill/docs/evidence/](eks-drill/docs/evidence/).

### Known local gap: NetworkPolicy enforcement

The box kernel (6.12, `CONFIG_IP_SET`, `CONFIG_NETFILTER_NETLINK_QUEUE`
and `CONFIG_NETFILTER_XT_TARGET_CT` all unset) cannot run any of the
policy engines we tried:

* k3s's kube-router controller logs `Skipping network policy controller
  start, ipset save failed`.
* Calico 3.33 in nftables mode still shells out to `ipset` and never
  turns ready.
* Cilium 1.20 runs, but its iptables rules need the `CT` target, so pods
  could not reach the API.
* kube-network-policies needs NFQUEUE.

So in the local regions the policies are applied, but cross-tenant
traffic is not blocked, and the isolation proof says so. This was not
papered over. The policies are guarded in CI instead: every foundation
must render default-deny (Ingress+Egress), allow-same-namespace,
allow-dns and an explicit external ingress rule. On AKS and EKS the
modules turn on a dataplane that enforces them.

## Layout (3 layers)

```
infra/tofu/                 layer 1: clusters (OpenTofu, cloud)
  modules/aks-cluster       AKS: CNI Overlay + Cilium, AAD RBAC, workload identity, zonal pools
  modules/eks-cluster       EKS: VPC (3 AZ), access entries, VPC CNI network policy, add-ons
  live/region-east-aks      eastus2 root, azurerm backend
  live/region-west-eks      us-west-2 root, S3 backend
  examples/                 minimal module usage
eks-drill/                  live EKS drill package (not applied; see eks-drill/README.md)
../infra/local/multi-region.sh   layer 1 locally: mgmt + 2 regions + global entry
../infra/argocd/multi-region-gitops-platform/   layer 2: fleet GitOps (AppProject, ApplicationSets, Velero)
deploy/                     layer 3: what runs on the regions
  tenants/<t>/tenant.yaml   tenant onboarding record (one directory = one tenant)
  failover/primary.yaml     active region for stateful services
  charts/tenant-foundation  Namespace (PSS restricted), quota, limits, NetworkPolicies, RBAC
  charts/tenant-project     Argo CD AppProject per tenant
  charts/tenant-web         stateless tenant app (active-active)
  charts/ledger             stateful demo service (active-passive) used to measure RPO
  charts/backup-schedule    Velero Schedule for the stateful tier (primary region only)
global-entry/               HAProxy (stand-in for Front Door / Route 53)
policies/                   Kyverno ValidatingPolicies (CEL); policy-tests/ = must-fail fixtures
scripts/                    render.sh, check-guardrails.py, dr-restore.sh
docs/                       DR runbook, drill results, raw proofs
```

## How the ApplicationSets fan out

* `mrgp-tenant-projects` uses a git files generator over
  `deploy/tenants/*/tenant.yaml` to create one AppProject per tenant.
  The project allows only this repo, only namespace `tenant-<t>` and no
  cluster-scoped kinds.
* `mrgp-tenant-foundations` and `mrgp-tenant-workloads` are a matrix of
  clusters (`platform-labs.dev/fleet=multi-region`) × tenant files. The
  region comes from the cluster label. Adding a region is one cluster
  Secret; adding a tenant is one directory.
* `mrgp-stateful-primary` is a nested matrix: tenant file × the cluster
  whose region equals `primaryRegion`, × the stateful components.
  Changing one line in git moves the ledger and its backup Schedule, and
  the old copy is pruned when the old region comes back.
* `mrgp-velero` installs Velero in every region against one fleet-wide
  backup location. The S3 URL comes from a cluster annotation.

## Shared services and resources

MinIO comes from the shared-services stack (`infra/local/shared-services.sh`),
which runs once for all projects. This project only adds the bucket
`velero-fleet` and a scoped key with a bucket-only policy. The key is
generated into `~/.config/platform-labs/velero.env` (0600) and is never
put in git. Every container and pod has requests and limits, including
the k3s nodes (`--memory`), HAProxy, Velero and the node-agent.

## Run it locally

```
sudo sysctl -w fs.inotify.max_user_instances=1024 fs.inotify.max_user_watches=524288
infra/local/multi-region.sh up        # shared services, mgmt Argo CD, 2 regions, global entry
curl 127.0.0.1:8081/                  # tenant-alpha web (east/west alternate)
curl 127.0.0.1:8083/ledger.txt        # ledger, served by the primary region
infra/local/multi-region.sh down && infra/local/shared-services.sh down
```

## Cloud equivalents (design, not deployed)

| Local | AKS region | EKS region |
|---|---|---|
| HAProxy global entry | Azure Front Door (health probes, priority routing for the stateful origin) | Route 53 failover/latency records with health checks |
| MinIO `velero-fleet` | Storage account with GZRS / object replication | S3 with Cross-Region Replication |
| Velero AWS plugin + static key | Velero Azure plugin + workload identity | Velero AWS plugin + EKS Pod Identity |
| Argo cluster Secret with SA token | `execProviderConfig` (kubelogin, workload identity) | `awsAuthConfig` (IAM role) |
| k3s embedded policy (not enforced here) | Cilium dataplane | VPC CNI network policy agent |

## CI

`.github/workflows/multi-region-gitops-platform.yml`:

* `iac`: tofu fmt/init/validate on every root, tflint and trivy.
* `manifests`: helm lint, then render tenant × region the way the
  ApplicationSets do, followed by guard rails, kubeconform (core + CRD
  schemas), Kyverno (renders must pass, fixtures must fail) and
  `haproxy -c`.
