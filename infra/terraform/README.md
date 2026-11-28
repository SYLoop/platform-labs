# terraform/ — provider-backed resources

OpenTofu/Terraform skeleton for the resources that HAVE a provider:

- **GitHub** (`integrations/github`): project repos, GitOps repo,
  Actions secrets/variables configuration (values injected at apply
  time, never stored in this repo).
- **Cloudflare** (`cloudflare/cloudflare`): DNS records pointing at
  the servers / Traefik entry points.
- **Tailscale** (`tailscale/tailscale`): tailnet ACLs that let the two
  VPS servers reach each other's services over the mesh.

There is intentionally **no VPS provider**: ServaRICA is WHMCS-based
with no Terraform provider, so server provisioning/configuration is
Ansible's job (see `../ansible/`).

## State

State is kept out of git. Either keep the state file locally on the
operator machine (it is covered by the root `.gitignore` convention:
`*.tfstate*`, `terraform.tfvars`) or add an uncommitted `backend.tf`
with a remote backend. State contains secrets in plain text; treat
the state file itself as a credential.

## Usage

```sh
export TF_VAR_github_token=... TF_VAR_cloudflare_api_token=... TF_VAR_tailscale_api_key=...
tofu init
tofu plan
tofu apply
```

## Adding resources

Add one `.tf` file per service (e.g. `github_poc_a.tf`,
`dns_poc_a.tf`) rather than growing a single main.tf. Resource blocks
land here as each service is actually deployed; this skeleton ships
with providers and variables only, no fake resources.
