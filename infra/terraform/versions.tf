# Provider requirements. Compatible with both Terraform and OpenTofu
# (`tofu init` / `tofu plan`).
terraform {
  required_version = ">= 1.6"

  required_providers {
    github = {
      source  = "integrations/github"
      version = "~> 6.0"
    }
    # Cloudflare provider intentionally absent: the only Cloudflare
    # resources in use (the mcp-mailbox Worker + D1) are wrangler-managed
    # outside this repo, and no DNS records are codified here. Re-add the
    # provider when a Cloudflare resource is actually managed from here.
    #
    # Tailscale provider intentionally absent: dropped 2026-11-28.
    # The two VPS boxes have separate roles (agent box vs side-project
    # box) and each is self-contained, so there is no private
    # cross-server traffic to manage. Re-add only if a concrete
    # cross-server need appears.
  }

  # State is deliberately NOT configured here: it is kept out of git.
  # Use a local state file on the operator machine (gitignored) or
  # configure a remote backend in a backend.tf that is not committed.
}
