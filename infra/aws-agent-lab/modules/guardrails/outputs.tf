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
