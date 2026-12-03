# Model comparison: scikit-learn baseline vs XGBoost

Training slices 0-4 (20594 rows; the latest 15% is the chronological validation split used for early stopping, model selection and the F1 threshold). Holdout = slice 5 (4119 rows), the next time period, never seen in training or selection.

## Holdout (next time slice)

| model | roc_auc | pr_auc | precision | recall | f1 | brier | log_loss | ece | threshold |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| logreg | 0.3662 | 0.0431 | 0.0375 | 0.2978 | 0.0666 | 0.0539 | 0.2303 | 0.0179 | 0.0699 |
| xgboost | 0.3874 | 0.0487 | 0.0414 | 0.3378 | 0.0738 | 0.0526 | 0.2229 | 0.0073 | 0.0641 |

## Validation (latest 15% of the training window)

| model | roc_auc | pr_auc | precision | recall | f1 | brier | log_loss | ece | threshold |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| logreg | 0.5174 | 0.0631 | 0.0684 | 0.3777 | 0.1158 | 0.0573 | 0.2308 | 0.0025 | 0.0699 |
| xgboost | 0.5530 | 0.0690 | 0.0759 | 0.5000 | 0.1318 | 0.0571 | 0.2290 | 0.0017 | 0.0641 |

Selected (higher validation ROC AUC): **xgboost**, registered as version 1 with alias `champion`.

## Fit time and runs

| model | fit seconds | MLflow run |
|---|---:|---|
| logreg | 1.570 | `55ecb680b5d74f7ba1982a8c002c1280` |
| xgboost | 0.273 | `5e8f6e96d0f1488ea687048b44c244e7` |

## Holdout calibration (reliability table)

**logreg**

| bin | n | mean predicted | observed rate |
|---|---:|---:|---:|
| 0.0-0.1 | 3617 | 0.0644 | 0.0567 |
| 0.1-0.2 | 485 | 0.1280 | 0.0392 |
| 0.2-0.3 | 16 | 0.2149 | 0.0625 |
| 0.3-0.4 | 1 | 0.3031 | 0.0000 |

**xgboost**

| bin | n | mean predicted | observed rate |
|---|---:|---:|---:|
| 0.0-0.1 | 4058 | 0.0612 | 0.0545 |
| 0.1-0.2 | 61 | 0.1154 | 0.0656 |

## Reference: random split (not deployable)

Same families on a random 80/20 split of the whole dataset (future rows leak into training), to separate model quality from temporal drift: logreg ROC AUC 0.7891, xgboost ROC AUC 0.8016.

## Time slices

| slice | rows | positive rate | period |
|---:|---:|---:|---|
| 0 | 4119 | 0.0277 | 2008-05 .. 2008-05 |
| 1 | 4119 | 0.0352 | 2008-05 .. 2008-06 |
| 2 | 4119 | 0.0422 | 2008-06 .. 2008-07 |
| 3 | 4119 | 0.0663 | 2008-07 .. 2008-07 |
| 4 | 4118 | 0.0624 | 2008-07 .. 2008-08 |
| 5 | 4119 | 0.0546 | 2008-08 .. 2008-11 |
| 6 | 4119 | 0.1017 | 2008-11 .. 2009-04 |
| 7 | 4119 | 0.1197 | 2009-04 .. 2009-05 |
| 8 | 4119 | 0.1573 | 2009-05 .. 2009-07 |
| 9 | 4118 | 0.4594 | 2009-07 .. 2010-11 |

Environment: Python 3.12.16, scikit-learn 1.9.1, XGBoost 3.4.1, MLflow 3.18.0, 8 CPUs. Total elapsed 17.06 s.
