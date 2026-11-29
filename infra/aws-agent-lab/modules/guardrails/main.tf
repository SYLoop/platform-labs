# guardrails — the cost seatbelts, enforced in code.
#
# Owns: AWS Budgets alarms, the shared log-retention defaults other
# modules consume, and the secrets-store default. Tag defaults live
# in the root providers.tf (default_tags); this module owns the
# alarms that make those tags worth having.
#
# STATUS: SKELETON — resource outlines only, all TODO.

# TODO: aws_budgets_budget.lab_monthly — limit_amount =
#   var.monthly_budget_usd, time_unit = MONTHLY, cost_filters on the
#   project tag; notifications at 50% / 80% / 100% ACTUAL and 100%
#   FORECASTED to var.budget_alert_email (when non-empty).
# TODO: aws_budgets_budget.credit_burndown — a second budget tracking
#   the 12-month credit horizon (~$1,200 total) so expiry-vs-balance
#   stays visible across the year. There is no end-of-lab token
#   blowout to plan around: LLM spend is off-AWS on flat
#   subscriptions (see modules/ai), so unspent balance simply means
#   more drill headroom.
#
# TODO: SSM Parameter Store is the DEFAULT secrets store for the lab
#   (SecureString, standard tier = free). This module exports the
#   parameter path prefix (/aws-agent-lab/<env>/...) other modules
#   write under. aws_secretsmanager_secret resources are created
#   ONLY where automatic rotation is required, per-resource, with a
#   comment naming the rotation requirement — $0.40/secret/mo is
#   small until it is multiplied by every module's every secret.
#
# Log retention: other modules create their own log groups but MUST
# take retention_in_days from this module's outputs
# (var.log_retention_days_drill / _baseline). CloudWatch's default
# is "never expire"; in this lab that default is treated as a bug.
# Container Insights stays OFF for drill clusters (compute module).
