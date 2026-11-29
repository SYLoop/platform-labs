output "session_table_name" {
  description = "DynamoDB session-state table name."
  # TODO: value = aws_dynamodb_table.sessions.name once it lands.
  value = null
}

output "work_queue_url" {
  description = "SQS work queue URL."
  # TODO: value = aws_sqs_queue.work.url once it lands.
  value = null
}

output "work_queue_arn" {
  description = "SQS work queue ARN (for IAM policies in compute/ai)."
  # TODO: value = aws_sqs_queue.work.arn once it lands.
  value = null
}

output "artifact_bucket_name" {
  description = "S3 artifact bucket name."
  # TODO: value = aws_s3_bucket.artifacts.id once it lands.
  value = null
}
