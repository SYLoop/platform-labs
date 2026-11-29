# Fleet region "region-east" on AKS.
module "cluster" {
  source = "../../modules/aks-cluster"

  name         = "mrgp-region-east"
  location     = var.location
  region_label = "region-east"

  vnet_cidr        = "10.10.0.0/16"
  node_subnet_cidr = "10.10.0.0/20"

  admin_group_object_ids          = var.admin_group_object_ids
  api_server_authorized_ip_ranges = var.api_server_authorized_ip_ranges

  tags = {
    project     = "multi-region-gitops-platform"
    environment = "production"
  }
}

output "cluster_name" {
  value = module.cluster.cluster_name
}

output "api_server_fqdn" {
  value = module.cluster.api_server_fqdn
}

output "oidc_issuer_url" {
  value = module.cluster.oidc_issuer_url
}
