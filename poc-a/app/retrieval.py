"""Hybrid retrieval: dense (pgvector) + lexical (Postgres FTS), merged
with reciprocal rank fusion (RRF) as the re-ranking step.

Two execution paths share the same merge logic:

- DB path (`hybrid_search`): candidate generation happens in SQL against
  the shared Postgres (cosine distance for dense, ts_rank_cd for FTS).
- Local path (`hybrid_search_local`): the same scoring computed in pure
  Python over an in-memory document list. The eval harness uses this so
  retrieval quality can be measured with no database running; the graph
  also falls back to it when the DB is unreachable.
"""
from __future__ import annotations

import math
from collections import Counter
from dataclasses import dataclass, field

from .embedder import Embedder, HashingEmbedder, tokenize, vector_literal

RRF_K = 60


@dataclass
class Doc:
    id: int
    title: str
    content: str
    embedding: list[float] | None = field(default=None, repr=False)


def _row_to_doc(row: dict) -> Doc:
    return Doc(id=row["id"], title=row["title"], content=row["content"])


# ---------------------------------------------------------------- scoring
def cosine(a: list[float], b: list[float]) -> float:
    return sum(x * y for x, y in zip(a, b))  # inputs are L2-normalised


def dense_rank(query_vec: list[float], docs: list[Doc]) -> list[tuple[int, float]]:
    scored = [
        (d.id, cosine(query_vec, d.embedding))
        for d in docs
        if d.embedding is not None
    ]
    return sorted(scored, key=lambda p: p[1], reverse=True)


def fts_score(query: str, doc: Doc) -> float:
    """Local stand-in for ts_rank_cd: saturating term-frequency coverage."""
    terms = set(tokenize(query))
    if not terms:
        return 0.0
    counts = Counter(tokenize(f"{doc.title} {doc.content}"))
    hit = sum(1.0 - 1.0 / (1.0 + counts[t]) for t in terms if counts[t])
    return hit / len(terms)


def fts_rank(query: str, docs: list[Doc]) -> list[tuple[int, float]]:
    scored = [(d.id, fts_score(query, d)) for d in docs]
    scored = [p for p in scored if p[1] > 0]
    return sorted(scored, key=lambda p: p[1], reverse=True)


def reciprocal_rank_fusion(
    rankings: list[list[tuple[int, float]]], k: int = RRF_K
) -> list[tuple[int, float]]:
    """Merge ranked lists; a document's fused score is sum(1/(k+rank))."""
    fused: dict[int, float] = {}
    for ranking in rankings:
        for rank, (doc_id, _score) in enumerate(ranking, start=1):
            fused[doc_id] = fused.get(doc_id, 0.0) + 1.0 / (k + rank)
    return sorted(fused.items(), key=lambda p: p[1], reverse=True)


def _assemble(
    docs_by_id: dict[int, Doc],
    dense: list[tuple[int, float]],
    fts: list[tuple[int, float]],
    limit: int,
) -> list[dict]:
    dense_map = dict(dense)
    fts_map = dict(fts)
    out = []
    for doc_id, rrf in reciprocal_rank_fusion([dense, fts])[:limit]:
        d = docs_by_id[doc_id]
        out.append(
            {
                "id": d.id,
                "title": d.title,
                "content": d.content,
                "score": rrf,
                "dense_score": dense_map.get(doc_id),
                "fts_score": fts_map.get(doc_id),
            }
        )
    return out


# ---------------------------------------------------------------- local path
def hybrid_search_local(
    query: str,
    docs: list[Doc],
    limit: int = 5,
    embedder: Embedder | None = None,
) -> list[dict]:
    embedder = embedder or HashingEmbedder()
    for d in docs:
        if d.embedding is None:
            d.embedding = embedder.embed(f"{d.title} {d.content}")
    dense = dense_rank(embedder.embed(query), docs)
    fts = fts_rank(query, docs)
    return _assemble({d.id: d for d in docs}, dense, fts, limit)


# ---------------------------------------------------------------- DB path
def _dense_candidates(conn, query_vec: list[float], limit: int) -> list[tuple[int, float]]:
    rows = conn.execute(
        "SELECT id, 1 - (embedding <=> %s::vector) AS score "
        "FROM documents ORDER BY embedding <=> %s::vector LIMIT %s",
        (vector_literal(query_vec), vector_literal(query_vec), limit),
    ).fetchall()
    return [(r["id"], float(r["score"])) for r in rows]


def _fts_candidates(conn, query: str, limit: int) -> list[tuple[int, float]]:
    rows = conn.execute(
        "SELECT id, ts_rank_cd(content_tsv, websearch_to_tsquery('english', %s)) AS score "
        "FROM documents "
        "WHERE content_tsv @@ websearch_to_tsquery('english', %s) "
        "ORDER BY score DESC LIMIT %s",
        (query, query, limit),
    ).fetchall()
    return [(r["id"], float(r["score"])) for r in rows]


def hybrid_search(
    conn,
    query: str,
    limit: int = 5,
    embedder: Embedder | None = None,
    candidate_pool: int = 20,
) -> list[dict]:
    embedder = embedder or HashingEmbedder()
    dense = _dense_candidates(conn, embedder.embed(query), candidate_pool)
    fts = _fts_candidates(conn, query, candidate_pool)
    wanted = {doc_id for doc_id, _ in dense} | {doc_id for doc_id, _ in fts}
    if not wanted:
        return []
    rows = conn.execute(
        "SELECT id, title, content FROM documents WHERE id = ANY(%s)",
        (list(wanted),),
    ).fetchall()
    docs_by_id = {r["id"]: _row_to_doc(r) for r in rows}
    return _assemble(docs_by_id, dense, fts, limit)
