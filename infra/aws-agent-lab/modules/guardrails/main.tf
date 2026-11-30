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
# Budgets data lags usage by up to ~12 h (refreshes <= 3x/day), so
# the budget machinery is the backstop, not the first line — the
# per-service ceilings in modules/compute and modules/state bound
# the hourly burn rate that this lag can cost (~$2.2/h worst case).

data "aws_caller_identity" "current" {}

data "aws_region" "current" {}

locals {
  name_prefix = "agent-lab-${var.environment}"

  alert_subscribers = var.budget_alert_email != "" ? [var.budget_alert_email] : []

  kill_switch_package = "${path.module}/lambda/dist/kill_switch.zip"
  sweeper_package     = "${path.module}/lambda/dist/sweeper.zip"
}

# ---------------------------------------------------------------------
# Notification topics
# ---------------------------------------------------------------------

resource "aws_sns_topic" "alerts" {
  name = "${local.name_prefix}-alerts"
}

resource "aws_sns_topic_policy" "alerts" {
  arn = aws_sns_topic.alerts.arn

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Sid       = "AllowBudgetsPublish"
      Effect    = "Allow"
      Action    = "SNS:Publish"
      Principal = { Service = "budgets.amazonaws.com" }
      Resource  = aws_sns_topic.alerts.arn
      Condition = {
        StringEquals = { "AWS:SourceAccount" = data.aws_caller_identity.current.account_id }
      }
    }]
  })
}

resource "aws_sns_topic_subscription" "alerts_email" {
  count = var.budget_alert_email != "" ? 1 : 0

  topic_arn = aws_sns_topic.alerts.arn
  protocol  = "email"
  endpoint  = var.budget_alert_email
}

# ---------------------------------------------------------------------
# The budget ladder
#
# CRITICAL: cost_types sets include_credit = false (and
# include_refund = false). The lab runs on ~$1,200 of credits; a
# budget that nets credits out reads $0 all year and NO control in
# this module ever fires. This is the single easiest way to
# silently disable the entire hard cap — do not "fix" it.
# ---------------------------------------------------------------------

resource "aws_budgets_budget" "lab_monthly" {
  name         = "${local.name_prefix}-monthly"
  budget_type  = "COST"
  limit_amount = tostring(var.monthly_budget_usd)
  limit_unit   = "USD"
  time_unit    = "MONTHLY"

  cost_types {
    include_credit             = false
    include_discount           = true
    include_other_subscription = true
    include_recurring          = true
    include_refund             = false
    include_subscription       = true
    include_support            = true
    include_tax                = true
    include_upfront            = true
    use_amortized              = false
    use_blended                = false
  }

  cost_filter {
    name   = "TagKeyValue"
    values = ["user:project$aws-agent-lab"]
  }

  notification {
    comparison_operator        = "GREATER_THAN"
    threshold                  = 50
    threshold_type             = "PERCENTAGE"
    notification_type          = "ACTUAL"
    subscriber_email_addresses = local.alert_subscribers
    subscriber_sns_topic_arns  = [aws_sns_topic.alerts.arn]
  }

  notification {
    comparison_operator        = "GREATER_THAN"
    threshold                  = 100
    threshold_type             = "PERCENTAGE"
    notification_type          = "FORECASTED"
    subscriber_email_addresses = local.alert_subscribers
    subscriber_sns_topic_arns  = [aws_sns_topic.alerts.arn]
  }

  # The kill switch trigger: the stop threshold publishes to the
  # kill switch topic, whose Lambda subscription does the stopping.
  dynamic "notification" {
    for_each = var.enable_kill_switch ? [1] : []

    content {
      comparison_operator       = "GREATER_THAN"
      threshold                 = var.kill_switch_stop_threshold_percent
      threshold_type            = "PERCENTAGE"
      notification_type         = "ACTUAL"
      subscriber_sns_topic_arns = [aws_sns_topic.kill_switch[0].arn]
    }
  }
}

# Tracks the 12-month credit horizon so expiry-vs-balance stays
# visible across the year. Gross spend (credits NOT netted out) is
# what consumes the envelope, so this budget uses the same
# cost_types posture as the monthly ladder. There is no end-of-lab
# token blowout to plan around: LLM spend is off-AWS on flat
# subscriptions (see modules/ai), so unspent balance simply means
# more drill headroom.
resource "aws_budgets_budget" "credit_burndown" {
  name         = "${local.name_prefix}-credit-burndown"
  budget_type  = "COST"
  limit_amount = tostring(var.credit_horizon_usd)
  limit_unit   = "USD"
  time_unit    = "ANNUALLY"

  cost_types {
    include_credit = false
    include_refund = false
    include_tax    = true
    use_amortized  = false
    use_blended    = false
  }

  cost_filter {
    name   = "TagKeyValue"
    values = ["user:project$aws-agent-lab"]
  }

  dynamic "notification" {
    for_each = [50, 80, 100]

    content {
      comparison_operator        = "GREATER_THAN"
      threshold                  = notification.value
      threshold_type             = "PERCENTAGE"
      notification_type          = "ACTUAL"
      subscriber_email_addresses = local.alert_subscribers
      subscriber_sns_topic_arns  = [aws_sns_topic.alerts.arn]
    }
  }
}

# ---------------------------------------------------------------------
# Deny-launches policy + budget actions (var.enable_kill_switch)
# ---------------------------------------------------------------------

# Stops NEW spend; running work finishes its hour. (An autoscaler
# would relaunch anything merely stopped — denying launches is what
# makes stops stick.)
resource "aws_iam_policy" "deny_launches" {
  name        = "${local.name_prefix}-deny-launches"
  description = "Applied by the budget action at the deny threshold: no new instances, clusters, or jobs."

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Sid      = "DenyLaunches"
      Effect   = "Deny"
      Resource = "*"
      Action = [
        "ec2:RunInstances",
        "eks:CreateCluster",
        "eks:CreateNodegroup",
        "batch:SubmitJob",
        "ecs:CreateService",
        "ecs:UpdateService",
        "rds:CreateDBInstance",
      ]
    }]
  })
}

resource "aws_iam_role" "budget_actions" {
  count = var.enable_kill_switch ? 1 : 0

  name = "${local.name_prefix}-budget-actions"

  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Action    = "sts:AssumeRole"
      Principal = { Service = "budgets.amazonaws.com" }
    }]
  })
}

resource "aws_iam_role_policy_attachment" "budget_actions" {
  count = var.enable_kill_switch ? 1 : 0

  role       = aws_iam_role.budget_actions[0].name
  policy_arn = "arn:aws:iam::aws:policy/AWSBudgetsActionsWithAWSResourceControlAccessPolicy"
}

# IAM-policy actions reset at the start of each budget period.
resource "aws_budgets_budget_action" "deny_launches" {
  count = var.enable_kill_switch && length(var.budget_action_role_arns) > 0 ? 1 : 0

  budget_name        = aws_budgets_budget.lab_monthly.name
  action_type        = "APPLY_IAM_POLICY"
  approval_model     = "AUTOMATIC"
  execution_role_arn = aws_iam_role.budget_actions[0].arn
  notification_type  = "ACTUAL"

  subscriber {
    subscription_type = "SNS"
    address           = aws_sns_topic.alerts.arn
  }

  action_threshold {
    action_threshold_type  = "PERCENTAGE"
    action_threshold_value = var.kill_switch_deny_threshold_percent
  }

  definition {
    iam_action_definition {
      policy_arn = aws_iam_policy.deny_launches.arn
      roles      = var.budget_action_role_arns
    }
  }
}

# Belt to the kill switch's braces: instance-stop actions do NOT
# reset monthly and only cover instances listed at configuration
# time — the SNS -> Lambda switch below is the real mechanism.
resource "aws_budgets_budget_action" "stop_fleet" {
  count = var.enable_kill_switch && length(var.stop_target_instance_ids) > 0 ? 1 : 0

  budget_name        = aws_budgets_budget.lab_monthly.name
  action_type        = "RUN_SSM_DOCUMENTS"
  approval_model     = "AUTOMATIC"
  execution_role_arn = aws_iam_role.budget_actions[0].arn
  notification_type  = "ACTUAL"

  subscriber {
    subscription_type = "SNS"
    address           = aws_sns_topic.alerts.arn
  }

  action_threshold {
    action_threshold_type  = "PERCENTAGE"
    action_threshold_value = var.kill_switch_stop_threshold_percent
  }

  definition {
    ssm_action_definition {
      action_sub_type = "SSM_StopEC2Instance"
      region          = data.aws_region.current.name
      instance_ids    = var.stop_target_instance_ids
    }
  }
}

# ---------------------------------------------------------------------
# Kill switch — Budgets -> SNS -> Lambda (var.enable_kill_switch)
#
# Pattern: AWS Builder Center sandbox kill switch (2026-11) and
# leonti/aws-budget-killswitch. Tag-scoped: only resources tagged
# kill_switch = "true" (drill resources) are touched.
# ---------------------------------------------------------------------

resource "aws_sns_topic" "kill_switch" {
  count = var.enable_kill_switch ? 1 : 0

  name = "${local.name_prefix}-kill-switch"
}

resource "aws_sns_topic_policy" "kill_switch" {
  count = var.enable_kill_switch ? 1 : 0

  arn = aws_sns_topic.kill_switch[0].arn

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Sid       = "AllowBudgetsPublish"
      Effect    = "Allow"
      Action    = "SNS:Publish"
      Principal = { Service = "budgets.amazonaws.com" }
      Resource  = aws_sns_topic.kill_switch[0].arn
      Condition = {
        StringEquals = { "AWS:SourceAccount" = data.aws_caller_identity.current.account_id }
      }
    }]
  })
}

resource "aws_iam_role" "kill_switch" {
  count = var.enable_kill_switch ? 1 : 0

  name = "${local.name_prefix}-kill-switch"

  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Action    = "sts:AssumeRole"
      Principal = { Service = "lambda.amazonaws.com" }
    }]
  })
}

resource "aws_iam_role_policy" "kill_switch" {
  count = var.enable_kill_switch ? 1 : 0

  name = "kill-switch-actions"
  role = aws_iam_role.kill_switch[0].id

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        Effect   = "Allow"
        Action   = ["ec2:DescribeInstances", "ec2:TerminateInstances"]
        Resource = "*"
      },
      {
        Effect = "Allow"
        Action = [
          "ecs:ListServices",
          "ecs:DescribeServices",
          "ecs:UpdateService",
        ]
        Resource = "*"
      },
      {
        Effect   = "Allow"
        Action   = ["lambda:ListFunctions", "lambda:PutFunctionConcurrency"]
        Resource = "*"
      },
      {
        Effect   = "Allow"
        Action   = ["apigateway:PATCH"]
        Resource = "*"
      },
      {
        Effect   = "Allow"
        Action   = ["ssm:PutParameter"]
        Resource = "arn:aws:ssm:${data.aws_region.current.name}:${data.aws_caller_identity.current.account_id}:parameter/aws-agent-lab/${var.environment}/kill-switch-tripped"
      },
    ]
  })
}

resource "aws_iam_role_policy_attachment" "kill_switch_logs" {
  count = var.enable_kill_switch ? 1 : 0

  role       = aws_iam_role.kill_switch[0].name
  policy_arn = "arn:aws:iam::aws:policy/service-role/AWSLambdaBasicExecutionRole"
}

resource "aws_cloudwatch_log_group" "kill_switch" {
  count = var.enable_kill_switch ? 1 : 0

  name              = "/aws/lambda/${local.name_prefix}-kill-switch"
  retention_in_days = var.log_retention_days_baseline
}

resource "aws_lambda_function" "kill_switch" {
  count = var.enable_kill_switch ? 1 : 0

  function_name = "${local.name_prefix}-kill-switch"
  role          = aws_iam_role.kill_switch[0].arn
  handler       = "handler.handler"
  runtime       = "python3.13"
  architectures = ["arm64"]

  filename         = local.kill_switch_package
  source_code_hash = try(filebase64sha256(local.kill_switch_package), null)

  timeout                        = 300
  reserved_concurrent_executions = 1

  environment {
    variables = {
      LAB_ENVIRONMENT   = var.environment
      DOORKEEPER_API_ID = var.doorkeeper_api_id
    }
  }

  depends_on = [aws_cloudwatch_log_group.kill_switch]
}

resource "aws_lambda_permission" "kill_switch_sns" {
  count = var.enable_kill_switch ? 1 : 0

  statement_id  = "AllowSNSInvoke"
  action        = "lambda:InvokeFunction"
  function_name = aws_lambda_function.kill_switch[0].function_name
  principal     = "sns.amazonaws.com"
  source_arn    = aws_sns_topic.kill_switch[0].arn
}

resource "aws_sns_topic_subscription" "kill_switch" {
  count = var.enable_kill_switch ? 1 : 0

  topic_arn = aws_sns_topic.kill_switch[0].arn
  protocol  = "lambda"
  endpoint  = aws_lambda_function.kill_switch[0].arn
}

# Fail-closed flag: set by the kill switch Lambda; the drill apply
# path checks it and refuses to provision while set. Cleared
# MANUALLY only. Without it, automation rebuilds whatever the
# switch tore down.
resource "aws_ssm_parameter" "kill_switch_tripped" {
  count = var.enable_kill_switch ? 1 : 0

  name  = "/aws-agent-lab/${var.environment}/kill-switch-tripped"
  type  = "String"
  value = "false"

  lifecycle {
    ignore_changes = [value]
  }
}

# ---------------------------------------------------------------------
# Deny permission boundary — prevention, not reaction
#
# SCPs need an Organization management account; this lab is a
# single account, so the same denies are expressed as an IAM
# permissions boundary attached to every workload/operator role.
# (If advanced-features activation hands the user an Organization,
# these graduate to SCPs unchanged — same policy documents.)
#
# Remaining outline TODOs, deliberately not in the policy yet:
#   - the Spot-market-type deny for WORKER roles (the boundary is
#     shared; the one on-demand system node group needs its own
#     narrow role without that statement);
#   - the RDS create deny except Aurora Serverless v2 shapes
#     (needs verified engine/version condition keys first).
# ---------------------------------------------------------------------

resource "aws_iam_policy" "lab_boundary" {
  name        = "${local.name_prefix}-boundary"
  description = "Permissions boundary for lab workload/operator roles: Graviton-only instances, no NAT, no idle-floor services, no provisioned concurrency."

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        Sid      = "GravitonOnlyInstances"
        Effect   = "Deny"
        Action   = ["ec2:RunInstances"]
        Resource = "*"
        Condition = {
          StringNotLike = {
            "ec2:InstanceType" = ["c*g", "m*g", "r*g", "t4g*"]
          }
        }
      },
      {
        Sid      = "NoNatGateway"
        Effect   = "Deny"
        Action   = ["ec2:CreateNatGateway"]
        Resource = "*"
      },
      {
        Sid      = "NoIdleFloorServices"
        Effect   = "Deny"
        Action   = ["kafka:CreateClusterV2", "opensearchserverless:CreateCollection"]
        Resource = "*"
      },
      {
        Sid      = "NoProvisionedConcurrency"
        Effect   = "Deny"
        Action   = ["lambda:PutProvisionedConcurrencyConfig"]
        Resource = "*"
      },
    ]
  })
}

# ---------------------------------------------------------------------
# TTL sweeper — time-boxing backstop (hourly)
# ---------------------------------------------------------------------

resource "aws_iam_role" "sweeper" {
  name = "${local.name_prefix}-sweeper"

  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Action    = "sts:AssumeRole"
      Principal = { Service = "lambda.amazonaws.com" }
    }]
  })
}

resource "aws_iam_role_policy" "sweeper" {
  name = "sweeper-actions"
  role = aws_iam_role.sweeper.id

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        Effect   = "Allow"
        Action   = ["ec2:DescribeInstances", "ec2:TerminateInstances"]
        Resource = "*"
      },
      {
        Effect = "Allow"
        Action = [
          "eks:ListClusters",
          "eks:DescribeCluster",
          "eks:ListNodegroups",
          "eks:DeleteNodegroup",
          "eks:DeleteCluster",
        ]
        Resource = "*"
      },
    ]
  })
}

resource "aws_iam_role_policy_attachment" "sweeper_logs" {
  role       = aws_iam_role.sweeper.name
  policy_arn = "arn:aws:iam::aws:policy/service-role/AWSLambdaBasicExecutionRole"
}

resource "aws_cloudwatch_log_group" "sweeper" {
  name              = "/aws/lambda/${local.name_prefix}-sweeper"
  retention_in_days = var.log_retention_days_baseline
}

resource "aws_lambda_function" "sweeper" {
  function_name = "${local.name_prefix}-sweeper"
  role          = aws_iam_role.sweeper.arn
  handler       = "handler.handler"
  runtime       = "python3.13"
  architectures = ["arm64"]

  filename         = local.sweeper_package
  source_code_hash = try(filebase64sha256(local.sweeper_package), null)

  timeout = 300

  environment {
    variables = {
      LAB_ENVIRONMENT = var.environment
    }
  }

  depends_on = [aws_cloudwatch_log_group.sweeper]
}

resource "aws_iam_role" "sweeper_scheduler" {
  name = "${local.name_prefix}-sweeper-scheduler"

  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Action    = "sts:AssumeRole"
      Principal = { Service = "scheduler.amazonaws.com" }
    }]
  })
}

resource "aws_iam_role_policy" "sweeper_scheduler" {
  name = "invoke-sweeper"
  role = aws_iam_role.sweeper_scheduler.id

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect   = "Allow"
      Action   = ["lambda:InvokeFunction"]
      Resource = aws_lambda_function.sweeper.arn
    }]
  })
}

resource "aws_scheduler_schedule" "sweeper" {
  name       = "${local.name_prefix}-sweeper"
  group_name = "default"

  schedule_expression          = "rate(1 hour)"
  schedule_expression_timezone = "UTC"

  flexible_time_window {
    mode = "OFF"
  }

  target {
    arn      = aws_lambda_function.sweeper.arn
    role_arn = aws_iam_role.sweeper_scheduler.arn

    retry_policy {
      maximum_retry_attempts = 2
    }
  }
}

# ---------------------------------------------------------------------
# Alarms for the two lines no ceiling can cap
#
# Both use metric SEARCH to aggregate across resources (per-instance
# / per-log-group metrics have no account-level stream). The egress
# alarm feeds the kill switch topic, per the design. The log alarm
# notifies via the alerts topic: the outline's auto-responder
# (set the offending group's retention to 1 day, stop the task)
# needs per-group attribution that a SEARCH aggregate does not
# carry, so it stays a documented follow-up rather than a guess.
# ---------------------------------------------------------------------

resource "aws_cloudwatch_metric_alarm" "egress_growth" {
  alarm_name          = "${local.name_prefix}-egress-growth"
  alarm_description   = "EC2 data-transfer-out across lab instances exceeded the hourly threshold; feeds the kill switch."
  comparison_operator = "GreaterThanThreshold"
  evaluation_periods  = 1
  threshold           = var.egress_alarm_threshold_bytes
  alarm_actions       = var.enable_kill_switch ? [aws_sns_topic.kill_switch[0].arn] : [aws_sns_topic.alerts.arn]
  treat_missing_data  = "notBreaching"

  metric_query {
    id          = "egress"
    expression  = "SEARCH('{AWS/EC2,InstanceId} MetricName=\"DataTransfer-Out-Bytes\" \"tag:project\"=\"aws-agent-lab\"', 'Sum', 3600)"
    return_data = true
  }
}

resource "aws_cloudwatch_metric_alarm" "log_ingestion" {
  alarm_name          = "${local.name_prefix}-log-ingestion"
  alarm_description   = "CloudWatch Logs ingestion across lab log groups spiked; retention caps bound storage, not ingestion."
  comparison_operator = "GreaterThanThreshold"
  evaluation_periods  = 1
  threshold           = var.log_ingestion_alarm_threshold_bytes
  alarm_actions       = [aws_sns_topic.alerts.arn]
  treat_missing_data  = "notBreaching"

  metric_query {
    id          = "ingest"
    expression  = "SEARCH('{AWS/Logs,LogGroupName} MetricName=\"IncomingBytes\"', 'Sum', 300)"
    return_data = true
  }
}

# ---------------------------------------------------------------------
# Secrets default
#
# SSM Parameter Store is the DEFAULT secrets store for the lab
# (SecureString, standard tier = free); other modules write under
# the prefix exported in outputs.tf. aws_secretsmanager_secret
# resources are created ONLY where automatic rotation is required,
# per-resource, with a comment naming the rotation requirement.
#
# Log retention: other modules create their own log groups but MUST
# take retention_in_days from this module's outputs. CloudWatch's
# default is "never expire"; in this lab that default is treated
# as a bug. Container Insights stays OFF for drill clusters
# (compute module).
# ---------------------------------------------------------------------
