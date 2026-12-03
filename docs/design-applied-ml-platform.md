# Design — Applied ML Platform

Status: design handed to grokbot 2026-12-03. Build order 3 of 4. (This is the backlog's POC-C, given a full design.)
Repo home: platform-labs, new top-level dir `applied-ml-platform/`.

## Why

Gap source: Softchoice 343009 and Reddit 343008 ideal-gaps (2026-11-30), user-confirmed 2026-11-30: applied GenAI/LLM work is 2–3 years and backed, but classical ML and model fine-tuning are not done. Kenova 328723 also asked for PyTorch (its computer-vision core is out of scope; the PyTorch/fine-tuning half is covered here).

## Scope

Two tracks in one platform, sharing one experiment/registry backbone (MLflow, which the candidate already used in a prior project — keep the same tool rather than introducing a second registry).

### Track 1 — Classical ML pipeline

- Dataset: a public, license-clean tabular dataset with a real prediction task (credit-risk or churn style; no scraped or personal data).
- Pipeline: feature engineering (versioned feature definitions), training (scikit-learn baseline + XGBoost), evaluation (AUC/precision/recall + calibration), and a model-comparison report.
- Automation: scheduled retraining job (new data slice simulated by time-split) that registers the candidate model, compares against the champion, and promotes only on a measured win; every run logged in MLflow.
- Serving: the champion model behind the same FastAPI + RBAC pattern as the other platforms, with a prediction endpoint and input validation.

### Track 2 — LoRA fine-tuning

- Base model: a small open model (1–3B class) that trains on a single consumer/datacenter GPU in reasonable time; document the hardware actually used.
- Task: instruction tuning on a small, license-clean dataset with a clear before/after eval (task accuracy or a rubric-scored sample set, Jev-style claim checks allowed for the qualitative half).
- Deliverable numbers: base vs fine-tuned eval scores, training config (rank, lr, epochs), and a short failure analysis (where the fine-tune did NOT help).

## Platform rules (same as the other platforms)

- Open-source first, containerized, consumes shared-services (PostgreSQL for MLflow backend, MinIO for artifacts) instead of bundling its own.
- GitOps deploy path: GitHub Actions → GHCR → Argo CD to the k3s target.
- No "POC" wording in user-visible names; honest side-project labeling.

## Acceptance criteria (evidenced, numbers reported)

- Retraining run completes end to end unattended and its MLflow run + promotion decision are inspectable.
- Model-comparison report exists with real metrics for baseline vs XGBoost.
- Fine-tune before/after eval table exists, produced by a rerunnable eval script, including at least one documented negative result.
- Serving endpoint answers a live prediction request in the deployed environment.

## CV framing (draft, finalize from measured results only)

"Applied ML Platform (side project) — classical ML pipeline (scikit-learn/XGBoost) with scheduled retraining and MLflow champion/challenger promotion, plus LoRA fine-tuning of a small open model in PyTorch with before/after evaluation."
