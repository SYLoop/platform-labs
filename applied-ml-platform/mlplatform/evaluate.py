"""Model evaluation: discrimination (ROC AUC, PR AUC), threshold metrics
(precision/recall/F1 at a threshold fixed on validation data), and
calibration (Brier, log loss, expected calibration error, reliability
table). Plus a paired bootstrap of the AUC difference between two models
scored on the same rows, which the promotion rule uses."""
from __future__ import annotations

import numpy as np
from sklearn.metrics import (average_precision_score, brier_score_loss, f1_score, log_loss, precision_score,
                             recall_score, roc_auc_score)


def best_f1_threshold(y: np.ndarray, p: np.ndarray) -> float:
    grid = np.unique(np.quantile(p, np.linspace(0.5, 0.995, 200)))
    scores = [f1_score(y, p >= t, zero_division=0) for t in grid]
    return float(grid[int(np.argmax(scores))])


def calibration_table(y: np.ndarray, p: np.ndarray, bins: int = 10) -> list[dict]:
    edges = np.linspace(0.0, 1.0, bins + 1)
    idx = np.clip(np.digitize(p, edges[1:-1]), 0, bins - 1)
    rows = []
    for b in range(bins):
        m = idx == b
        if m.any():
            rows.append({"bin": f"{edges[b]:.1f}-{edges[b + 1]:.1f}", "n": int(m.sum()),
                         "mean_predicted": round(float(p[m].mean()), 4),
                         "observed_rate": round(float(y[m].mean()), 4)})
    return rows


def ece(y: np.ndarray, p: np.ndarray, bins: int = 10) -> float:
    return float(sum(r["n"] * abs(r["mean_predicted"] - r["observed_rate"]) for r in calibration_table(y, p, bins))
                 / len(y))


def metrics(y: np.ndarray, p: np.ndarray, threshold: float) -> dict:
    pred = p >= threshold
    return {
        "roc_auc": float(roc_auc_score(y, p)),
        "pr_auc": float(average_precision_score(y, p)),
        "precision": float(precision_score(y, pred, zero_division=0)),
        "recall": float(recall_score(y, pred, zero_division=0)),
        "f1": float(f1_score(y, pred, zero_division=0)),
        "brier": float(brier_score_loss(y, p)),
        "log_loss": float(log_loss(y, np.clip(p, 1e-7, 1 - 1e-7))),
        "ece": ece(y, p),
        "threshold": float(threshold),
        "rows": int(len(y)),
        "positive_rate": float(y.mean()),
    }


def paired_bootstrap_auc(y: np.ndarray, p_new: np.ndarray, p_old: np.ndarray, rounds: int = 1000,
                         seed: int = 7) -> dict:
    """AUC(new) - AUC(old) over `rounds` resamples of the same rows."""
    rng = np.random.default_rng(seed)
    n = len(y)
    deltas = []
    for _ in range(rounds):
        i = rng.integers(0, n, n)
        if y[i].min() == y[i].max():
            continue
        deltas.append(roc_auc_score(y[i], p_new[i]) - roc_auc_score(y[i], p_old[i]))
    d = np.array(deltas)
    return {"delta_auc": float(roc_auc_score(y, p_new) - roc_auc_score(y, p_old)),
            "ci90_low": float(np.quantile(d, 0.05)), "ci90_high": float(np.quantile(d, 0.95)),
            "p_new_better": float((d > 0).mean()), "rounds": int(len(d))}
