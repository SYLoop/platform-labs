# Smallest useful EKS region: two AZs, a single NAT gateway, small node
# groups. For trying the module in a sandbox account.
terraform {
  required_version = ">= 1.8"
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = ">= 6.59, < 7.0"
    }
  }
}

provider "aws" {
  region = "eu-west-1"
}

module "cluster" {
  source = "../../modules/eks-cluster"

  name               = "mrgp-sandbox"
  region_label       = "region-sandbox"
  az_count           = 2
  single_nat_gateway = true
  system_node_group = {
    min_size     = 1
    desired_size = 1
  }
  tenant_node_group = {
    instance_types = ["t3.large"]
    capacity_type  = "SPOT"
    min_size       = 1
    desired_size   = 1
  }
}

output "cluster_name" {
  value = module.cluster.cluster_name
}
