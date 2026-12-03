# Retraining run: evaluation slice 9

Challenger trained on slices 0-8 (37070 rows); champion v4 (logreg, trained through slice 7). Both scored on slice 9 (4118 rows).

| model | roc_auc | pr_auc | precision | recall | f1 | brier | log_loss | ece | threshold |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| champion v4 (logreg) | 0.5366 | 0.5016 | 0.4796 | 0.6041 | 0.5347 | 0.3320 | 1.0092 | 0.2748 | 0.1235 |
| challenger v5 (logreg) | 0.6161 | 0.5532 | 0.5015 | 0.8219 | 0.6229 | 0.2675 | 0.7542 | 0.1725 | 0.1771 |

Paired bootstrap (1000 rounds): delta AUC +0.0795, 90% CI [+0.0680, +0.0917], P(challenger better) 1.000.

**Decision: promoted**

- delta AUC +0.0795 >= 0.005
- bootstrap 90% CI low +0.0680 > 0
- Brier 0.2675 vs champion 0.3320 (within +0.005)

Candidates on this window (selection by validation ROC AUC):

| family | val ROC AUC | holdout ROC AUC | holdout Brier | fit s |
|---|---:|---:|---:|---:|
| logreg | 0.7145 | 0.6161 | 0.2675 | 2.550 |
| xgboost | 0.6455 | 0.6118 | 0.3139 | 0.654 |

MLflow parent run `8042bbfbf9264f09a73d1a6db6a8ae1a`; elapsed 17.51 s.
