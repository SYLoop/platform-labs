# ai — external AI provider wiring. NOT an AWS AI module.
#
# Bedrock is intentionally absent from this lab (user decision,
# 2026-11-29), and so is AgentCore. The agent's model calls go to
# providers the user already pays flat subscriptions for:
#   - OpenCode Go API — the primary route for agent turns and evals.
#   - agy-pool / Cursor — the coding-work backends.
# Model spend therefore happens off-AWS at $0 against the credit
# balance; AWS supplies compute, orchestration, and state only. Do
# not re-add Bedrock here without revisiting that decision —
# metered per-token spend is exactly what the credit-runway plan is
# built to avoid.
#
# This module owns wiring, not inference, and creates NO IAM for
# model access (there is no AWS model service to authorise). Its
# jobs:
#   1. Key references: provider API keys live as SSM Parameter Store
#      SecureString parameters under /aws-agent-lab/<env>/ai/...,
#      created and rotated OUT OF BAND (console/CLI). This module
#      only ever sees parameter NAMES (var.provider_key_parameters);
#      key values never appear in code, variables, or state.
#   2. Injection: it exports the env map and secret references the
#      compute module stamps into Lambda environment blocks, ECS
#      task definitions (valueFrom), and EKS workload env /
#      ExternalSecrets, so every worker resolves the same provider
#      configuration.
#   3. Routing config: provider base URLs and the job-class ->
#      provider mapping (var.provider_routes) live here as data, so
#      re-pointing a job class is a variable change, not a code hunt.
#
# Egress: workers reach provider endpoints (opencode.ai and friends)
# over the public internet. That is compatible with the lab's no-NAT
# design — drill VPCs use public subnets + IGW, so outbound HTTPS
# needs no NAT gateway and no VPC endpoint. If a future drill moves
# workers into private subnets, egress is that drill's problem to
# solve explicitly; do not grow a NAT gateway here by default.
#
# NOTE on the skeleton's original TODO (data.aws_ssm_parameter
# lookups for fail-fast existence checks): deliberately NOT done
# that way. A data read pulls the SecureString VALUE into the
# OpenTofu state, which breaks this module's first rule (values
# never in state). References are therefore constructed from the
# parameter name + region + account id, sight unseen; a missing
# parameter then fails at workload runtime instead of at plan time.
# That is the accepted trade for keeping secrets out of state.

data "aws_caller_identity" "current" {}

data "aws_region" "current" {}

locals {
  # Non-secret env for workloads: PROVIDER_<NAME>_BASE_URL entries
  # plus ROUTE_<JOB_CLASS> entries naming the provider each job
  # class resolves to.
  provider_env = merge(
    { for name, url in var.provider_base_urls :
    "PROVIDER_${upper(name)}_BASE_URL" => url },
    { for class, provider in var.provider_routes :
    "ROUTE_${upper(class)}" => provider },
  )

  # References only — never values (see the header note).
  provider_secret_refs = { for name, param in var.provider_key_parameters :
    name => {
      name = param
      arn  = "arn:aws:ssm:${data.aws_region.current.name}:${data.aws_caller_identity.current.account_id}:parameter${param}"
    }
  }
}
