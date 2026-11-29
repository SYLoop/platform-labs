# Infrastructure as Code

The infrastructure is split by what each tool can actually manage.
Three layers, three tools, no overlap:

| Layer | Tool | Manages |
|---|---|---|
| Provider-backed resources | Terraform / OpenTofu (`terraform/`) | GitHub repos and Actions configuration, Cloudflare DNS records |
| Server configuration | Ansible (`ansible/`) | OS hardening, firewall, unattended upgrades, Docker + Compose on each VPS; on the side-project box also the shared-services compose stack, k3s and Argo CD install |
| In-cluster workloads | Argo CD (GitOps repo) | Everything running inside k3s, including the applications |

## Why Ansible for the servers

The VPS host is ServaRICA, a WHMCS-based provider. There is no
Terraform provider for it: a server is ordered through the web panel
and arrives as a plain Debian box. Terraform therefore stops at the
provider APIs that do exist (GitHub, Cloudflare), and Ansible owns
everything from first SSH login onward. After the bootstrap, Ansible
changes are rare; day-to-day deployment is Argo CD's job.

## What Ansible codifies (`ansible/bootstrap.yml`)

The playbook was written against the live servers on 2026-11-28 and
converges to exactly what is running — `ansible-playbook bootstrap.yml
--check --diff` reports no changes on either box.

Common layer (both boxes):

- SSH hardening drop-in `/etc/ssh/sshd_config.d/00-hardening.conf`:
  key-only root login (`PermitRootLogin prohibit-password`,
  `PasswordAuthentication no`). The agent box's drop-in additionally
  sets `KbdInteractiveAuthentication no`. (A cloud-init leftover,
  `50-cloud-init.conf`, also exists on both boxes; sshd's first-match
  rule means the hardening file wins, and Ansible leaves it alone.)
- ufw enabled: default deny incoming / allow outgoing / deny routed,
  logging low, TCP 22/80/443 allowed in.
- `unattended-upgrades` installed and enabled
  (`/etc/apt/apt.conf.d/20auto-upgrades`); the package's stock
  `50unattended-upgrades` file is not managed.
- Docker Engine + Compose plugin from Docker's official apt repo
  (`/etc/apt/sources.list.d/docker.list`, key in
  `/etc/apt/keyrings/docker.asc`), service enabled. There is no
  `/etc/docker/daemon.json`.

Side-project box only (V2):

- External Docker network `shared-net` and the shared-services compose
  project at `/opt/side-projects/shared-services` (Postgres 16 +
  pgvector, Redis 7, MinIO, Traefik), deployed from this repo's
  `shared-services/docker-compose.yml`. Host ports bind to 127.0.0.1
  and the k3s bridge address 10.42.0.1 only. The project's `.env`
  lives on the server and is never read into git; Ansible only checks
  that it exists and re-runs `docker compose up -d` when the compose
  file changes.
- k3s v1.37.2 (single node, official installer, no extra flags, no
  `/etc/rancher/k3s/config.yaml`).
- Argo CD v3.6.3 installed from the upstream manifest
  (`manifests/install.yaml` via `kubectl apply`) — not Helm; there is
  no Helm binary on the box.
- The `docker-compose.cluster-bridge.yml` override
  (`shared_services_cluster_bridge_addr`, default the k3s `cni0`
  address `10.42.0.1`), which publishes the shared services on a
  host-internal address for in-cluster consumers. This replaces the
  hard-coded `10.42.0.1` bindings that used to sit in the base compose
  file and made it fail on any host without k3s.
- GitOps bootstrap, three objects only: the cluster registration
  `infra/argocd/clusters/<platform_target>.yaml`, the `agentic-retrieval-platform-secrets`
  Secret (values from Vault/environment, `no_log`), and the
  `agentic-retrieval-platform-root` app-of-apps. Argo CD creates the rest (AppProject,
  ApplicationSet, `agentic-retrieval-platform` Application) from `infra/argocd/agentic-retrieval-platform/`.
  A legacy hand-made `agentic-retrieval-platform` Application is handed over to the
  ApplicationSet under the same name.

The agent box (V3) gets the common layer only. Its agent runtime and
tunnel services are managed outside this playbook.

## Multi-server design

There are two VPS servers:

- **agent box** (V3) — runs the 24/7 agent workloads
- **side-project box** (V2) — runs the shared services and the applications

Both live in ONE Ansible inventory (groups `agents` and
`sideprojects`; see `ansible/inventory.example.yml` — the real
`inventory.yml` is gitignored) so a bootstrap or a hardening change
applies to the fleet, not to one machine at a time.

Each box is self-contained. The shared services live on the
side-project box and are consumed from inside that box: containers
reach them over the `shared-net` Docker network, and k3s workloads
reach them through the per-target bridge (`10.42.0.1` for target
`k3s-host`; see `agentic-retrieval-platform/deploy/targets/`). Nothing
database-shaped is exposed on the public internet; host ports bind to
loopback and the bridge address only, and Docker-published ports
bypass ufw, so the bindings are the real firewall for those services.

## Secrets

No credentials in git, in any layer: Terraform variables come from the
environment or a local `*.tfvars` (gitignored, state also kept out of
git), Ansible secrets from Ansible Vault or the environment, and
in-cluster secrets from Kubernetes Secrets created out of band.

## Design note — 2026-11-28: Tailscale dropped

The two VPS boxes have separate roles (V3 = agent-dedicated, V2 =
side-project services) and each box is self-contained: shared services
live inside the V2 cluster network and the agent box runs independently.
There is no private cross-server traffic, so the Tailscale mesh layer
(and its Terraform provider / Ansible stage) was removed. Server
management is key-only SSH to root over the public IPs. Revisit only
if a concrete cross-server need appears (e.g. the agent box consuming
a V2 database directly).

## Argo CD layout (`argocd/`) and local verification (`local/`)

| Path | Applied by | Contents |
|---|---|---|
| `clusters/<target>.yaml` | bootstrap | in-cluster registration labelled `platform-labs.dev/target` (no credentials) |
| `agentic-retrieval-platform-root.yaml` | bootstrap | app-of-apps -> `agentic-retrieval-platform/` (AppProject + ApplicationSet) |
| `observability-root.yaml` | bootstrap (+ Secret `monitoring/grafana-admin`) | app-of-apps -> `observability/`: the ONE shared Prometheus (projects add rule files as values) and Grafana (dashboards from labelled ConfigMaps in any namespace) |
| `progressive-delivery-platform-root.yaml` | bootstrap | app-of-apps -> `progressive-delivery-platform/` (Argo Rollouts, workload; analysis uses the shared Prometheus) |
| `real-time-decisioning-platform-root.yaml` | bootstrap | app-of-apps -> `real-time-decisioning-platform/` (AppProject + ApplicationSet) |
| `service-mesh-governance-platform-root.yaml` | bootstrap | app-of-apps -> `service-mesh-governance-platform/`: AppProject and wave-ordered Applications (istio-base, gatekeeper, istiod, mesh baseline, policy library, workload) |
| `multi-region-gitops-platform-root.yaml` | `local/multi-region.sh up` | app-of-apps -> `multi-region-gitops-platform/`: fleet AppProject, ApplicationSets over clusters (`platform-labs.dev/fleet=multi-region`) × tenants, stateful primary, Velero per region; `clusters/examples/` = AKS/EKS registrations (not applied) |

Deploy targets: `k3s-host` (k3s on the host running the shared-services
stack) and `k3s-in-docker` (local). New servers pick a target in
Ansible (`platform_target`); no manifest changes are needed unless the
host layout is new.

`local/cluster.sh` is the shared throwaway cluster (k3s in Docker on the
default bridge, kube-proxy nftables, flannel host-gw, Argo CD pinned to
the Ansible version); `local/shared-services.sh` runs the one shared
stack with generated passwords kept outside the repo;
`local/agentic-retrieval-platform.sh` is the Agentic Retrieval Platform
bootstrap (shared services, cluster, Secret, root);
`local/cluster.sh up observability progressive-delivery-platform` brings up the
Progressive Delivery Platform and
`local/cluster.sh up observability real-time-decisioning-platform` the
Real-Time Decisioning Platform (with `local/shared-services.sh up` first
for its Redis). `local/cluster.sh up service-mesh-governance-platform` brings up the
Service Mesh Governance Platform (no shared services needed).
`local/multi-region.sh up|down` is the Multi-Region
GitOps Platform fleet: the management cluster (Argo CD) plus
`region-east` and `region-west` started with `cluster.sh`
(`INSTALL_ARGOCD=0`, `PUBLISH` for NodePorts), registered as Argo CD
cluster Secrets, Velero credentials scoped to one bucket on the shared
MinIO, and the HAProxy global entry. `cluster.sh` creates the Grafana admin Secret with a
generated password when it applies the observability root; Ansible does
the same on servers.

OpenTofu is unchanged by the GitOps wiring: it has no provider-backed
resource to add (the GHCR package's public visibility is a GitHub
package setting the GitHub provider does not manage).
