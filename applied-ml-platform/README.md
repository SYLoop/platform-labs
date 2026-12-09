# Applied ML Platform

Side project in [platform-labs](../README.md). Two tracks on one
experiment/registry backbone (MLflow):

1. **Classical ML pipeline**: versioned feature definitions,
   scikit-learn logistic-regression baseline and XGBoost, evaluation
   (ROC/PR AUC, precision/recall/F1, Brier, ECE, reliability table), a
   model-comparison report, and a **scheduled retraining job** that
   registers a challenger and moves the `champion` alias only on a
   measured win. The champion is served by a FastAPI prediction API with
   the same API-key RBAC pattern as the other platforms.
2. **LoRA fine-tuning** of a small open model (Qwen2.5-0.5B-Instruct) in
   PyTorch/PEFT on CPU, with a rerunnable before/after evaluation that
   reports where the fine-tune did not help.

Measured results and raw output: [`docs/README.md`](docs/README.md).

```
UCI Bank Marketing (CC BY 4.0) ──ingest (sha256 pin)──► shared MinIO s3://aml-data/raw/…
                                                              │  10 chronological slices
                                                              ▼
           train (initial) / retrain (CronJob) ── logreg + XGBoost on feature set v1
                     │ params, metrics, models, reports            │ challenger vs champion on the
                     ▼                                             ▼ next unseen slice (paired bootstrap)
   MLflow server ── backend: shared PostgreSQL (db mlflow) ── registry aliases champion / challenger
                └─ artifacts: shared MinIO s3://aml-mlflow (proxied; clients hold no S3 keys)
                     ▲
   prediction API ───┘ resolves models:/bank-marketing-propensity@champion every 60 s
```

## Track 1: data, features, promotion rule

- **Dataset**: [UCI Bank Marketing](https://archive.ics.uci.edu/dataset/222)
  `bank-additional-full.csv` (41,188 calls, CC BY 4.0), target = the
  client subscribed a term deposit. Its rows are in date order (May 2008
  to Nov 2010), so the time split is real, not simulated by shuffling:
  `mlplatform/data.py` derives the calendar period and cuts 10 equal
  chronological slices. Each retraining run "releases" the next slice.
- **Features**: `mlplatform/feature_sets/v1.yaml` (version + sha256 logged
  on every run and model version). `duration` is dropped: the dataset
  documentation says it is only known after the call (leakage).
- **Selection**: per training window, the latest 15% is the
  chronological validation split (early stopping, family selection,
  F1 threshold); the next slice is the holdout, never used for choices.
- **Promotion** (`mlplatform/retrain.py`): promote iff delta AUC >=
  0.005, the paired-bootstrap (1,000 rounds) 90% CI lower bound of delta
  AUC > 0, and Brier not worse by more than 0.005. Decision, reasons and
  both models' metrics are an MLflow parent run with child runs, a tag on
  the model version, and a JSON/Markdown report artifact.

## Track 2: LoRA

`finetune/`: BANKING77 (PolyAI, CC BY 4.0), 12 intents with six
confusable pairs, 40 training examples per intent, all 480 official test
messages. Base model `Qwen/Qwen2.5-0.5B-Instruct` (Apache 2.0), fp32 on
CPU. The design doc asked for a 1-3B model on a GPU; the verification
box has no GPU and 15.6 GB RAM shared with other work, and a 1.5B fp32
training step was OOM-killed there, so the 0.5B model is used and the
hardware is stated with every number. `finetune/run_all.sh` reruns the
whole track (base eval, main fine-tune, two ablations, report).

**GPU follow-up (2026-12-09)**: the 1-3B-on-a-GPU run the design doc asked
for, on one RTX 3090 (24 GB). Same task, prompts, test set and probe;
LiquidAI `LFM3-1.7B` (bf16) and `google/gemma-4-E4B-it` (4-bit NF4 base,
QLoRA) with 3 seeds each, plus the CPU config rerun on the GPU as a
reproduction check. `finetune/run_gpu.sh` reruns it (~25 min); the CPU
path is unchanged (`FINETUNE_DEVICE`, `FINETUNE_DTYPE`,
`FINETUNE_LOAD_4BIT` select the GPU variants). Results and the honest
reading: [`docs/README.md`](docs/README.md#track-2-gpu-follow-up-lfm3-17b-and-gemma-4-e4b-rtx-3090).

## Layout

```
mlplatform/            config, data (ingest/slices), features (+ feature_sets/), train, retrain,
                       evaluate, report, bootstrap, inspect_registry, serving/main.py, mlflow_server.sh
finetune/              data, prompts, train_lora, evaluate, report, run_all.sh (CPU);
                       run_gpu.sh, report_gpu (GPU, multi-model, multi-seed)
deploy/k8s/            bridge to shared services, sync-hook Jobs (bootstrap, ingest, initial training),
                       MLflow, API, retrain CronJob
deploy/targets/        k3s-host, k3s-in-docker (retrain every 4 min there for verification)
docker-compose*.yml    local stack on the shared services (HOST_GATEWAY override)
scripts/local.sh       up / run / api / down;  scripts/evidence.sh  track 1 evidence run
Dockerfile             app image (MLflow server, jobs, API);  Dockerfile.finetune  CPU PyTorch image
```

## Run locally

```
infra/local/shared-services.sh up                     # once per host
cd applied-ml-platform
HOST_GATEWAY=1 scripts/local.sh up                    # bootstrap footprint + MLflow
HOST_GATEWAY=1 scripts/local.sh run python -m mlplatform.data ingest
HOST_GATEWAY=1 scripts/local.sh run python -m mlplatform.train initial
HOST_GATEWAY=1 scripts/local.sh api
HOST_GATEWAY=1 scripts/local.sh run python -m mlplatform.retrain   # what the CronJob runs
HOST_GATEWAY=1 scripts/evidence.sh                    # all of the above, recorded to docs/evidence/track1
scripts/local.sh down
```

Secrets are generated into `~/.config/platform-labs/applied-ml-platform.env`
(mode 600, outside the repo) and never printed.

## Deploy (GitOps)

GitHub Actions (`.github/workflows/applied-ml-platform.yml`) tests,
renders and schema-checks both targets, builds both images, pushes them
to GHCR and commits the new tag into `deploy/k8s/kustomization.yaml`.
Argo CD (`infra/argocd/applied-ml-platform-root.yaml` -> AppProject +
ApplicationSet) syncs `deploy/targets/<target>/`. Sync waves: bridge
(-1), bootstrap (0), ingest (1), MLflow (2), initial training (3), API +
retrain CronJob (4).

Out-of-band Secret `applied-ml-platform-secrets` (created by
`infra/local/cluster.sh` locally or Ansible from `AML_SECRETS_ENV_FILE`
on a server), keys: `admin-pg-dsn`, `minio-root-user`,
`minio-root-password`, `mlflow-db-password`, `pipeline-s3-secret`,
`mlflow-s3-secret`, `api-keys` (`admin:<k>,scorer:<k>,viewer:<k>`).

IaC layers: OpenTofu (`infra/terraform/`, GitHub repo + Actions; this
project needs no new provider resources), Ansible (namespace, Secret,
root app), Argo CD (everything in the cluster).

## API

| method | path | role |
|---|---|---|
| GET | `/health`, `/ready` | none |
| GET | `/v1/whoami`, `/v1/model` | viewer |
| POST | `/v1/predict` (1-1000 validated records; `duration` rejected) | scorer |
| POST | `/v1/admin/reload` | admin |

MLflow itself has no Ingress and no auth: it is cluster-internal, and
access control sits on the API.
