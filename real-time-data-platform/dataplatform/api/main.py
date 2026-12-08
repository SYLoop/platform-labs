"""Read-back API: serves the warehouse marts to a product surface, with
the caller's role applied.

Auth: `X-API-Key` header; keys map to roles via API_KEYS="admin:<k>,analyst:<k>,reader:<k>".
Each role reads ONLY its own serving file (s3://<warehouse>/serving/<role>/warehouse.duckdb)
with its own MinIO credential (rtdp-serving-<role>), so a reader request
cannot reach unmasked data even through a bug in this service's queries.
Files are re-fetched when their ETag changes (checked at most every REFRESH_S).

  GET /health                         liveness (no auth)
  GET /v1/whoami                      role of the key
  GET /v1/daily-revenue?days=30&currency=CAD
  GET /v1/customers/risk?flag=high&limit=50
  GET /v1/customers/{customer_id}
  GET /v1/accounts/{customer_id}/activation   product.account_risk written by reverse ETL
"""
from __future__ import annotations

import hmac
import os
import tempfile
import threading
import time
from datetime import date, timedelta
from pathlib import Path

import duckdb
from fastapi import Depends, FastAPI, Header, HTTPException, Query
from minio import Minio

from dataplatform.config import settings
from dataplatform.reverse_etl.postgres import fetch_activation

REFRESH_S = float(os.environ.get("SERVING_REFRESH_S", "30"))
app = FastAPI(title="Real-Time Data Platform read API", version="1.0.0")


def _keys() -> dict[str, str]:
    out = {}
    for pair in os.environ.get("API_KEYS", "").split(","):
        if ":" in pair:
            role, key = pair.split(":", 1)
            out[key.strip()] = role.strip()
    return out


class ServingFile:
    def __init__(self, role: str):
        s = settings()
        self.role = role
        self.client = Minio(s.s3_host, access_key=f"rtdp-serving-{role}",
                            secret_key=os.environ.get(f"SERVING_{role.upper()}_SECRET", ""), secure=s.s3_secure,
                            region=s.s3_region)  # explicit region: no GetBucketLocation call
        self.bucket, self.key = s.warehouse_bucket, f"serving/{role}/warehouse.duckdb"
        self.dir = Path(tempfile.mkdtemp(prefix=f"serving-{role}-"))
        self.etag, self.checked, self.con = None, 0.0, None
        self.lock = threading.Lock()

    def connection(self) -> duckdb.DuckDBPyConnection:
        with self.lock:
            if self.con is None or time.monotonic() - self.checked > REFRESH_S:
                self.checked = time.monotonic()
                st = self.client.stat_object(self.bucket, self.key)
                if st.etag != self.etag:
                    path = self.dir / f"{st.etag}.duckdb"
                    self.client.fget_object(self.bucket, self.key, str(path))
                    old = self.con
                    self.con = duckdb.connect(str(path), read_only=True)
                    self.etag = st.etag
                    if old is not None:
                        old.close()
                    for p in self.dir.glob("*.duckdb"):
                        if p != path:
                            p.unlink(missing_ok=True)
            return self.con.cursor()


_files: dict[str, ServingFile] = {}


def role_of(x_api_key: str = Header(default="")) -> str:
    for key, role in _keys().items():
        if x_api_key and hmac.compare_digest(key, x_api_key):
            return role
    raise HTTPException(status_code=401, detail="invalid or missing X-API-Key")


def db(role: str = Depends(role_of)) -> duckdb.DuckDBPyConnection:
    if role not in _files:
        _files[role] = ServingFile(role)
    try:
        return _files[role].connection()
    except Exception as exc:  # noqa: BLE001
        raise HTTPException(status_code=503, detail=f"serving data unavailable: {type(exc).__name__}") from exc


def _rows(cur) -> list[dict]:
    cols = [d[0] for d in cur.description]
    return [dict(zip(cols, r)) for r in cur.fetchall()]


@app.get("/health")
def health():
    return {"status": "ok"}


@app.get("/v1/whoami")
def whoami(role: str = Depends(role_of)):
    return {"role": role}


@app.get("/v1/daily-revenue")
def daily_revenue(days: int = Query(30, ge=1, le=3650), currency: str | None = Query(None, pattern="^[A-Z]{3}$"),
                  con=Depends(db), role: str = Depends(role_of)):
    since = date.today() - timedelta(days=days)
    sql = "SELECT * FROM mart_daily_revenue WHERE order_date >= ?"
    params: list = [since]
    if currency:
        sql += " AND currency = ?"
        params.append(currency)
    rows = _rows(con.execute(sql + " ORDER BY order_date DESC, currency", params))
    return {"role": role, "rows": rows}


@app.get("/v1/customers/risk")
def customers_risk(flag: str = Query("high", pattern="^(none|watch|high)$"), limit: int = Query(50, ge=1, le=1000),
                   con=Depends(db), role: str = Depends(role_of)):
    rows = _rows(con.execute("SELECT * FROM mart_customer_risk WHERE risk_flag = ? "
                             "ORDER BY max_risk_score DESC, customer_id LIMIT ?", [flag, limit]))
    return {"role": role, "rows": rows}


@app.get("/v1/accounts/{customer_id}/activation")
def account_activation(customer_id: int, role: str = Depends(role_of)):
    """Values the reverse ETL sync wrote into PostgreSQL, not the warehouse mart."""
    try:
        row = fetch_activation(customer_id, settings().source_dsn)
    except Exception as exc:  # noqa: BLE001
        raise HTTPException(status_code=503, detail=f"product table unavailable: {type(exc).__name__}") from exc
    if row is None:
        raise HTTPException(status_code=404, detail="not found")
    return {"role": role, "source": "product.account_risk", "row": row}


@app.get("/v1/customers/{customer_id}")
def customer(customer_id: int, con=Depends(db), role: str = Depends(role_of)):
    rows = _rows(con.execute("SELECT * FROM mart_customer_risk WHERE customer_id = ?", [customer_id]))
    if not rows:
        raise HTTPException(status_code=404, detail="not found")
    return {"role": role, "row": rows[0]}
