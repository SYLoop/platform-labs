# events — EventBridge Scheduler: every cron job in the lab.
#
# Post-migration counterpart: k8s CronJob on the ServaRICA box (the
# cluster there is always on anyway). Schedule definitions here are
# written so they translate mechanically: name, cron, target, input.
#
# STATUS: SKELETON — resource outlines only, all TODO.

# TODO: aws_scheduler_schedule_group.lab — one group per environment.
#
# TODO: aws_scheduler_schedule.this — for_each over var.schedules:
#   schedule_expression          = "cron(${each.value.cron})"
#   schedule_expression_timezone = var.timezone
#   flexible_time_window { mode = "OFF" }  # agent cron wants exact times
#   target { arn = <resolved target ARN>, input = each.value.input,
#            retry_policy { maximum_retry_attempts = 2 } }
#
# TODO: aws_iam_role.scheduler — execution role scoped to invoking
# exactly the lab's targets (doorkeeper Lambda, Step Functions state
# machines, Batch job queues). No wildcard invoke.
#
# TODO: target ARN resolution. The root module will pass a map of
# logical key -> ARN once modules/compute lands real resources;
# until then var.schedules stays empty and this module creates
# nothing.
