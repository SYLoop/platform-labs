output "provider_env" {
  description = "Non-secret environment map (provider base URLs + job-class routing) that modules/compute stamps into Lambda, ECS, and EKS workloads."
  value       = local.provider_env
}

output "provider_secret_refs" {
  description = "Map of provider name -> SSM parameter reference (name/ARN) for secret injection (ECS valueFrom, EKS ExternalSecrets, Lambda environment). References only — never key values."
  value       = local.provider_secret_refs
}
