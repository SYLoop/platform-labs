variable "name" {
  description = "Cluster name; also the prefix for the VPC and IAM resources."
  type        = string

  validation {
    condition     = can(regex("^[a-z0-9][a-z0-9-]{1,36}[a-z0-9]$", var.name))
    error_message = "name must be 3-38 lowercase alphanumerics or hyphens."
  }
}

variable "region_label" {
  description = "Fleet region label applied to nodes and tags (e.g. region-west). Argo CD cluster registrations use the same value."
  type        = string
}

variable "kubernetes_version" {
  description = "EKS Kubernetes version."
  type        = string
  default     = "1.34"
}

variable "vpc_cidr" {
  description = "VPC CIDR. Must not overlap other regions (peering / failover)."
  type        = string
  default     = "10.20.0.0/16"
}

variable "az_count" {
  description = "Number of availability zones to spread subnets and nodes over."
  type        = number
  default     = 3

  validation {
    condition     = var.az_count >= 2 && var.az_count <= 4
    error_message = "az_count must be between 2 and 4."
  }
}

variable "single_nat_gateway" {
  description = "One NAT gateway for all AZs (cheaper) instead of one per AZ (zone-resilient egress)."
  type        = bool
  default     = false
}

variable "endpoint_public_access_cidrs" {
  description = "CIDRs allowed to reach the public API endpoint (CI runners, the Argo CD egress). Private access is always on."
  type        = list(string)
  default     = []
}

variable "system_node_group" {
  description = "Managed node group for platform add-ons (tainted CriticalAddonsOnly)."
  type = object({
    instance_types = optional(list(string), ["m7i.large"])
    min_size       = optional(number, 2)
    max_size       = optional(number, 4)
    desired_size   = optional(number, 2)
  })
  default = {}
}

variable "tenant_node_group" {
  description = "Managed node group for tenant workloads."
  type = object({
    instance_types = optional(list(string), ["m7i.xlarge", "m6i.xlarge"])
    capacity_type  = optional(string, "ON_DEMAND")
    min_size       = optional(number, 2)
    max_size       = optional(number, 10)
    desired_size   = optional(number, 2)
  })
  default = {}
}

variable "cluster_admin_principal_arns" {
  description = "IAM principals (roles) granted cluster admin through EKS access entries."
  type        = list(string)
  default     = []
}

variable "log_retention_days" {
  description = "CloudWatch retention for control-plane logs."
  type        = number
  default     = 30
}

variable "tags" {
  description = "Tags applied to every resource."
  type        = map(string)
  default     = {}
}
