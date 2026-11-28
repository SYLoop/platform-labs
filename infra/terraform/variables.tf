# All values are placeholders. Supply real values through TF_VAR_*
# environment variables or a local terraform.tfvars that is gitignored.
# Never commit real tokens.

variable "github_owner" {
  type        = string
  description = "GitHub user/org that owns the project and GitOps repos."
  default     = "yansigit"
}

variable "github_token" {
  type        = string
  description = "GitHub token with repo + admin:repo_hook scopes. Env: TF_VAR_github_token."
  sensitive   = true
  default     = ""
}

variable "cloudflare_api_token" {
  type        = string
  description = "Cloudflare API token scoped to DNS edit on the project zone. Env: TF_VAR_cloudflare_api_token."
  sensitive   = true
  default     = ""
}

variable "cloudflare_zone_id" {
  type        = string
  description = "Zone ID of the domain the projects are published under."
  default     = ""
}

variable "tailscale_api_key" {
  type        = string
  description = "Tailscale API key for ACL management. Env: TF_VAR_tailscale_api_key."
  sensitive   = true
  default     = ""
}

variable "tailscale_tailnet" {
  type        = string
  description = "Tailnet name (usually the login email or org name)."
  default     = ""
}
