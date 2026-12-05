# terraform/ — provider-backed resources

OpenTofu configuration for the resources that HAVE a provider.
Currently codified:

- **GitHub** (`integrations/github`): the `platform-labs` repository
  itself — name, public visibility, description, topics, feature and
  merge settings (`github_platform_labs.tf`), plus its default branch.
  The repo was imported into local state on 2026-11-28; `tofu plan`
  reports no changes against live. Actions permissions are at GitHub
  defaults and there are no Actions secrets or variables on the repo,
  so nothing Actions-related is codified yet.

Deliberately NOT here:

- **Cloudflare**: the only Cloudflare resources in use (the
  mcp-mailbox Worker + D1 database) are managed with wrangler outside
  this repo, and no DNS records are codified here, so the Cloudflare
  provider is not declared. Add it when a Cloudflare resource is
  actually managed from here.
- **Tailscale**: dropped 2026-11-28. The two VPS boxes have separate
  roles and no private cross-server traffic, so there are no ACLs to
  manage.
- **VPS servers**: ServaRICA is WHMCS-based with no Terraform provider,
  so server provisioning/configuration is Ansible's job (see
  `../ansible/`).

- **Agent Control Plane** (`agent-control-plane/`): adds no
  provider-backed resource. Its pieces fall under the other layers:
  - the PostgreSQL database and roles are created by its bootstrap Job
    against the shared instance;
  - the GHCR image is pushed by GitHub Actions with the built-in token;
  - the k8s workload comes through Argo CD;
  - the Secret and GitOps root come through Ansible or
    `infra/local/cluster.sh`.
  Nothing was added here, and nothing was applied.

## State

State is local and kept out of git (root `.gitignore` covers
`*.tfstate*`, `*.tfplan`, `terraform.tfvars`, `.terraform/`). State can
contain secrets in plain text; treat the state file itself as a
credential. `.terraform.lock.hcl` IS committed, so provider versions
stay reproducible.

## Usage

The GitHub token comes from the operator's `gh` CLI login (never
commit a token):

```sh
export TF_VAR_github_token="$(gh auth token)"
tofu init
tofu plan
tofu apply
```

The existing repo was adopted with:

```sh
tofu import github_repository.platform_labs platform-labs
tofu import github_branch_default.platform_labs platform-labs
```

## Adding resources

Add one `.tf` file per service (e.g. `github_<name>.tf`) rather than
growing a single main.tf. Resource blocks land here as each service is
actually deployed; do not add fake resources.
