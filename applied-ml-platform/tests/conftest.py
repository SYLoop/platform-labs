import sys
from pathlib import Path

import numpy as np
import pandas as pd
import pytest

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from mlplatform.features import CATEGORIES  # noqa: E402

MONTH_SEQ = ["may", "jun", "jul", "aug", "oct", "nov", "dec", "mar", "apr", "may", "jun"]


def synthetic(n: int = 2400, seed: int = 0) -> pd.DataFrame:
    """Bank-marketing-shaped rows with a learnable signal (no real data in CI)."""
    rng = np.random.default_rng(seed)
    month = [MONTH_SEQ[i * len(MONTH_SEQ) // n] for i in range(n)]
    df = pd.DataFrame({
        "age": rng.integers(18, 90, n),
        **{c: rng.choice(v, n) for c, v in CATEGORIES.items() if c not in ("month",)},
        "month": month,
        "duration": rng.integers(0, 1000, n),
        "campaign": rng.integers(1, 10, n),
        "pdays": np.where(rng.random(n) < 0.9, 999, rng.integers(0, 27, n)),
        "previous": rng.integers(0, 3, n),
        "emp.var.rate": rng.normal(0, 1.5, n),
        "cons.price.idx": rng.normal(93.5, 0.5, n),
        "cons.conf.idx": rng.normal(-40, 4, n),
        "euribor3m": rng.uniform(0.6, 5.0, n),
        "nr.employed": rng.normal(5150, 60, n),
    })
    logit = -2.5 + 1.8 * (df["poutcome"] == "success") - 0.6 * (df["euribor3m"] - 2.5) + 0.4 * (df["contact"] == "cellular")
    df["y"] = np.where(rng.random(n) < 1 / (1 + np.exp(-logit)), "yes", "no")
    return df


@pytest.fixture
def raw_df():
    return synthetic()
