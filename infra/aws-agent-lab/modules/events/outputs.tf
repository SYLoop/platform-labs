output "schedule_group_name" {
  description = "EventBridge Scheduler group name."
  # TODO: value = aws_scheduler_schedule_group.lab.name once it lands.
  value = null
}

output "schedule_names" {
  description = "Names of the schedules created."
  # TODO: value = keys(aws_scheduler_schedule.this) once they land.
  value = []
}
