# Retraining run: evaluation slice 6

Challenger trained on slices 0-5 (24713 rows); champion v1 (xgboost, trained through slice 4). Both scored on slice 6 (4119 rows).

| model | roc_auc | pr_auc | precision | recall | f1 | brier | log_loss | ece | threshold |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| champion v1 (xgboost) | 0.5391 | 0.1132 | 0.1097 | 0.5251 | 0.1815 | 0.0927 | 0.3393 | 0.0391 | 0.0641 |
| challenger v2 (xgboost) | 0.5385 | 0.1143 | 0.1132 | 0.3413 | 0.1700 | 0.0928 | 0.3396 | 0.0396 | 0.0673 |

Paired bootstrap (1000 rounds): delta AUC -0.0006, 90% CI [-0.0140, +0.0146], P(challenger better) 0.501.

**Decision: kept_champion**

- delta AUC -0.0006 < required 0.005
- bootstrap 90% CI low -0.0140 <= 0 (win not significant)
- Brier 0.0928 vs champion 0.0927 (within +0.005)

Candidates on this window (selection by validation ROC AUC):

| family | val ROC AUC | holdout ROC AUC | holdout Brier | fit s |
|---|---:|---:|---:|---:|
| logreg | 0.3444 | 0.6952 | 0.1037 | 1.237 |
| xgboost | 0.3687 | 0.5385 | 0.0928 | 0.266 |

MLflow parent run `cb9ae5559c864df9aaaef9a455fa8caf`; elapsed 16.32 s.
