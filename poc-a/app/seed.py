"""Sample corpus + database seeding.

SAMPLE_DOCS is the single source of truth for the demo corpus: the DB
seeder inserts it into Postgres, and the offline paths (graph fallback,
eval harness) read it directly. Run as a module once the shared
Postgres is up:

    python -m app.seed
"""
from __future__ import annotations

from . import db
from .embedder import DEFAULT_DIM, HashingEmbedder, vector_literal

SAMPLE_DOCS: list[dict] = [
    {
        "id": 1,
        "title": "GitOps deployments with Argo CD",
        "content": "Argo CD watches a Git repository and continuously reconciles the cluster state with the manifests stored in Git. Application definitions, environments and promotion history all live in version control, so a deployment is a pull request and a rollback is a git revert. Argo CD reports drift between the desired and live state and can sync automatically or on demand.",
    },
    {
        "id": 2,
        "title": "Canary rollouts with Argo Rollouts",
        "content": "Argo Rollouts replaces the plain Kubernetes Deployment with progressive delivery. A canary rollout shifts traffic in steps, for example 5, 25, 50 and 100 percent of pods, and runs analysis templates against metrics such as error rate and latency between steps. If an analysis run fails, the rollout aborts and traffic returns to the stable version automatically, which gives an automated rollback strategy.",
    },
    {
        "id": 3,
        "title": "Feature flags with OpenFeature",
        "content": "Feature flags decouple deployment from release. OpenFeature is a vendor-neutral API for flag evaluation; providers such as flagd evaluate rules per user, tenant or percentage. Teams use flags for canary releases, kill switches and A/B experiments, and a flag that misbehaves can be turned off in seconds without redeploying code.",
    },
    {
        "id": 4,
        "title": "Vector similarity search with pgvector",
        "content": "pgvector adds a vector type and similarity operators to PostgreSQL. Embeddings are stored next to the relational data and queried with cosine distance using the <=> operator. HNSW and IVFFlat indexes make approximate nearest neighbour search fast enough for retrieval augmented generation over millions of rows.",
    },
    {
        "id": 5,
        "title": "PostgreSQL full-text search",
        "content": "PostgreSQL full-text search turns documents into tsvector values with lexemes and positions, and queries into tsquery values. ts_rank and ts_rank_cd rank results by term frequency and proximity. A generated tsvector column with a GIN index keeps lexical search fast, and websearch_to_tsquery accepts natural user input safely.",
    },
    {
        "id": 6,
        "title": "Caching patterns with Redis",
        "content": "Redis is commonly used as a cache aside layer: the application checks Redis first, falls back to the database on a miss, and writes the result back with a TTL. Redis also provides rate limiting counters, distributed locks with Redlock, pub/sub messaging and sorted sets for leaderboards. Persistence with AOF keeps cached data across restarts when needed.",
    },
    {
        "id": 7,
        "title": "Hybrid retrieval and re-ranking",
        "content": "Hybrid retrieval combines dense vector search, which captures semantic similarity, with lexical search such as BM25 or full-text search, which captures exact terms and identifiers. The two ranked lists are merged with reciprocal rank fusion, and an optional cross-encoder re-ranker rescoring the top candidates improves precision for the final context window.",
    },
    {
        "id": 8,
        "title": "Agent orchestration with LangGraph",
        "content": "LangGraph models an agent as a state graph: nodes are steps such as retrieve, generate and evaluate, edges define the flow, and conditional edges allow loops, for example retrying retrieval when an evaluation node scores the answer as ungrounded. Shared state is a typed dictionary that every node reads and updates, which makes the pipeline inspectable and testable.",
    },
    {
        "id": 9,
        "title": "Evaluating retrieval augmented generation",
        "content": "RAG evaluation separates retrieval quality from answer quality. Retrieval is measured with hit rate and mean reciprocal rank against judged relevant documents. Answers are measured for groundedness, whether every claim is supported by the retrieved context, for relevance of the retrieved passages, and for completeness against the sub-questions a query implies.",
    },
    {
        "id": 10,
        "title": "Object storage with MinIO",
        "content": "MinIO is an S3-compatible object store that runs anywhere. Applications store files, backups and model artefacts in buckets and access them with the standard S3 API. In this stack MinIO runs as a shared service next to Postgres and Redis, and project containers reach it over the shared Docker network by the service name minio.",
    },
    {
        "id": 11,
        "title": "Reverse proxy routing with Traefik",
        "content": "Traefik discovers services from the Docker provider and routes HTTP traffic by host and path rules declared as container labels. With exposedbydefault disabled, only labelled containers are reachable. Traefik also terminates TLS with automatic Lets Encrypt certificates, which makes it the single entry point for every project on the host.",
    },
]

SCHEMA_SQL = f"""
CREATE EXTENSION IF NOT EXISTS vector;
CREATE TABLE IF NOT EXISTS documents (
    id          INTEGER PRIMARY KEY,
    title       TEXT NOT NULL,
    content     TEXT NOT NULL,
    embedding   vector({DEFAULT_DIM}) NOT NULL,
    content_tsv tsvector GENERATED ALWAYS AS (
        to_tsvector('english', title || ' ' || content)
    ) STORED
);
CREATE INDEX IF NOT EXISTS documents_embedding_idx
    ON documents USING hnsw (embedding vector_cosine_ops);
CREATE INDEX IF NOT EXISTS documents_tsv_idx
    ON documents USING gin (content_tsv);
"""


def seed_database() -> int:
    embedder = HashingEmbedder()
    with db.connect() as conn:
        conn.execute(SCHEMA_SQL)
        for doc in SAMPLE_DOCS:
            vec = embedder.embed(f"{doc['title']} {doc['content']}")
            conn.execute(
                "INSERT INTO documents (id, title, content, embedding) "
                "VALUES (%s, %s, %s, %s::vector) "
                "ON CONFLICT (id) DO UPDATE SET title = EXCLUDED.title, "
                "content = EXCLUDED.content, embedding = EXCLUDED.embedding",
                (doc["id"], doc["title"], doc["content"], vector_literal(vec)),
            )
        conn.commit()
    return len(SAMPLE_DOCS)


if __name__ == "__main__":
    n = seed_database()
    print(f"seeded {n} documents")
