# Smallest useful AKS region: Free tier, one zone-less system pool, no user
# pools. For trying the module in a sandbox subscription.
terraform {
  required_version = ">= 1.8"
  required_providers {
    azurerm = {
      source  = "hashicorp/azurerm"
      version = "~> 4.50"
    }
  }
}

provider "azurerm" {
  features {}
}

module "cluster" {
  source = "../../modules/aks-cluster"

  name               = "mrgp-sandbox"
  location           = "westeurope"
  region_label       = "region-sandbox"
  sku_tier           = "Free"
  availability_zones = []
  system_pool = {
    vm_size   = "Standard_D2ds_v5"
    min_count = 1
    max_count = 2
  }
  user_pools = {}

  api_server_authorized_ip_ranges = ["203.0.113.10/32"] # your egress IP
}

output "cluster_name" {
  value = module.cluster.cluster_name
}
