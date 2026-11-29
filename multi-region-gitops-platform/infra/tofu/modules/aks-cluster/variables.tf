variable "name" {
  description = "Cluster name; also the prefix for the resource group, VNet and workspace."
  type        = string

  validation {
    condition     = can(regex("^[a-z0-9][a-z0-9-]{1,40}[a-z0-9]$", var.name))
    error_message = "name must be 3-42 lowercase alphanumerics or hyphens."
  }
}

variable "location" {
  description = "Azure region, e.g. eastus2 or westeurope."
  type        = string
}

variable "region_label" {
  description = "Fleet region label applied to nodes and tags (e.g. region-east). Argo CD cluster registrations use the same value."
  type        = string
}

variable "kubernetes_version" {
  description = "AKS Kubernetes minor version (patches follow automatic_upgrade_channel)."
  type        = string
  default     = "1.34"
}

variable "sku_tier" {
  description = "AKS control plane tier: Free, Standard (uptime SLA) or Premium."
  type        = string
  default     = "Standard"

  validation {
    condition     = contains(["Free", "Standard", "Premium"], var.sku_tier)
    error_message = "sku_tier must be Free, Standard or Premium."
  }
}

variable "vnet_cidr" {
  description = "Address space of the cluster VNet. Must not overlap other regions (peering / failover)."
  type        = string
  default     = "10.10.0.0/16"
}

variable "node_subnet_cidr" {
  description = "Subnet for the node NICs (Azure CNI Overlay: pods use pod_cidr, not this subnet)."
  type        = string
  default     = "10.10.0.0/20"
}

variable "pod_cidr" {
  description = "Overlay pod CIDR (not routable outside the cluster)."
  type        = string
  default     = "192.168.0.0/16"
}

variable "service_cidr" {
  description = "Kubernetes Service CIDR."
  type        = string
  default     = "172.16.0.0/16"
}

variable "dns_service_ip" {
  description = "CoreDNS Service IP inside service_cidr."
  type        = string
  default     = "172.16.0.10"
}

variable "availability_zones" {
  description = "Zones for node pools; empty for regions without zones."
  type        = list(string)
  default     = ["1", "2", "3"]
}

variable "system_pool" {
  description = "System node pool (critical add-ons only)."
  type = object({
    vm_size   = optional(string, "Standard_D4ds_v5")
    min_count = optional(number, 3)
    max_count = optional(number, 5)
  })
  default = {}
}

variable "user_pools" {
  description = "Additional user node pools keyed by pool name (<= 12 lowercase alphanumerics)."
  type = map(object({
    vm_size     = string
    min_count   = number
    max_count   = number
    node_labels = optional(map(string), {})
    node_taints = optional(list(string), [])
  }))
  default = {
    tenants = {
      vm_size   = "Standard_D4ds_v5"
      min_count = 2
      max_count = 10
    }
  }
}

variable "admin_group_object_ids" {
  description = "Entra ID groups granted cluster-admin through Azure RBAC."
  type        = list(string)
  default     = []
}

variable "api_server_authorized_ip_ranges" {
  description = "CIDRs allowed to reach the public API server (e.g. CI runners, the Argo CD egress). Required unless private_cluster_enabled."
  type        = list(string)
  default     = []

  validation {
    condition     = var.private_cluster_enabled || length(var.api_server_authorized_ip_ranges) > 0
    error_message = "Set api_server_authorized_ip_ranges, or private_cluster_enabled = true: a public API server open to the internet is not allowed."
  }
}

variable "private_cluster_enabled" {
  description = "Private API server endpoint (requires network line of sight for Argo CD)."
  type        = bool
  default     = false
}

variable "log_retention_days" {
  description = "Log Analytics retention for Container Insights."
  type        = number
  default     = 30
}

variable "tags" {
  description = "Tags applied to every resource."
  type        = map(string)
  default     = {}
}
