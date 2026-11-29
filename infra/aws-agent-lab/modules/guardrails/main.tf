# guardrails — the cost seatbelts, enforced in code.
#
# Owns: the $100/month hard-cap enforcement stack (budget ladder,
# budget actions, SNS -> Lambda kill switch, deny permission
# boundaries, TTL sweeper), AWS Budgets alarms, the shared
# log-retention defaults other modules consume, and the
# secrets-store default. Tag defaults live in the root providers.tf
# (default_tags); this module owns the machinery that makes the cap
# in var.monthly_budget_usd real.
#
# Design: docs/aws-agent-lab-architecture.md, "Hard cap:
# US$100/month". Research:
# ~/workspace/research_notes/aws-100usd-hardcap-20261129/report.md
#
# STATUS: SKELETON — resource outlines only, all TODO.

# ------------------------------------------------------------------
# The budget ladder (aws_budgets_budget)
# ------------------------------------------------------------------
# TODO: aws_budgets_budget.lab_monthly — limit_amount =
#   var.monthly_budget_usd, time_unit = MONTHLY, cost_filters on the
#   project tag. Notifications at 50% ACTUAL (warn, email/SNS),
#   100% FORECASTED (warn), and the action thresholds below.
#
#   CRITICAL: cost_types MUST set include_credit = false (and
#   include_refund = false). The lab runs on ~$1,200 of credits; a
#   budget that nets credits out reads $0 all year and NO control in
#   this module ever fires. This is the single easiest way to
#   silently disable the entire hard cap — do not "fix" it.
#
# TODO: aws_budgets_budget.credit_burndown — a second budget
#   tracking the 12-month credit horizon (~$1,200 total) so
#   expiry-vs-balance stays visible across the year. There is no
#   end-of-lab token blowout to plan around: LLM spend is off-AWS
#   on flat subscriptions (see modules/ai), so unspent balance
#   simply means more drill headroom.

# ------------------------------------------------------------------
# Budget actions — the native kill switch (var.enable_kill_switch)
# ------------------------------------------------------------------
# Budgets data lags usage by up to ~12 h (refreshes <= 3x/day), so
# actions are the backstop, not the first line — the per-service
# ceilings in modules/compute and modules/state bound the hourly
# burn rate that this lag can cost (~$2.2/h worst case; see doc).
#
# TODO: aws_budgets_budget_action.deny_launches — at
#   var.kill_switch_deny_threshold_percent ACTUAL: apply
#   aws_iam_policy.deny_launches (below) to the operator and
#   workload roles, execution_type = AUTOMATIC. IAM-policy actions
#   reset at the start of each budget period.
# TODO: aws_budgets_budget_action.stop_fleet — at
#   var.kill_switch_stop_threshold_percent ACTUAL: SSM-automation
#   action stopping the pre-listed drill EC2/RDS targets
#   (AWSBudgetsActions_RolePolicyForResourceAdministrationWithSSM).
#   NOTE: instance-stop actions do NOT reset monthly and only cover
#   instances listed at configuration time — that is why the
#   SNS -> Lambda switch below exists; this action is the
#   belt to its braces, not a substitute.
# TODO: aws_iam_policy.deny_launches — Deny: ec2:RunInstances,
#   eks:CreateCluster, eks:CreateNodegroup, batch:SubmitJob,
#   ecs:CreateService / ecs:UpdateService, rds:CreateDBInstance.
#   Stops NEW spend; running work finishes its hour. (An autoscaler
#   would relaunch anything merely stopped — denying launches is
#   what makes stops stick.)

# ------------------------------------------------------------------
# Kill switch — Budgets -> SNS -> Lambda (var.enable_kill_switch)
# ------------------------------------------------------------------
# Pattern: AWS Builder Center sandbox kill switch (2026-11) and
# leonti/aws-budget-killswitch. Tag-scoped: only resources tagged
# kill_switch = "true" (all drill resources, set by the root
# module's tag defaults) are touched.
#
# TODO: aws_sns_topic.kill_switch — the lab_monthly budget
#   publishes here at var.kill_switch_stop_threshold_percent.
# TODO: aws_lambda_function.kill_switch (arm64, reserved
#   concurrency = 1, timeout 300 s) — on trigger:
#     1. stop (drills: terminate) EC2 instances tagged
#        project=aws-agent-lab & kill_switch=true;
#     2. set ECS worker service desired counts to 0 (Fargate Spot
#        tasks drain via the normal checkpoint contract);
#     3. set reserved concurrency 0 on worker Lambdas — the fastest
#        kill lever in the design (seconds, and the only one that
#        stops a recursive Lambda loop; Budgets actions cannot
#        throttle Lambda). The doorkeeper is deliberately NOT in
#        this list: it is ~$0 idle and is how the user learns the
#        switch fired;
#     4. set the doorkeeper API's stage throttling to a minimal
#        rate (leonti pattern) so request-driven spend stops at
#        the front door;
#     5. write the fail-closed SSM flag (below).
# TODO: SSM parameter /aws-agent-lab/<env>/kill-switch-tripped —
#   set by the Lambda; the drill apply path checks it and refuses
#   to provision while set. Cleared MANUALLY only (make
#   guard-rearm equivalent). Without this, automation rebuilds
#   whatever the switch tore down.

# ------------------------------------------------------------------
# Deny permission boundaries — prevention, not reaction
# ------------------------------------------------------------------
# SCPs need an Organization management account; this lab is a
# single account, so the same denies are expressed as an IAM
# permissions boundary attached to every workload/operator role.
# (If advanced-features activation hands the user an Organization,
# these graduate to SCPs unchanged — same policy documents.)
#
# TODO: aws_iam_policy.lab_boundary — Deny statements:
#   - ec2:RunInstances when ec2:InstanceType StringNotLike the
#     Graviton families (c*g, m*g, r*g, t4g): x86 is impossible,
#     not merely non-default.
#   - ec2:RunInstances when ec2:InstanceMarketType != "spot", for
#     WORKER roles (Karpenter node role, Batch service role). The
#     one on-demand system node group runs under its own narrow
#     role without this statement. (Condition key verified against
#     AWS's own AWSEC2SpotServiceRolePolicy.)
#   - ec2:CreateNatGateway, unconditionally. The ~$32/mo + per-GB
#     trap becomes un-creatable.
#   - kafka:CreateClusterV2 (MSK Serverless path) and
#     opensearchserverless:CreateCollection: the ~$547/mo and
#     ~$350/mo idle-floor services cannot be started by a workload
#     role at all. TODO at implementation: confirm exact action /
#     condition names; wholesale deny of the create actions in
#     workload roles is safe — the lab never uses these services.
#   - lambda:PutProvisionedConcurrencyConfig: provisioned
#     concurrency is an always-on floor; banned.
#   - rds:CreateDBCluster / CreateDBInstance except Aurora
#     Serverless v2 shapes used by the baseline (TODO: express as
#     engine/version conditions at implementation).

# ------------------------------------------------------------------
# TTL sweeper — time-boxing backstop
# ------------------------------------------------------------------
# TODO: aws_scheduler_schedule.sweeper (hourly, modules/events
#   conventions) -> aws_lambda_function.sweeper (arm64):
#   lists resources tagged ttl = <rfc3339> in the past and
#   terminates drill EC2 / deletes expired drill EKS clusters.
#   Every drill apply sets ttl = drill end + 2 h; an EKS cluster
#   older than 72 h is deleted on sight (control plane = $73/mo).
#   The sweeper is the backstop for a forgotten `tofu destroy`;
#   the scheduled destroy at drill end (events module) is the
#   primary path.

# ------------------------------------------------------------------
# Alarms for the two lines no ceiling can cap
# ------------------------------------------------------------------
# TODO: aws_cloudwatch_metric_alarm.egress_growth — EC2
#   DataTransfer-Out-Bytes anomaly/growth alarm -> SNS. Egress
#   ($0.09/GB) has no per-service ceiling; the mitigation is a
#   small capped fleet (bounded instance-hours) plus this alarm
#   feeding the kill switch topic.
# TODO: aws_cloudwatch_metric_alarm.log_ingestion —
#   CloudWatch Logs IncomingBytes spike -> Lambda that sets the
#   offending log group's retention to 1 day and stops the
#   producing task. Retention caps bound storage, NOT ingestion
#   ($0.50/GB); a looping container is an ingestion attack on
#   oneself.

# ------------------------------------------------------------------
# Secrets default
# ------------------------------------------------------------------
# TODO: SSM Parameter Store is the DEFAULT secrets store for the
#   lab (SecureString, standard tier = free). This module exports
#   the parameter path prefix (/aws-agent-lab/<env>/...) other
#   modules write under. aws_secretsmanager_secret resources are
#   created ONLY where automatic rotation is required,
#   per-resource, with a comment naming the rotation requirement —
#   $0.40/secret/mo is small until it is multiplied by every
#   module's every secret.
#
# Log retention: other modules create their own log groups but MUST
# take retention_in_days from this module's outputs
# (var.log_retention_days_drill / _baseline). CloudWatch's default
# is "never expire"; in this lab that default is treated as a bug.
# Container Insights stays OFF for drill clusters (compute module).
