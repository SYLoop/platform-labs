"""Flink scale / exactly-once test harness (runs on the operator's machine).

  backlog  - run the seeded generator as a k8s Job and save its EXPECTED aggregates
  run      - deploy a FlinkDeployment at a given parallelism over a topic, sample the
             source throughput from the Flink REST API until every event is processed,
             optionally kill a TaskManager pod mid-stream, collect checkpoint stats and
             run verify.py (read_committed) against the output topic
  live     - latency phase: job on a fresh topic, verifier following, live generator

Requires kubectl (KUBECONFIG) and docker (verifier runs in the RTDP app image with
kafka resolved to the host gateway). Results are written as JSON under --out-dir.
"""
from __future__ import annotations

import argparse
import json
import os
import statistics
import subprocess
import sys
import tempfile
import time
from pathlib import Path

NS = "rtdp-processing"
IMAGE = os.environ.get("FLINK_JOB_IMAGE", "ghcr.io/yansigit/rtdp-flink-job:dev")
APP_IMAGE = os.environ.get("RTDP_APP_IMAGE", "ghcr.io/yansigit/real-time-data-platform:dev")
HERE = Path(__file__).resolve().parent
JAR_CP = "/opt/flink/usrlib/rtdp-stream.jar:/opt/flink/lib/*"


def sh(*cmd: str, check: bool = True, input: str | None = None) -> str:
    return subprocess.run(cmd, check=check, capture_output=True, text=True, input=input).stdout


def kubectl(*args: str, check: bool = True, input: str | None = None) -> str:
    return sh("kubectl", "-n", NS, *args, check=check, input=input)


def wait_generator(name: str, timeout: int) -> str:
    t0 = time.time()
    while time.time() - t0 < timeout:
        ok = kubectl("get", f"job/{name}", "-o", "jsonpath={.status.succeeded}", check=False).strip()
        bad = kubectl("get", f"job/{name}", "-o", "jsonpath={.status.failed}", check=False).strip()
        if ok == "1":
            return kubectl("logs", f"job/{name}")
        if bad and bad != "0":
            raise RuntimeError("generator failed:\n" + kubectl("logs", f"job/{name}", check=False)[-3000:])
        time.sleep(5)
    raise TimeoutError(name)


def generator_job(name: str, topic: str, partitions: int, events: int, seed: int, step_us: int, start_ms: int,
                  window_s: int = 60) -> str:
    return json.dumps({
        "apiVersion": "batch/v1", "kind": "Job",
        "metadata": {"name": name, "labels": {"app.kubernetes.io/part-of": "real-time-data-platform",
                                              "rtdp/scale-test": "generator"}},
        "spec": {"backoffLimit": 0, "ttlSecondsAfterFinished": 3600, "template": {"spec": {
            "restartPolicy": "Never",
            "containers": [{
                "name": "generator", "image": IMAGE, "imagePullPolicy": "IfNotPresent",
                "command": ["java", "-Xmx768m", "-cp", JAR_CP, "dev.platformlabs.rtdp.stream.ScaleGenerator",
                            "kafka:9092", "http://apicurio:8080", topic, str(partitions), str(events),
                            str(seed), str(step_us), str(start_ms), str(window_s)],
                "resources": {"requests": {"cpu": "1", "memory": "1Gi"}, "limits": {"memory": "1Gi"}},
            }]}}},
    })


def flink_deployment(name: str, parallelism: int, topic: str, output: str, window_s: int,
                     upgrade_mode: str = "stateless") -> str:
    slots = 2
    return json.dumps({
        "apiVersion": "flink.apache.org/v1beta1", "kind": "FlinkDeployment",
        "metadata": {"name": name, "labels": {"rtdp/scale-test": "job"}},
        "spec": {
            "image": IMAGE, "imagePullPolicy": "IfNotPresent", "flinkVersion": "v2_2", "serviceAccount": "flink",
            "flinkConfiguration": {
                "taskmanager.numberOfTaskSlots": str(slots),
                "execution.checkpointing.interval": "10s",
                "execution.checkpointing.mode": "EXACTLY_ONCE",
                "execution.checkpointing.dir": f"s3://rtdp-warehouse/flink/checkpoints/{name}",
                "execution.checkpointing.savepoint-dir": f"s3://rtdp-warehouse/flink/savepoints/{name}",
                "state.backend.type": "hashmap",
                "s3.endpoint": "http://minio:9000", "s3.path.style.access": "true",
                "fs.s3a.endpoint.region": "us-east-1",
                "restart-strategy.type": "fixed-delay",
                "restart-strategy.fixed-delay.attempts": "100",
                "restart-strategy.fixed-delay.delay": "5s",
                "heartbeat.timeout": "20000",
                "metrics.fetcher.update-interval": "1000",
            },
            "podTemplate": {"spec": {"containers": [{"name": "flink-main-container", "env": [
                {"name": "AWS_ACCESS_KEY_ID", "value": "rtdp-pipeline"},
                {"name": "AWS_SECRET_ACCESS_KEY", "valueFrom": {"secretKeyRef": {
                    "name": "rtdp-processing-secrets", "key": "pipeline-s3-secret"}}}]}]}},
            "jobManager": {"resource": {"memory": "1024m", "cpu": 0.5}},
            "taskManager": {"resource": {"memory": "1536m", "cpu": 2}},
            "job": {
                "jarURI": "local:///opt/flink/usrlib/rtdp-stream.jar",
                "entryClass": "dev.platformlabs.rtdp.stream.PaymentWindowJob",
                "args": ["--topics", topic, "--output", output, "--group", name, "--txn-prefix", name,
                         "--job-name", name, "--window-seconds", str(window_s), "--openlineage-url", ""],
                "parallelism": parallelism, "upgradeMode": upgrade_mode, "state": "running",
            },
        },
    })


def rest(dep: str, path: str):
    out = kubectl("exec", f"deploy/{dep}", "-c", "flink-main-container", "--", "curl", "-s", f"localhost:8081{path}",
                  check=False)
    try:
        return json.loads(out)
    except json.JSONDecodeError:
        return None


def wait_job(dep: str, timeout: float = 300) -> tuple[str, str]:
    t0 = time.time()
    while time.time() - t0 < timeout:
        jid = kubectl("get", "flinkdeployment", dep, "-o", "jsonpath={.status.jobStatus.jobId}", check=False).strip()
        st = kubectl("get", "flinkdeployment", dep, "-o", "jsonpath={.status.jobStatus.state}", check=False).strip()
        if jid and st == "RUNNING":
            job = rest(dep, f"/jobs/{jid}")
            if job and all(v["status"] == "RUNNING" for v in job.get("vertices", [])):
                src = next(v["id"] for v in job["vertices"] if v["name"].startswith("Source"))
                return jid, src
        time.sleep(3)
    raise TimeoutError(f"{dep} not running")


def source_count(dep: str, jid: str, vid: str) -> int | None:
    m = rest(dep, f"/jobs/{jid}/vertices/{vid}/subtasks/metrics?get=numRecordsOut&agg=sum")
    try:
        return int(float(m[0]["sum"]))
    except (TypeError, IndexError, KeyError, ValueError):
        return None


def checkpoint_stats(dep: str, jid: str) -> dict:
    cp = rest(dep, f"/jobs/{jid}/checkpoints") or {}
    hist = [h for h in cp.get("history", []) if h.get("status") == "COMPLETED"]
    dur = [h["end_to_end_duration"] for h in hist]
    size = [h.get("checkpointed_size", h.get("state_size", 0)) for h in hist]
    full = [h.get("state_size", 0) for h in hist]
    return {
        "counts": cp.get("counts"),
        "completed_in_history": len(hist),
        "duration_ms": {"p50": statistics.median(dur) if dur else None, "max": max(dur) if dur else None},
        "checkpointed_size_bytes": {"p50": statistics.median(size) if size else None, "max": max(size) if size else None},
        "state_size_bytes": {"p50": statistics.median(full) if full else None, "max": max(full) if full else None},
        "latest_completed_path": ((cp.get("latest") or {}).get("completed") or {}).get("external_path"),
        "latest_restored": (cp.get("latest") or {}).get("restored"),
        "summary": cp.get("summary"),
    }


def verify_cmd(topic: str, expected_dir: Path, expected_name: str, extra: list[str]) -> list[str]:
    return ["sg", "docker", "-c", " ".join([
        "docker", "run", "--rm", "--network", "host", "--add-host", "kafka:172.17.0.1",
        "-v", f"{HERE}:/st", "-v", f"{expected_dir}:/out", "--entrypoint", "python", APP_IMAGE,
        "/st/verify.py", "--topic", topic, "--expected", f"/out/{expected_name}", *extra])]


def verify(topic: str, expected: Path, out: Path, extra: list[str]) -> dict:
    cmd = ["sg", "docker", "-c", " ".join([
        "docker", "run", "--rm", "--network", "host", "--add-host", "kafka:172.17.0.1",
        "-v", f"{HERE}:/st", "-v", f"{out.parent}:/out", "--entrypoint", "python", APP_IMAGE,
        "/st/verify.py", "--topic", topic, "--expected", f"/out/{expected.name}", *extra])]
    r = subprocess.run(cmd, capture_output=True, text=True)
    if r.returncode != 0:
        raise RuntimeError(f"verify failed: {r.stderr[-2000:]}")
    out.write_text(r.stdout)
    return json.loads(r.stdout)


def reset_topic(topic: str) -> None:
    """Delete a previous run's output topic so every run is verified from an empty topic."""
    kt = "docker exec real-time-data-platform-kafka-1 /opt/kafka/bin/kafka-topics.sh --bootstrap-server localhost:9092"
    sh("sg", "docker", "-c", f"{kt} --delete --if-exists --topic {topic}", check=False)
    for _ in range(30):
        if topic not in sh("sg", "docker", "-c", f"{kt} --list", check=False).split():
            return
        time.sleep(1)


def cmd_backlog(a) -> None:
    name = f"scale-gen-{int(time.time())}"
    kubectl("apply", "-f", "-", input=generator_job(name, a.topic, a.partitions, a.events, a.seed, a.step_us,
                                                     a.start_ms))
    logs = wait_generator(name, a.timeout)
    line = next(l for l in logs.splitlines() if l.startswith("EXPECTED "))
    exp = json.loads(line[len("EXPECTED "):])
    out = Path(a.out_dir) / a.expected_name
    out.write_text(json.dumps(exp, indent=1))
    print(json.dumps({k: v for k, v in exp.items() if k != "windows"}))


def group_lag(group: str) -> int | None:
    """Total lag of the job's consumer group (offsets are committed on checkpoint completion)."""
    out = sh("sg", "docker", "-c", "docker exec real-time-data-platform-kafka-1 /opt/kafka/bin/kafka-consumer-groups.sh "
             f"--bootstrap-server localhost:9092 --describe --group {group}", check=False)
    lags = []
    for line in out.splitlines():
        parts = line.split()
        if len(parts) >= 6 and parts[0] == group:
            try:
                lags.append(int(parts[5]))
            except ValueError:
                return None
    return sum(lags) if lags else None


def cmd_run(a) -> None:
    out_dir = Path(a.out_dir)
    exp_path = out_dir / a.expected
    exp = json.loads(exp_path.read_text())
    n = exp["total_count"]
    dep = f"scale-{a.label}"
    output = f"rtdp.agg.scale.{a.label}"
    kubectl("delete", "flinkdeployment", dep, "--ignore-not-found", "--wait=true")
    reset_topic(output)
    t_apply = time.time()
    kubectl("apply", "-f", "-", input=flink_deployment(dep, a.parallelism, a.topic, output, a.window_seconds))
    jid, vid = wait_job(dep)
    t_running = time.time()
    samples, killed, recovered = [], None, None
    t_first = t_done = None
    deadline = time.time() + a.timeout
    while time.time() < deadline:
        c = source_count(dep, jid, vid)
        now = time.time()
        if c is not None:
            samples.append((round(now - t_apply, 2), c))
            if c > 0 and t_first is None:
                t_first = now
            if a.kill_at and killed is None and c >= a.kill_at:
                pods = kubectl("get", "pods", "-l", f"app={dep},component=taskmanager", "-o",
                               "jsonpath={.items[*].metadata.name}").split()
                victim = sorted(pods)[0]
                kubectl("delete", "pod", victim, "--grace-period=0", "--force", check=False)
                killed = {"pod": victim, "at_source_count": c, "t": round(now - t_apply, 2)}
                print("killed", killed, flush=True)
        if killed:
            # after a restart the source counter restarts from the restored offsets, so
            # completion is judged by the committed offsets of the job's consumer group
            if recovered is None and c is not None and c > 0 and now - t_apply > killed["t"] + 1:
                recovered = round(now - t_apply - killed["t"], 2)
            lag = group_lag(dep)
            if lag is not None and lag <= a.partitions_markers:
                t_done = now
                break
            time.sleep(a.sample_seconds)
            continue
        if c is not None and c >= n:
            t_done = now
            break
        time.sleep(a.sample_seconds)
    if t_done is None:
        raise TimeoutError("job did not process all events")
    # sustained rate: best 10 s and median of per-interval rates while running
    rates = []
    for (t1, c1), (t2, c2) in zip(samples, samples[1:]):
        if t2 > t1 and c2 >= c1 and c1 > 0:
            rates.append((c2 - c1) / (t2 - t1))
    (out_dir / f"samples-{a.label}.json").write_text(json.dumps({"samples": samples, "killed": killed,
                                                                "t_first": t_first, "t_done": t_done}))
    time.sleep(25)  # let the final transactions commit (checkpoint interval 10 s)
    cps = checkpoint_stats(dep, jid)
    exceptions = rest(dep, f"/jobs/{jid}/exceptions") or {}
    ver = verify(output, exp_path, out_dir / f"verify-{a.label}.json",
                 ["--idle-seconds", "30"] + (["--uncommitted"] if a.kill_at else []))
    restarts = len((exceptions.get("exceptionHistory") or {}).get("entries", []))
    result = {
        "label": a.label, "parallelism": a.parallelism, "input_topic": a.topic, "output_topic": output,
        "events": n, "job_id": jid, "taskmanagers": -(-a.parallelism // 2), "slots_per_tm": 2,
        # conservative: timed from the moment every vertex reported RUNNING
        "drain_seconds": round(t_done - t_running, 2),
        "throughput_events_per_sec": round(n / (t_done - t_running)),
        "drain_seconds_from_first_record": round(t_done - t_first, 2),
        "interval_rate_p50": round(statistics.median(rates)) if rates else None,
        "interval_rate_max": round(max(rates)) if rates else None,
        "killed": killed, "job_restarts": restarts, "seconds_until_source_reports_again_after_kill": recovered,
        "checkpoints": cps, "verify": {k: v for k, v in ver.items() if k != "examples"},
        "samples": samples,
    }
    (out_dir / f"run-{a.label}.json").write_text(json.dumps(result, indent=1))
    print(json.dumps({k: v for k, v in result.items() if k not in ("samples", "checkpoints")}, indent=1))
    print(json.dumps({k: v for k, v in cps.items() if k != "summary"}))
    if not a.keep:
        kubectl("delete", "flinkdeployment", dep, "--wait=true")


def cmd_live(a) -> None:
    out_dir = Path(a.out_dir)
    dep = f"scale-{a.label}"
    topic = f"rtdp.scale.live.{a.label}"
    output = f"rtdp.agg.scale.{a.label}"
    kubectl("delete", "flinkdeployment", dep, "--ignore-not-found", "--wait=true")
    reset_topic(output)
    reset_topic(topic)
    # create the input topic first so the job's source sees all partitions
    sh("sg", "docker", "-c", f"docker exec real-time-data-platform-kafka-1 /opt/kafka/bin/kafka-topics.sh "
       f"--bootstrap-server localhost:9092 --create --if-not-exists --topic {topic} --partitions {a.partitions}")
    kubectl("apply", "-f", "-", input=flink_deployment(dep, a.parallelism, topic, output, a.window_seconds))
    jid, _ = wait_job(dep)
    time.sleep(15)
    step_us = int(1_000_000 / a.rate)
    # The expected file is only known after generation, so the concurrent verifier gets a
    # placeholder with the expected total and is re-scored against the real file afterwards.
    exp_path = out_dir / f"expected-{a.label}.json"
    exp_path.write_text(json.dumps({"windows": {}, "total_count": a.events, "total_cents": 0}))
    live_out = out_dir / f"verify-{a.label}-live.json"
    follower = subprocess.Popen(verify_cmd(output, out_dir, exp_path.name, ["--follow", "--idle-seconds", "120"]),
                                stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
    time.sleep(10)  # verifier connected and polling before the first event
    name = f"scale-live-{int(time.time())}"
    kubectl("apply", "-f", "-", input=generator_job(name, topic, a.partitions, a.events, a.seed, step_us, 0,
                                                     a.window_seconds))
    logs = wait_generator(name, a.timeout)
    exp = json.loads(next(l for l in logs.splitlines() if l.startswith("EXPECTED "))[len("EXPECTED "):])
    stdout, stderr = follower.communicate(timeout=600)
    if follower.returncode != 0:
        raise RuntimeError(stderr[-2000:])
    live_out.write_text(stdout)
    live = json.loads(stdout)
    exp_path.write_text(json.dumps(exp, indent=1))
    ver = verify(output, exp_path, out_dir / f"verify-{a.label}.json", ["--idle-seconds", "30"])
    ver["latency_visible_after_window_close_ms"] = live["latency_visible_after_window_close_ms"]
    ver["latency_measured_by"] = "concurrent read_committed consumer (verify-%s-live.json)" % a.label
    cps = checkpoint_stats(dep, jid)
    result = {"label": a.label, "parallelism": a.parallelism, "rate_events_per_sec": a.rate, "events": a.events,
              "generator_measured_rate": exp.get("produce_events_per_sec"), "window_seconds": a.window_seconds,
              "job_id": jid, "checkpoints": cps, "verify": {k: v for k, v in ver.items() if k != "examples"}}
    (out_dir / f"live-{a.label}.json").write_text(json.dumps(result, indent=1))
    print(json.dumps(result["verify"], indent=1))
    print(json.dumps({k: v for k, v in cps.items() if k != "summary"}))
    kubectl("delete", "flinkdeployment", dep, "--wait=true")


def cmd_savepoint(a) -> None:
    """Savepoint/restore under load: live generator running, the job is suspended with a
    savepoint (upgradeMode savepoint), resumed from it, and the output verified."""
    out_dir = Path(a.out_dir)
    dep = f"scale-{a.label}"
    topic = f"rtdp.scale.live.{a.label}"
    output = f"rtdp.agg.scale.{a.label}"
    kubectl("delete", "flinkdeployment", dep, "--ignore-not-found", "--wait=true")
    reset_topic(output)
    reset_topic(topic)
    sh("sg", "docker", "-c", f"docker exec real-time-data-platform-kafka-1 /opt/kafka/bin/kafka-topics.sh "
       f"--bootstrap-server localhost:9092 --create --if-not-exists --topic {topic} --partitions {a.partitions}")
    kubectl("apply", "-f", "-", input=flink_deployment(dep, a.parallelism, topic, output, a.window_seconds,
                                                       "savepoint"))
    jid1, _ = wait_job(dep)
    step_us = int(1_000_000 / a.rate)
    name = f"scale-sp-{int(time.time())}"
    kubectl("apply", "-f", "-", input=generator_job(name, topic, a.partitions, a.events, a.seed, step_us, 0,
                                                     a.window_seconds))
    time.sleep(a.suspend_after)
    t_suspend = time.time()
    kubectl("patch", "flinkdeployment", dep, "--type", "merge", "-p", '{"spec":{"job":{"state":"suspended"}}}')
    sp_path = ""
    while time.time() - t_suspend < 300:
        st = json.loads(kubectl("get", "flinkdeployment", dep, "-o", "json"))["status"]
        sp_path = (((st.get("jobStatus") or {}).get("upgradeSavepointPath"))
                   or st.get("jobStatus", {}).get("savepointInfo", {}).get("lastSavepoint", {}).get("location", ""))
        if st.get("lifecycleState") == "SUSPENDED":
            break
        time.sleep(3)
    t_suspended = time.time()
    status_suspended = json.loads(kubectl("get", "flinkdeployment", dep, "-o", "json"))["status"]
    time.sleep(a.suspended_seconds)  # events keep arriving while the job is down
    t_resume = time.time()
    kubectl("patch", "flinkdeployment", dep, "--type", "merge", "-p", '{"spec":{"job":{"state":"running"}}}')
    jid2, _ = wait_job(dep)
    t_running = time.time()
    logs = wait_generator(name, a.timeout)
    exp = json.loads(next(l for l in logs.splitlines() if l.startswith("EXPECTED "))[len("EXPECTED "):])
    exp_path = out_dir / f"expected-{a.label}.json"
    exp_path.write_text(json.dumps(exp, indent=1))
    time.sleep(30)
    ver = verify(output, exp_path, out_dir / f"verify-{a.label}.json", ["--idle-seconds", "45", "--uncommitted"])
    cps = checkpoint_stats(dep, jid2)
    result = {"label": a.label, "parallelism": a.parallelism, "events": a.events, "rate_events_per_sec": a.rate,
              "job_id_before": jid1, "job_id_after": jid2,
              "savepoint_path": sp_path, "suspend_to_suspended_seconds": round(t_suspended - t_suspend, 2),
              "resume_to_running_seconds": round(t_running - t_resume, 2),
              "status_when_suspended": {k: status_suspended.get(k) for k in ("lifecycleState", "jobStatus")},
              "restored_checkpoint": cps.get("latest_restored"),
              "verify": {k: v for k, v in ver.items() if k != "examples"}}
    (out_dir / f"savepoint-{a.label}.json").write_text(json.dumps(result, indent=1))
    print(json.dumps({k: v for k, v in result.items() if k != "status_when_suspended"}, indent=1))
    kubectl("delete", "flinkdeployment", dep, "--wait=true")


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--out-dir", default=str(HERE.parents[1] / "docs" / "evidence" / "stream-processing"))
    sub = ap.add_subparsers(dest="cmd", required=True)
    b = sub.add_parser("backlog")
    b.add_argument("--topic", default="rtdp.scale.payments")
    b.add_argument("--partitions", type=int, default=4)
    b.add_argument("--events", type=int, default=10_000_000)
    b.add_argument("--seed", type=int, default=20261205)
    b.add_argument("--step-us", type=int, default=100)
    b.add_argument("--start-ms", type=int, default=1796083200000)  # 2026-12-01T00:00:00Z
    b.add_argument("--expected-name", default="expected-backlog.json")
    b.add_argument("--timeout", type=int, default=1800)
    r = sub.add_parser("run")
    r.add_argument("--label", required=True)
    r.add_argument("--parallelism", type=int, required=True)
    r.add_argument("--topic", default="rtdp.scale.payments")
    r.add_argument("--expected", default="expected-backlog.json")
    r.add_argument("--window-seconds", type=int, default=60)
    r.add_argument("--kill-at", type=int, default=0, help="kill a TaskManager when the source count reaches this")
    r.add_argument("--sample-seconds", type=float, default=2.0)
    r.add_argument("--partitions-markers", type=int, default=0,
                   help="lag tolerated at completion in kill mode (0: every record incl. markers committed)")
    r.add_argument("--timeout", type=int, default=3600)
    r.add_argument("--keep", action="store_true")
    lv = sub.add_parser("live")
    lv.add_argument("--label", required=True)
    lv.add_argument("--parallelism", type=int, required=True)
    lv.add_argument("--partitions", type=int, default=4)
    lv.add_argument("--rate", type=int, default=5000)
    lv.add_argument("--events", type=int, default=600_000)
    lv.add_argument("--seed", type=int, default=7)
    lv.add_argument("--window-seconds", type=int, default=10)
    lv.add_argument("--timeout", type=int, default=1200)
    sp = sub.add_parser("savepoint")
    sp.add_argument("--label", default="savepoint")
    sp.add_argument("--parallelism", type=int, default=2)
    sp.add_argument("--partitions", type=int, default=4)
    sp.add_argument("--rate", type=int, default=5000)
    sp.add_argument("--events", type=int, default=900_000)
    sp.add_argument("--seed", type=int, default=11)
    sp.add_argument("--window-seconds", type=int, default=10)
    sp.add_argument("--suspend-after", type=int, default=60)
    sp.add_argument("--suspended-seconds", type=int, default=20)
    sp.add_argument("--timeout", type=int, default=1200)
    a = ap.parse_args()
    Path(a.out_dir).mkdir(parents=True, exist_ok=True)
    {"backlog": cmd_backlog, "run": cmd_run, "live": cmd_live, "savepoint": cmd_savepoint}[a.cmd](a)


if __name__ == "__main__":
    main()
