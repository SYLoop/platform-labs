"""FastAPI entry point for the POC-A agent platform.

Endpoints:
  GET  /health  liveness plus shared-Postgres reachability
  POST /query   run the retrieve -> generate -> evaluate graph
"""
from __future__ import annotations

from fastapi import FastAPI
from pydantic import BaseModel

from . import db
from .graph import run_rag

app = FastAPI(title="POC-A Agent Platform", version="0.1.0")


class QueryRequest(BaseModel):
    question: str


@app.get("/health")
def health() -> dict:
    return {"status": "ok", "db": db.healthcheck()}


@app.post("/query")
def query(req: QueryRequest) -> dict:
    return run_rag(req.question)
