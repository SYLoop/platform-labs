"""Versioned feature definitions (feature_sets/<version>.yaml) -> an
sklearn transformer. The transform is part of every logged model, so the
serving API sends raw records and gets the exact training-time features."""
from __future__ import annotations

import hashlib
from functools import lru_cache
from pathlib import Path

import numpy as np
import pandas as pd
import yaml
from sklearn.compose import ColumnTransformer
from sklearn.pipeline import Pipeline
from sklearn.preprocessing import FunctionTransformer, OneHotEncoder, StandardScaler

FEATURE_DIR = Path(__file__).parent / "feature_sets"
DEFAULT_VERSION = "v1"

# Allowed category values (also used by the serving API's input validation).
CATEGORIES: dict[str, list[str]] = {
    "job": ["admin.", "blue-collar", "entrepreneur", "housemaid", "management", "retired", "self-employed",
            "services", "student", "technician", "unemployed", "unknown"],
    "marital": ["divorced", "married", "single", "unknown"],
    "education": ["basic.4y", "basic.6y", "basic.9y", "high.school", "illiterate", "professional.course",
                  "university.degree", "unknown"],
    "default": ["no", "unknown", "yes"],
    "housing": ["no", "unknown", "yes"],
    "loan": ["no", "unknown", "yes"],
    "contact": ["cellular", "telephone"],
    "month": ["jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"],
    "day_of_week": ["mon", "tue", "wed", "thu", "fri"],
    "poutcome": ["failure", "nonexistent", "success"],
}


@lru_cache(maxsize=8)
def load_spec(version: str = DEFAULT_VERSION) -> dict:
    path = FEATURE_DIR / f"{version}.yaml"
    raw = path.read_bytes()
    spec = yaml.safe_load(raw)
    if spec["version"] != version:
        raise ValueError(f"{path} declares version {spec['version']!r}")
    spec["sha256"] = hashlib.sha256(raw).hexdigest()
    return spec


def add_derived(df: pd.DataFrame) -> pd.DataFrame:
    """Derived columns of feature set v1 (module-level so pickled models
    reference it by name)."""
    out = df.copy()
    pdays = out["pdays"].astype(float)
    out["prev_contacted"] = (pdays != 999).astype(float)
    out["pdays_capped"] = np.minimum(pdays, 30.0)
    return out


def input_columns(version: str = DEFAULT_VERSION) -> list[str]:
    spec = load_spec(version)
    derived_from = sorted({d["from"] for d in spec.get("derived", [])})
    return spec["categorical"] + spec["numeric"] + derived_from


def target(df: pd.DataFrame, version: str = DEFAULT_VERSION) -> np.ndarray:
    t = load_spec(version)["target"]
    return (df[t["column"]] == t["positive"]).astype(int).to_numpy()


def preprocessor(version: str = DEFAULT_VERSION, scale: bool = True) -> Pipeline:
    spec = load_spec(version)
    numeric = spec["numeric"] + [d["name"] for d in spec.get("derived", [])]
    cats = spec["categorical"]
    ct = ColumnTransformer(
        [
            ("cat", OneHotEncoder(categories=[CATEGORIES[c] for c in cats], handle_unknown="ignore",
                                  sparse_output=False), cats),
            ("num", StandardScaler() if scale else "passthrough", numeric),
        ],
        remainder="drop",
        verbose_feature_names_out=False,
    )
    return Pipeline([("derive", FunctionTransformer(add_derived, validate=False)), ("columns", ct)])
