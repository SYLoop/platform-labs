# state — all durable state for the agent lab. Workers hold nothing.
#
#   DynamoDB  session state + per-work-item step cursors
#   SQS       work queue (+ DLQ); items carry idempotency keys
#   S3        artifacts (eval outputs, drill logs, build products)
#
# Post-migration counterparts: PostgreSQL (sessions), Redis (queue),
# MinIO (artifacts) in the shared-services stack. Idempotency keys
# and step cursors are data shapes, not AWS features — they carry
# over unchanged.
#
# STATUS: SKELETON — resource outlines only, all TODO.

# TODO: aws_dynamodb_table.sessions — PAY_PER_REQUEST (no idle floor),
#   hash key session_id; attribute for the owning user; TTL attribute
#   for abandoned sessions. Point-in-time recovery OFF for drill
#   stacks (cost), ON for baseline.
#
# TODO: aws_dynamodb_table.work_items — hash key idempotency_key,
#   attributes: step cursor, status, updated_at. This table is the
#   checkpoint store for the Spot interruption design.
#
# BOTH tables: on_demand_throughput { max_read_request_units =
# var.dynamodb_max_read_request_units, max_write_request_units =
# var.dynamodb_max_write_request_units }. On-demand's default
# ceiling is 40,000 units/s per table — a runaway writer against
# that is a four-figure month. The configured caps bound a table
# to ~$0.20/h worst case (see variables).
#
# TODO: aws_sqs_queue.work — STANDARD queue (not FIFO: FIFO costs
#   more and ordering is not required; idempotency keys already make
#   duplicate/out-of-order delivery safe). visibility_timeout_seconds
#   = var.work_queue_visibility_timeout_seconds; redrive_policy to
#   the DLQ after 5 receives.
# TODO: aws_sqs_queue.work_dlq — 14-day retention; alarm on depth > 0
#   is guardrails' job, not this module's.
#
# TODO: aws_s3_bucket.artifacts — versioning on, public access fully
#   blocked, default encryption; storage class via Intelligent-
#   Tiering (lifecycle transition on all prefixes: artifacts are
#   write-once/read-rarely); lifecycle rule expiring drill/ prefixes
#   after var.artifact_retention_days.
