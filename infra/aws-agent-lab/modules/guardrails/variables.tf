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
  description = "The lab's HARD monthly cap in USD (design doc: 'Hard cap: US$100/month'). The budget ladder, budget actions, and kill switch in this module are all percentages of this number. Envelopes it must contain: slimmed baseline ~$12 + elastic compute ~$55 + drills ~$33. AWS has no native hard cap usable by this lab (the Project Spend Limit is removed by the advanced-features activation that Activate credits require), so this number is enforced by the stack in main.tf, not by a single setting."
  default     = 100
}

variable "kill_switch_deny_threshold_percent" {
  type        = number
  description = "At this % of monthly_budget_usd (ACTUAL), the budget action applies the deny-launches policy to the operator/workload roles: no new instances, clusters, or jobs, while running work finishes. Set below 100 so the deny lands before the cap does, given Budgets data lags usage by up to ~12 h."
  default     = 80
}

variable "kill_switch_stop_threshold_percent" {
  type        = number
  description = "At this % of monthly_budget_usd (ACTUAL), the SNS -> Lambda kill switch stops the drill fleet: tagged EC2 stopped/terminated, ECS service desired counts to 0, worker Lambda reserved concurrency to 0. The doorkeeper and baseline state are NOT touched (they are the ~$0-idle layer and the lab's memory)."
  default     = 100
}

variable "enable_kill_switch" {
  type        = bool
  description = "Whether the SNS -> Lambda kill switch and budget actions are created. Kept as a variable for the first supervised drills; the design intent is that it is never false outside them."
  default     = true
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
