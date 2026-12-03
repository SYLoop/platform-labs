output "cluster_name" {
  value = module.eks.cluster_name
}

output "region" {
  value = var.region
}

output "vpc_id" {
  value = module.vpc.vpc_id
}

output "irsa_role_arn" {
  description = "Annotate the irsa-probe ServiceAccount with this."
  value       = aws_iam_role.irsa_s3_reader.arn
}

output "lbc_role_arn" {
  description = "Annotate the aws-load-balancer-controller ServiceAccount with this."
  value       = aws_iam_role.lbc.arn
}

output "drill_bucket" {
  value = aws_s3_bucket.drill.bucket
}

output "expires_at" {
  value = var.expires_at
}
