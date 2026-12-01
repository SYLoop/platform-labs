# state — all durable state for the agent lab. Workers hold nothing.
#
#   DynamoDB  session state, per-session messages, and per-work-item step cursors
#   SQS       work queue (+ DLQ); items carry idempotency keys
#   S3        artifacts (eval outputs, drill logs, build products)
#
# Post-migration counterparts: PostgreSQL (sessions), Redis (queue),
# MinIO (artifacts) in the shared-services stack. Idempotency keys
# and step cursors are data shapes, not AWS features — they carry
# over unchanged.
#
# Durability defaults follow the design doc's storage durability
# section: PITR on (var.pitr_enabled; baseline leaves it on, drill
# stacks may turn it off for cost), S3 versioning on with bounded
# noncurrent-version retention.

data "aws_caller_identity" "current" {}

locals {
  name_prefix = "agent-lab-${var.environment}"
}

# ---------------------------------------------------------------------
# DynamoDB
# ---------------------------------------------------------------------

resource "aws_dynamodb_table" "sessions" {
  name         = "${local.name_prefix}-sessions"
  billing_mode = "PAY_PER_REQUEST"
  hash_key     = "session_id"

  attribute {
    name = "session_id"
    type = "S"
  }

  attribute {
    name = "owner_id"
    type = "S"
  }

  global_secondary_index {
    name            = "owner-index"
    hash_key        = "owner_id"
    projection_type = "ALL"
  }

  ttl {
    attribute_name = "expires_at"
    enabled        = true
  }

  point_in_time_recovery {
    enabled = var.pitr_enabled
  }

  on_demand_throughput {
    max_read_request_units  = var.dynamodb_max_read_request_units
    max_write_request_units = var.dynamodb_max_write_request_units
  }
}

resource "aws_dynamodb_table" "messages" {
  name         = "${local.name_prefix}-messages"
  billing_mode = "PAY_PER_REQUEST"
  hash_key     = "session_id"
  range_key    = "sort_key"

  attribute {
    name = "session_id"
    type = "S"
  }

  attribute {
    name = "sort_key"
    type = "S"
  }

  # sort_key is "<created_at>#<message_id>" so a query on session_id
  # returns messages in chronological order. TTL matches the sessions
  # table: items expire via the expires_at attribute.
  ttl {
    attribute_name = "expires_at"
    enabled        = true
  }

  point_in_time_recovery {
    enabled = var.pitr_enabled
  }

  on_demand_throughput {
    max_read_request_units  = var.dynamodb_max_read_request_units
    max_write_request_units = var.dynamodb_max_write_request_units
  }
}

resource "aws_dynamodb_table" "work_items" {
  name         = "${local.name_prefix}-work-items"
  billing_mode = "PAY_PER_REQUEST"
  hash_key     = "idempotency_key"

  attribute {
    name = "idempotency_key"
    type = "S"
  }

  # Step cursor, status and updated_at are plain item attributes;
  # DynamoDB only declares key attributes. This table is the
  # checkpoint store for the Spot interruption design, so it gets
  # the same PITR posture as the session table.
  point_in_time_recovery {
    enabled = var.pitr_enabled
  }

  on_demand_throughput {
    max_read_request_units  = var.dynamodb_max_read_request_units
    max_write_request_units = var.dynamodb_max_write_request_units
  }
}

# ---------------------------------------------------------------------
# SQS
# ---------------------------------------------------------------------

resource "aws_sqs_queue" "work_dlq" {
  name                      = "${local.name_prefix}-work-dlq"
  message_retention_seconds = 1209600 # 14 days
}

resource "aws_sqs_queue" "work" {
  name                       = "${local.name_prefix}-work"
  visibility_timeout_seconds = var.work_queue_visibility_timeout_seconds

  redrive_policy = jsonencode({
    deadLetterTargetArn = aws_sqs_queue.work_dlq.arn
    maxReceiveCount     = 5
  })
}

# ---------------------------------------------------------------------
# S3
# ---------------------------------------------------------------------

resource "aws_s3_bucket" "artifacts" {
  bucket = "${local.name_prefix}-artifacts-${data.aws_caller_identity.current.account_id}"
}

resource "aws_s3_bucket_versioning" "artifacts" {
  bucket = aws_s3_bucket.artifacts.id

  versioning_configuration {
    status = "Enabled"
  }
}

resource "aws_s3_bucket_public_access_block" "artifacts" {
  bucket = aws_s3_bucket.artifacts.id

  block_public_acls       = true
  block_public_policy     = true
  ignore_public_acls      = true
  restrict_public_buckets = true
}

resource "aws_s3_bucket_server_side_encryption_configuration" "artifacts" {
  bucket = aws_s3_bucket.artifacts.id

  rule {
    apply_server_side_encryption_by_default {
      sse_algorithm = "AES256"
    }
  }
}

resource "aws_s3_bucket_lifecycle_configuration" "artifacts" {
  bucket = aws_s3_bucket.artifacts.id

  # Artifacts are write-once/read-rarely: move everything to
  # Intelligent-Tiering immediately.
  rule {
    id     = "intelligent-tiering"
    status = "Enabled"

    filter {}

    transition {
      days          = 0
      storage_class = "INTELLIGENT_TIERING"
    }
  }

  # Drill output is disposable by design.
  rule {
    id     = "expire-drill-prefix"
    status = "Enabled"

    filter {
      prefix = "drill/"
    }

    expiration {
      days = var.artifact_retention_days
    }
  }

  # Keep versioning from becoming a slow leak, and clean up
  # abandoned uploads.
  rule {
    id     = "housekeeping"
    status = "Enabled"

    filter {}

    noncurrent_version_expiration {
      noncurrent_days = var.artifact_retention_days
    }

    abort_incomplete_multipart_upload {
      days_after_initiation = 7
    }
  }
}
