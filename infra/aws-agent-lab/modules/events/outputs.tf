output "schedule_group_name" {
  description = "EventBridge Scheduler group name."
  value       = aws_scheduler_schedule_group.lab.name
}

output "schedule_names" {
  description = "Names of the schedules created."
  value       = keys(aws_scheduler_schedule.this)
}
