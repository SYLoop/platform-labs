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
  description = "PEM private key for key-pair auth (TF_VAR_admin_private_key; never in git)."
}

variable "roles" {
  type    = list(string)
  default = ["RTDP_ADMIN", "RTDP_ANALYST", "RTDP_READER", "RTDP_LOADER", "RTDP_TRANSFORMER", "RTDP_GOVERNANCE"]
}
