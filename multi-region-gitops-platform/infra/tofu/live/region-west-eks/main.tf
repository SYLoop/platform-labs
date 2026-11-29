# Fleet region "region-west" on EKS.
module "cluster" {
  source = "../../modules/eks-cluster"

  name         = "mrgp-region-west"
  region_label = "region-west"
  vpc_cidr     = "10.20.0.0/16"

  cluster_admin_principal_arns = var.cluster_admin_principal_arns
  endpoint_public_access_cidrs = var.endpoint_public_access_cidrs
}

output "cluster_name" {
  value = module.cluster.cluster_name
}

output "cluster_endpoint" {
  value = module.cluster.cluster_endpoint
}

output "oidc_provider_arn" {
  value = module.cluster.oidc_provider_arn
}
