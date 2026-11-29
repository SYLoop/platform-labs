"""FastAPI entry point for the Agentic Retrieval Platform.

Endpoints:
  GET  /health  liveness plus shared-Postgres reachability
  POST /query   run the retrieve -> generate -> evaluate graph
"""
from __future__ import annotations

from fastapi import FastAPI
from pydantic import BaseModel

from . import db
from .graph import run_rag

app = FastAPI(title="Agentic Retrieval Platform", version="0.1.0")


class QueryRequest(BaseModel):
    question: str


@app.get("/health")
def health() -> dict:
    # Probes (readiness + liveness in deployment.yaml) target /health, so
    # always return HTTP 200: a DB outage must report degraded promptly
    # instead of hanging or restart-looping the pod.
    db_ok = db.healthcheck()
    if db_ok:
        return {"status": "ok", "db": True}
    return {"status": "degraded", "db": False}


@app.post("/query")
def query(req: QueryRequest) -> dict:
    return run_rag(req.question)
