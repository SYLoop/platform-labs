"""LangGraph orchestration: retrieve -> generate -> evaluate.

The evaluate node scores how well the generated answer is grounded in
the retrieved context. If the score is too low and one retry remains,
a conditional edge loops back to retrieve (which re-runs the hybrid
search); otherwise the graph ends. Generation goes through the
`Generator` interface: the default `ExtractiveGenerator` composes an
answer from retrieved sentences with no external model, and a real LLM
generator can be dropped in behind the same method.
"""
from __future__ import annotations

import logging
import re
from typing import Any, TypedDict

from langgraph.graph import END, START, StateGraph

from . import db, retrieval
from .embedder import HashingEmbedder, tokenize
from .seed import SAMPLE_DOCS

log = logging.getLogger(__name__)

GROUNDING_THRESHOLD = 0.15
MAX_ATTEMPTS = 2


class RagState(TypedDict, total=False):
    question: str
    documents: list[dict]
    answer: str
    eval_score: float
    eval_notes: str
    attempts: int
    retrieval_backend: str


# ---------------------------------------------------------------- generate
class Generator:
    """Interface for answer generation. Implementations receive the
    question plus the retrieved documents and return answer text."""

    def generate(self, question: str, documents: list[dict]) -> str:
        raise NotImplementedError


class ExtractiveGenerator(Generator):
    """Stub generator: picks the retrieved sentences most relevant to
    the question and concatenates them. Deterministic and dependency
    free; swap for an LLM-backed Generator in production."""

    def generate(self, question: str, documents: list[dict]) -> str:
        if not documents:
            return "No relevant documents were retrieved for this question."
        q_terms = set(tokenize(question))
        scored: list[tuple[float, str]] = []
        for doc in documents:
            for sent in re.split(r"(?<=[.!?])\s+", doc["content"]):
                sent = sent.strip()
                if len(sent) < 25:
                    continue
                overlap = len(q_terms & set(tokenize(sent)))
                scored.append((overlap, sent))
        scored.sort(key=lambda p: p[0], reverse=True)
        top = [s for score, s in scored if score > 0][:3]
        if not top:
            top = [re.split(r"(?<=[.!?])\s+", documents[0]["content"])[0].strip()]
        return " ".join(top)


# ---------------------------------------------------------------- nodes
_embedder = HashingEmbedder()
_generator: Generator | None = None


def get_generator() -> Generator:
    """Generator selected by LLM_PROVIDER (default: extractive). Built
    lazily because app.providers imports this module."""
    global _generator
    if _generator is None:
        from .providers import get_generator as _select
        _generator = _select()
    return _generator


def set_generator(gen: Generator | None) -> None:
    global _generator
    _generator = gen
_local_docs = [retrieval.Doc(**d) for d in SAMPLE_DOCS]


def retrieve_node(state: RagState) -> RagState:
    question = state["question"]
    try:
        with db.connect() as conn:
            docs = retrieval.hybrid_search(conn, question, limit=5, embedder=_embedder)
        backend = "postgres"
    except Exception:
        docs = retrieval.hybrid_search_local(question, _local_docs, limit=5, embedder=_embedder)
        backend = "local-fallback"
    return {
        "documents": docs,
        "attempts": state.get("attempts", 0) + 1,
        "retrieval_backend": backend,
    }


def generate_node(state: RagState) -> RagState:
    docs = state.get("documents", [])
    try:
        answer = get_generator().generate(state["question"], docs)
    except Exception as exc:  # provider outage must not take the API down
        if type(exc).__name__ != "ProviderError":
            raise
        log.warning("generator failed (%s); falling back to extractive", exc)
        answer = ExtractiveGenerator().generate(state["question"], docs)
    return {"answer": answer}


def evaluate_node(state: RagState) -> RagState:
    """Groundedness proxy: fraction of answer content tokens that also
    appear in the retrieved context. The Jev layer in eval/jev_eval.py
    is the stricter, model-based version of this check."""
    answer_terms = {t for t in tokenize(state.get("answer", "")) if len(t) > 2}
    context_terms: set[str] = set()
    for doc in state.get("documents", []):
        context_terms |= set(tokenize(f"{doc['title']} {doc['content']}"))
    if not answer_terms:
        return {"eval_score": 0.0, "eval_notes": "empty answer"}
    covered = len(answer_terms & context_terms)
    score = covered / len(answer_terms)
    notes = f"{covered}/{len(answer_terms)} answer terms grounded in context"
    return {"eval_score": round(score, 3), "eval_notes": notes}


def _route_after_evaluate(state: RagState) -> str:
    if state.get("eval_score", 0.0) < GROUNDING_THRESHOLD and state.get("attempts", 0) < MAX_ATTEMPTS:
        return "retrieve"
    return END


def build_graph():
    builder = StateGraph(RagState)
    builder.add_node("retrieve", retrieve_node)
    builder.add_node("generate", generate_node)
    builder.add_node("evaluate", evaluate_node)
    builder.add_edge(START, "retrieve")
    builder.add_edge("retrieve", "generate")
    builder.add_edge("generate", "evaluate")
    builder.add_conditional_edges("evaluate", _route_after_evaluate)
    return builder.compile()


GRAPH = build_graph()


def run_rag(question: str) -> dict[str, Any]:
    final = GRAPH.invoke({"question": question, "attempts": 0})
    return {
        "question": question,
        "answer": final.get("answer", ""),
        "documents": final.get("documents", []),
        "eval_score": final.get("eval_score"),
        "eval_notes": final.get("eval_notes", ""),
        "attempts": final.get("attempts", 0),
        # "postgres" = hybrid search ran in the shared pgvector DB;
        # "local-fallback" = DB unreachable, in-process scoring used.
        "retrieval_backend": final.get("retrieval_backend", ""),
    }
