#!/usr/bin/env python3
"""Two-layer evaluation harness for the Agentic Retrieval Platform.

Layer 1 (deterministic, always runs): hit rate and MRR of the hybrid
retriever against judged relevant documents in EVAL_CASES, computed on
the offline local path so no database or network is needed.

Layer 2 (Jev, eval/jev_eval.py): for each case, the extractive
generator answers from the retrieved context and jev-1.14 verifies the
answer claim by claim (groundedness / relevance / completeness).
Skipped cleanly when OPENCODE_API_KEY is unset.

Live traced mode (--live, WP3b): every case also runs through the full
graph (run_rag) with the configured LLM_PROVIDER, and the case's scores
(hit@5, reciprocal rank, the graph's groundedness proxy, and Jev
groundedness when layer 2 runs) are attached to that session's trace as
gen_ai.evaluation.result events on an `evaluate rag-eval` child span, and
exported as the gen_ai.evaluation.score metric. Needs
OTEL_EXPORTER_OTLP_ENDPOINT for export (otherwise spans are no-ops).

Usage:
    python eval/run_evals.py            # from the agentic-retrieval-platform directory
    python eval/run_evals.py --live     # + traced end-to-end run per case
Results are printed and appended as one JSON line to eval/results.jsonl.
"""
from __future__ import annotations

import json
import os
import sys
from datetime import datetime, timezone

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

from app import retrieval, telemetry  # noqa: E402
from app.embedder import HashingEmbedder  # noqa: E402
from app.graph import ExtractiveGenerator  # noqa: E402
from app.seed import SAMPLE_DOCS  # noqa: E402
from eval.jev_eval import evaluate_answer  # noqa: E402

RESULTS_PATH = os.path.join(os.path.dirname(os.path.abspath(__file__)), "results.jsonl")
TOP_K = 5

EVAL_CASES: list[dict] = [
    {
        "query": "How do canary rollouts reduce deployment risk?",
        "relevant_ids": [2],
        "sub_questions": [
            "How is traffic shifted during a canary rollout?",
            "What happens when an analysis check fails?",
        ],
    },
    {
        "query": "How does pgvector store embeddings and search them?",
        "relevant_ids": [4],
        "sub_questions": [
            "Which distance operator does pgvector use?",
            "Which index types speed up vector search?",
        ],
    },
    {
        "query": "What is hybrid retrieval and how are results merged?",
        "relevant_ids": [7],
        "sub_questions": [
            "What do dense and lexical search each capture?",
            "How are the two rankings combined?",
        ],
    },
    {
        "query": "How does Argo CD keep cluster state in sync with Git?",
        "relevant_ids": [1],
        "sub_questions": ["What does Argo CD do when live state drifts from Git?"],
    },
    {
        "query": "What can Redis be used for besides caching?",
        "relevant_ids": [6],
        "sub_questions": [
            "How does the cache aside pattern work?",
            "Name another Redis use such as locks or pub/sub.",
        ],
    },
    {
        "query": "How is a RAG system evaluated?",
        "relevant_ids": [9],
        "sub_questions": [
            "Which metrics measure retrieval quality?",
            "What does groundedness mean for an answer?",
        ],
    },
]


def layer1_metrics(cases: list[dict], docs: list[retrieval.Doc]) -> tuple[list[dict], dict]:
    embedder = HashingEmbedder()
    per_case = []
    hits = 0
    rr_sum = 0.0
    for case in cases:
        ranked = retrieval.hybrid_search_local(
            case["query"], docs, limit=len(docs), embedder=embedder
        )
        ranked_ids = [r["id"] for r in ranked]
        relevant = set(case["relevant_ids"])
        first = next(
            (i for i, doc_id in enumerate(ranked_ids, start=1) if doc_id in relevant),
            None,
        )
        hit = first is not None and first <= TOP_K
        hits += 1 if hit else 0
        rr_sum += (1.0 / first) if first else 0.0
        per_case.append(
            {
                "query": case["query"],
                "ranked_ids": ranked_ids,
                "first_relevant_rank": first,
                "hit_at_k": hit,
            }
        )
    n = len(cases)
    summary = {"hit_rate": hits / n, "mrr": rr_sum / n, "cases": n, "top_k": TOP_K}
    return per_case, summary


def live_traced(cases: list[dict], layer1_rows: list[dict], run_jev: bool) -> list[dict]:
    """Run each case end to end and attach its scores to the case's trace."""
    from app.graph import run_rag

    out = []
    stamp = datetime.now(timezone.utc).strftime("%Y%m%dT%H%M%S")
    for i, (case, l1) in enumerate(zip(cases, layer1_rows)):
        res = run_rag(case["query"], session_id=f"eval-{stamp}-{i}", user_id="eval-harness")
        row = {"query": case["query"], "trace_id": res["trace_id"], "session_id": res["session_id"],
               "groundedness_proxy": res["eval_score"], "usage": res["usage"]}
        rr = 1.0 / l1["first_relevant_rank"] if l1["first_relevant_rank"] else 0.0
        if res["trace_id"] and res["span_id"]:
            with telemetry.evaluation_span(res["trace_id"], res["span_id"]) as span:
                span.set_attribute("gen_ai.conversation.id", res["session_id"])
                telemetry.record_evaluation(span, "retrieval_hit_at_5", 1.0 if l1["hit_at_k"] else 0.0,
                                            source="eval-harness")
                telemetry.record_evaluation(span, "retrieval_reciprocal_rank", rr, source="eval-harness")
                if run_jev:
                    jev = evaluate_answer(case["query"], res["answer"], res["documents"],
                                          sub_questions=case.get("sub_questions"))
                    row["jev_status"] = jev["status"]
                    if jev["status"] == "ok":
                        g = jev["groundedness"]["pass_rate"]
                        row["jev_groundedness"] = g
                        telemetry.record_evaluation(span, "jev_groundedness", g, source="eval-harness",
                                                    label="pass" if g >= 0.8 else "fail")
        out.append(row)
        print(f"  trace={res['trace_id']} grounded_proxy={res['eval_score']} "
              f"tokens={res['usage']['input_tokens']}+{res['usage']['output_tokens']} "
              f"cost=${res['usage']['cost_usd']} :: {case['query']}")
    return out


def main() -> int:
    live = "--live" in sys.argv[1:]
    if live:
        telemetry.configure()
    docs = [retrieval.Doc(**d) for d in SAMPLE_DOCS]
    embedder = HashingEmbedder()
    generator = ExtractiveGenerator()

    per_case, summary = layer1_metrics(EVAL_CASES, docs)
    print(f"Layer 1 (deterministic): hit_rate@{TOP_K}={summary['hit_rate']:.2f} "
          f"MRR={summary['mrr']:.3f} over {summary['cases']} cases")
    for row in per_case:
        print(f"  rank1={row['ranked_ids'][:3]} first_relevant={row['first_relevant_rank']} "
              f":: {row['query']}")

    jev_results = []
    if not os.environ.get("OPENCODE_API_KEY", "").strip():
        print("Layer 2 (Jev): SKIPPED - OPENCODE_API_KEY not set "
              "(deterministic layer still ran).")
    else:
        print("Layer 2 (Jev): verifying answers claim by claim...")
        for case in EVAL_CASES:
            top = retrieval.hybrid_search_local(
                case["query"], docs, limit=TOP_K, embedder=embedder
            )
            answer = generator.generate(case["query"], top)
            res = evaluate_answer(
                case["query"], answer, top, sub_questions=case.get("sub_questions")
            )
            jev_results.append({"query": case["query"], **res})
            if res["status"] == "ok":
                print(f"  grounded={res['groundedness']['pass_rate']:.2f} "
                      f"relevant={res['relevance']['pass_rate']} "
                      f"complete={res['completeness']['pass_rate']} :: {case['query']}")
            else:
                print(f"  {res['status']}: {res.get('reason', '')} :: {case['query']}")

    ok = [r for r in jev_results if r.get("status") == "ok"]
    jev_summary = None
    if ok:
        jev_summary = {
            "cases": len(ok),
            "groundedness_pass_rate": sum(r["groundedness"]["pass_rate"] for r in ok) / len(ok),
            "relevance_pass_rate": sum(
                r["relevance"]["pass_rate"] or 0 for r in ok) / len(ok),
            "completeness_pass_rate": sum(
                r["completeness"]["pass_rate"] or 0 for r in ok) / len(ok),
        }
        print(f"Layer 2 summary: {json.dumps(jev_summary, indent=2)}")

    live_rows = None
    if live:
        print("Live traced run (scores attached to each session trace):")
        live_rows = live_traced(EVAL_CASES, per_case, run_jev=bool(os.environ.get("OPENCODE_API_KEY", "").strip()))
        telemetry.shutdown()

    record = {
        "ts": datetime.now(timezone.utc).isoformat(),
        "live_traced": live_rows,
        "layer1": summary,
        "layer1_cases": per_case,
        "layer2_summary": jev_summary,
        "layer2_cases": jev_results,
    }
    with open(RESULTS_PATH, "a", encoding="utf-8") as f:
        f.write(json.dumps(record, ensure_ascii=False) + "\n")
    print(f"results appended to {RESULTS_PATH}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
