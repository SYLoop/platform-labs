variable "environment" {
  type        = string
  description = "Environment label for names/tags."
}

variable "pitr_enabled" {
  type        = bool
  description = "DynamoDB point-in-time recovery on the sessions, messages, and work-items tables. Design default is ON (35-day rolling window); drill stacks may set false for cost. PITR is priced per GB of table data, negligible at lab scale."
  default     = true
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

variable "dynamodb_max_read_request_units" {
  type        = number
  description = "Per-table on-demand maximum read throughput (OnDemandThroughput.MaxReadRequestUnits) applied to the sessions, messages, and work-items tables. A rate ceiling for runaway readers: at 100 RRU/s a table's read burn is capped near $0.09/h. NOTE: AWS applies on-demand max throughput on a best-effort basis ('targets, not guaranteed ceilings') — it is a rate limiter in front of the budget ladder, not a guarantee."
  default     = 100
}

variable "dynamodb_max_write_request_units" {
  type        = number
  description = "Per-table on-demand maximum write throughput (OnDemandThroughput.MaxWriteRequestUnits). Writes cost 5x reads per unit, so the write cap is the tighter one: at 25 WRU/s a table's write burn is capped near $0.11/h. Session/checkpoint traffic at lab scale (<= 5 tenants) is orders of magnitude below this."
  default     = 25
}
