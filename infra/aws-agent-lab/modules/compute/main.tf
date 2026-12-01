# compute — all compute shapes in the lab, cheapest viable first.
#
#   Doorkeeper   API Gateway + Lambda (arm64)         — always on, ~$0 idle
#   Short turns  ECS/Fargate ARM64; FARGATE_SPOT for worker tasks,
#                regular Fargate only on the doorkeeper-critical path
#   EKS drills   EKS + Karpenter, Graviton Spot pools,
#                one small on-demand ARM system node group
#   Fan-out      AWS Batch on Graviton Spot
#
# Images for every shape here MUST be multi-arch (arm64 + amd64):
# Graviton pools cannot run amd64-only images, and the same tags must
# run unchanged on the x86 ServaRICA/k3s boxes after migration.

locals {
  name_prefix = "agent-lab-${var.environment}"

  lambda_arch        = var.cpu_architecture == "arm64" ? "arm64" : "x86_64"
  fargate_arch       = var.cpu_architecture == "arm64" ? "ARM64" : "X86_64"
  doorkeeper_package = var.doorkeeper_package_path != "" ? var.doorkeeper_package_path : "${path.module}/lambda/dist/doorkeeper.zip"
}

# ---------------------------------------------------------------------
# Doorkeeper (always on)
# ---------------------------------------------------------------------

resource "aws_iam_role" "doorkeeper" {
  name = "${local.name_prefix}-doorkeeper"

  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Action    = "sts:AssumeRole"
      Principal = { Service = "lambda.amazonaws.com" }
    }]
  })
}

data "aws_caller_identity" "current" {}
data "aws_region" "current" {}

# Least privilege: read/write sessions and messages, enqueue work,
# and read the bearer token from SSM. The doorkeeper never runs the
# agent loop.
resource "aws_iam_role_policy" "doorkeeper" {
  name = "doorkeeper-access"
  role = aws_iam_role.doorkeeper.id

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        Effect = "Allow"
        Action = [
          "dynamodb:PutItem",
          "dynamodb:GetItem",
          "dynamodb:UpdateItem",
          "dynamodb:Query",
        ]
        Resource = [
          var.session_table_arn,
          "${var.session_table_arn}/index/*",
        ]
      },
      {
        Effect = "Allow"
        Action = [
          "dynamodb:PutItem",
          "dynamodb:GetItem",
          "dynamodb:Query",
        ]
        Resource = var.message_table_arn
      },
      {
        Effect   = "Allow"
        Action   = ["sqs:SendMessage"]
        Resource = var.work_queue_arn
      },
      {
        Effect   = "Allow"
        Action   = ["ssm:GetParameter"]
        Resource = "arn:aws:ssm:${data.aws_region.current.name}:${data.aws_caller_identity.current.account_id}:parameter/agent-lab/baseline/app/*"
      },
      # kms:Decrypt is required when the token parameter is a
      # SecureString encrypted with the AWS-managed SSM key
      # (alias/aws/ssm). Scoped to SSM via kms:ViaService so this
      # does not grant general KMS use. A customer-managed key would
      # need its ARN added here instead.
      {
        Effect   = "Allow"
        Action   = ["kms:Decrypt"]
        Resource = "*"
        Condition = {
          StringEquals = {
            "kms:ViaService" = "ssm.${data.aws_region.current.name}.amazonaws.com"
          }
        }
      },
    ]
  })
}

resource "aws_iam_role_policy_attachment" "doorkeeper_logs" {
  role       = aws_iam_role.doorkeeper.name
  policy_arn = "arn:aws:iam::aws:policy/service-role/AWSLambdaBasicExecutionRole"
}

resource "aws_cloudwatch_log_group" "doorkeeper" {
  name              = "/aws/lambda/${local.name_prefix}-doorkeeper"
  retention_in_days = 14
}

resource "aws_lambda_function" "doorkeeper" {
  function_name = "${local.name_prefix}-doorkeeper"
  role          = aws_iam_role.doorkeeper.arn
  handler       = "handler.handler"
  runtime       = "python3.13"
  architectures = [local.lambda_arch]

  filename         = local.doorkeeper_package
  source_code_hash = try(filebase64sha256(local.doorkeeper_package), null)

  memory_size = 512
  timeout     = 30

  # A cost ceiling as much as a reservation (see the variable);
  # provisioned concurrency is banned lab-wide.
  reserved_concurrent_executions = var.doorkeeper_reserved_concurrency

  environment {
    variables = {
      SESSION_TABLE          = var.session_table_name
      MESSAGE_TABLE          = var.message_table_name
      WORK_QUEUE_URL         = var.work_queue_url
      DOORKEEPER_TOKEN_PARAM = var.doorkeeper_token_param
    }
  }

  depends_on = [aws_cloudwatch_log_group.doorkeeper]
}

resource "aws_apigatewayv2_api" "doorkeeper" {
  name          = "${local.name_prefix}-doorkeeper"
  protocol_type = "HTTP"

  # Browser and Expo web clients call this API with a bearer token.
  cors_configuration {
    allow_origins = ["*"]
    allow_methods = ["GET", "POST", "OPTIONS"]
    allow_headers = ["authorization", "content-type", "idempotency-key"]
    max_age       = 3600
  }
}

resource "aws_apigatewayv2_stage" "doorkeeper" {
  api_id      = aws_apigatewayv2_api.doorkeeper.id
  name        = "$default"
  auto_deploy = true

  # Request-driven spend is capped at the door; the guardrails kill
  # switch can drive these rates to ~0.
  default_route_settings {
    throttling_rate_limit  = var.apigw_throttle_rate_limit
    throttling_burst_limit = var.apigw_throttle_burst_limit
  }
}

resource "aws_apigatewayv2_integration" "doorkeeper" {
  api_id                 = aws_apigatewayv2_api.doorkeeper.id
  integration_type       = "AWS_PROXY"
  integration_uri        = aws_lambda_function.doorkeeper.arn
  payload_format_version = "2.0"
}

resource "aws_apigatewayv2_route" "create_session" {
  api_id    = aws_apigatewayv2_api.doorkeeper.id
  route_key = "POST /sessions"
  target    = "integrations/${aws_apigatewayv2_integration.doorkeeper.id}"
}

resource "aws_apigatewayv2_route" "list_sessions" {
  api_id    = aws_apigatewayv2_api.doorkeeper.id
  route_key = "GET /sessions"
  target    = "integrations/${aws_apigatewayv2_integration.doorkeeper.id}"
}

resource "aws_apigatewayv2_route" "get_session" {
  api_id    = aws_apigatewayv2_api.doorkeeper.id
  route_key = "GET /sessions/{session_id}"
  target    = "integrations/${aws_apigatewayv2_integration.doorkeeper.id}"
}

resource "aws_apigatewayv2_route" "post_message" {
  api_id    = aws_apigatewayv2_api.doorkeeper.id
  route_key = "POST /sessions/{session_id}/messages"
  target    = "integrations/${aws_apigatewayv2_integration.doorkeeper.id}"
}

resource "aws_lambda_permission" "doorkeeper_apigw" {
  statement_id  = "AllowAPIGatewayInvoke"
  action        = "lambda:InvokeFunction"
  function_name = aws_lambda_function.doorkeeper.function_name
  principal     = "apigateway.amazonaws.com"
  source_arn    = "${aws_apigatewayv2_api.doorkeeper.execution_arn}/*/*"
}

# ---------------------------------------------------------------------
# ECS / Fargate (short turns + orchestrator tasks)
#
# Task definitions land with the first real service; every task
# definition in this lab MUST set runtime_platform
# cpu_architecture = local.fargate_arch, operating_system_family =
# "LINUX" (see the module header).
# ---------------------------------------------------------------------

resource "aws_ecs_cluster" "lab" {
  name = local.name_prefix

  setting {
    name  = "containerInsights"
    value = "disabled" # guardrails posture; drill observability via AMP/Grafana
  }
}

resource "aws_ecs_cluster_capacity_providers" "lab" {
  cluster_name = aws_ecs_cluster.lab.name

  capacity_providers = ["FARGATE", "FARGATE_SPOT"]

  # Worker/orchestrator services default to Spot (interruption-
  # tolerant; same checkpoint contract as EC2 Spot). Only the
  # doorkeeper-critical service opts into plain FARGATE explicitly.
  default_capacity_provider_strategy {
    capacity_provider = "FARGATE_SPOT"
    weight            = 1
  }
}

# ---------------------------------------------------------------------
# ECR — one repository per lab image, lifecycle-bounded.
# ---------------------------------------------------------------------

resource "aws_ecr_repository" "lab" {
  for_each = toset(var.ecr_repositories)

  name                 = "agent-lab/${each.key}"
  image_tag_mutability = "MUTABLE"

  image_scanning_configuration {
    scan_on_push = true
  }
}

resource "aws_ecr_lifecycle_policy" "lab" {
  for_each = aws_ecr_repository.lab

  repository = each.value.name

  policy = jsonencode({
    rules = [
      {
        rulePriority = 1
        description  = "Expire untagged images after 7 days"
        selection = {
          tagStatus   = "untagged"
          countType   = "sinceImagePushed"
          countUnit   = "days"
          countNumber = 7
        }
        action = { type = "expire" }
      },
      {
        rulePriority = 2
        description  = "Keep only the last 10 tagged images"
        selection = {
          tagStatus   = "any"
          countType   = "imageCountMoreThan"
          countNumber = 10
        }
        action = { type = "expire" }
      },
    ]
  })
}

# ---------------------------------------------------------------------
# EKS drill cluster (var.enable_eks_drill)
#
# NOTE: no EKS module exists in this repo yet. The Multi-Region
# GitOps Platform's OpenTofu EKS module lives outside platform-labs;
# decide whether to import it here before implementing this section
# (see "Open questions" in the design doc). Do NOT duplicate an
# unverified copy.
#
# Planned shape when that decision lands: cluster at
# var.eks_kubernetes_version in modules/network's VPC (public
# subnets, no NAT); one small ON_DEMAND managed system node group
# (var.system_node_instance_type); Karpenter installed as a GitOps
# workload (not from OpenTofu) whose worker NodePool is capped at
# var.karpenter_nodepool_cpu_limit vCPU /
# var.karpenter_nodepool_memory_limit_gib GiB — the caps are
# mandatory, an unbounded NodePool is a billing incident; Spot
# interruption queue wired to the work_items checkpoint contract.
# ---------------------------------------------------------------------

# ---------------------------------------------------------------------
# AWS Batch (var.enable_batch) — Graviton Spot fan-out.
# ---------------------------------------------------------------------

resource "aws_iam_role" "batch_service" {
  count = var.enable_batch ? 1 : 0

  name = "${local.name_prefix}-batch-service"

  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Action    = "sts:AssumeRole"
      Principal = { Service = "batch.amazonaws.com" }
    }]
  })
}

resource "aws_iam_role_policy_attachment" "batch_service" {
  count = var.enable_batch ? 1 : 0

  role       = aws_iam_role.batch_service[0].name
  policy_arn = "arn:aws:iam::aws:policy/service-role/AWSBatchServiceRole"
}

resource "aws_iam_role" "batch_instance" {
  count = var.enable_batch ? 1 : 0

  name = "${local.name_prefix}-batch-instance"

  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Action    = "sts:AssumeRole"
      Principal = { Service = "ec2.amazonaws.com" }
    }]
  })
}

resource "aws_iam_role_policy_attachment" "batch_instance" {
  count = var.enable_batch ? 1 : 0

  role       = aws_iam_role.batch_instance[0].name
  policy_arn = "arn:aws:iam::aws:policy/service-role/AmazonEC2ContainerServiceforEC2Role"
}

resource "aws_iam_instance_profile" "batch" {
  count = var.enable_batch ? 1 : 0

  name = "${local.name_prefix}-batch-instance"
  role = aws_iam_role.batch_instance[0].name
}

resource "aws_iam_role" "batch_spot_fleet" {
  count = var.enable_batch ? 1 : 0

  name = "${local.name_prefix}-batch-spot-fleet"

  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Action    = "sts:AssumeRole"
      Principal = { Service = "spotfleet.amazonaws.com" }
    }]
  })
}

resource "aws_iam_role_policy_attachment" "batch_spot_fleet" {
  count = var.enable_batch ? 1 : 0

  role       = aws_iam_role.batch_spot_fleet[0].name
  policy_arn = "arn:aws:iam::aws:policy/service-role/AmazonEC2SpotFleetTaggingRole"
}

resource "aws_security_group" "batch" {
  count = var.enable_batch ? 1 : 0

  name        = "${local.name_prefix}-batch"
  description = "Batch fan-out instances: no ingress, egress via public subnets"
  vpc_id      = var.vpc_id

  egress {
    description = "All egress (public subnets + IGW, no NAT)"
    from_port   = 0
    to_port     = 0
    protocol    = "-1"
    cidr_blocks = ["0.0.0.0/0"]
  }
}

resource "aws_batch_compute_environment" "fanout" {
  count = var.enable_batch ? 1 : 0

  compute_environment_name = "${local.name_prefix}-fanout"
  type                     = "MANAGED"
  service_role             = aws_iam_role.batch_service[0].arn
  state                    = "ENABLED"

  compute_resources {
    type                = "SPOT"
    allocation_strategy = "SPOT_CAPACITY_OPTIMIZED"
    instance_type       = ["c7g", "m7g", "r7g"] # Graviton families
    min_vcpus           = 0                     # scale to zero is the point
    max_vcpus           = var.batch_max_vcpus
    subnets             = var.public_subnet_ids
    security_group_ids  = [aws_security_group.batch[0].id]
    instance_role       = aws_iam_instance_profile.batch[0].arn
    spot_iam_fleet_role = aws_iam_role.batch_spot_fleet[0].arn
  }

  depends_on = [aws_iam_role_policy_attachment.batch_service]
}

resource "aws_batch_job_queue" "fanout" {
  count = var.enable_batch ? 1 : 0

  name     = "${local.name_prefix}-fanout"
  state    = "ENABLED"
  priority = 1

  compute_environment_order {
    order               = 1
    compute_environment = aws_batch_compute_environment.fanout[0].arn
  }
}

resource "aws_iam_role" "batch_job" {
  count = var.enable_batch ? 1 : 0

  name = "${local.name_prefix}-batch-job"

  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Action    = "sts:AssumeRole"
      Principal = { Service = "ecs-tasks.amazonaws.com" }
    }]
  })
}

# Fan-out jobs read/write their products in the artifact bucket;
# anything broader is a per-job decision, not a template default.
resource "aws_iam_role_policy" "batch_job" {
  count = var.enable_batch ? 1 : 0

  name = "artifact-access"
  role = aws_iam_role.batch_job[0].id

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect = "Allow"
      Action = ["s3:GetObject", "s3:PutObject", "s3:ListBucket"]
      Resource = [
        "arn:aws:s3:::${var.artifact_bucket}",
        "arn:aws:s3:::${var.artifact_bucket}/*",
      ]
    }]
  })
}

resource "aws_batch_job_definition" "fanout" {
  count = var.enable_batch ? 1 : 0

  name                  = "${local.name_prefix}-fanout"
  type                  = "container"
  platform_capabilities = ["EC2"]

  container_properties = jsonencode({
    image      = "${aws_ecr_repository.lab[var.batch_image_repository].repository_url}:latest"
    jobRoleArn = aws_iam_role.batch_job[0].arn
    resourceRequirements = [
      { type = "VCPU", value = "1" },
      { type = "MEMORY", value = "2048" },
    ]
  })

  retry_strategy {
    attempts = 2
  }
}

# ---------------------------------------------------------------------
# Agent worker (ECS service) — the first real service on the cluster.
#
# Runs the combined agent-worker image (Zephyr + OpenCode; the job
# class selects the runtime via AGENT_RUNTIME, default zephyr
# supervise). One always-on executor on FARGATE_SPOT; session state
# stays in DynamoDB/S3/SQS per the design (the worker is disposable).
#
# ARCHITECTURE NOTE: the task definition pins X86_64 on purpose. The
# combined image is amd64-only today (its Zephyr base image publishes
# no arm64 variant yet — see images/agent-worker/Dockerfile), so this
# service takes the design doc's documented x86 fallback. Flip to
# local.fargate_arch when the multi-arch image lands; nothing else
# in this section changes.
# ---------------------------------------------------------------------

data "aws_region" "current" {}

locals {
  worker_secret_env_names = {
    opencode_go = "OPENCODE_API_KEY"
  }

  worker_secrets = [
    for provider, ref in var.provider_secret_refs : {
      name      = lookup(local.worker_secret_env_names, provider, "${upper(provider)}_API_KEY")
      valueFrom = ref.arn
    }
  ]

  worker_environment = concat(
    [
      { name = "AGENT_RUNTIME", value = "zephyr" },
      # The zephyr daemon runs as root and drops to this uid/gid for the
      # agent child; /srv/agent in the image is owned by it.
      { name = "ZEPHYR_AGENT_UID", value = "1000" },
      { name = "ZEPHYR_AGENT_GID", value = "1000" },
      # The published image's layout puts the agent home at /zephyr (its
      # env already points NPM_CONFIG_PREFIX and the browser profile
      # there); the daemon resolves the desktop cookie as $HOME/... and
      # the config as $ZEPHYR_CONFIG or ~/agent/zephyr.toml.
      { name = "HOME", value = "/zephyr" },
      { name = "ZEPHYR_CONFIG", value = "/root/agent/zephyr.toml" },
      { name = "SESSION_TABLE", value = var.session_table_name },
      { name = "WORK_QUEUE_URL", value = var.work_queue_url },
      { name = "ARTIFACT_BUCKET", value = var.artifact_bucket },
    ],
    [for k, v in var.provider_env : { name = k, value = v }],
  )
}

resource "aws_cloudwatch_log_group" "worker" {
  name              = "/ecs/${local.name_prefix}/agent-worker"
  retention_in_days = 14
}

resource "aws_iam_role" "worker_execution" {
  name = "${local.name_prefix}-worker-execution"

  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Action    = "sts:AssumeRole"
      Principal = { Service = "ecs-tasks.amazonaws.com" }
    }]
  })
}

resource "aws_iam_role_policy_attachment" "worker_execution" {
  role       = aws_iam_role.worker_execution.name
  policy_arn = "arn:aws:iam::aws:policy/service-role/AmazonECSTaskExecutionRolePolicy"
}

# The execution role fetches provider keys for valueFrom injection;
# scoped to exactly the parameters modules/ai references.
resource "aws_iam_role_policy" "worker_execution_secrets" {
  count = length(var.provider_secret_refs) > 0 ? 1 : 0

  name = "provider-key-access"
  role = aws_iam_role.worker_execution.id

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect   = "Allow"
      Action   = ["ssm:GetParameters"]
      Resource = [for ref in values(var.provider_secret_refs) : ref.arn]
    }]
  })
}

resource "aws_iam_role" "worker_task" {
  name = "${local.name_prefix}-worker-task"

  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Action    = "sts:AssumeRole"
      Principal = { Service = "ecs-tasks.amazonaws.com" }
    }]
  })
}

# The executor contract: consume work items, read/write session
# state, read/write artifacts. Nothing else.
resource "aws_iam_role_policy" "worker_task" {
  name = "worker-access"
  role = aws_iam_role.worker_task.id

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        Effect = "Allow"
        Action = [
          "sqs:ReceiveMessage",
          "sqs:DeleteMessage",
          "sqs:ChangeMessageVisibility",
          "sqs:GetQueueAttributes",
          "sqs:GetQueueUrl",
        ]
        Resource = var.work_queue_arn
      },
      {
        Effect = "Allow"
        Action = [
          "dynamodb:GetItem",
          "dynamodb:PutItem",
          "dynamodb:UpdateItem",
          "dynamodb:Query",
        ]
        Resource = var.session_table_arn
      },
      {
        Effect = "Allow"
        Action = ["s3:GetObject", "s3:PutObject", "s3:ListBucket"]
        Resource = [
          "arn:aws:s3:::${var.artifact_bucket}",
          "arn:aws:s3:::${var.artifact_bucket}/*",
        ]
      },
    ]
  })
}

resource "aws_security_group" "worker" {
  name        = "${local.name_prefix}-worker"
  description = "Agent worker tasks: no ingress, egress via public subnets (LLM providers are off-AWS)"
  vpc_id      = var.vpc_id

  egress {
    description = "All egress (public subnets + IGW, no NAT)"
    from_port   = 0
    to_port     = 0
    protocol    = "-1"
    cidr_blocks = ["0.0.0.0/0"]
  }
}

resource "aws_ecs_task_definition" "agent_worker" {
  family                   = "${local.name_prefix}-agent-worker"
  network_mode             = "awsvpc"
  requires_compatibilities = ["FARGATE"]
  cpu                      = var.worker_cpu
  memory                   = var.worker_memory
  execution_role_arn       = aws_iam_role.worker_execution.arn
  task_role_arn            = aws_iam_role.worker_task.arn

  runtime_platform {
    cpu_architecture        = "X86_64" # see the section header: amd64-only image, documented fallback
    operating_system_family = "LINUX"
  }

  container_definitions = jsonencode([
    {
      name      = "agent-worker"
      image     = "${aws_ecr_repository.lab["agent-worker"].repository_url}:${var.worker_image_tag}"
      essential = true

      environment = local.worker_environment
      secrets     = local.worker_secrets

      logConfiguration = {
        logDriver = "awslogs"
        options = {
          "awslogs-group"         = aws_cloudwatch_log_group.worker.name
          "awslogs-region"        = data.aws_region.current.name
          "awslogs-stream-prefix" = "worker"
        }
      }
    },
  ])
}

resource "aws_ecs_service" "agent_worker" {
  name            = "agent-worker"
  cluster         = aws_ecs_cluster.lab.id
  task_definition = aws_ecs_task_definition.agent_worker.arn
  desired_count   = var.worker_desired_count

  capacity_provider_strategy {
    capacity_provider = "FARGATE_SPOT"
    weight            = 1
  }

  network_configuration {
    subnets          = var.public_subnet_ids
    security_groups  = [aws_security_group.worker.id]
    assign_public_ip = true # public subnets + IGW; there is no NAT in this lab
  }

  deployment_circuit_breaker {
    enable   = true
    rollback = true
  }

  depends_on = [
    aws_iam_role_policy.worker_task,
    aws_iam_role_policy_attachment.worker_execution,
  ]
}
