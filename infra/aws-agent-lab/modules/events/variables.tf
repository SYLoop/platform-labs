variable "environment" {
  type        = string
  description = "Environment label for names/tags."
}

variable "timezone" {
  type        = string
  description = "Timezone for cron schedules (EventBridge Scheduler supports IANA names). Schedules are authored in the user's local time, not UTC."
  default     = "America/Edmonton"
}

variable "target_arns" {
  type        = map(string)
  description = "Map of logical target key -> ARN, passed by the root module once modules/compute exposes real resources (doorkeeper Lambda, Step Functions state machines, Batch job queues). Every key referenced by var.schedules must exist here; a missing key fails the plan, by design."
  default     = {}
}

variable "schedules" {
  type = list(object({
    name   = string
    cron   = string # cron() expression body, e.g. "0 8 * * ? *"
    target = string # logical target key, resolved to an ARN by the root module
    input  = optional(string, "{}")
  }))
  description = "Cron schedules to create. ALL cron in the lab lives here — no in-cluster CronJobs, no always-on scheduler. Targets are passed as logical keys until modules/compute exposes real ARNs."
  default     = []
}
