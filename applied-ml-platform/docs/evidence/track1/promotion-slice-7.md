# Retraining run: evaluation slice 7

Challenger trained on slices 0-6 (28832 rows); champion v1 (xgboost, trained through slice 4). Both scored on slice 7 (4119 rows).

| model | roc_auc | pr_auc | precision | recall | f1 | brier | log_loss | ece | threshold |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| champion v1 (xgboost) | 0.4723 | 0.1139 | 0.1093 | 0.4949 | 0.1791 | 0.1086 | 0.3896 | 0.0544 | 0.0641 |
| challenger v3 (xgboost) | 0.5776 | 0.1481 | 0.1743 | 0.3083 | 0.2227 | 0.1103 | 0.4047 | 0.0707 | 0.0496 |

Paired bootstrap (1000 rounds): delta AUC +0.1053, 90% CI [+0.0732, +0.1378], P(challenger better) 1.000.

**Decision: promoted**

- delta AUC +0.1053 >= 0.005
- bootstrap 90% CI low +0.0732 > 0
- Brier 0.1103 vs champion 0.1086 (within +0.005)

Candidates on this window (selection by validation ROC AUC):

| family | val ROC AUC | holdout ROC AUC | holdout Brier | fit s |
|---|---:|---:|---:|---:|
| logreg | 0.3249 | 0.5768 | 0.1197 | 2.064 |
| xgboost | 0.5534 | 0.5776 | 0.1103 | 0.204 |

MLflow parent run `39a859382937424aa70a1df5457486a2`; elapsed 16.1 s.
