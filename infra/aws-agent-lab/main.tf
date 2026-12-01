# AWS agent lab — root module.
#
# Design: docs/aws-agent-lab-architecture.md
# Status: SKELETON. Module wiring and interfaces are real; the
# resources inside each submodule are commented outlines with TODOs.
# Blocks land as each piece is actually deployed (repo rule: no fake
# resources).

locals {
  common_tags = {
    project = "aws-agent-lab"
    env     = var.environment
    # 'drill' is set per-apply for drill stacks so Cost Explorer can
    # attribute a weekend's spend; baseline applies leave it "none".
    drill   = var.enable_eks_drill || var.enable_batch ? var.environment : "none"
    managed = "opentofu"
  }
}

module "network" {
  source = "./modules/network"

  region      = var.region
  environment = var.environment
  # TODO: drill VPCs default to public subnets + IGW (no NAT). Set
  # true only for a drill that specifically practises private-subnet
  # patterns; endpoints are still cheaper than a NAT gateway.
  enable_vpc_endpoints = false
}

module "state" {
  source = "./modules/state"

  environment = var.environment
}

module "events" {
  source = "./modules/events"

  environment = var.environment
  schedules   = var.schedules
  # Logical target keys resolved from modules/compute. The Batch
  # key exists only when Batch is enabled in this stack.
  target_arns = merge(
    { doorkeeper = module.compute.doorkeeper_lambda_arn },
    var.enable_batch ? { batch_fanout = module.compute.batch_job_queue_arn } : {},
  )
}

module "compute" {
  source = "./modules/compute"

  environment            = var.environment
  enable_eks_drill       = var.enable_eks_drill
  enable_batch           = var.enable_batch
  eks_kubernetes_version = var.eks_kubernetes_version
  cpu_architecture       = var.cpu_architecture

  vpc_id                 = module.network.vpc_id
  public_subnet_ids      = module.network.public_subnet_ids
  session_table_name     = module.state.session_table_name
  session_table_arn      = module.state.session_table_arn
  message_table_name     = module.state.message_table_name
  message_table_arn      = module.state.message_table_arn
  work_queue_url         = module.state.work_queue_url
  work_queue_arn         = module.state.work_queue_arn
  artifact_bucket        = module.state.artifact_bucket_name
  doorkeeper_token_param = var.doorkeeper_token_param

  # Provider wiring from modules/ai: non-secret env stamped into the
  # worker container, key references injected via ECS valueFrom.
  # provider_secret_refs stays empty until provider_key_parameters
  # is set on modules/ai (parameters are created out of band).
  provider_env         = module.ai.provider_env
  provider_secret_refs = module.ai.provider_secret_refs
}

module "ai" {
  source = "./modules/ai"

  environment = var.environment
  # External AI provider wiring only (no Bedrock — see modules/ai).
  # TODO: pass workload identities from modules/compute once they
  # exist, so provider secret references can be scoped to the real
  # consumers.

  # Parameter NAMES only — the SecureString itself was created out of
  # band (2026-11-30, value delivered via the GPG vault); its value
  # never appears in code, variables, or state.
  provider_key_parameters = {
    opencode_go = "/agent-lab/baseline/ai/opencode-go-key"
  }

  provider_base_urls = {
    opencode_go = "https://opencode.ai/zen/go/v1"
  }
}

module "guardrails" {
  source = "./modules/guardrails"

  environment        = var.environment
  budget_alert_email = var.budget_alert_email
  # The cap is a root-level decision; guardrails turns it into the
  # budget ladder, the kill switch, and the deny boundaries. The
  # per-service ceilings that make the cap arithmetically real live
  # in modules/compute and modules/state (their own variables, sized
  # to the same envelopes — see the design doc's hard-cap section).
  monthly_budget_usd = var.monthly_budget_usd
}
