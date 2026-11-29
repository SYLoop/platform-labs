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
- The `agentic-retrieval-platform` Argo CD Application (this repo, path
  `agentic-retrieval-platform/deploy/k8s`, automated prune + selfHeal,
  `CreateNamespace=true`, destination namespace `agentic-retrieval-platform`).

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
reach them through the bridge address 10.42.0.1. Nothing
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
