"""Export the lineage of one warehouse column from Marquez, hop by hop.

    python -m dataplatform.lineage_export --dataset warehouse.marts.mart_daily_revenue --field currency \
        --out docs/evidence/lineage

Column hops come from each dataset's columnLineage facet in Marquez
(dbt-ol for dbt models; this project's sink/registration jobs for
lake/raw). Where a dataset has no column facet (the Kafka topic: Debezium
reports dataset-level lineage only), the export follows the producing job
from Marquez's lineage graph to its input datasets. Writes <out>.json
(raw API extracts) and <out>.md (chain + Mermaid diagram).
"""
from __future__ import annotations

import argparse
import json
import sys
import urllib.parse
from datetime import datetime, timezone

import requests

from dataplatform import lineage
from dataplatform.config import settings


def _q(s: str) -> str:
    return urllib.parse.quote(s, safe="")


def get_dataset(base: str, ns: str, name: str) -> dict:
    r = requests.get(f"{base}/api/v1/namespaces/{_q(ns)}/datasets/{_q(name)}", timeout=10)
    r.raise_for_status()
    return r.json()


def producing_job(base: str, ns: str, name: str) -> dict | None:
    r = requests.get(f"{base}/api/v1/lineage", params={"nodeId": f"dataset:{ns}:{name}", "depth": 1}, timeout=10)
    r.raise_for_status()
    for node in r.json()["graph"]:
        if node["type"] == "JOB":
            outs = [(o["namespace"], o["name"]) for o in node["data"].get("outputs", [])]
            if (ns, name) in outs:
                return node["data"]
    return None


def trace(base: str, ns: str, name: str, field: str) -> list[dict]:
    hops, frontier, seen = [], [(ns, name, field)], set()
    while frontier:
        ns, name, field = frontier.pop(0)
        if (ns, name, field) in seen:
            continue
        seen.add((ns, name, field))
        ds = get_dataset(base, ns, name)
        col = next((c for c in (ds.get("columnLineage") or []) if c["name"] == field), None)
        if col:
            inputs = sorted({(i["namespace"], i["dataset"], i["field"]) for i in col["inputFields"]})
            hops.append({"dataset": f"{ns}:{name}", "field": field, "via": "columnLineage facet",
                         "inputs": [{"dataset": f"{a}:{b}", "field": c} for a, b, c in inputs]})
            frontier.extend(inputs)
            continue
        job = producing_job(base, ns, name)
        if job:
            ins = [(i["namespace"], i["name"]) for i in job.get("inputs", [])]
            # A job without a column facet (dbt `select * exclude`, Debezium) passes
            # the column through by name: follow inputs that carry the same field,
            # or, for Debezium, the source table that the topic is named after.
            picked = []
            for a, b in ins:
                fields = {f["name"] for f in get_dataset(base, a, b).get("fields", [])}
                if field in fields or b.split(".")[-1] == name.split(".")[-1]:
                    picked.append((a, b))
            hops.append({"dataset": f"{ns}:{name}", "field": field,
                         "via": f"job {job['namespace']}:{job['name']} (column passed through by name)",
                         "inputs": [{"dataset": f"{a}:{b}", "field": field} for a, b in picked]})
            frontier.extend((a, b, field) for a, b in picked)
        else:
            hops.append({"dataset": f"{ns}:{name}", "field": field, "via": "source (no upstream job)", "inputs": []})
    return hops


def mermaid(hops: list[dict]) -> str:
    ids, lines = {}, ["flowchart RL"]

    def nid(label):
        if label not in ids:
            ids[label] = f"n{len(ids)}"
            lines.append(f'  {ids[label]}["{label}"]')
        return ids[label]

    for h in hops:
        me = nid(f"{h['dataset']}.{h['field']}" if h["field"] else h["dataset"])
        for i in h["inputs"]:
            src = nid(f"{i['dataset']}.{i['field']}" if i["field"] else i["dataset"])
            lines.append(f"  {me} --> {src}")
    return "\n".join(lines)


def main(argv=None) -> int:
    s = settings()
    p = argparse.ArgumentParser()
    p.add_argument("--dataset", default="warehouse.marts.mart_daily_revenue")
    p.add_argument("--field", default="currency")
    p.add_argument("--namespace", default=None)
    p.add_argument("--out", default="/tmp/lineage")
    a = p.parse_args(argv)
    ns = a.namespace or lineage.warehouse_ns(s)
    base = s.openlineage_url.rstrip("/")
    hops = trace(base, ns, a.dataset, a.field)
    doc = {"exported_at": datetime.now(timezone.utc).isoformat(), "marquez": base,
           "start": {"dataset": f"{ns}:{a.dataset}", "field": a.field}, "hops": hops}
    with open(a.out + ".json", "w") as f:
        json.dump(doc, f, indent=2)
    md = [f"# Column lineage: `{a.dataset}.{a.field}`", "",
          f"Exported from Marquez ({base}) at {doc['exported_at']}.", "", "| Dataset.field | Derived via | From |",
          "|---|---|---|"]
    for h in hops:
        frm = "<br>".join(f"`{i['dataset']}`" + (f" `.{i['field']}`" if i["field"] else "") for i in h["inputs"])
        md.append(f"| `{h['dataset']}` `.{h['field']}` | {h['via']} | {frm or '—'} |")
    md += ["", "```mermaid", mermaid(hops), "```", ""]
    with open(a.out + ".md", "w") as f:
        f.write("\n".join(md))
    print("\n".join(md))
    return 0


if __name__ == "__main__":
    sys.exit(main())
