# Lab-wide inputs. Supply real values through TF_VAR_* environment
# variables or a local terraform.tfvars that is gitignored.

variable "region" {
  type        = string
  description = "AWS region for the lab. ca-central-1 (Montreal) matches the ServaRICA latency profile and keeps data in Canada; some services/models land in us-east-1 first, so modules may override per-resource."
  default     = "ca-central-1"
}

variable "environment" {
  type        = string
  description = "Environment label used in names and tags: 'baseline' for the always-on stack, or a drill id (e.g. 'drill-2026-12-eks1') for drill-scoped stacks."
  default     = "baseline"
}

variable "enable_baseline" {
  type        = bool
  description = "Whether the always-on ~$12/mo slimmed baseline (prototype DB storage, business site, state storage, capped logs) is part of this stack. Baseline and drills are usually separate applies of the same root module."
  default     = true
}

variable "enable_eks_drill" {
  type        = bool
  description = "Whether to include the EKS + Karpenter drill cluster from modules/compute. Drill-scoped: apply Saturday, destroy Sunday."
  default     = false
}

variable "enable_batch" {
  type        = bool
  description = "Whether to include the AWS Batch (Spot) compute environment for compile/eval fan-out."
  default     = false
}

variable "schedules" {
  type = list(object({
    name   = string
    cron   = string
    target = string
    input  = optional(string, "{}")
  }))
  description = "Cron schedules for modules/events. Target is a logical key: 'doorkeeper' (always available) or 'batch_fanout' (only when enable_batch is true)."
  default     = []
}

variable "budget_alert_email" {
  type        = string
  description = "Email address for AWS Budgets alarms from modules/guardrails. Env: TF_VAR_budget_alert_email."
  default     = ""
}

variable "monthly_budget_usd" {
  type        = number
  description = "The lab's hard monthly cap in USD, enforced by modules/guardrails (budget ladder + kill switch + per-service ceilings). 100 is the design point: slimmed baseline ~$12 + elastic envelope ~$55 + drill envelope ~$33. See the design doc, 'Hard cap: US$100/month'. Env: TF_VAR_monthly_budget_usd."
  default     = 100
}

variable "cpu_architecture" {
  type        = string
  description = "CPU architecture for all lab compute. 'arm64' (Graviton) is the default and the design point — best price/performance across EKS nodes, Lambda, Fargate, and Batch. Set to 'x86_64' only as a fallback for a workload with an x86-only dependency; the compute module translates this into instance families / runtime platforms."
  default     = "arm64"

  validation {
    condition     = contains(["arm64", "x86_64"], var.cpu_architecture)
    error_message = "cpu_architecture must be 'arm64' or 'x86_64'."
  }
}

variable "eks_kubernetes_version" {
  type        = string
  description = "EKS Kubernetes version for drills. MUST track the current version: clusters past standard support bill $0.60/hr instead of $0.10/hr for the control plane. TODO: pin at first drill."
  default     = ""
}

variable "doorkeeper_token_param" {
  type        = string
  description = "SSM parameter NAME holding the doorkeeper API bearer token (for example /agent-lab/baseline/app/doorkeeper-token). No default — set TF_VAR_doorkeeper_token_param and create the SecureString parameter before apply. The name is passed to the doorkeeper Lambda as DOORKEEPER_TOKEN_PARAM; the value never enters OpenTofu state."
}
