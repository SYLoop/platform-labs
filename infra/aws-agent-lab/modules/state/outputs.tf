output "session_table_name" {
  description = "DynamoDB session-state table name."
  value       = aws_dynamodb_table.sessions.name
}

output "session_table_arn" {
  description = "DynamoDB session-state table ARN (for IAM policies in compute)."
  value       = aws_dynamodb_table.sessions.arn
}


output "message_table_name" {
  description = "DynamoDB per-session messages table name."
  value       = aws_dynamodb_table.messages.name
}

output "message_table_arn" {
  description = "DynamoDB per-session messages table ARN (for IAM policies in compute)."
  value       = aws_dynamodb_table.messages.arn
}

output "work_items_table_name" {
  description = "DynamoDB work-item checkpoint table name."
  value       = aws_dynamodb_table.work_items.name
}

output "work_queue_url" {
  description = "SQS work queue URL."
  value       = aws_sqs_queue.work.url
}

output "work_queue_arn" {
  description = "SQS work queue ARN (for IAM policies in compute/ai)."
  value       = aws_sqs_queue.work.arn
}

output "artifact_bucket_name" {
  description = "S3 artifact bucket name."
  value       = aws_s3_bucket.artifacts.id
}

output "artifact_bucket_arn" {
  description = "S3 artifact bucket ARN (for IAM policies in compute/ai)."
  value       = aws_s3_bucket.artifacts.arn
}
