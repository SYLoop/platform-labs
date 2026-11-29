variable "region" {
  description = "AWS region backing fleet region region-west."
  type        = string
  default     = "us-west-2"
}

variable "cluster_admin_principal_arns" {
  description = "IAM roles with cluster admin (EKS access entries)."
  type        = list(string)
  default     = []
}

variable "endpoint_public_access_cidrs" {
  description = "CIDRs allowed to reach the public API endpoint (CI, Argo CD management cluster egress)."
  type        = list(string)
  default     = []
}
