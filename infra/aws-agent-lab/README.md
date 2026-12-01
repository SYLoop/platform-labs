# aws-agent-lab/ — AWS agent lab (OpenTofu)

OpenTofu for the 12-month, credit-funded AWS agent lab.
Design, cost model, and migration plan:
[`docs/aws-agent-lab-architecture.md`](../../docs/aws-agent-lab-architecture.md).

**Status: implemented, not yet applied.** All six modules carry real
resources and the root configuration is `tofu validate`-clean
(2026-11-29). Two deliberate exceptions: the EKS drill section of
modules/compute waits on the module-import decision (see the design
doc's "Open questions"), and a few guardrails follow-ups are wired
only once their inputs exist (budget-action target roles, the log
alarm's auto-responder). The lab account (682420200839) exists;
first apply waits on CLI credentials, then
`scripts/bootstrap-state.sh` + `tofu init`.

## Layout

```
aws-agent-lab/
├── main.tf            # wires the six submodules together
├── variables.tf       # lab-wide inputs (region, tags, toggles)
├── outputs.tf
├── providers.tf
├── versions.tf        # OpenTofu + AWS provider pins
├── backend.tf.example # copy to backend.tf (gitignored) after bootstrap
├── scripts/
│   └── bootstrap-state.sh  # one-time: create state bucket + lock table
└── modules/
    ├── network/       # NAT-free VPC (public subnets, optional VPC endpoints)
    ├── events/        # EventBridge Scheduler — all cron lives here
    ├── state/         # DynamoDB sessions + messages, S3 artifacts, SQS work queue + DLQ
    ├── compute/       # EKS + Karpenter (Spot Graviton), Batch, doorkeeper Lambda/API GW
    ├── ai/            # External AI provider wiring: SSM key references, routing (no Bedrock)
    └── guardrails/    # Budgets alarms, tag defaults, log retention
```


## Doorkeeper HTTP API

The doorkeeper Lambda is the lab's only always-on ingress. It never
runs the agent loop: it writes session/message rows and enqueues SQS
work items. Until a queue consumer exists, sessions stay in status
`queued`.

All routes require `Authorization: Bearer <token>`. A missing or
wrong token returns `401 {"error":"unauthorized"}`. The token lives
in SSM; the Lambda environment variable `DOORKEEPER_TOKEN_PARAM`
holds the **parameter name** (not the secret). The function fetches
the value with decryption and caches it for the life of the
container.

| Method | Path | Result |
| --- | --- | --- |
| `POST` | `/sessions` | Body `{owner_id, input:{text}}`. Creates a session, optionally persists `input.text` as the first user message (and sets `title` to the first 40 characters), enqueues SQS, returns `202 {session_id, status:"queued"}`. |
| `GET` | `/sessions?owner_id=<id>` | Lists that owner's sessions (id, title, status, timestamps, last-message preview), newest first, via the `owner-index` GSI. |
| `GET` | `/sessions/{session_id}` | Session plus messages (oldest first). `404` if unknown. |
| `POST` | `/sessions/{session_id}/messages` | Body `{text}`. Appends a user message, sets status to `queued`, enqueues SQS `{session_id, message_id, input:{text}}`, returns `202 {message_id, status:"queued"}`. `404` if unknown. |

Both POST routes honour an `Idempotency-Key` header the same way the
original handler did: the key is generated if omitted and forwarded
on the SQS work item. The doorkeeper itself does not de-duplicate
retries.

### Before apply

The root variable `doorkeeper_token_param` has no default.

1. Create the SSM parameter (SecureString, AWS-managed SSM key is
   enough — the Lambda role may `kms:Decrypt` only via
   `ssm.<region>.amazonaws.com`):

   ```sh
   aws ssm put-parameter \
     --name /agent-lab/baseline/app/doorkeeper-token \
     --type SecureString \
     --value '<generate a long random token>'
   ```

2. Export the **name** (never the value) for OpenTofu:

   ```sh
   export TF_VAR_doorkeeper_token_param=/agent-lab/baseline/app/doorkeeper-token
   ```

3. Rebuild the doorkeeper zip after handler changes:
   `./scripts/build-doorkeeper.sh`.

Handler tests (moto, no AWS credentials):

```sh
pip install -r modules/compute/lambda/doorkeeper/requirements-dev.txt
python -m pytest -q modules/compute/lambda/doorkeeper/tests
```

## State

Remote state in S3 with a DynamoDB lock table — unlike
`infra/terraform/` (local state), because drill infrastructure is
created/destroyed from possibly-ephemeral operator machines and its
state must survive them. The bucket and lock table cannot be managed
by the state they store, so they are created once, out of band:

```sh
./scripts/bootstrap-state.sh   # creates bucket + lock table, prints backend config
cp backend.tf.example backend.tf   # fill in the printed values; backend.tf is gitignored
tofu init
```

At lab end (credits exhausted, migration to ServaRICA done), the
state bucket is emptied and deleted by hand — it is lab scaffolding,
not a permanent asset.

## Drill lifecycle

A drill is a full create → exercise → destroy cycle in one weekend:

```sh
export TF_VAR_...           # per-drill inputs (see variables.tf)
tofu init
tofu apply                  # provision (EKS drills: cluster + nodes + workload)
# ... run the drill (Argo CD sync, DR exercise, eval sweep) ...
tofu destroy                # same weekend. No exceptions.
# 48 h later: check Cost Explorer for orphaned EBS / EIPs / storage.
```

Rules that the modules encode (see the design doc for why):

- No NAT gateways. Public subnets + IGW, or VPC endpoints.
- ARM-first (Graviton) + Spot by default everywhere: Karpenter
  pools (c7g/c8g, m7g/m8g, r7g Spot), Lambda arm64, Fargate ARM64,
  Batch Graviton Spot, Graviton Aurora classes. x86 is a documented
  fallback variable, never the default. Container images must
  therefore be multi-arch (arm64 + amd64) builds.
- Every log group gets an explicit retention.
- The EKS control plane bills $73/mo if forgotten — `tofu destroy`
  is part of the drill, not cleanup for later.

## Always-on baseline vs drills

Only the pieces in the design doc's slimmed ~$12/mo baseline
(prototype DB storage, business site, state storage, capped logs)
are meant to persist between drills, behind their own toggles in
`variables.tf`. Everything in `compute` defaults to drill-scoped:
applied on Saturday, destroyed on Sunday. The whole lab is bound
by the $100/month hard cap (`monthly_budget_usd`, enforced by
`modules/guardrails`) — see the design doc's hard-cap section.
