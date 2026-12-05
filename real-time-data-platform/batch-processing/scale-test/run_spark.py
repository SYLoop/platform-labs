"""Submit a SparkApplication (kubeflow spark-operator) in rtdp-processing, wait for it,
and save the driver's RESULT/DATASET line plus the application status as JSON.

  python run_spark.py --name gen --main generate_dataset.py --executors 2 -- --orders 20000000
  python run_spark.py --name e2 --main mart_daily_revenue.py --executors 2 --conf spark.sql.shuffle.partitions=200 -- --label e2
"""
from __future__ import annotations

import argparse
import json
import subprocess
import time
from pathlib import Path

NS = "rtdp-processing"
OUT = Path(__file__).resolve().parents[2] / "docs" / "evidence" / "batch-processing"


def kubectl(*args: str, input: str | None = None, check: bool = True) -> str:
    return subprocess.run(["kubectl", "-n", NS, *args], input=input, capture_output=True, text=True,
                          check=check).stdout


def app(name: str, main: str, args: list[str], executors: int, cores: int, memory: str, confs: dict) -> dict:
    s3_env = [{"name": "AWS_ACCESS_KEY_ID", "value": "rtdp-pipeline"},
              {"name": "AWS_SECRET_ACCESS_KEY",
               "valueFrom": {"secretKeyRef": {"name": "rtdp-processing-secrets", "key": "pipeline-s3-secret"}}}]
    conf = {
        "spark.hadoop.fs.s3a.endpoint": "http://minio:9000",
        "spark.hadoop.fs.s3a.path.style.access": "true",
        "spark.hadoop.fs.s3a.endpoint.region": "us-east-1",
        "spark.hadoop.fs.s3a.connection.ssl.enabled": "false",
        "spark.hadoop.fs.s3a.committer.name": "magic",
        "spark.sql.session.timeZone": "UTC",
        "spark.sql.sources.partitionOverwriteMode": "static",
        "spark.kubernetes.executor.deleteOnTermination": "true",
    }
    conf.update(confs)
    return {
        "apiVersion": "sparkoperator.k8s.io/v1beta2", "kind": "SparkApplication",
        "metadata": {"name": name, "namespace": NS, "labels": {"rtdp/scale-test": "spark"}},
        "spec": {
            "type": "Python", "pythonVersion": "3", "mode": "cluster",
            "image": "ghcr.io/yansigit/rtdp-spark-job:dev", "imagePullPolicy": "IfNotPresent",
            "mainApplicationFile": f"local:///opt/rtdp/jobs/{main}", "arguments": args,
            "sparkVersion": "4.0.1", "sparkConf": conf,
            "restartPolicy": {"type": "Never"},
            "driver": {"cores": 1, "memory": "1g", "serviceAccount": "spark", "env": s3_env,
                       "labels": {"rtdp/scale-test": "spark"}},
            "executor": {"instances": executors, "cores": cores, "memory": memory, "env": s3_env,
                         "labels": {"rtdp/scale-test": "spark"}},
        },
    }


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--name", required=True)
    ap.add_argument("--main", required=True)
    ap.add_argument("--executors", type=int, default=2)
    ap.add_argument("--cores", type=int, default=2)
    ap.add_argument("--memory", default="1g")
    ap.add_argument("--conf", action="append", default=[])
    ap.add_argument("--timeout", type=int, default=3600)
    ap.add_argument("rest", nargs=argparse.REMAINDER)
    a = ap.parse_args()
    args = a.rest[1:] if a.rest[:1] == ["--"] else a.rest
    confs = dict(c.split("=", 1) for c in a.conf)
    name = f"rtdp-{a.name}"
    kubectl("delete", "sparkapplication", name, "--ignore-not-found", "--wait=true")
    spec = app(name, a.main, args, a.executors, a.cores, a.memory, confs)
    t0 = time.time()
    kubectl("apply", "-f", "-", input=json.dumps(spec))
    state = ""
    while time.time() - t0 < a.timeout:
        state = kubectl("get", "sparkapplication", name, "-o", "jsonpath={.status.applicationState.state}",
                        check=False).strip()
        if state in ("COMPLETED", "FAILED", "SUBMISSION_FAILED"):
            break
        time.sleep(5)
    wall = round(time.time() - t0, 1)
    status = json.loads(kubectl("get", "sparkapplication", name, "-o", "json"))["status"]
    log = kubectl("logs", f"{name}-driver", check=False)
    OUT.mkdir(parents=True, exist_ok=True)
    (OUT / f"spark-{a.name}-driver.log").write_text(log)
    line = next((l for l in log.splitlines() if l.startswith(("RESULT ", "DATASET "))), None)
    result = {"name": name, "state": state, "submit_to_finish_seconds": wall,
              "executors": a.executors, "executor_cores": a.cores, "executor_memory": a.memory,
              "driver": {"cores": 1, "memory": "1g"}, "conf_overrides": confs,
              "job": json.loads(line.split(" ", 1)[1]) if line else None,
              "status": {k: status.get(k) for k in ("applicationState", "submissionAttempts", "lastSubmissionAttemptTime",
                                                    "terminationTime", "executorState", "sparkApplicationId")}}
    (OUT / f"spark-{a.name}.json").write_text(json.dumps(result, indent=1))
    print(json.dumps({k: v for k, v in result.items() if k != "status"}, indent=1))


if __name__ == "__main__":
    main()
