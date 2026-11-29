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
# STATUS: SKELETON — resource outlines only, all TODO.

# TODO: aws_ssm_parameter resources are intentionally NOT created
#   here — a SecureString value set from OpenTofu would land the
#   plaintext key in state. Parameters are created out of band; this
#   module consumes their names via var.provider_key_parameters and
#   re-exports references as outputs.
# TODO: data.aws_ssm_parameter lookups (one per provider key) so a
#   plan fails fast when a referenced parameter does not exist.
#   Names only — values are resolved by the workloads at runtime and
#   are never surfaced as outputs.
# TODO: locals building the provider_env map (base URLs + routes)
#   consumed by modules/compute for Lambda/ECS/EKS injection.
