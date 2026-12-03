# Surface 1 (IRSA): a drill bucket, a role that can only read it, and the
# trust policy that binds the role to one service account.
# Plus the roles the cluster add-ons need (EBS CSI via Pod Identity,
# AWS Load Balancer Controller via IRSA).

data "aws_caller_identity" "current" {}
data "aws_partition" "current" {}

locals {
  oidc_issuer = replace(module.eks.cluster_oidc_issuer_url, "https://", "")
  bucket_name = "${var.name}-irsa-${var.bucket_suffix}"
  irsa_probe  = { namespace = "irsa-probe", service_account = "s3-reader" }
  lbc         = { namespace = "kube-system", service_account = "aws-load-balancer-controller" }
}

resource "aws_s3_bucket" "drill" {
  bucket        = local.bucket_name
  force_destroy = true # teardown must not stop on a non-empty bucket
}

resource "aws_s3_bucket_public_access_block" "drill" {
  bucket                  = aws_s3_bucket.drill.id
  block_public_acls       = true
  block_public_policy     = true
  ignore_public_acls      = true
  restrict_public_buckets = true
}

resource "aws_s3_bucket_server_side_encryption_configuration" "drill" {
  bucket = aws_s3_bucket.drill.id
  rule {
    apply_server_side_encryption_by_default {
      sse_algorithm = "AES256"
    }
  }
}

resource "aws_s3_object" "marker" {
  bucket       = aws_s3_bucket.drill.id
  key          = "drill/hello.txt"
  content      = "irsa-ok ${var.name}\n"
  content_type = "text/plain"
}

data "aws_iam_policy_document" "irsa_trust" {
  statement {
    actions = ["sts:AssumeRoleWithWebIdentity"]
    principals {
      type        = "Federated"
      identifiers = [module.eks.oidc_provider_arn]
    }
    condition {
      test     = "StringEquals"
      variable = "${local.oidc_issuer}:sub"
      values   = ["system:serviceaccount:${local.irsa_probe.namespace}:${local.irsa_probe.service_account}"]
    }
    condition {
      test     = "StringEquals"
      variable = "${local.oidc_issuer}:aud"
      values   = ["sts.amazonaws.com"]
    }
  }
}

resource "aws_iam_role" "irsa_s3_reader" {
  name               = "${var.name}-irsa-s3-reader"
  assume_role_policy = data.aws_iam_policy_document.irsa_trust.json
}

data "aws_iam_policy_document" "s3_read_one_bucket" {
  statement {
    sid       = "ListDrillBucket"
    actions   = ["s3:ListBucket"]
    resources = [aws_s3_bucket.drill.arn]
  }
  statement {
    sid       = "ReadDrillObjects"
    actions   = ["s3:GetObject"]
    resources = ["${aws_s3_bucket.drill.arn}/*"]
  }
}

resource "aws_iam_role_policy" "irsa_s3_reader" {
  name   = "read-one-bucket"
  role   = aws_iam_role.irsa_s3_reader.id
  policy = data.aws_iam_policy_document.s3_read_one_bucket.json
}

# EBS CSI controller: EKS Pod Identity.
data "aws_iam_policy_document" "pod_identity_trust" {
  statement {
    actions = ["sts:AssumeRole", "sts:TagSession"]
    principals {
      type        = "Service"
      identifiers = ["pods.eks.amazonaws.com"]
    }
  }
}

resource "aws_iam_role" "ebs_csi" {
  name               = "${var.name}-ebs-csi"
  assume_role_policy = data.aws_iam_policy_document.pod_identity_trust.json
}

resource "aws_iam_role_policy_attachment" "ebs_csi" {
  role       = aws_iam_role.ebs_csi.name
  policy_arn = "arn:${data.aws_partition.current.partition}:iam::aws:policy/service-role/AmazonEBSCSIDriverPolicy"
}

# AWS Load Balancer Controller: IRSA. The policy is the upstream
# iam_policy.json for the pinned controller (policies/README below).
data "aws_iam_policy_document" "lbc_trust" {
  statement {
    actions = ["sts:AssumeRoleWithWebIdentity"]
    principals {
      type        = "Federated"
      identifiers = [module.eks.oidc_provider_arn]
    }
    condition {
      test     = "StringEquals"
      variable = "${local.oidc_issuer}:sub"
      values   = ["system:serviceaccount:${local.lbc.namespace}:${local.lbc.service_account}"]
    }
    condition {
      test     = "StringEquals"
      variable = "${local.oidc_issuer}:aud"
      values   = ["sts.amazonaws.com"]
    }
  }
}

resource "aws_iam_role" "lbc" {
  name               = "${var.name}-aws-load-balancer-controller"
  assume_role_policy = data.aws_iam_policy_document.lbc_trust.json
}

resource "aws_iam_role_policy" "lbc" {
  name   = "aws-load-balancer-controller"
  role   = aws_iam_role.lbc.id
  policy = file("${path.module}/policies/aws-load-balancer-controller.json")
}
