"""Exactly-once verifier for the Flink window job's output topic.

Reads the output topic from the beginning with isolation.level=read_committed (what a
downstream consumer sees) and compares it with the generator's EXPECTED aggregates:

  * duplicates: the same (window, method, status, firing) pane visible more than once
  * losses / mismatches: final pane per (window, method, status) vs expected count and sum
  * latency: receipt time - window_end (result visible downstream after window close),
             emitted_ms - window_end (pane fired inside Flink, before the commit)

With --uncommitted the same topic is also read with read_uncommitted, which shows
records written by transactions that were aborted (e.g. after a TaskManager kill).

Usage: python verify.py --bootstrap kafka:9092 --topic T --expected expected.json
       [--idle-seconds 60] [--uncommitted] [--out report.json]
"""
from __future__ import annotations

import argparse
import json
import statistics
import time
import uuid

from confluent_kafka import Consumer, TopicPartition


def read(bootstrap: str, topic: str, isolation: str, expected_total: int, idle: float, follow: bool):
    c = Consumer({
        "bootstrap.servers": bootstrap,
        "group.id": f"verify-{uuid.uuid4()}",
        "auto.offset.reset": "earliest",
        "enable.auto.commit": False,
        "isolation.level": isolation,
    })
    md = c.list_topics(topic, timeout=10).topics[topic]
    c.assign([TopicPartition(topic, p, 0) for p in md.partitions])
    records, final = [], {}
    last = time.time()
    while True:
        msg = c.poll(0.5)
        now = time.time()
        if msg is None:
            done = sum(v["count"] for v in final.values()) >= expected_total and not follow
            if done or now - last > idle:
                break
            continue
        if msg.error():
            continue
        last = now
        v = json.loads(msg.value())
        v["received_ms"] = int(now * 1000)
        records.append(v)
        key = (v["window_start"], v["method"], v["status"])
        if key not in final or v["firing"] >= final[key]["firing"]:
            final[key] = v
        if follow and sum(x["count"] for x in final.values()) >= expected_total:
            break
    c.close()
    return records, final


def pct(xs, q):
    if not xs:
        return None
    xs = sorted(xs)
    return xs[min(len(xs) - 1, int(round(q * (len(xs) - 1))))]


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--bootstrap", default="kafka:9092")
    ap.add_argument("--topic", required=True)
    ap.add_argument("--expected", required=True)
    ap.add_argument("--idle-seconds", type=float, default=60)
    ap.add_argument("--follow", action="store_true", help="stop as soon as all expected events are visible")
    ap.add_argument("--uncommitted", action="store_true")
    ap.add_argument("--out")
    a = ap.parse_args()

    exp = json.load(open(a.expected))
    expected = {tuple([int(k.split("|")[0])] + k.split("|")[1:]): v for k, v in exp["windows"].items()}
    records, final = read(a.bootstrap, a.topic, "read_committed", exp["total_count"], a.idle_seconds, a.follow)

    seen, dups = set(), []
    for r in records:
        pk = (r["window_start"], r["method"], r["status"], r["firing"])
        if pk in seen:
            dups.append(r)
        seen.add(pk)
    missing = [list(k) for k in expected if k not in final]
    extra = [list(k) for k in final if k not in expected]
    mismatch = [{"key": list(k), "expected": expected[k], "got": [final[k]["count"], final[k]["amount_cents"]]}
                for k in expected if k in final and [final[k]["count"], final[k]["amount_cents"]] != expected[k]]
    got_count = sum(v["count"] for v in final.values())
    got_cents = sum(v["amount_cents"] for v in final.values())
    visible = [r["received_ms"] - r["window_end"] for r in records]
    fired = [r["emitted_ms"] - r["window_end"] for r in records]
    report = {
        "topic": a.topic,
        "isolation": "read_committed",
        "records": len(records),
        "panes_expected": len(expected),
        "panes_final": len(final),
        "late_refirings": sum(1 for r in records if r["firing"] > 1),
        "duplicates": len(dups),
        "missing_panes": len(missing),
        "extra_panes": len(extra),
        "mismatched_panes": len(mismatch),
        "expected_events": exp["total_count"],
        "counted_events": got_count,
        "lost_events": exp["total_count"] - got_count,
        "expected_cents": exp["total_cents"],
        "counted_cents": got_cents,
        "latency_visible_after_window_close_ms": {
            "p50": pct(visible, 0.5), "p95": pct(visible, 0.95), "max": max(visible) if visible else None},
        "latency_fired_after_window_close_ms": {
            "p50": pct(fired, 0.5), "p95": pct(fired, 0.95), "max": max(fired) if fired else None},
        "exactly_once_ok": not dups and not missing and not extra and not mismatch
                           and got_count == exp["total_count"] and got_cents == exp["total_cents"],
        "examples": {"duplicates": dups[:3], "missing": missing[:3], "mismatch": mismatch[:3]},
    }
    if a.uncommitted:
        unc, _ = read(a.bootstrap, a.topic, "read_uncommitted", 10**18, 15, False)
        pks = [(r["window_start"], r["method"], r["status"], r["firing"]) for r in unc]
        report["read_uncommitted_records"] = len(unc)
        report["read_uncommitted_duplicate_panes"] = len(pks) - len(set(pks))
    print(json.dumps(report, indent=2))
    if a.out:
        with open(a.out, "w") as f:
            json.dump(report, f, indent=2)


if __name__ == "__main__":
    main()
