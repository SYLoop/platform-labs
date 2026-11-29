variable "environment" {
  type        = string
  description = "Environment label for names/tags."
}

variable "work_queue_visibility_timeout_seconds" {
  type        = number
  description = "SQS visibility timeout for the work queue. Must exceed the longest single agent step: on Spot interruption the worker exits, the timeout expires, and the item is requeued with its step cursor intact (see design doc, interruption design)."
  default     = 900
}

variable "artifact_retention_days" {
  type        = number
  description = "S3 lifecycle expiry for drill artifacts. Baseline artifacts opt out per-prefix; drill output is disposable by design."
  default     = 30
}
