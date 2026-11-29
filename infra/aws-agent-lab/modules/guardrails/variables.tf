variable "environment" {
  type        = string
  description = "Environment label for names/tags."
}

variable "budget_alert_email" {
  type        = string
  description = "Email for AWS Budgets threshold notifications. Empty string disables notification subscribers (the budgets still exist)."
  default     = ""
}

variable "monthly_budget_usd" {
  type        = number
  description = "Monthly cost budget for the whole lab account. Sized against the ~$1,200 credit pool: the burn plan's heaviest months are ~$150; 200 gives headroom without letting a trap (e.g. a forgotten endpoint) run quietly."
  default     = 200
}

variable "log_retention_days_drill" {
  type        = number
  description = "CloudWatch Logs retention for drill resources. Short on purpose: drill logs are evidence for the weekend, not an archive."
  default     = 7
}

variable "log_retention_days_baseline" {
  type        = number
  description = "CloudWatch Logs retention for baseline resources."
  default     = 14
}
