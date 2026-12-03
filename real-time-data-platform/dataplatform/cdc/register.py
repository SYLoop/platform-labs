"""Register (or update) the Debezium connector from connectors/*.json and
wait until it and its task are RUNNING. Idempotent: PUT /config."""
from __future__ import annotations

import json
import os
import sys
import time
from pathlib import Path

import requests

CONNECT_URL = os.environ.get("CONNECT_URL", "http://connect:8083")
CONNECTOR_DIR = Path(os.environ.get("CONNECTOR_DIR", "/app/connectors"))


def wait_connect(timeout: float = 300) -> None:
    deadline = time.monotonic() + timeout
    while True:
        try:
            if requests.get(f"{CONNECT_URL}/connectors", timeout=3).ok:
                return
        except requests.RequestException:
            pass
        if time.monotonic() > deadline:
            raise TimeoutError("Kafka Connect not reachable")
        time.sleep(2)


def register(path: Path, timeout: float = 120) -> dict:
    spec = json.loads(path.read_text())
    name = spec["name"]
    r = requests.put(f"{CONNECT_URL}/connectors/{name}/config", json=spec["config"], timeout=30)
    r.raise_for_status()
    deadline = time.monotonic() + timeout
    while True:
        st = requests.get(f"{CONNECT_URL}/connectors/{name}/status", timeout=10).json()
        tasks = st.get("tasks", [])
        if st.get("connector", {}).get("state") == "RUNNING" and tasks and all(t["state"] == "RUNNING" for t in tasks):
            return st
        failed = [t for t in tasks if t["state"] == "FAILED"]
        if failed or time.monotonic() > deadline:
            raise RuntimeError(json.dumps(st)[:4000])
        time.sleep(2)


def main() -> int:
    wait_connect()
    for path in sorted(CONNECTOR_DIR.glob("*.json")):
        st = register(path)
        print(f"{st['name']}: connector {st['connector']['state']}, tasks "
              + ", ".join(t["state"] for t in st["tasks"]))
    return 0


if __name__ == "__main__":
    sys.exit(main())
