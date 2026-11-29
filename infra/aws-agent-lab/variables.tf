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
  description = "Whether the always-on ~$25/mo baseline (prototype DB, cache, business site, metrics) is part of this stack. Baseline and drills are usually separate applies of the same root module."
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

variable "budget_alert_email" {
  type        = string
  description = "Email address for AWS Budgets alarms from modules/guardrails. Env: TF_VAR_budget_alert_email."
  default     = ""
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
