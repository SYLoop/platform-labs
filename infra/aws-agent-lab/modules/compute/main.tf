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
#
# STATUS: SKELETON — resource outlines only, all TODO.

# ------------------------------------------------------------------
# Doorkeeper (always on)
# ------------------------------------------------------------------
# TODO: aws_lambda_function.doorkeeper — architectures = ["arm64"]
#   (or ["x86_64"] iff var.cpu_architecture is overridden), memory
#   right-sized (512 MB starting point), timeout short: it enqueues
#   and replies, it never runs the agent loop.
#   reserved_concurrent_executions =
#   var.doorkeeper_reserved_concurrency — a cost ceiling (see the
#   variable), not just a reservation. NEVER provisioned
#   concurrency (banned by the guardrails boundary: it is an
#   always-on floor).
# TODO: aws_apigatewayv2_api.doorkeeper (HTTP API, not REST API —
#   cheaper per request) + stage + route to the Lambda. Stage
#   default_route_settings throttling_rate_limit /
#   throttling_burst_limit = var.apigw_throttle_* — request-driven
#   spend is capped at the door, and the guardrails kill switch
#   can drive the rate to ~0.
# TODO: aws_iam_role.doorkeeper — least privilege: DynamoDB Put/Get
#   on the session table, SQS SendMessage on the work queue, nothing
#   else. Log group with retention from modules/guardrails' default
#   (14 days baseline).

# ------------------------------------------------------------------
# ECS / Fargate (short turns + orchestrator tasks)
# ------------------------------------------------------------------
# TODO: aws_ecs_cluster.lab with TWO capacity providers:
#   FARGATE_SPOT — default for orchestrator/worker services
#     (interruption-tolerant; same checkpoint contract as EC2 Spot).
#   FARGATE — only for the doorkeeper-critical service.
# TODO: task definitions set runtime_platform cpu_architecture =
#   "ARM64", operating_system_family = "LINUX".
# TODO: Container Insights OFF on this cluster (guardrails posture);
#   drill observability goes through AMP/Grafana instead.

# ------------------------------------------------------------------
# EKS drill cluster (var.enable_eks_drill)
# ------------------------------------------------------------------
# NOTE: no EKS module exists in this repo yet. The Multi-Region
# GitOps Platform's OpenTofu EKS module lives outside platform-labs;
# decide whether to import it here before implementing this section
# (see "Open questions" in the design doc). Do NOT duplicate an
# unverified copy.
#
# TODO: cluster — version = var.eks_kubernetes_version (current!),
#   in modules/network's VPC, public subnets, no NAT.
# TODO: system node group — managed, ON_DEMAND, instance_types =
#   [var.system_node_instance_type] (t4g.medium), 1 node, tainted/
#   labelled for system pods (CoreDNS etc.).
# TODO: Karpenter (installed as a cluster workload via GitOps, not
#   from OpenTofu — same split as the rest of the repo) with
#   NodePools:
#     - workers: families = var.worker_instance_families,
#       capacity-type = spot, allocation = capacity-optimized,
#       requirements arch = arm64; EBS volumes gp3 ONLY.
#       spec.limits.cpu = var.karpenter_nodepool_cpu_limit and
#       spec.limits.memory =
#       var.karpenter_nodepool_memory_limit_gib — MANDATORY: an
#       unbounded NodePool is a billing incident waiting for a
#       pending pod. (Limits are eventually consistent; brief
#       overshoot is priced into the cap math in the design doc.)
#     - interruption queue (SQS) wired to Karpenter's interruption
#       handling: 2-min warning -> checkpoint step cursor (state
#       module's work_items table) -> requeue.
# TODO: aws_ecr_repository per lab image — with lifecycle policy
#   (expire untagged after 7 days, keep last 10 tagged) so the
#   registry cannot grow unboundedly.

# ------------------------------------------------------------------
# AWS Batch (var.enable_batch)
# ------------------------------------------------------------------
# TODO: aws_batch_compute_environment.fanout — type SPOT,
#   allocation_strategy = SPOT_CAPACITY_OPTIMIZED, instance types
#   from the Graviton families (c7g/m7g/r7g), max_vcpus =
#   var.batch_max_vcpus (the compile-farm burst ceiling — a cost
#   cap, see the variable), min_vcpus = 0 (scale to zero is the
#   point).
# TODO: aws_batch_job_queue + a job definition template whose jobs
#   are restart-safe by construction (compile/eval units of work).
