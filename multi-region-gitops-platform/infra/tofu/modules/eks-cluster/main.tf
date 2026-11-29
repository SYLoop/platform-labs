# Production-shaped EKS cluster for one region of the fleet, built on the
# community terraform-aws-modules (VPC + EKS) rather than hand-rolled IAM:
#  - VPC across az_count AZs: private node subnets, public subnets for load
#    balancers, intra subnets for the control-plane ENIs, NAT per AZ
#  - EKS with API authentication mode (access entries, no aws-auth
#    ConfigMap), KMS envelope encryption of Secrets, control-plane logs,
#    private endpoint always on and the public one CIDR-restricted
#  - VPC CNI with NetworkPolicy enforcement enabled (tenant isolation relies
#    on it), CoreDNS, kube-proxy, EBS CSI and Pod Identity add-ons
#  - two managed node groups: a tainted system group for add-ons and an
#    autoscalable tenant group

data "aws_availability_zones" "available" {
  state = "available"

  filter {
    name   = "opt-in-status"
    values = ["opt-in-not-required"]
  }
}

locals {
  azs = slice(data.aws_availability_zones.available.names, 0, var.az_count)

  tags = merge(var.tags, {
    "platform-labs.dev/region" = var.region_label
    "managed-by"               = "opentofu"
  })
}

module "vpc" {
  source  = "terraform-aws-modules/vpc/aws"
  version = "~> 6.9"

  name = "vpc-${var.name}"
  cidr = var.vpc_cidr
  azs  = local.azs

  private_subnets = [for i, _ in local.azs : cidrsubnet(var.vpc_cidr, 4, i)]
  public_subnets  = [for i, _ in local.azs : cidrsubnet(var.vpc_cidr, 8, 48 + i)]
  intra_subnets   = [for i, _ in local.azs : cidrsubnet(var.vpc_cidr, 8, 52 + i)]

  enable_nat_gateway     = true
  single_nat_gateway     = var.single_nat_gateway
  one_nat_gateway_per_az = !var.single_nat_gateway

  enable_flow_log                      = true
  create_flow_log_cloudwatch_log_group = true
  create_flow_log_cloudwatch_iam_role  = true
  flow_log_max_aggregation_interval    = 60

  public_subnet_tags = {
    "kubernetes.io/role/elb" = 1
  }
  private_subnet_tags = {
    "kubernetes.io/role/internal-elb" = 1
  }

  tags = local.tags
}

module "eks" {
  source  = "terraform-aws-modules/eks/aws"
  version = "~> 21.30"

  name               = var.name
  kubernetes_version = var.kubernetes_version

  vpc_id                   = module.vpc.vpc_id
  subnet_ids               = module.vpc.private_subnets
  control_plane_subnet_ids = module.vpc.intra_subnets

  endpoint_private_access      = true
  endpoint_public_access       = length(var.endpoint_public_access_cidrs) > 0
  endpoint_public_access_cidrs = var.endpoint_public_access_cidrs

  authentication_mode                      = "API"
  enable_cluster_creator_admin_permissions = false
  access_entries = {
    for i, arn in var.cluster_admin_principal_arns : "admin-${i}" => {
      principal_arn = arn
      policy_associations = {
        admin = {
          policy_arn = "arn:aws:eks::aws:cluster-access-policy/AmazonEKSClusterAdminPolicy"
          access_scope = {
            type = "cluster"
          }
        }
      }
    }
  }

  enabled_log_types                      = ["api", "audit", "authenticator", "controllerManager", "scheduler"]
  cloudwatch_log_group_retention_in_days = var.log_retention_days
  deletion_protection                    = true

  addons = {
    coredns    = {}
    kube-proxy = {}
    eks-pod-identity-agent = {
      before_compute = true
    }
    vpc-cni = {
      before_compute = true
      configuration_values = jsonencode({
        enableNetworkPolicy = "true"
      })
    }
    aws-ebs-csi-driver = {}
  }

  eks_managed_node_groups = {
    system = {
      ami_type       = "AL2023_x86_64_STANDARD"
      instance_types = var.system_node_group.instance_types
      min_size       = var.system_node_group.min_size
      max_size       = var.system_node_group.max_size
      desired_size   = var.system_node_group.desired_size
      labels = {
        "platform-labs.dev/region" = var.region_label
        "platform-labs.dev/pool"   = "system"
      }
      taints = {
        critical = {
          key    = "CriticalAddonsOnly"
          value  = "true"
          effect = "NO_SCHEDULE"
        }
      }
    }
    tenants = {
      ami_type       = "AL2023_x86_64_STANDARD"
      instance_types = var.tenant_node_group.instance_types
      capacity_type  = var.tenant_node_group.capacity_type
      min_size       = var.tenant_node_group.min_size
      max_size       = var.tenant_node_group.max_size
      desired_size   = var.tenant_node_group.desired_size
      labels = {
        "platform-labs.dev/region" = var.region_label
        "platform-labs.dev/pool"   = "tenants"
      }
    }
  }

  tags = local.tags
}
