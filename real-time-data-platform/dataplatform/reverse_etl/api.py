"""Control API for reverse ETL. Dry-run is the default mode.

  POST /syncs   {"mart_run_id": "...", "mode": "dry-run"|"apply"}
  GET  /syncs/{run_id}
  GET  /health
"""
from __future__ import annotations

import os
from pathlib import Path

import duckdb
from fastapi import Body, FastAPI, HTTPException

from dataplatform.config import settings
from dataplatform.reverse_etl import postgres as pg

app = FastAPI(title="Real-Time Data Platform reverse ETL", version="1.0.0")


def _run(mode: str, mart_run_id: str) -> dict:
    path = os.environ.get("MART_DUCKDB") or settings().warehouse_path
    con = duckdb.connect(path, read_only=True)
    try:
        return pg.sync_database(dsn=settings().source_dsn, mart_db=con, mode=mode, mart_run_id=mart_run_id)
    finally:
        con.close()


@app.get("/health")
def health():
    return {"status": "ok"}


@app.post("/syncs")
def create_sync(payload: dict = Body(...)):
    mode = payload.get("mode") or "dry-run"
    mart_run_id = payload.get("mart_run_id")
    if mode not in ("dry-run", "apply"):
        raise HTTPException(status_code=422, detail="mode must be dry-run or apply")
    if not mart_run_id:
        raise HTTPException(status_code=422, detail="mart_run_id is required")
    path = os.environ.get("MART_DUCKDB") or settings().warehouse_path
    if not Path(path).exists():
        try:
            return pg.enqueue(settings().source_dsn, mode, mart_run_id)
        except Exception as exc:  # noqa: BLE001
            raise HTTPException(status_code=503, detail=f"{type(exc).__name__}: {exc}") from exc
    try:
        return _run(mode, mart_run_id)
    except Exception as exc:  # noqa: BLE001
        raise HTTPException(status_code=503, detail=f"{type(exc).__name__}: {exc}") from exc


@app.get("/syncs/{run_id}")
def get_sync(run_id: str):
    import psycopg
    with psycopg.connect(settings().source_dsn) as conn:
        row = conn.execute("SELECT report FROM product.sync_run WHERE run_id = %s", (run_id,)).fetchone()
    if row is None:
        raise HTTPException(status_code=404, detail="not found")
    return row[0]
