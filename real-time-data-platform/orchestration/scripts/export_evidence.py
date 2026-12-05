"""Export Airflow run evidence (run list, task states, task logs) into docs/evidence.

Task logs are read from the remote-logging location in MinIO
(s3://rtdp-evidence/airflow-logs); run metadata is read with the airflow CLI
inside the scheduler pod.  Usage:

    python orchestration/scripts/export_evidence.py <label> <dag_id> <run_id> [<dag_id> <run_id> ...]
"""
from __future__ import annotations

import json
import os
import subprocess
import sys
from pathlib import Path

import boto3

OUT = Path(__file__).resolve().parents[2] / "docs" / "evidence" / "orchestration"
NS = os.environ.get("AIRFLOW_NAMESPACE", "rtdp-processing")


def airflow(*args: str) -> str:
    cmd = ["kubectl", "-n", NS, "exec", "deploy/airflow-scheduler", "-c", "scheduler", "--", "airflow", *args]
    out = subprocess.run(cmd, check=True, capture_output=True, text=True).stdout
    # The CLI prints startup log lines on stdout before the JSON document.
    lines = out.splitlines()
    start = next(i for i, line in enumerate(lines) if line.startswith("["))
    return "\n".join(lines[start:])


def main() -> None:
    label, pairs = sys.argv[1], sys.argv[2:]
    s3 = boto3.client(
        "s3",
        endpoint_url=os.environ["S3_ENDPOINT"],
        aws_access_key_id=os.environ["S3_ACCESS_KEY"],
        aws_secret_access_key=os.environ["S3_SECRET_KEY"],
    )
    dest = OUT / label
    dest.mkdir(parents=True, exist_ok=True)
    summary = []
    for dag_id, run_id in zip(pairs[::2], pairs[1::2]):
        runs = json.loads(airflow("dags", "list-runs", dag_id, "-o", "json"))
        run = next(r for r in runs if r["run_id"] == run_id)
        tis = json.loads(airflow("tasks", "states-for-dag-run", dag_id, run_id, "-o", "json"))
        prefix = f"airflow-logs/dag_id={dag_id}/run_id={run_id}/"
        logs = []
        for page in s3.get_paginator("list_objects_v2").paginate(Bucket="rtdp-evidence", Prefix=prefix):
            for obj in page.get("Contents", []):
                rel = obj["Key"][len(prefix):].replace("/", "__")
                target = dest / f"{dag_id}__{run_id.replace(':', '_')}__{rel}"
                s3.download_file("rtdp-evidence", obj["Key"], str(target))
                logs.append(target.name)
        summary.append({"dag_id": dag_id, "run": run, "task_instances": tis, "log_files": sorted(logs)})
    (dest / "runs.json").write_text(json.dumps(summary, indent=2, default=str) + "\n")
    for s in summary:
        print(s["dag_id"], s["run"]["run_id"], s["run"]["state"],
              {t["task_id"]: t["state"] for t in s["task_instances"]})


if __name__ == "__main__":
    main()
