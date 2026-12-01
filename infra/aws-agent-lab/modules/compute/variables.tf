variable "environment" {
  type        = string
  description = "Environment label for names/tags."
}

variable "enable_eks_drill" {
  type        = bool
  description = "Include the EKS + Karpenter drill cluster. Drill-scoped: apply Saturday, destroy Sunday (the control plane alone bills ~$73/mo if forgotten)."
  default     = false
}

variable "enable_batch" {
  type        = bool
  description = "Include the AWS Batch (Graviton Spot) compute environment for compile/eval fan-out."
  default     = false
}

variable "eks_kubernetes_version" {
  type        = string
  description = "EKS Kubernetes version. Must track current: versions past standard support bill $0.60/hr instead of $0.10/hr for the control plane."
  default     = ""
}

variable "cpu_architecture" {
  type        = string
  description = "arm64 (Graviton) by design; x86_64 only as a documented fallback. Drives instance families, Lambda architectures, and Fargate runtime_platform."
  default     = "arm64"
}

variable "worker_instance_families" {
  type        = list(string)
  description = "Karpenter worker families. ARM-first defaults: compute (c7g/c8g), general (m7g/m8g), memory (r7g). If cpu_architecture is x86_64, the caller must override with x86 families (c7i/m7i/r7i) — the defaults are deliberately ARM."
  default     = ["c7g", "c8g", "m7g", "m8g", "r7g"]
}

variable "system_node_instance_type" {
  type        = string
  description = "On-demand ARM instance for the EKS system node group (CoreDNS etc.). Small on purpose: it is the one always-on-during-a-drill node, bought for stability, not capacity."
  default     = "t4g.medium"
}

variable "karpenter_nodepool_cpu_limit" {
  type        = number
  description = "Hard ceiling on total vCPU the Karpenter worker NodePool may provision (NodePool spec.limits.cpu). This is a cost ceiling, not a sizing guess: 32 vCPU of Spot Graviton burns ~$0.65/h worst case, which is what bounds the damage during the ~12 h Budgets data lag. Raise it for a drill only by lowering something else in the drill envelope (~$33/mo of the $100 cap)."
  default     = 32
}

variable "karpenter_nodepool_memory_limit_gib" {
  type        = number
  description = "Hard ceiling on total memory the Karpenter worker NodePool may provision (NodePool spec.limits.memory), paired with karpenter_nodepool_cpu_limit at the Graviton families' typical 1:4 ratio."
  default     = 128
}

variable "batch_max_vcpus" {
  type        = number
  description = "aws_batch_compute_environment max_vcpus for the fan-out environment. Same envelope logic as the Karpenter cap: 32 vCPU of Graviton Spot ≈ $0.50/h worst case. min_vcpus stays 0 — scale to zero is the point."
  default     = 32
}

variable "doorkeeper_reserved_concurrency" {
  type        = number
  description = "Reserved concurrency for the doorkeeper Lambda. Reserved concurrency is a floor AND a ceiling: at 20 concurrent x 512 MB (arm64) the function's worst-case duration burn is ~$0.48/h, and a recursive-invoke loop hits this wall instead of the account limit. Provisioned concurrency is banned lab-wide (guardrails boundary). Default null (no reservation): the account Lambda quota starts at 10 total and any reservation breaks the minimum-unreserved rule; set this once the quota is raised."
  default     = null
}

variable "apigw_throttle_rate_limit" {
  type        = number
  description = "HTTP API stage throttling steady-state rate (requests/second) for the doorkeeper API. Caps request-driven spend at the ingress; the guardrails kill switch can drive this to ~0 when the cap trips."
  default     = 50
}

variable "apigw_throttle_burst_limit" {
  type        = number
  description = "HTTP API stage throttling burst limit for the doorkeeper API."
  default     = 100
}

variable "vpc_id" {
  type        = string
  description = "VPC id from modules/network."
  default     = null
}

variable "public_subnet_ids" {
  type        = list(string)
  description = "Public subnet ids from modules/network."
  default     = []
}

variable "session_table_name" {
  type        = string
  description = "DynamoDB session table from modules/state (doorkeeper IAM)."
  default     = null
}

variable "work_queue_url" {
  type        = string
  description = "SQS work queue URL from modules/state (doorkeeper IAM)."
  default     = null
}

variable "artifact_bucket" {
  type        = string
  description = "S3 artifact bucket from modules/state."
  default     = null
}

variable "session_table_arn" {
  type        = string
  description = "DynamoDB session table ARN from modules/state (doorkeeper IAM policy)."
  default     = null
}

variable "work_queue_arn" {
  type        = string
  description = "SQS work queue ARN from modules/state (doorkeeper IAM policy)."
  default     = null
}


variable "message_table_name" {
  type        = string
  description = "DynamoDB messages table from modules/state (doorkeeper env MESSAGE_TABLE)."
  default     = null
}

variable "message_table_arn" {
  type        = string
  description = "DynamoDB messages table ARN from modules/state (doorkeeper IAM policy)."
  default     = null
}

variable "doorkeeper_token_param" {
  type        = string
  description = "SSM parameter NAME that holds the doorkeeper bearer token (Lambda env DOORKEEPER_TOKEN_PARAM). No default — the root module passes var.doorkeeper_token_param."
}

variable "doorkeeper_package_path" {
  type        = string
  description = "Path to the built doorkeeper Lambda zip. Empty = the module default (lambda/dist/doorkeeper.zip under this module, produced by scripts/build-doorkeeper.sh)."
  default     = ""
}

variable "ecr_repositories" {
  type        = list(string)
  description = "ECR repositories to create. One combined worker image (user decision 2026-11-30): a single 'agent-worker' image carries BOTH agent runtimes (Zephyr and OpenCode); the job class picks which runtime the container starts. Each repo gets the shared lifecycle policy so the registry cannot grow unboundedly."
  default     = ["agent-worker"]
}

variable "batch_image_repository" {
  type        = string
  description = "Which var.ecr_repositories entry the Batch job definition template runs."
  default     = "agent-worker"
}

variable "worker_image_tag" {
  type        = string
  description = "Tag of the combined agent-worker image the ECS worker service runs (one image, both runtimes; AGENT_RUNTIME selects)."
  default     = "0.1.8"
}

variable "worker_desired_count" {
  type        = number
  description = "Desired task count for the agent-worker ECS service. 1 = one always-on agent executor; the kill switch drives this to 0."
  default     = 1
}

variable "worker_cpu" {
  type        = number
  description = "Fargate CPU units for the agent-worker task (1024 = 1 vCPU)."
  default     = 1024
}

variable "worker_memory" {
  type        = number
  description = "Fargate memory (MiB) for the agent-worker task."
  default     = 2048
}

variable "provider_env" {
  type        = map(string)
  description = "Non-secret provider environment (base URLs + job-class routing) from modules/ai, stamped into the worker container."
  default     = {}
}

variable "provider_secret_refs" {
  type = map(object({
    name = string
    arn  = string
  }))
  description = "Provider key references (SSM parameter name/ARN) from modules/ai. References only — values are fetched by ECS at task start (valueFrom), never by OpenTofu. Empty until the root wires provider_key_parameters in modules/ai (the parameters are created out of band)."
  default     = {}
}
