"""Dataset: UCI Bank Marketing, bank-additional-full.csv (Moro, Cortez &
Rita 2014; CC BY 4.0; https://archive.ics.uci.edu/dataset/222). 41,188
phone-campaign contacts of a Portuguese bank, ORDERED BY DATE from May
2008 to November 2010, target `y` = client subscribed a term deposit.

The row order is the time axis. `ingest` fetches the archive once,
checks the CSV's pinned sha256 and stores it in the shared MinIO
(s3://aml-data/raw/...). `load` adds `row_order`, the derived calendar
`period` (YYYY-MM, year advanced whenever the month wraps) and `slice`
(N equal, contiguous, chronological slices) that the retraining job
releases one at a time.
"""
from __future__ import annotations

import hashlib
import io
import json
import os
import sys
import urllib.request
import zipfile
from pathlib import Path

import numpy as np
import pandas as pd

from mlplatform.config import settings

SOURCE_URL = "https://archive.ics.uci.edu/static/public/222/bank+marketing.zip"
CSV_MEMBER = "bank-additional/bank-additional-full.csv"
CSV_SHA256 = "74adfc578bf77a7ff4bb1ba4a9f8709d9e3c6907342959c2c8416847e0afb4d8"
OBJECT_KEY = "raw/bank-marketing/bank-additional-full.csv"
MONTHS = ["jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"]


def _minio():
    from minio import Minio

    s = settings()
    return Minio(s.s3_host, access_key=s.s3_access_key, secret_key=s.s3_secret_key, secure=s.s3_secure,
                 region=s.s3_region)


def fetch_csv_bytes(url: str = SOURCE_URL) -> bytes:
    req = urllib.request.Request(url, headers={"User-Agent": "applied-ml-platform-ingest"})
    outer = zipfile.ZipFile(io.BytesIO(urllib.request.urlopen(req, timeout=120).read()))
    inner = zipfile.ZipFile(io.BytesIO(outer.read("bank-additional.zip")))
    raw = inner.read(CSV_MEMBER)
    digest = hashlib.sha256(raw).hexdigest()
    if digest != CSV_SHA256:
        raise RuntimeError(f"sha256 mismatch for {CSV_MEMBER}: {digest} != {CSV_SHA256}")
    return raw


def ingest() -> dict:
    """Idempotent: skips the download when the object already has the pinned digest."""
    s = settings()
    client = _minio()
    try:
        st = client.stat_object(s.data_bucket, OBJECT_KEY)
        if (st.metadata or {}).get("x-amz-meta-sha256") == CSV_SHA256:
            out = {"status": "present", "object": f"s3://{s.data_bucket}/{OBJECT_KEY}", "sha256": CSV_SHA256,
                   "bytes": st.size}
            print(json.dumps(out))
            return out
    except Exception:  # noqa: BLE001 - not there yet
        pass
    raw = fetch_csv_bytes()
    client.put_object(s.data_bucket, OBJECT_KEY, io.BytesIO(raw), len(raw), content_type="text/csv",
                      metadata={"sha256": CSV_SHA256, "source": SOURCE_URL, "license": "CC BY 4.0"})
    out = {"status": "uploaded", "object": f"s3://{s.data_bucket}/{OBJECT_KEY}", "sha256": CSV_SHA256,
           "bytes": len(raw), "rows": raw.count(b"\n") - 1}
    print(json.dumps(out))
    return out


def read_raw() -> pd.DataFrame:
    """DATA_PATH (a local CSV, for tests and offline runs) or the shared MinIO object."""
    path = os.environ.get("DATA_PATH")
    if path:
        raw = Path(path).read_bytes()
    else:
        s = settings()
        resp = _minio().get_object(s.data_bucket, OBJECT_KEY)
        try:
            raw = resp.read()
        finally:
            resp.close()
            resp.release_conn()
    return pd.read_csv(io.BytesIO(raw), sep=";")


def add_time_axis(df: pd.DataFrame, n_slices: int) -> pd.DataFrame:
    df = df.reset_index(drop=True).copy()
    df["row_order"] = np.arange(len(df))
    month_idx = df["month"].map({m: i for i, m in enumerate(MONTHS)}).to_numpy()
    year = 2008 + np.concatenate([[0], np.cumsum(np.diff(month_idx) < 0)])
    df["period"] = [f"{y}-{m + 1:02d}" for y, m in zip(year, month_idx)]
    df["slice"] = (df["row_order"] * n_slices // len(df)).astype(int)
    return df


def load(n_slices: int | None = None) -> pd.DataFrame:
    return add_time_axis(read_raw(), n_slices or settings().n_slices)


def slice_summary(df: pd.DataFrame) -> list[dict]:
    g = df.groupby("slice")
    return [
        {"slice": int(k), "rows": int(len(v)), "positive_rate": round(float((v["y"] == "yes").mean()), 4),
         "period_from": v["period"].iloc[0], "period_to": v["period"].iloc[-1]}
        for k, v in g
    ]


if __name__ == "__main__":
    cmd = sys.argv[1] if len(sys.argv) > 1 else "ingest"
    if cmd == "ingest":
        ingest()
    elif cmd == "summary":
        print(json.dumps(slice_summary(load()), indent=1))
    else:
        sys.exit(f"usage: python -m mlplatform.data [ingest|summary]")
