# AWS Agent Lab — Architecture

Status: design, agreed 2026-11-29. Implementation lives in
`infra/aws-agent-lab/` (root module + six submodules): state,
network, events, ai, compute (minus the EKS section, which waits on
the module-import decision under "Open questions") and guardrails
are implemented and `tofu validate`-clean as of 2026-11-29. Nothing
in this design is deployed yet — first apply waits on CLI
credentials for the lab account.

## Context and goals

The lab is a 12-month AWS environment funded by roughly **US$1,200 of
expiring credits** (US$200 new-account Free Tier credits + US$1,000 AWS
Activate Founders credits, assuming approval). The credits die at
~month 12 and cannot pay for Marketplace purchases,
training/certification, Route 53 domain registrations, taxes, or
Savings Plan / Reserved Instance upfront fees.

The lab has two jobs:

1. **EKS drills.** Close the confirmed EKS/ECS skill gap with real,
   repeated, short-lived clusters: provision with OpenTofu, deploy a
   workload with Argo CD, exercise IRSA / VPC CNI / EBS CSI / AWS Load
   Balancer Controller, run a DR drill, tear everything down. Budget
   per weekend: US$15–40.
2. **A real workload: the agent suite — Zephyr and OpenCode.**
   Instead of drilling on empty clusters, the drills carry the user's
   own agents as the payload. Two agent runtimes run side by side
   (user decision, 2026-11-29): **Zephyr**, the user's Rust always-on
   agent runtime (per-person containers, sandbox, permissions,
   subagents), and **OpenCode**, the agent framework, run as a
   first-class agent workload in its own right — not merely as the
   name of the model subscription both runtimes call (Layer 4). The
   lab doubles as production-shaped practice for the event-driven
   agent architecture described below, with the agents' real traffic
   as the drill workload. **Packaging (user decision, 2026-11-30):
   ONE combined worker image carries both runtimes** — a single
   `agent-worker` image (one ECR repository); the job class selects
   which runtime the container starts, per the Layer 4 routing map.
   There are no per-runtime images.

**Exit is part of the design.** When the credits expire, the validated
setup migrates to the user's ServaRICA VPS boxes (V3 agent box, V2
side-project box; see `infra/README.md`). Every pattern chosen here
must have a 1:1 counterpart in the ServaRICA/k3s world — see the
[migration mapping](#migration-mapping-servarica) table. AWS-only
services with no self-hosted analogue are avoided for anything on the
agent's critical path.

Non-goals: a permanent AWS home for the agent (the post-credit
run-rate is 5–17× the ServaRICA equivalent), Savings Plans / Reserved
Instances (credits can't pay the upfront fees and the account's
funding horizon is 12 months), and anything that bills a meaningful
floor while idle (see [traps](#cost-model)).

## Architecture

```mermaid
flowchart LR
    user([User message]) --> apigw[API Gateway]
    apigw --> door[Lambda doorkeeper]
    door -->|session state| ddb[(DynamoDB)]
    door -->|work items + idempotency key| sqs[[SQS work queue]]
    door -->|fast reply| user

    sched[EventBridge Scheduler<br/>all cron] --> sfn
    sched --> batch
    sched --> door

    sqs --> sfn[Step Functions<br/>long workflows]
    sfn --> eks[EKS + Karpenter<br/>Spot Graviton workers]
    sfn --> fargate[Fargate<br/>short turns / system pods]
    sfn --> batch[AWS Batch + Spot<br/>compile farm, eval sweeps]

    eks --> llm[External LLM providers<br/>OpenCode Go API · agy-pool · Cursor<br/>off-AWS, flat subscription]
    eks --> s3[(S3 artifacts)]
    fargate --> llm
    batch --> llm
    batch --> s3

    eks -.->|2-min Spot warning:<br/>checkpoint + requeue| sqs
```

### Layer 1 — Doorkeeper (always on, near-zero idle cost)

API Gateway + a Lambda function is the only always-on ingress. It
receives a user message, writes session state to DynamoDB, enqueues a
work item to SQS with a per-message **idempotency key**, and replies
fast (accept/short-turn responses). It never runs the agent loop
itself. Scale-to-zero is total: with no traffic this layer costs
storage plus per-request pennies. The Lambda runs on **arm64**
(Graviton) — Lambda prices arm64 ~20% below x86 for identical work,
and the doorkeeper has no native dependencies that would argue
otherwise.

Rationale: a 24/7 orchestrator process on an always-on instance is
the cost shape this lab exists to avoid. The doorkeeper is the only
component that must be awake, so it is the cheapest component AWS
sells.

### Layer 2 — Orchestration

- **Step Functions** runs every workflow longer than a single turn.
  Waiting is free (no per-second charge while a state machine waits),
  and retries/branching live in the state machine instead of in agent
  code. This is where multi-hour agent tasks, drill sequences
  (provision → deploy → verify → teardown), and eval pipelines are
  expressed. Workflow class is chosen per cost: **Express** workflows
  for high-volume, short orchestrations (per-request + duration
  pricing, at-least-once semantics); **Standard** only when long
  waits or exactly-once execution actually matter.
- **EventBridge Scheduler** owns *all* cron. No in-cluster CronJobs,
  no always-on scheduler process. Schedules invoke the doorkeeper,
  Step Functions, or Batch directly.

### Layer 3 — Workers (Spot-first, checkpointed)

- **EKS + Karpenter on Spot Graviton nodes** is the default compute
  for agent workers and drill workloads. Node pools are ARM-first:
  `c7g`/`c8g` and `m7g`/`m8g` families for general workers, `r7g` for
  memory-heavy Spot work, capacity-optimized allocation; interruption
  handling is via the standard SQS/EventBridge interruption queue.
  System pods (CoreDNS and friends) run on one small **on-demand ARM**
  node (t4g/m7g class) or on Fargate (ARM64) so a Spot reclaim never
  destabilises the cluster itself.
- **AWS Batch + Spot** takes the embarrassingly parallel, restartable
  work: the compile farm and eval sweeps. Its compute environments
  are Graviton Spot for the same reason. A job that dies mid-run is
  requeued, not mourned.
- **Fargate** takes short turns and anything that needs a fast,
  interruption-free start (Spot capacity acquisition can take
  30 s–3 min; the doorkeeper path must not wait for it). Task
  definitions specify the ARM64 runtime platform. Capacity is split
  by tolerance: orchestrator/worker tasks run on the **FARGATE_SPOT**
  capacity provider (~70% off, reclaimable with the same checkpoint
  contract as EC2 Spot); regular Fargate is reserved for the
  doorkeeper-critical path only.

**State is never on a worker.** Session state lives in DynamoDB,
artifacts in S3, work in SQS. A worker is a disposable executor of
one step of one work item — the same contract the agent runtime
already assumes for its own sandboxed subagents.

### Storage durability — persistence defaults

State being off the workers is necessary but not sufficient: the
state services themselves carry explicit durability settings, all
cheap at this lab's scale, all pinned in the `state` module rather
than left at account defaults.

- **DynamoDB session table: point-in-time recovery (PITR) ON** —
  a 35-day rolling backup window. On-demand PITR is priced per GB
  restored/stored and is pennies at session-table size; an
  accidental delete or a bad write becomes a restore, not a loss.
- **S3 buckets: versioning ON** — the artifact bucket and the
  OpenTofu remote-state bucket alike. Overwrites and deletes are
  recoverable; lifecycle rules (Intelligent-Tiering, expiry of old
  noncurrent versions) keep versioning from becoming a slow leak.
- **Aurora Serverless v2 (baseline DB): automated backups with
  7-day retention**, plus a manual final snapshot before any
  destroy of the baseline stack. Backup storage up to the cluster's
  storage size is included, so this is ~free at prototype scale.
- **EBS stays deliberately ephemeral in drills** — snapshot-and-
  delete, per the cost table. Drill volumes hold no suite state
  (state is in DynamoDB/S3 by the rule above), so ephemerality
  there costs nothing in durability.

ServaRICA counterparts keep the 1:1 migration mapping: DynamoDB
PITR ↔ PostgreSQL WAL archiving / scheduled base backups, S3
versioning ↔ MinIO bucket versioning, Aurora automated backups ↔
the shared-services Postgres backup job.

**Operational note — multi-arch images are now a hard requirement.**
ARM-first compute means every container image the lab runs must have
an arm64 build: Zephyr, the POC services, and any third-party image
pulled into a drill. The existing GitHub Actions → GHCR pipeline
must publish multi-arch manifests (arm64 + amd64), not amd64-only
tags — an amd64-only image on a Graviton pool is an `exec format
error`, not a slow path. Rust workloads cross-compile cleanly
(`aarch64-unknown-linux-gnu`); images with native dependencies are
the ones to audit before the first drill. Keeping amd64 in the
manifest is also what makes the ServaRICA migration free: the k3s
boxes are x86, and the same tags must run there unchanged.

### Layer 4 — External LLM providers (off-AWS)

**Amazon Bedrock is intentionally not used anywhere in this lab**
(user decision, 2026-11-29) — and neither is Bedrock AgentCore.
The lab supplies compute, orchestration, and state only; the model
plane lives outside AWS, on subscriptions the user already pays
for:

- **OpenCode Go API** is the primary LLM route: agent turns and
  evals call it directly. It is an existing flat subscription, so
  token spend is $0 against the credit balance no matter how heavily
  the agent is used — heavy use burns wall-clock, not credits.
- **agy-pool and Cursor** are the coding-work backends, selected per
  job; they run as worker tooling, not as AWS services.

Wiring, owned by `modules/ai`:

- Provider API keys live in **SSM Parameter Store SecureString**
  (standard tier, free), created and rotated out of band. OpenTofu
  only ever handles parameter *names*; key values never appear in
  code, variables, or state. Workers resolve keys at runtime via
  the injection paths (Lambda environment, ECS `valueFrom`, EKS
  ExternalSecrets).
- Provider base URLs and the job-class → provider routing map are
  module variables, so re-pointing a job class is a config change.
- **Egress:** workers reach provider endpoints over the public
  internet from the drill VPCs' public subnets + IGW. This layer is
  one more reason the no-NAT design holds — outbound HTTPS to
  `opencode.ai` et al. needs no NAT gateway and no VPC endpoint.

### Layer 5 — Cost guardrails (enforced in code, not by vigilance)

- **Scale-to-zero everywhere.** The only always-on spend is the
  slimmed ~$12/mo baseline in the cost model below, and every line
  of it is a deliberate keep (prototype DB storage, business site,
  state storage, capped logs). Anything with an idle floor that
  isn't on that list is drill-only by construction.
- **No NAT gateways, ever.** A NAT gateway is ~$32/mo each plus
  per-GB processing, and it survives cluster teardowns if the VPC
  isn't deleted. Drill VPCs use public subnets + IGW, or VPC
  endpoints (ECR/S3) where private subnets are the thing being
  practised.
- **ARM-first (Graviton) + Spot are the defaults** in every compute
  module: EKS/Karpenter pools, Lambda (`arm64`), Fargate (ARM64),
  Batch compute environments, and Graviton instance classes for
  Aurora where applicable. Graviton is AWS's best price/performance
  axis (~20–40% over comparable x86) and Spot stacks on top of it.
  x86 remains available as a documented fallback *variable* (e.g. for
  a workload with an x86-only dependency), never as the default; the
  same applies to on-demand over Spot.
- **Log retention is set explicitly** on every log group the modules
  create — 7 days for drills, 14 for baseline. (CloudWatch Logs'
  default is "never expire", which is a slow leak.) Container
  Insights stays off (or basic) on drill clusters.
- **Secrets default to SSM Parameter Store SecureString** (standard
  tier is free). Secrets Manager ($0.40/secret/mo) is used only where
  automatic rotation is genuinely required.
- **The $100 monthly cap is enforced, not observed.** AWS Budgets
  (counting **gross** cost — `include_credit = false`, or the
  credit balance hides everything) drives a ladder of alarms,
  budget actions, and an SNS → Lambda kill switch, on top of
  per-service ceilings and deny permission boundaries. Mandatory
  cost-allocation tags (`project`, `env`, `drill`) let Cost
  Explorer attribute every drill. Full design: the
  [hard cap](#hard-cap-us100month) section below.
- **Full teardown is a first-class operation.** Drill environments
  are built to be `tofu destroy`ed the same weekend they are built,
  followed by a Cost Explorer check 48 h later for orphaned EBS
  volumes, EIPs, and per-replica storage that outlived the compute.

### Cost posture — every component takes its cheapest viable shape

The rule generalises beyond EC2 Spot: *wherever a service sells a
discounted, reclaimable, or scale-to-zero variant, that variant is
the default, and the full-price variant needs a stated reason.*

| Component | Chosen cheap option | Discount mechanism | Trap it avoids |
|---|---|---|---|
| EKS worker nodes | Graviton (c7g/c8g, m7g/m8g, r7g) via Karpenter | EC2 Spot, capacity-optimized | On-demand x86 at 2–3× the price |
| EKS system pods | One small on-demand ARM node (t4g/m7g) or Fargate ARM64 | Small fixed cost, deliberately | Spot reclaim destabilising CoreDNS/cluster |
| ECS tasks (workers/orchestration) | FARGATE_SPOT capacity provider | ~70% off Fargate | Full-price Fargate for interruption-tolerant work |
| ECS tasks (doorkeeper path) | Regular Fargate ARM64 | — (reliability bought on purpose, tiny scope) | Spot reclaim on the user-facing ingress path |
| Lambda | arm64, memory right-sized | Graviton pricing (~20% under x86) | x86 default; over-provisioned memory |
| AWS Batch | Graviton Spot compute environments | EC2 Spot | On-demand batch fleets |
| LLM inference | External providers on existing flat subscriptions: OpenCode Go API (agent turns, evals); agy-pool / Cursor (coding) | $0 against credits — spend is off-AWS and unmetered by AWS | Metered per-token Bedrock spend draining the credit balance; provisioned throughput floors |
| SageMaker (when in scope) | Managed Spot Training; notebooks stopped when idle | Spot training discount | Real-time endpoints / notebooks billing 24/7 (~$166/mo forgotten endpoint) |
| EMR / data drills | Spot task nodes or EMR Serverless; transient only | Spot / per-second serverless | Persistent clusters idling between drills |
| Kafka (drills) | MSK Provisioned, smallest brokers (kafka.t3.small), drill-only + destroy | Hourly pro-rating, no floor while deleted | **MSK Serverless banned** — ~$547/mo minimum burn |
| Search / vectors | S3 Vectors (~$0 floor); if OpenSearch is the lesson, a small Graviton domain spun up per drill | Scale-to-zero storage pricing | **OpenSearch Serverless Classic banned** — 2-OCU floor ≈ $350/mo idle |
| Database | Aurora Serverless v2, min 0 ACU auto-pause | Pay only for active ACU-hours + storage | The 0.5-ACU no-pause floor ($43.80/mo) |
| Session/work state | DynamoDB on-demand; SQS Standard (FIFO only if ordering is proven necessary) | Per-request, no idle floor | Provisioned capacity idling; FIFO premium by default |
| Artifacts / storage | S3 Intelligent-Tiering; gp3-only EBS, snapshot-and-delete in drills; ECR lifecycle policies | Tiering + lifecycle expiry | Standard S3 for cold artifacts; orphaned EBS volumes; unbounded image registries |
| Streaming (if used) | Kinesis on-demand | Per-request, no shard floor | Provisioned shards billing while idle (~$11/shard/mo) |
| Orchestration | Step Functions Express for high-volume short flows; Standard only for long waits / exactly-once | Express per-request pricing | Standard transition costs on chatty flows |
| Cron | EventBridge Scheduler | Per-invocation | An always-on scheduler host |
| Networking | Gateway VPC endpoints (S3/DynamoDB — free) preferred; interface endpoints only when necessary; single-AZ bias for drills | Free gateway endpoints; no NAT (~$32/mo each avoided) | NAT gateways; interface-endpoint hourly creep; cross-AZ transfer charges |
| Secrets | SSM Parameter Store SecureString (standard tier, free) by default; Secrets Manager only where rotation is required | Free tier vs $0.40/secret/mo | Secrets Manager line items multiplying per secret |
| Logs / metrics | CloudWatch Logs retention 7–14 days default; Container Insights off or basic for drills | Retention caps; no per-node enhanced metrics | "Never expire" log defaults; enhanced Container Insights on drill clusters |
| Static web | CloudFront + S3 | Per-request, no server | Any always-on web server for a landing page |
| Cache | ElastiCache smallest Graviton node, **drill-only** (session state lives in DynamoDB; no cache floor in the baseline) | Hourly pro-rating, $0 while deleted | A cache tier idling in the baseline "just in case" (~$8/mo floor) |

## Hard cap: US$100/month

The requirement is a **maximum**, not an estimate: no month of this
lab may cost more than ~$100, including the pathological ones. This
section is the enforcement design. Research and sources:
`~/workspace/research_notes/aws-100usd-hardcap-20261129/report.md`.

**First, the honest constraint: AWS sells no hard cap this lab can
use.** AWS Budgets tracks and notifies; it does not stop spend, and
its data lags usage by up to ~12 h (refreshes ≤ 3×/day). The one
genuine hard cap — the **Project Spend Limit** in the new sign-up
experience (Sept 2026), which pauses a project at a monthly
pre-tax limit — is **removed permanently when advanced features
are activated**, and advanced features are required for full IAM
administration *and for AWS Activate credits themselves* (the
$1,000 of this lab's funding). So the signup sequence is: earn the
activity credits first, then activate advanced features and accept
that from that moment the cap is this section's stack, not an AWS
setting. Design target, stated plainly: **a month over ~$120
requires multiple independent failures of the layers below.**

### The enforcement stack (cheapest failure first)

1. **Preventive ceilings bound the hourly burn rate.** Every
   elastic service carries a config-set ceiling, because a cap on
   *rate* is what turns billing lag from unbounded to arithmetic:
   - Karpenter NodePool `spec.limits`: **32 vCPU / 128 GiB** total
     (≈ $0.65/h worst case, Spot Graviton).
   - AWS Batch compute environment `max_vcpus`: **32** (≈ $0.50/h).
   - Doorkeeper Lambda reserved concurrency: **20** (reserving is
     also a ceiling; 20 × 512 MB arm64 ≈ $0.48/h max duration
     burn). Provisioned concurrency is banned — it is a floor.
   - DynamoDB on-demand per-table max throughput: **100 read /
     25 write units/s** (≈ $0.20/h per table sustained at cap;
     AWS applies these best-effort — rate limiters, not
     guarantees).
   - API Gateway stage throttling (50 rps / 100 burst) caps
     request-driven spend at the ingress.
   - Fargate Spot tasks for the agent's own workers: bounded by
     the SQS queue's consumers and the same envelope (~$0.40/h).
   Summed worst case ≈ **$2.2/h** — one full Budgets lag window of
   everything running away at once is ~$25, which is why the
   ladder below trips at 50/80/100 instead of at 100 only.
2. **Deny permission boundaries make the traps un-creatable.**
   A single account has no SCPs, so every workload/operator role
   carries a boundary that denies: non-Graviton instance types
   (`ec2:InstanceType` not like `*g`), on-demand launches for
   worker roles (`ec2:InstanceMarketType` ≠ `spot`), NAT gateway
   creation outright, MSK Serverless and OpenSearch Serverless
   creation (the $547/mo and ~$350/mo idle floors), and Lambda
   provisioned concurrency. Prevention beats reaction: these
   lines can never appear on the bill in the first place.
3. **The budget ladder reacts.** One monthly budget at $100,
   counting **gross** cost (`include_credit = false` — with
   credits applied, a netted budget reads $0 all year and nothing
   ever fires; this flag is the cap's single point of silent
   failure and is pinned in code):
   - **50% actual** — alarm (email + SNS). Human looks.
   - **100% forecasted** — alarm. The month is trending over.
   - **80% actual** — Budgets **action** (automatic): apply the
     deny-launches policy to operator/workload roles. New
     instances, clusters, and jobs stop; running work finishes
     its hour. (Stopping without denying doesn't work — an
     autoscaler relaunches what you stop.)
   - **100% actual** — the **kill switch**: Budgets → SNS →
     Lambda stops the drill fleet (tagged EC2 terminated, ECS
     worker desired counts to 0, worker-Lambda reserved
     concurrency to 0 — seconds-fast, and the only lever that
     stops a recursive Lambda loop, which Budgets actions cannot
     throttle), drives doorkeeper API throttling to ~0, and sets
     a fail-closed SSM flag that blocks re-provisioning until the
     user clears it by hand. The doorkeeper and baseline state
     are never touched: they are ~$0 idle and are how the user
     finds out.
4. **Time-boxing makes teardown the default.** Every drill
   resource carries a `ttl` tag (drill end + 2 h); an EventBridge
   schedule at drill creation triggers the teardown path, and an
   hourly sweeper Lambda terminates anything expired — including
   any EKS cluster older than 72 h, which is by definition
   forgotten ($73/mo control plane). A drill that nobody
   remembers cannot bill for a month.
5. **Shift-left:** Infracost runs on infra PRs (free tier) with a
   committed usage file, pricing the *shape* errors (a NAT
   gateway, an on-demand node group) before apply — the boundary
   catches at apply what the review missed.

### How the cap binds: the monthly envelopes

| Envelope | Cap | Contents |
|---|---|---|
| Baseline (always-on) | **~$12** | The slimmed floor in the cost model below |
| Elastic compute | **~$55** | Agent workers (Fargate Spot), doorkeeper Lambda/API, DynamoDB/SQS requests, warm pool **on a schedule** (EventBridge on/off windows cut a warm resource's hours ~65–70% vs 24/7 — the Instance Scheduler arithmetic, without the Instance Scheduler's own ~$5–9/mo running cost) |
| Drills | **~$33** | EKS weekends at the capped pool size (~$12–15 each at 32 vCPU Spot instead of $15–40 uncapped), plus one data-drill block; heavy blocks (an MSK two-week run ≈ $45) consume a whole month's drill envelope and crowd out that month's other drills |
| **Total** | **$100** | `monthly_budget_usd` in the root module; the ladder above is percentages of it |

### Residual risk — the holes, named

- **Billing lag** is irreducible: the ladder fires on data up to
  ~12 h old. The ceilings (layer 1) are what make that safe —
  the bound is *cap + one lag window of a deliberately small
  fleet* (~$25), not cap + a day of arbitrary spend.
- **Data egress** ($0.09/GB) has no per-service ceiling anywhere
  in AWS. A runaway sync is bounded only by the capped fleet's
  instance-hours and per-instance bandwidth; mitigation is a
  CloudWatch alarm on egress growth feeding the kill-switch
  topic. This is the least capp-able line in the design and is
  accepted knowingly.
- **Log ingestion** ($0.50/GB) is bounded by retention only for
  *storage*, not ingestion. A looping container is an ingestion
  attack on oneself; an `IncomingBytes` alarm triggers a Lambda
  that cuts the offending log group to 1-day retention and stops
  the producing task.
- **Soft ceilings:** DynamoDB max throughput is best-effort by
  AWS's own description; Karpenter limits are eventually
  consistent. Both are rate limiters standing in front of the
  budget ladder, which is the guarantee-shaped layer.
- **Credits masking:** if `include_credit` is ever flipped, every
  control above silently stops working while credits last. The
  Terraform pins it false, with a comment saying why.

## Interruption and checkpoint design

Spot reclaims are a normal event, not an error path:

1. Every work item carries an idempotency key (assigned by the
   doorkeeper at ingress) and a step cursor stored in DynamoDB.
2. On the 2-minute Spot interruption warning (delivered via the
   Karpenter interruption queue / EC2 rebalance recommendation), the
   worker finishes or abandons the current step, writes the cursor,
   and exits. The SQS visibility timeout expires and the item is
   requeued with its cursor intact.
3. The next worker — possibly a different instance type in a
   different AZ — resumes from the cursor. Duplicate delivery is
   expected and harmless because the idempotency key makes step
   effects safe to replay.
4. Long workflows don't hold state in memory at all: Step Functions
   owns the workflow state, so a worker loss never loses the
   workflow, only the in-flight step.

Batch jobs follow the same rule with coarser granularity: jobs are
sized so that a full restart is cheaper than fine-grained
checkpointing (true for compiles and eval sweeps).

## Cost model

Source: `~/workspace/research_notes/aws-credit-burn-plan-20261129/report.md`
(on-demand list prices, us-east-1 / ca-central-1 ballpark, checked
2026-11-29). Revised 2026-11-29 after the no-Bedrock decision and
the $100 hard-cap slimming: planned burn is now ~US$805 of the
~US$1,200 (baseline ~$145/yr + scheduled blocks ~$660), leaving
~$395 of headroom for extra drills and overruns. Because LLM spend
is off-AWS (flat subscriptions), heavy agent use no longer draws
the balance down — at this burn rate the credits plausibly outlast
the 12-month plan instead of expiring mid-flight.

**Always-on baseline (~US$12/mo, ~$145/yr)** — the keep-alive
stack, slimmed for the $100 cap (it was ~$25/mo in the first draft;
at $100/mo a $25–40 floor eats a third of the cap before any
compute exists, so everything with an idle floor that isn't
load-bearing moved to drill-only):

| Item | $/mo |
|---|---|
| Aurora Serverless v2 (min 0 ACU, verified auto-paused; residual is storage + backup only; prototype DB) | 3 |
| CloudFront + S3 + SES (business site; no always-on web server) | 4 |
| CloudWatch logs/metrics (retention capped at 7/14 days) | 3 |
| DynamoDB + S3 storage (session state, artifacts, remote state) | 2 |
| ElastiCache — **removed from baseline** (session state already lives in DynamoDB; cache is drill-only) | 0 |
| Managed Prometheus / Grafana — **drill-only** (the always-on metrics home is P2's self-hosted stack on ServaRICA) | 0 |

**Scheduled blocks (~$660 over 12 months):**

| Item | Pattern | Total |
|---|---|---|
| EKS drills | 10 weekends × ~$25 (range $15–40) | $250 |
| MSK Provisioned runs | 2 × two-week runs incl. storage | $90 |
| SageMaker | notebook evenings + 2 training weekends | $120 |
| Data drill weekends (Glue/Athena/EMR/Kinesis/Redshift/Neptune/DocDB) | months 3–10 | $120 |
| Managed Grafana | 6 mo × $9 (after 90-day trial) | $54 |
| Buffer / overruns | | $26 |

There is deliberately **no LLM line** in this table: model spend is
off-AWS on flat subscriptions (Layer 4), $0 against credits. The
earlier draft carried a ~$240/yr Bedrock allocation; removing it is
what drops the scheduled blocks from ~$900 to ~$660 and turns the
credit balance from a countdown into headroom.

**Monthly view (the cap's view).** The annual blocks above are
scheduled *inside* the hard cap's monthly envelopes (baseline ~$12
+ elastic ~$55 + drills ~$33 = $100 — see the hard-cap section).
A typical heavy-use month (baseline + active Spot workers + two
drill weekends) runs **~$50–85**; the pre-cap draft's $80–150
expected range and $300–350 worst case are exactly what the
enforcement stack exists to make impossible. Months carrying a
heavy block (an MSK run, a SageMaker weekend) spend their whole
drill envelope on it and run no other drills that month — the cap
rations breadth, which is the correct trade for a hard maximum.

**Traps the modules must make impossible** (each has burned real
money for someone): OpenSearch Serverless Classic collections bill a
2-OCU floor ≈ $350/mo *idle* — not used; the retrieval comparison
runs on S3 Vectors at ~$0. MSK Serverless floors at ~$547/mo —
Provisioned only. An EKS cluster left running bills $73/mo for the
control plane alone ($0.60/hr instead of $0.10/hr on Kubernetes
versions past standard support — always provision the current
version). SageMaker real-time endpoints and notebooks bill until
explicitly stopped/deleted. Redshift Serverless defaults to 128 RPU
base capacity ($48/active-hour) — cap it at 4 RPU before first use.

## Migration mapping (ServaRICA)

The lab is a 12-month rental of patterns, not of services. When the
credits expire, each layer lands on the existing ServaRICA/k3s stack
(`infra/ansible/`, Argo CD, shared services) as follows:

| AWS lab | ServaRICA home | Notes |
|---|---|---|
| API Gateway + Lambda doorkeeper | Small always-on service on the V3 agent box behind Traefik | The one component that was scale-to-zero becomes simply always-on; the box is already paid for |
| DynamoDB (session state) | PostgreSQL 16 (shared services) | Sessions are relational-shaped; pg was the prototype DB choice there anyway |
| SQS work queue + DLQ | Redis (shared services) list/stream | Idempotency keys and step cursors carry over unchanged — they are data, not AWS features |
| S3 artifacts | MinIO (shared services) | S3 API compatibility makes this a config change |
| EventBridge Scheduler | k8s CronJob | Schedules are the one place in-cluster cron is acceptable post-migration: the cluster is always on anyway |
| Step Functions | Argo Workflows | State machines translate to workflow DAGs; retry/branch semantics map directly |
| EKS + Karpenter (Spot) | k3s on the V2 box | No Spot market on a owned box — "interruption handling" becomes ordinary pod rescheduling |
| AWS Batch + Spot | Argo Workflows / k8s Jobs | Compile farm and eval sweeps are already GitOps workloads in the poc repos |
| External LLM providers (OpenCode Go API, agy-pool, Cursor) | The same providers, called from the ServaRICA boxes | Nothing to migrate: the model plane was never in AWS. Only the callers move, and they already speak plain HTTPS to provider endpoints |
| Managed Prometheus + Grafana | Self-hosted Prometheus + Grafana in-cluster | P2 already runs this stack self-hosted |
| Aurora Serverless v2 | PostgreSQL 16 (shared services) | Same engine, no ACU floor to manage |

Because state, queues, and workflow definitions are all portable
data/shapes, the migration is a redeploy, not a rewrite — provided
the lab code never lets an AWS-proprietary API leak into the agent's
core loop. That constraint is the real deliverable of the lab year.

## Module map

Implemented as a skeleton in `infra/aws-agent-lab/`:

| Module | Owns |
|---|---|
| `network` | NAT-free VPC: public subnets + IGW, optional VPC endpoints (ECR/S3), security groups |
| `events` | EventBridge Scheduler schedules + targets (all cron) |
| `state` | DynamoDB session table, S3 artifact bucket, SQS work queue + DLQ |
| `compute` | EKS cluster + Karpenter (Spot Graviton), on-demand system node group, AWS Batch compute environment (Spot), doorkeeper Lambda + API Gateway |
| `ai` | External AI provider wiring: SSM SecureString key references, env/secret injection config, provider routing variables. No IAM, no Bedrock (intentionally absent — see Layer 4) |
| `guardrails` | The $100 hard-cap stack: Budgets ladder (gross cost), budget actions, SNS → Lambda kill switch, deny permission boundaries, TTL sweeper, egress/log-ingestion alarms; mandatory tag defaults, log-retention defaults |

Remote state is S3 + DynamoDB lock, bootstrapped once by
`infra/aws-agent-lab/scripts/bootstrap-state.sh` (the bucket/table
cannot be managed by the state they store). This deliberately
differs from `infra/terraform/`, which keeps local state out of git:
the AWS lab is drill infrastructure that gets created and destroyed
from possibly-ephemeral operator machines, so its state must survive
the operator machine — and the state bucket is itself destroyed at
lab end.

## Open questions

- **Bedrock / AgentCore — closed, not open.** Both were removed
  from the architecture by the 2026-11-29 no-Bedrock decision
  (Layer 4): the model plane is external providers on flat
  subscriptions. Provider-coverage questions for AgentCore are
  therefore moot; do not re-open without revisiting the decision.
- **Existing EKS module location.** The Multi-Region GitOps
  Platform's OpenTofu EKS module (validated, never provisioned) does
  **not** live in this repository — the platform-labs repo currently
  contains poc-a, shared-services, and infra only. Before the
  `compute` module grows a real EKS implementation, decide: import
  that module here, or reference it where it lives. The skeleton
  therefore defines the module *interface* (variables/outputs) and
  leaves the implementation as a TODO rather than duplicating an
  unverified copy.
- **Activate approval itself.** The $1,000 is discretionary. If it is
  denied, the lab shrinks to the $200 Free Tier balance: EKS drills
  survive (~5–13 drills), the Tier-2 breadth blocks mostly do not.
  The architecture does not change.
- **Region.** ca-central-1 (Montreal) matches the ServaRICA latency
  profile and keeps data in Canada; some services/models land in
  us-east-1 first. Default to ca-central-1, allow per-module override.
