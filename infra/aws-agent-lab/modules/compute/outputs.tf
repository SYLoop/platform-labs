output "eks_cluster_name" {
  description = "EKS drill cluster name, when enabled."
  # TODO: value = aws_eks_cluster.drill[0].name once it lands.
  value = null
}

output "doorkeeper_api_endpoint" {
  description = "API Gateway endpoint for the doorkeeper."
  # TODO: value = aws_apigatewayv2_api.doorkeeper.api_endpoint once it lands.
  value = null
}

output "ecs_cluster_name" {
  description = "ECS cluster name for Fargate (Spot) tasks."
  # TODO: value = aws_ecs_cluster.lab.name once it lands.
  value = null
}
