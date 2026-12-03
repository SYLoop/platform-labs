import numpy as np

from mlplatform import data, evaluate, features, report, train
from mlplatform.retrain import decide


def test_feature_spec_versioned_and_drops_leakage():
    spec = features.load_spec("v1")
    assert spec["version"] == "v1" and len(spec["sha256"]) == 64
    assert "duration" in spec["drop"]
    assert "duration" not in features.input_columns("v1")


def test_time_axis_slices_are_contiguous_and_periods_advance(raw_df):
    df = data.add_time_axis(raw_df, 10)
    assert df["slice"].tolist() == sorted(df["slice"].tolist())
    assert df["slice"].nunique() == 10
    assert df["period"].iloc[0] == "2008-05"
    assert df["period"].iloc[-1].startswith("2009-")  # month wrap advanced the year
    s = data.slice_summary(df)
    assert sum(r["rows"] for r in s) == len(df)


def test_both_families_learn_signal(raw_df):
    df = data.add_time_axis(raw_df, 10)
    train_df, hold = df[df.slice <= 6], df[df.slice >= 7]
    for fam in train.FAMILIES:
        c = train.fit_family(fam, train_df, seed=1)
        _, m = train.score(c.model, hold, c.threshold)
        assert m["roc_auc"] > 0.6, (fam, m)
        assert 0 <= m["ece"] <= 1 and m["rows"] == len(hold)


def test_model_ignores_duration(raw_df):
    df = data.add_time_axis(raw_df, 10)
    c = train.fit_family("logreg", df, seed=1)
    a = c.model.predict_proba(df)[:, 1]
    df2 = df.copy()
    df2["duration"] = 0
    assert np.allclose(a, c.model.predict_proba(df2)[:, 1])


def test_metrics_and_bootstrap():
    rng = np.random.default_rng(0)
    y = rng.integers(0, 2, 500)
    good = np.clip(y * 0.6 + rng.random(500) * 0.4, 0, 1)
    bad = rng.random(500)
    m = evaluate.metrics(y, good, 0.5)
    assert m["roc_auc"] > 0.9 and m["brier"] < evaluate.metrics(y, bad, 0.5)["brier"]
    b = evaluate.paired_bootstrap_auc(y, good, bad, rounds=200)
    assert b["ci90_low"] > 0 and b["p_new_better"] > 0.99
    assert sum(r["n"] for r in evaluate.calibration_table(y, good)) == 500


def test_promotion_rule():
    champ, chall = {"brier": 0.10}, {"brier": 0.10}
    ok, _ = decide({"delta_auc": 0.02, "ci90_low": 0.004}, champ, chall, 0.005, 0.005)
    assert ok
    ok, why = decide({"delta_auc": 0.003, "ci90_low": 0.001}, champ, chall, 0.005, 0.005)
    assert not ok and "required" in why[0]
    ok, why = decide({"delta_auc": 0.02, "ci90_low": -0.01}, champ, chall, 0.005, 0.005)
    assert not ok and "not significant" in why[1]
    ok, why = decide({"delta_auc": 0.02, "ci90_low": 0.01}, champ, {"brier": 0.2}, 0.005, 0.005)
    assert not ok and "regressed" in why[2]


def test_reports_render():
    m = {k: 0.5 for k in report.COLS} | {"threshold": 0.1}
    p = {"context": {"train_through": 4, "train_rows": 10, "eval_slice": 5, "holdout_rows": 5},
         "candidates": [{"family": "logreg", "holdout": m, "validation": m, "fit_seconds": 0.1, "run_id": "r",
                         "holdout_calibration": [{"bin": "0.0-0.1", "n": 5, "mean_predicted": 0.05,
                                                  "observed_rate": 0.0}]}],
         "selected": "logreg", "registered_version": "1", "slices": [], "random_split_reference_roc_auc": {"logreg": 0.8},
         "env": {"python": "3", "sklearn": "1", "xgboost": "3", "mlflow": "3", "host_cpus": 8}, "elapsed_seconds": 1}
    assert "logreg" in report.comparison_md(p)
