output "eks_cluster_name" {
  description = "EKS drill cluster name, when enabled."
  # The EKS section waits on the import decision documented in
  # main.tf; null until it lands.
  value = null
}

output "doorkeeper_api_endpoint" {
  description = "API Gateway endpoint for the doorkeeper."
  value       = aws_apigatewayv2_api.doorkeeper.api_endpoint
}

output "doorkeeper_lambda_arn" {
  description = "Doorkeeper Lambda ARN (EventBridge Scheduler target for the root wiring)."
  value       = aws_lambda_function.doorkeeper.arn
}

output "ecs_cluster_name" {
  description = "ECS cluster name for Fargate (Spot) tasks."
  value       = aws_ecs_cluster.lab.name
}

output "worker_service_name" {
  description = "Agent worker ECS service name."
  value       = aws_ecs_service.agent_worker.name
}

output "worker_task_definition_arn" {
  description = "Agent worker ECS task definition ARN."
  value       = aws_ecs_task_definition.agent_worker.arn
}

output "worker_log_group" {
  description = "CloudWatch log group for the agent worker container."
  value       = aws_cloudwatch_log_group.worker.name
}

output "batch_job_queue_arn" {
  description = "Batch fan-out job queue ARN, when Batch is enabled (Scheduler target for the root wiring)."
  value       = var.enable_batch ? aws_batch_job_queue.fanout[0].arn : null
}
