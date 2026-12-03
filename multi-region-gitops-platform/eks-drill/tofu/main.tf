# EKS Operations Drill: a minimal, short-lived EKS cluster built on the same
# community modules and conventions as ../../infra/tofu/modules/eks-cluster
# (VPC + EKS modules, access entries, VPC CNI NetworkPolicy enforcement,
# EBS CSI, Pod Identity agent), cut down for a window of under four hours:
#   - 2 AZs, 1 managed node group per AZ with 1 t3.medium each (2 nodes)
#   - one NAT gateway, no VPC flow logs, 1-day control-plane log retention
#   - no KMS key (a key would outlive the drill in "pending deletion")
#   - deletion_protection off, so `tofu destroy` is the whole teardown
# Everything is tagged for the drill, with a TTL.
#
# It is a separate root rather than a use of the module because the module
# fixes production settings (3 AZs, NAT per AZ, flow logs, KMS, deletion
# protection, 2+2 m7i nodes) that are right for the fleet and wrong here.

locals {
  drill_tags = {
    "platform-labs.dev/drill" = "eks-operations-drill"
    "drill"                   = "eks-operations-drill"
    "ttl-hours"               = tostring(var.ttl_hours)
    "expires-at"              = var.expires_at
    "managed-by"              = "opentofu"
    "project"                 = "multi-region-gitops-platform"
    "environment"             = "drill"
  }
}

module "vpc" {
  source  = "terraform-aws-modules/vpc/aws"
  version = "~> 6.9"

  name = "vpc-${var.name}"
  cidr = var.vpc_cidr
  azs  = var.azs

  private_subnets = [for i, _ in var.azs : cidrsubnet(var.vpc_cidr, 4, i)]
  public_subnets  = [for i, _ in var.azs : cidrsubnet(var.vpc_cidr, 8, 48 + i)]

  enable_nat_gateway     = true
  single_nat_gateway     = true
  one_nat_gateway_per_az = false

  public_subnet_tags = {
    "kubernetes.io/role/elb" = 1
  }
  private_subnet_tags = {
    "kubernetes.io/role/internal-elb" = 1
  }
}

module "eks" {
  source  = "terraform-aws-modules/eks/aws"
  version = "~> 21.30"

  name               = var.name
  kubernetes_version = var.kubernetes_version

  vpc_id     = module.vpc.vpc_id
  subnet_ids = module.vpc.private_subnets

  endpoint_private_access      = true
  endpoint_public_access       = true
  endpoint_public_access_cidrs = [var.operator_cidr]

  authentication_mode                      = "API"
  enable_cluster_creator_admin_permissions = true

  create_kms_key                         = false
  encryption_config                      = null
  enabled_log_types                      = ["api", "audit", "authenticator"]
  cloudwatch_log_group_retention_in_days = 1
  deletion_protection                    = false

  # IRSA (surface 1) needs the cluster OIDC provider.
  enable_irsa = true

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
    aws-ebs-csi-driver = {
      # Volumes the driver creates carry the drill tag (teardown check).
      configuration_values = jsonencode({
        controller = { extraVolumeTags = { drill = "eks-operations-drill" } }
      })
      pod_identity_association = [{
        role_arn        = aws_iam_role.ebs_csi.arn
        service_account = "ebs-csi-controller-sa"
      }]
    }
  }

  # One node group per AZ so that "lose the node in AZ a" is a precise,
  # repeatable failure and the EBS-volume-is-AZ-bound behaviour is visible.
  eks_managed_node_groups = {
    for i, az in var.azs : "drill-${substr(az, -1, 1)}" => {
      ami_type = "AL2023_x86_64_STANDARD"
      # EKS picks the current default AL2023 AMI; no SSM lookup at plan time.
      use_latest_ami_release_version = false
      instance_types                 = [var.node_instance_type]
      subnet_ids                     = [module.vpc.private_subnets[i]]
      min_size                       = 1
      max_size                       = 1
      desired_size                   = 1
      labels = {
        "platform-labs.dev/pool" = "drill"
        "platform-labs.dev/az"   = az
      }
    }
  }
}
