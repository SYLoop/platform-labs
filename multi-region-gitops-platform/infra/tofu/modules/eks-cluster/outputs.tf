output "cluster_name" {
  description = "EKS cluster name."
  value       = module.eks.cluster_name
}

output "cluster_arn" {
  description = "EKS cluster ARN (Argo CD awsAuthConfig.roleARN pairs with this)."
  value       = module.eks.cluster_arn
}

output "cluster_endpoint" {
  description = "API server endpoint for the Argo CD cluster registration."
  value       = module.eks.cluster_endpoint
}

output "cluster_certificate_authority_data" {
  description = "Base64 CA bundle of the API server."
  value       = module.eks.cluster_certificate_authority_data
}

output "oidc_provider_arn" {
  description = "IRSA OIDC provider ARN."
  value       = module.eks.oidc_provider_arn
}

output "vpc_id" {
  description = "Cluster VPC ID (for cross-region peering / Transit Gateway)."
  value       = module.vpc.vpc_id
}

output "region_label" {
  description = "Fleet region label to set on the Argo CD cluster Secret."
  value       = var.region_label
}
