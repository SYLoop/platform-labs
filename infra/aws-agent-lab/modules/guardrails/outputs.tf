output "log_retention_days_drill" {
  description = "Retention other modules must apply to drill log groups."
  value       = var.log_retention_days_drill
}

output "log_retention_days_baseline" {
  description = "Retention other modules must apply to baseline log groups."
  value       = var.log_retention_days_baseline
}

output "secrets_parameter_prefix" {
  description = "SSM Parameter Store path prefix for lab secrets (SecureString default store)."
  value       = "/aws-agent-lab/${var.environment}"
}

output "monthly_budget_usd" {
  description = "The hard monthly cap this module enforces; other modules size their ceilings against the same envelopes (baseline ~$12 + elastic ~$55 + drills ~$33 at the default 100)."
  value       = var.monthly_budget_usd
}

output "alerts_topic_arn" {
  description = "SNS topic for budget warnings and alarms."
  value       = aws_sns_topic.alerts.arn
}

output "kill_switch_topic_arn" {
  description = "SNS topic that fires the kill switch Lambda, when enabled."
  value       = var.enable_kill_switch ? aws_sns_topic.kill_switch[0].arn : null
}

output "lab_boundary_policy_arn" {
  description = "Permissions boundary policy ARN to attach to lab workload/operator roles."
  value       = aws_iam_policy.lab_boundary.arn
}

output "deny_launches_policy_arn" {
  description = "Deny-launches policy ARN applied by the budget action at the deny threshold."
  value       = aws_iam_policy.deny_launches.arn
}
