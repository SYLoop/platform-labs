variable "region" {
  description = "AWS region for the drill."
  type        = string
  default     = "us-west-2"
}

variable "azs" {
  description = "Exactly two availability zones. Explicit (no data source) so the plan is reproducible offline; one managed node per AZ."
  type        = list(string)
  default     = ["us-west-2a", "us-west-2b"]

  validation {
    condition     = length(var.azs) == 2
    error_message = "The drill uses exactly two AZs (one node each)."
  }
}

variable "name" {
  description = "Cluster name; also the prefix of every drill resource."
  type        = string
  default     = "eks-drill"

  validation {
    condition     = can(regex("^eks-drill[a-z0-9-]{0,24}$", var.name))
    error_message = "name must start with eks-drill (the teardown verification finds resources by that prefix and by the drill tag)."
  }
}

variable "kubernetes_version" {
  description = "EKS Kubernetes version (same default as modules/eks-cluster)."
  type        = string
  default     = "1.34"
}

variable "vpc_cidr" {
  description = "VPC CIDR (the same range the region-west root uses; the drill replaces it, it does not peer)."
  type        = string
  default     = "10.20.0.0/16"
}

variable "node_instance_type" {
  description = "Smallest viable node type: t3.medium (2 vCPU, 4 GiB, 17 pods per node) fits the add-ons, Argo CD and the workloads; t3.small (11 pods) does not."
  type        = string
  default     = "t3.medium"
}

variable "operator_cidr" {
  description = "Your public IP as a /32 (scripts/apply.sh fills it in). The only CIDR allowed on the public API endpoint."
  type        = string

  validation {
    condition     = can(cidrhost(var.operator_cidr, 0)) && !contains(["0.0.0.0/0", "::/0"], var.operator_cidr)
    error_message = "operator_cidr must be a CIDR and must not be open to the world."
  }
}

variable "ttl_hours" {
  description = "Drill time-to-live, written to the ttl-hours tag. The budget target is under 4."
  type        = number
  default     = 4
}

variable "expires_at" {
  description = "RFC 3339 UTC time at which the cluster must be gone (scripts/apply.sh sets now + ttl_hours). Written to the expires-at tag."
  type        = string
}

variable "bucket_suffix" {
  description = "Globally-unique suffix for the drill bucket (scripts/apply.sh uses the account id)."
  type        = string
}
