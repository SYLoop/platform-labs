# Provider requirements. Compatible with both Terraform and OpenTofu
# (`tofu init` / `tofu plan`). No resources are defined yet; they are
# added per service next to this skeleton.
terraform {
  required_version = ">= 1.6"

  required_providers {
    github = {
      source  = "integrations/github"
      version = "~> 6.0"
    }
    cloudflare = {
      source  = "cloudflare/cloudflare"
      version = "~> 4.0"
    }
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

provider "github" {
  owner = var.github_owner
  token = var.github_token
}

provider "cloudflare" {
  api_token = var.cloudflare_api_token
}
