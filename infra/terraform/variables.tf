# Supply real values through TF_VAR_* environment variables or a local
# terraform.tfvars that is gitignored. Never commit real tokens.

variable "github_owner" {
  type        = string
  description = "GitHub user/org that owns the project and GitOps repos."
  default     = "yansigit"
}

variable "github_token" {
  type        = string
  description = "GitHub token with repo scope. Env: TF_VAR_github_token."
  sensitive   = true
  default     = ""
}
