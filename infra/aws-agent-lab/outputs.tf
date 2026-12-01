output "vpc_id" {
  description = "Lab VPC id (from modules/network)."
  value       = module.network.vpc_id
}

output "session_table_name" {
  description = "DynamoDB session-state table (from modules/state)."
  value       = module.state.session_table_name
}

output "work_queue_url" {
  description = "SQS work queue URL (from modules/state)."
  value       = module.state.work_queue_url
}

output "artifact_bucket_name" {
  description = "S3 artifact bucket (from modules/state)."
  value       = module.state.artifact_bucket_name
}

output "eks_cluster_name" {
  description = "EKS drill cluster name, when a drill cluster is enabled (from modules/compute)."
  value       = module.compute.eks_cluster_name
}

output "doorkeeper_api_endpoint" {
  description = "API Gateway endpoint for the doorkeeper, when deployed (from modules/compute)."
  value       = module.compute.doorkeeper_api_endpoint
}

output "message_table_name" {
  description = "DynamoDB per-session messages table (from modules/state)."
  value       = module.state.message_table_name
}
