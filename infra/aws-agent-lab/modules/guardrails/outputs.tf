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
