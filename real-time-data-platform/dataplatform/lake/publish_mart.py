"""Copy dbt marts into the lake marts zone, one directory per run id.

    python -m dataplatform.lake.publish_mart --run-id 20261208T000000Z

The warehouse file (WAREHOUSE_PATH) is the source. Objects land at
marts/<mart>/run_id=<id>/data.parquet under LAKE_FS_ROOT when that is
set, otherwise s3://<lake bucket>/.
"""
from __future__ import annotations

import argparse
import json
import os
import sys
from pathlib import Path

from dataplatform.config import settings
from dataplatform.warehouse.duck import connect


def destination(mart: str, run_id: str) -> str:
    root = os.environ.get("LAKE_FS_ROOT")
    if root:
        path = Path(root) / "marts" / mart / f"run_id={run_id}" / "data.parquet"
        path.parent.mkdir(parents=True, exist_ok=True)
        return str(path)
    return f"s3://{settings().lake_bucket}/marts/{mart}/run_id={run_id}/data.parquet"


def publish(con, run_id: str) -> dict:
    marts = [r[0] for r in con.execute(
        "SELECT table_name FROM information_schema.tables WHERE table_schema = 'marts' ORDER BY 1").fetchall()]
    written = {}
    for mart in marts:
        target = destination(mart, run_id)
        con.execute(
            f"COPY (SELECT * FROM marts.{mart}) TO '{target}' (FORMAT parquet, COMPRESSION zstd)")
        written[mart] = target
    return {"run_id": run_id, "marts": written}


def main(argv=None) -> int:
    p = argparse.ArgumentParser()
    p.add_argument("--run-id", required=True)
    a = p.parse_args(argv)
    con = connect()
    try:
        result = publish(con, a.run_id)
    finally:
        con.close()
    print(json.dumps(result))
    return 0


if __name__ == "__main__":
    sys.exit(main())
