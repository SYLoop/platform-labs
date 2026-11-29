"""Connection handling for the shared Postgres (pgvector) instance.

The database lives in the shared-services stack; this project never
runs its own Postgres. Reach it over the shared-net Docker network by
service name (`postgres`) via DATABASE_URL.
"""
from __future__ import annotations

import os
from contextlib import contextmanager
from typing import Iterator

import psycopg
from psycopg.rows import dict_row

DATABASE_URL = os.environ.get(
    "DATABASE_URL",
    "postgresql://platform:platform_dev_password@postgres:5432/agentic_retrieval",
)


CONNECT_TIMEOUT = 3


@contextmanager
def connect() -> Iterator[psycopg.Connection]:
    with psycopg.connect(
        DATABASE_URL, row_factory=dict_row, connect_timeout=CONNECT_TIMEOUT
    ) as conn:
        yield conn


def healthcheck() -> bool:
    try:
        with connect() as conn:
            conn.execute("SELECT 1")
        return True
    except Exception:
        return False
