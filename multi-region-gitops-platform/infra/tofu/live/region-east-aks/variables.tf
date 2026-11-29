variable "subscription_id" {
  description = "Azure subscription for this region's resources."
  type        = string
}

variable "location" {
  description = "Azure region backing fleet region region-east."
  type        = string
  default     = "eastus2"
}

variable "admin_group_object_ids" {
  description = "Entra ID groups with cluster-admin."
  type        = list(string)
  default     = []
}

variable "api_server_authorized_ip_ranges" {
  description = "CIDRs allowed to reach the API server (CI, Argo CD management cluster egress)."
  type        = list(string)
}
