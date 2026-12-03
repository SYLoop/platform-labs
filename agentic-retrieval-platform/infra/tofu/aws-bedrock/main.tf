# AWS side of the LLM provider expansion: least-privilege IAM for the
# caller of Bedrock Converse. Offline-validated only (tofu fmt/validate);
# nothing here has been applied. See docs/runbook-live-providers.md.
#
# Bedrock model ACCESS itself is a console action (Bedrock > Model
# access) that has no OpenTofu resource for the one-time agreement; the
# runbook lists it as a manual gate.

terraform {
  required_version = ">= 1.8"
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = ">= 6.0, < 7.0"
    }
  }
}

provider "aws" {
  region = var.region
}

variable "region" {
  type        = string
  description = "Region where Bedrock model access is enabled."
  default     = "us-east-1"
}

variable "model_ids" {
  type        = list(string)
  description = "Foundation model ids (or inference-profile ids) the platform may invoke. Must match BEDROCK_MODEL_ID."
  validation {
    condition     = length(var.model_ids) > 0
    error_message = "List at least one model id."
  }
}

variable "inference_profile_arns" {
  type        = list(string)
  description = "Optional cross-region inference profile ARNs, when BEDROCK_MODEL_ID is a profile id."
  default     = []
}

variable "oidc_provider_arn" {
  type        = string
  description = "ARN of the cluster's IAM OIDC provider (IRSA). Empty = create the policy only."
  default     = ""
}

variable "oidc_provider_host" {
  type        = string
  description = "OIDC issuer host without https://, e.g. oidc.eks.us-east-1.amazonaws.com/id/XXXX."
  default     = ""
}

variable "namespace" {
  type    = string
  default = "agentic-retrieval-platform"
}

variable "service_account" {
  type    = string
  default = "agentic-retrieval-platform"
}

locals {
  model_arns = concat(
    [for m in var.model_ids : "arn:aws:bedrock:*::foundation-model/${m}"],
    var.inference_profile_arns,
  )
  create_role = var.oidc_provider_arn != "" && var.oidc_provider_host != ""
}

data "aws_iam_policy_document" "invoke" {
  statement {
    sid       = "ConverseSelectedModels"
    actions   = ["bedrock:InvokeModel", "bedrock:Converse"]
    resources = local.model_arns
  }
}

resource "aws_iam_policy" "invoke" {
  name        = "agentic-retrieval-platform-bedrock-invoke"
  description = "Invoke only the configured Bedrock models."
  policy      = data.aws_iam_policy_document.invoke.json
}

data "aws_iam_policy_document" "trust" {
  count = local.create_role ? 1 : 0
  statement {
    actions = ["sts:AssumeRoleWithWebIdentity"]
    principals {
      type        = "Federated"
      identifiers = [var.oidc_provider_arn]
    }
    condition {
      test     = "StringEquals"
      variable = "${var.oidc_provider_host}:sub"
      values   = ["system:serviceaccount:${var.namespace}:${var.service_account}"]
    }
    condition {
      test     = "StringEquals"
      variable = "${var.oidc_provider_host}:aud"
      values   = ["sts.amazonaws.com"]
    }
  }
}

resource "aws_iam_role" "caller" {
  count              = local.create_role ? 1 : 0
  name               = "agentic-retrieval-platform-bedrock"
  assume_role_policy = data.aws_iam_policy_document.trust[0].json
}

resource "aws_iam_role_policy_attachment" "caller" {
  count      = local.create_role ? 1 : 0
  role       = aws_iam_role.caller[0].name
  policy_arn = aws_iam_policy.invoke.arn
}

output "policy_arn" {
  value = aws_iam_policy.invoke.arn
}

output "role_arn" {
  value = local.create_role ? aws_iam_role.caller[0].arn : null
}
