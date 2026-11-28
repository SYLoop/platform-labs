# Infrastructure as Code

The infrastructure is split by what each tool can actually manage.
Three layers, three tools, no overlap:

| Layer | Tool | Manages |
|---|---|---|
| Provider-backed resources | Terraform / OpenTofu (`terraform/`) | GitHub repos and Actions configuration, Cloudflare DNS records, Tailscale ACLs |
| Server configuration | Ansible (`ansible/`) | OS hardening, Docker, k3s, Argo CD install, Tailscale join on each VPS |
| In-cluster workloads | Argo CD (GitOps repo) | Everything running inside k3s, including the shared services and the POCs |

## Why Ansible for the servers

The VPS host is ServaRICA, a WHMCS-based provider. There is no
Terraform provider for it: a server is ordered through the web panel
and arrives as a plain Debian box. Terraform therefore stops at the
provider APIs that do exist (GitHub, Cloudflare, Tailscale), and
Ansible owns everything from first SSH login onward: hardening,
Docker, k3s, Argo CD bootstrap, and joining the tailnet. After the
bootstrap, Ansible changes are rare; day-to-day deployment is Argo
CD's job.

## Multi-server design

There are two VPS servers:

- **agent box** — runs the 24/7 agent workloads
- **side-project box** — runs the shared services and the POCs

Both live in ONE Ansible inventory (`ansible/inventory.example.yml`,
groups `agents` and `sideprojects`) so a bootstrap or a hardening
change applies to the fleet, not to one machine at a time.

Shared services do not have to live on the same box as their
consumers. Services are reachable across servers over **Tailscale**
(a WireGuard mesh): each server joins the tailnet during bootstrap,
and cross-server traffic (for example the agent box querying Postgres
on the side-project box) goes to the peer's Tailscale address, never
to a public port. Nothing database-shaped is exposed on the public
internet; the only public surface is what Traefik/Cloudflare
deliberately publishes.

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
management is key-only SSH. Revisit only if a concrete cross-server
need appears (e.g. the agent box consuming a V2 database directly).
