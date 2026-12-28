variable "organization_name" {
  type        = string
  description = "Snowflake organization (from the trial account URL)."
}

variable "account_name" {
  type        = string
  description = "Snowflake account name (from the trial account URL)."
}

variable "admin_user" {
  type        = string
  description = "User with ACCOUNTADMIN used only to bootstrap these objects."
}

variable "admin_private_key" {
  type        = string
  sensitive   = true
  default     = ""
  description = "PEM private key for key-pair auth (TF_VAR_admin_private_key; never in git). Empty = password auth."
}

variable "admin_password" {
  type        = string
  sensitive   = true
  default     = ""
  description = "Password for the bootstrap user when no key pair is set (TF_VAR_admin_password; never in git)."
}

variable "credit_quota" {
  type        = number
  default     = 10
  description = "Monthly credit cap for RTDP_WH (resource monitor suspends the warehouse at 100%)."
}

variable "roles" {
  type    = list(string)
  default = ["RTDP_ADMIN", "RTDP_ANALYST", "RTDP_READER", "RTDP_LOADER", "RTDP_TRANSFORMER", "RTDP_GOVERNANCE", "RTDP_ACTIVATION"]
}
