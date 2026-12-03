# Runbook: enabling live Bedrock / Vertex AI calls

Status: code, IaC and offline evidence are done; **live calls are gated on
account steps only the account owner can do**. Nothing in this repo holds
or requests cloud credentials; live tests and `--mode live` stay
skipped/refused until the env below exists.

Activation is configuration only: set `LLM_PROVIDER` (one line in
`deploy/k8s/llm-config.yaml`, or the env var locally) to `bedrock` or
`vertex`. No code change. If a provider call fails at runtime the graph
falls back to the extractive generator and logs a warning.

## Amazon Bedrock (AWS account 682420200839)

User steps
1. Console -> Amazon Bedrock -> **Model access** (chosen region, e.g. `us-east-1`):
   request/enable the model you want. Some models need a use-case form and
   are approved after submission. Note the exact **model id** (or
   inference-profile id) shown in the console.
2. Create credentials the cluster can use. Preferred: apply
   `infra/tofu/aws-bedrock` (`cp terraform.tfvars.example terraform.tfvars`,
   set `model_ids`; `tofu plan` then `tofu apply` from your own `aws login`
   session) which creates the least-privilege policy `...-bedrock-invoke`
   (bedrock:InvokeModel/Converse on those models only). Attach it to an IAM
   user or role you create for this; on k3s (no IRSA) use short-lived keys
   or an IAM user's access key.
3. Create the Secret (values never go in git):
   `kubectl -n agentic-retrieval-platform create secret generic agentic-retrieval-platform-llm-credentials --from-literal=aws-access-key-id=... --from-literal=aws-secret-access-key=... [--from-literal=aws-session-token=...]`
4. The one config change: in `deploy/k8s/llm-config.yaml` set
   `LLM_PROVIDER: "bedrock"`, `BEDROCK_MODEL_ID: "<id>"`, `AWS_REGION: "<region>"`
   and push; Argo CD syncs.

Verify live (local, with the same env exported):
```
export LLM_PROVIDER_LIVE_BEDROCK=1 BEDROCK_MODEL_ID=<id> AWS_REGION=<region>   # + AWS creds in env
python -m pytest tests/test_provider_contract.py -k bedrock-live -rs
python eval/provider_parity.py --mode live --providers extractive,bedrock --out docs/evidence/live
```
Optional cost column: `PRICE_BEDROCK_IN=<usd per 1M in> PRICE_BEDROCK_OUT=<usd per 1M out>` (no prices are hardcoded).

## Google Vertex AI (no GCP project exists yet - user decision)

User steps
1. Create a GCP project with **billing enabled**; note the project id.
2. `cp infra/tofu/gcp-vertex/terraform.tfvars.example terraform.tfvars`, set
   `project_id`, then from your own `gcloud auth application-default login`
   session: `tofu plan && tofu apply`. This enables `aiplatform.googleapis.com`,
   creates SA `agentic-retrieval-vertex` with `roles/aiplatform.user`.
3. Credential for the cluster without a long-lived key: configure
   Workload Identity Federation and pass its `principalSet://` as
   `workload_identity_pool_principal`; mount the resulting external-account
   credential config as secret key `google-credentials.json`:
   `kubectl -n agentic-retrieval-platform create secret generic agentic-retrieval-platform-llm-credentials --from-file=google-credentials.json=./external-account.json`
   (a downloaded SA key JSON works the same way but is a long-lived secret; avoid).
4. Enable the model in Vertex AI Model Garden if it requires it.
5. The one config change: `LLM_PROVIDER: "vertex"`, `VERTEX_PROJECT: "<id>"`,
   `VERTEX_LOCATION: "us-central1"`, `VERTEX_MODEL: "<model id>"`.

Verify live:
```
export LLM_PROVIDER_LIVE_VERTEX=1 VERTEX_PROJECT=<id> VERTEX_MODEL=<model> GOOGLE_APPLICATION_CREDENTIALS=...
python -m pytest tests/test_provider_contract.py -k vertex-live -rs
python eval/provider_parity.py --mode live --providers extractive,vertex --out docs/evidence/live
```

## What the offline evidence does and does not prove
Proves: request/response shapes (Bedrock params validated by botocore's
service model; Vertex per the documented generateContent schema), retry /
error normalisation, config selection, graph integration and fallback.
Does not prove: real model quality, live latency, cost, IAM correctness
(IaC is only fmt/validate-checked), model availability per region.
The Vertex mock bodies are written from the public API docs, not captured
from live traffic.
