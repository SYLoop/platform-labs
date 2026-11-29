output "provider_env" {
  description = "Non-secret environment map (provider base URLs + job-class routing) that modules/compute stamps into Lambda, ECS, and EKS workloads."
  # TODO: value = local.provider_env once the locals land.
  value = {}
}

output "provider_secret_refs" {
  description = "Map of provider name -> SSM parameter reference (name/ARN) for secret injection (ECS valueFrom, EKS ExternalSecrets, Lambda environment). References only — never key values."
  # TODO: value = data.aws_ssm_parameter lookups once they land.
  value = {}
}
