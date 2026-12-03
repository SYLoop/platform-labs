"""Masking proof: the same PII query as each role.

    python -m dataplatform.governance.masking_proof [--limit 3]

1. Warehouse governed views: SELECT email, full_name, phone FROM gov_<role>.mart_customer_risk.
2. Serving files with each role's OWN MinIO credential (rtdp-serving-<role>),
   plus a cross-role attempt (reader credential -> admin file) that MinIO must refuse.
"""
from __future__ import annotations

import argparse
import json
import os
import sys

from dataplatform.config import settings
from dataplatform.governance.catalog import Catalog
from dataplatform.warehouse.duck import connect

SQL = "SELECT customer_id, email, full_name, phone FROM {rel} ORDER BY customer_id LIMIT {n}"


def serving(role: str, cred_role: str, n: int):
    s = settings()
    con = connect(":memory:", s3_key=f"rtdp-serving-{cred_role}",
                  s3_secret=os.environ[f"SERVING_{cred_role.upper()}_SECRET"])
    try:
        con.execute(f"ATTACH 's3://{s.warehouse_bucket}/serving/{role}/warehouse.duckdb' AS srv (READ_ONLY)")
        return con.execute(SQL.format(rel="srv.mart_customer_risk", n=n)).fetchall()
    finally:
        con.close()


def main(argv=None) -> int:
    p = argparse.ArgumentParser()
    p.add_argument("--limit", type=int, default=3)
    a = p.parse_args(argv)
    cat = Catalog.load()
    out = {"catalog_sha256": cat.sha256, "warehouse_views": {}, "serving_files": {}, "cross_role": {}}
    wh = connect(read_only=True)
    for role in cat.roles:
        out["warehouse_views"][role] = wh.execute(SQL.format(rel=f"gov_{role}.mart_customer_risk", n=a.limit)).fetchall()
    wh.close()
    for role in cat.roles:
        out["serving_files"][role] = serving(role, role, a.limit)
    try:
        serving("admin", "reader", 1)
        out["cross_role"]["reader credential -> serving/admin"] = "ALLOWED (FAIL)"
    except Exception as exc:  # noqa: BLE001
        out["cross_role"]["reader credential -> serving/admin"] = f"DENIED: {str(exc).splitlines()[0][:160]}"
    admin_raw = out["serving_files"]["admin"]
    reader = out["serving_files"]["reader"]
    out["checks"] = {
        "admin_sees_raw_email": all("@example.com" in r[1] and "***" not in r[1] for r in admin_raw),
        "reader_sees_masked_email": all("***@" in r[1] for r in reader),
        "reader_sees_masked_name": all("***" in r[2] for r in reader),
        "analyst_sees_pseudonyms": all(r[1].startswith("h_") for r in out["serving_files"]["analyst"]),
        "cross_role_denied": out["cross_role"]["reader credential -> serving/admin"].startswith("DENIED"),
    }
    print(json.dumps(out, indent=2, default=str))
    return 0 if all(out["checks"].values()) else 1


if __name__ == "__main__":
    sys.exit(main())
