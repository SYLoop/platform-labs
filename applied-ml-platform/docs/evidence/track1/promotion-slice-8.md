# Retraining run: evaluation slice 8

Challenger trained on slices 0-7 (32951 rows); champion v3 (xgboost, trained through slice 6). Both scored on slice 8 (4119 rows).

| model | roc_auc | pr_auc | precision | recall | f1 | brier | log_loss | ece | threshold |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| champion v3 (xgboost) | 0.5953 | 0.1942 | 0.2422 | 0.2978 | 0.2671 | 0.1442 | 0.5163 | 0.1082 | 0.0496 |
| challenger v4 (logreg) | 0.7073 | 0.3306 | 0.3680 | 0.4583 | 0.4082 | 0.1235 | 0.4103 | 0.0497 | 0.1235 |

Paired bootstrap (1000 rounds): delta AUC +0.1119, 90% CI [+0.0937, +0.1308], P(challenger better) 1.000.

**Decision: promoted**

- delta AUC +0.1119 >= 0.005
- bootstrap 90% CI low +0.0937 > 0
- Brier 0.1235 vs champion 0.1442 (within +0.005)

Candidates on this window (selection by validation ROC AUC):

| family | val ROC AUC | holdout ROC AUC | holdout Brier | fit s |
|---|---:|---:|---:|---:|
| logreg | 0.6511 | 0.7073 | 0.1235 | 2.505 |
| xgboost | 0.4285 | 0.6559 | 0.1386 | 0.297 |

MLflow parent run `0da926a128134b739a36025d46010453`; elapsed 17.23 s.
