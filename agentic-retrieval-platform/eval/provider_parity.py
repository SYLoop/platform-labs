#!/usr/bin/env python3
"""Provider-parity eval: run the existing eval harness against each
LLM provider and emit one comparison table.

Reuses eval/run_evals.py unchanged (EVAL_CASES, layer1_metrics, the
Jev layer). For every provider it measures:
  * retrieval hit rate@5 / MRR (provider-independent by construction;
    reported per provider to prove the wiring does not perturb it)
  * generation: per-case answer latency (median / p95), token counts
    from provider usage metadata, deterministic groundedness proxy (the
    platform's own evaluate-node score), answer length
  * Jev groundedness / relevance / completeness when OPENCODE_API_KEY
    is set (otherwise "skipped", same behaviour as run_evals.py)
  * cost note: only when PRICE_<NAME>_IN / PRICE_<NAME>_OUT (USD per 1M
    tokens, e.g. PRICE_BEDROCK_IN) are given; no prices are hardcoded

Modes:
  --mode mock   (default) real adapters over offline network stand-ins
  --mode live   real endpoints; needs the env from docs/runbook-live-providers.md,
                refuses to run (exit 2) when it is missing
Usage:  python eval/provider_parity.py [--providers extractive,bedrock,vertex]
        [--mode mock|live] [--out DIR]
"""
from __future__ import annotations

import argparse
import json
import os
import statistics
import sys
import time
from datetime import datetime, timezone

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

from app import retrieval  # noqa: E402
from app.embedder import HashingEmbedder  # noqa: E402
from app.graph import ExtractiveGenerator, evaluate_node  # noqa: E402
from app.providers import get_generator  # noqa: E402
from app.seed import SAMPLE_DOCS  # noqa: E402
from eval.jev_eval import evaluate_answer  # noqa: E402
from eval.mock_providers import mock_bedrock, mock_vertex  # noqa: E402
from eval.run_evals import EVAL_CASES, TOP_K, layer1_metrics  # noqa: E402

LIVE_ENV = {
    "bedrock": ["LLM_PROVIDER_LIVE_BEDROCK", "BEDROCK_MODEL_ID", "AWS_REGION"],
    "vertex": ["LLM_PROVIDER_LIVE_VERTEX", "VERTEX_PROJECT", "VERTEX_MODEL"],
}


def build(name: str, mode: str):
    if name == "extractive":
        return ExtractiveGenerator()
    if mode == "mock":
        return {"bedrock": mock_bedrock, "vertex": mock_vertex}[name]()
    missing = [v for v in LIVE_ENV[name] if not os.environ.get(v)]
    if missing:
        raise SystemExit(f"live mode for {name} is gated; missing env: {', '.join(missing)} "
                         "(see docs/runbook-live-providers.md)")
    return get_generator(name)


def price_note(name: str, tin: int, tout: int) -> str:
    if name == "extractive":
        return "$0 (no model)"
    pi = os.environ.get(f"PRICE_{name.upper()}_IN")
    po = os.environ.get(f"PRICE_{name.upper()}_OUT")
    if not (pi and po):
        return "n/a (set PRICE_%s_IN/_OUT)" % name.upper()
    return f"${(tin * float(pi) + tout * float(po)) / 1e6:.6f}"


def run_provider(name: str, mode: str) -> dict:
    docs = [retrieval.Doc(**d) for d in SAMPLE_DOCS]
    embedder = HashingEmbedder()
    _, l1 = layer1_metrics(EVAL_CASES, docs)
    gen = build(name, mode)
    lat, ground, lens, jev, tin, tout = [], [], [], [], 0, 0
    for case in EVAL_CASES:
        top = retrieval.hybrid_search_local(case["query"], docs, limit=TOP_K, embedder=embedder)
        t0 = time.perf_counter()
        answer = gen.generate(case["query"], top)
        lat.append((time.perf_counter() - t0) * 1000)
        ground.append(evaluate_node({"answer": answer, "documents": top})["eval_score"])
        lens.append(len(answer.split()))
        usage = getattr(gen, "last_usage", None) or {}
        tin += usage.get("input_tokens") or 0
        tout += usage.get("output_tokens") or 0
        if os.environ.get("OPENCODE_API_KEY", "").strip():
            jev.append(evaluate_answer(case["query"], answer, top,
                                       sub_questions=case.get("sub_questions")))
    ok = [r for r in jev if r.get("status") == "ok"]
    jsum = None
    if ok:
        jsum = {k: sum((r[k]["pass_rate"] or 0) for r in ok) / len(ok)
                for k in ("groundedness", "relevance", "completeness")}
    lat_sorted = sorted(lat)
    return {
        "provider": name, "mode": mode if name != "extractive" else "local",
        "hit_rate": l1["hit_rate"], "mrr": l1["mrr"], "cases": l1["cases"],
        "grounded_proxy": statistics.mean(ground), "avg_answer_words": statistics.mean(lens),
        "latency_ms_median": statistics.median(lat),
        "latency_ms_p95": lat_sorted[min(len(lat) - 1, int(0.95 * len(lat)))],
        "input_tokens": tin, "output_tokens": tout, "cost": price_note(name, tin, tout),
        "jev": jsum if jsum else "skipped (OPENCODE_API_KEY unset)",
    }


def table(rows: list[dict]) -> str:
    h = ("| provider | mode | hit@5 | MRR | grounded (proxy) | Jev g/r/c | latency ms med / p95 "
         "| tokens in/out | cost | avg words |\n|---|---|---|---|---|---|---|---|---|---|\n")
    out = h
    for r in rows:
        j = r["jev"]
        jtxt = (f"{j['groundedness']:.2f}/{j['relevance']:.2f}/{j['completeness']:.2f}"
                if isinstance(j, dict) else "skipped")
        out += (f"| {r['provider']} | {r['mode']} | {r['hit_rate']:.2f} | {r['mrr']:.3f} "
                f"| {r['grounded_proxy']:.3f} | {jtxt} | {r['latency_ms_median']:.2f} / "
                f"{r['latency_ms_p95']:.2f} | {r['input_tokens']}/{r['output_tokens']} "
                f"| {r['cost']} | {r['avg_answer_words']:.1f} |\n")
    return out


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--providers", default="extractive,bedrock,vertex")
    ap.add_argument("--mode", choices=["mock", "live"], default="mock")
    ap.add_argument("--out", default=None, help="directory for parity.json / parity.md")
    a = ap.parse_args()
    rows = [run_provider(p.strip(), a.mode) for p in a.providers.split(",")]
    md = table(rows)
    print(md)
    if a.mode == "mock":
        print("NOTE: mock mode - simulated extractive model behind real adapters; "
              "measures wiring parity, not model quality or live latency/cost.")
    if a.out:
        os.makedirs(a.out, exist_ok=True)
        with open(os.path.join(a.out, "parity.json"), "w") as f:
            json.dump({"ts": datetime.now(timezone.utc).isoformat(), "mode": a.mode,
                       "rows": rows}, f, indent=2)
        with open(os.path.join(a.out, "parity.md"), "w") as f:
            f.write(md)
    # parity assertion: retrieval metrics must be identical across providers
    if len({(r["hit_rate"], r["mrr"]) for r in rows}) != 1:
        print("PARITY FAILURE: retrieval metrics differ across providers", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
