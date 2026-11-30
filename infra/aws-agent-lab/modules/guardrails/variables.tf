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

variable "budget_action_role_arns" {
  type        = list(string)
  description = "Operator/workload role ARNs the deny-launches budget action applies its policy to at the deny threshold. Empty disables the action (roles are wired in once they exist — compute/EKS follow-up)."
  default     = []
}

variable "stop_target_instance_ids" {
  type        = list(string)
  description = "Pre-listed EC2 instance ids for the SSM stop-fleet budget action. Instance-stop actions only cover instances listed at configuration time and do not reset monthly — the SNS -> Lambda kill switch is the real mechanism; this is the belt to its braces."
  default     = []
}

variable "credit_horizon_usd" {
  type        = number
  description = "Total credit envelope the burndown budget tracks over its annual window (~$200 Free Tier + $1,000 Activate Founders at design time)."
  default     = 1200
}

variable "doorkeeper_api_id" {
  type        = string
  description = "Doorkeeper HTTP API id from modules/compute. The kill switch Lambda uses it to drive stage throttling to ~0 when it fires. Empty = the throttling step is skipped."
  default     = ""
}

variable "egress_alarm_threshold_bytes" {
  type        = number
  description = "Hourly EC2 data-transfer-out (summed across lab instances, via metric SEARCH) that trips the egress alarm into the kill switch topic. Egress has no per-service ceiling; this alarm is the mitigation."
  default     = 21474836480 # 20 GiB
}

variable "log_ingestion_alarm_threshold_bytes" {
  type        = number
  description = "CloudWatch Logs IncomingBytes (summed across lab log groups per 5-minute period, via metric SEARCH) that trips the log-ingestion alarm. Retention caps bound storage, not ingestion ($0.50/GB)."
  default     = 1000000000 # 1 GB per 5 min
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
