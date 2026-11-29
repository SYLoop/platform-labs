variable "environment" {
  type        = string
  description = "Environment label for names/tags."
}

variable "enable_eks_drill" {
  type        = bool
  description = "Include the EKS + Karpenter drill cluster. Drill-scoped: apply Saturday, destroy Sunday (the control plane alone bills ~$73/mo if forgotten)."
  default     = false
}

variable "enable_batch" {
  type        = bool
  description = "Include the AWS Batch (Graviton Spot) compute environment for compile/eval fan-out."
  default     = false
}

variable "eks_kubernetes_version" {
  type        = string
  description = "EKS Kubernetes version. Must track current: versions past standard support bill $0.60/hr instead of $0.10/hr for the control plane."
  default     = ""
}

variable "cpu_architecture" {
  type        = string
  description = "arm64 (Graviton) by design; x86_64 only as a documented fallback. Drives instance families, Lambda architectures, and Fargate runtime_platform."
  default     = "arm64"
}

variable "worker_instance_families" {
  type        = list(string)
  description = "Karpenter worker families. ARM-first defaults: compute (c7g/c8g), general (m7g/m8g), memory (r7g). If cpu_architecture is x86_64, the caller must override with x86 families (c7i/m7i/r7i) — the defaults are deliberately ARM."
  default     = ["c7g", "c8g", "m7g", "m8g", "r7g"]
}

variable "system_node_instance_type" {
  type        = string
  description = "On-demand ARM instance for the EKS system node group (CoreDNS etc.). Small on purpose: it is the one always-on-during-a-drill node, bought for stability, not capacity."
  default     = "t4g.medium"
}

variable "vpc_id" {
  type        = string
  description = "VPC id from modules/network."
  default     = null
}

variable "public_subnet_ids" {
  type        = list(string)
  description = "Public subnet ids from modules/network."
  default     = []
}

variable "session_table_name" {
  type        = string
  description = "DynamoDB session table from modules/state (doorkeeper IAM)."
  default     = null
}

variable "work_queue_url" {
  type        = string
  description = "SQS work queue URL from modules/state (doorkeeper IAM)."
  default     = null
}

variable "artifact_bucket" {
  type        = string
  description = "S3 artifact bucket from modules/state."
  default     = null
}
