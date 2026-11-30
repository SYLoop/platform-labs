# events — EventBridge Scheduler: every cron job in the lab.
#
# Post-migration counterpart: k8s CronJob on the ServaRICA box (the
# cluster there is always on anyway). Schedule definitions here are
# written so they translate mechanically: name, cron, target, input.
#
# Schedules resolve their target through var.target_arns (logical
# key -> ARN, passed by the root once modules/compute lands real
# resources). With no schedules configured this module creates only
# the group and the (policy-less) execution role.

locals {
  name_prefix = "agent-lab-${var.environment}"

  schedules = { for s in var.schedules : s.name => s }

  # Partition the resolved target ARNs by service so the execution
  # role gets exactly the invoke action each target type needs —
  # no wildcard invoke.
  target_arns = distinct([for s in var.schedules : var.target_arns[s.target]])
  lambda_arns = [for a in local.target_arns : a if strcontains(a, ":lambda:")]
  states_arns = [for a in local.target_arns : a if strcontains(a, ":states:")]
  batch_arns  = [for a in local.target_arns : a if strcontains(a, ":batch:")]
}

resource "aws_scheduler_schedule_group" "lab" {
  name = local.name_prefix
}

resource "aws_iam_role" "scheduler" {
  name = "${local.name_prefix}-scheduler"

  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Action    = "sts:AssumeRole"
      Principal = { Service = "scheduler.amazonaws.com" }
    }]
  })
}

resource "aws_iam_role_policy" "scheduler_invoke" {
  count = length(local.target_arns) > 0 ? 1 : 0

  name = "invoke-targets"
  role = aws_iam_role.scheduler.id

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = concat(
      length(local.lambda_arns) > 0 ? [{
        Effect   = "Allow"
        Action   = "lambda:InvokeFunction"
        Resource = local.lambda_arns
      }] : [],
      length(local.states_arns) > 0 ? [{
        Effect   = "Allow"
        Action   = "states:StartExecution"
        Resource = local.states_arns
      }] : [],
      length(local.batch_arns) > 0 ? [{
        Effect   = "Allow"
        Action   = "batch:SubmitJob"
        Resource = local.batch_arns
      }] : [],
    )
  })
}

resource "aws_scheduler_schedule" "this" {
  for_each = local.schedules

  name       = each.value.name
  group_name = aws_scheduler_schedule_group.lab.name

  schedule_expression          = "cron(${each.value.cron})"
  schedule_expression_timezone = var.timezone

  flexible_time_window {
    mode = "OFF" # agent cron wants exact times
  }

  target {
    arn      = var.target_arns[each.value.target]
    role_arn = aws_iam_role.scheduler.arn
    input    = each.value.input

    retry_policy {
      maximum_retry_attempts = 2
    }
  }
}
