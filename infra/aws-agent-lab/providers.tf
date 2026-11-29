provider "aws" {
  region = var.region

  # Mandatory cost-allocation tags on every resource that supports
  # them. The guardrails module owns the budget alarms that read
  # these; do not override tags per-resource without a reason.
  default_tags {
    tags = local.common_tags
  }
}
