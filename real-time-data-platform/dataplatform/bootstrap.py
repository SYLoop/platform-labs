"""One-shot, idempotent setup of this project's footprint on the SHARED
services (it creates databases, roles and buckets there; it never runs
its own Postgres or MinIO).

PostgreSQL (admin DSN = shared-services superuser):
  db commerce         owner commerce_app; schema shop (source tables)
  role debezium       LOGIN REPLICATION, SELECT on shop.*, publication rtdp_cdc
  db marquez          owner marquez   (lineage backend)
  db schema_registry  owner registry  (Apicurio storage)
MinIO (root credentials):
  buckets rtdp-lake, rtdp-warehouse, rtdp-evidence
  users   rtdp-pipeline (read/write the three buckets),
          rtdp-serving-<role> (read only serving/<role>/ in the warehouse bucket)
"""
from __future__ import annotations

import os
import sys
import time

import psycopg
from psycopg import sql
from minio import Minio
from minio.credentials import StaticProvider
from minio.minioadmin import MinioAdmin

from dataplatform.config import settings
from dataplatform.source.generator import apply_schema

ROLES = ("admin", "analyst", "reader")


def _wait_pg(dsn: str, timeout: float = 120) -> None:
    deadline = time.monotonic() + timeout
    while True:
        try:
            with psycopg.connect(dsn, connect_timeout=3):
                return
        except psycopg.OperationalError:
            if time.monotonic() > deadline:
                raise
            time.sleep(2)


def _ensure_role(cur, name: str, password: str, *attrs: str) -> None:
    cur.execute("SELECT 1 FROM pg_roles WHERE rolname = %s", (name,))
    verb = "ALTER" if cur.fetchone() else "CREATE"
    opts = sql.SQL(" ").join(sql.SQL(a) for a in ("LOGIN", *attrs))
    cur.execute(sql.SQL("{} ROLE {} WITH {} PASSWORD {}").format(
        sql.SQL(verb), sql.Identifier(name), opts, sql.Literal(password)))


def _ensure_db(conn, name: str, owner: str) -> None:
    with conn.cursor() as cur:
        cur.execute("SELECT 1 FROM pg_database WHERE datname = %s", (name,))
        if not cur.fetchone():
            cur.execute(sql.SQL("CREATE DATABASE {} OWNER {}").format(sql.Identifier(name), sql.Identifier(owner)))


def postgres(admin_dsn: str) -> None:
    _wait_pg(admin_dsn)
    with psycopg.connect(admin_dsn, autocommit=True) as conn:
        with conn.cursor() as cur:
            _ensure_role(cur, "commerce_app", os.environ["COMMERCE_DB_PASSWORD"])
            _ensure_role(cur, "debezium", os.environ["DEBEZIUM_DB_PASSWORD"], "REPLICATION")
            _ensure_role(cur, "marquez", os.environ["MARQUEZ_DB_PASSWORD"])
            _ensure_role(cur, "registry", os.environ["REGISTRY_DB_PASSWORD"])
        for db, owner in (("commerce", "commerce_app"), ("marquez", "marquez"), ("schema_registry", "registry")):
            _ensure_db(conn, db, owner)
    commerce_admin = psycopg.conninfo.make_conninfo(admin_dsn, dbname="commerce")
    with psycopg.connect(commerce_admin, autocommit=True) as conn:
        conn.execute("CREATE SCHEMA IF NOT EXISTS shop AUTHORIZATION commerce_app")
    with psycopg.connect(settings().source_dsn, autocommit=True) as conn:
        apply_schema(conn)
        conn.execute("GRANT USAGE ON SCHEMA shop TO debezium")
        conn.execute("GRANT SELECT ON ALL TABLES IN SCHEMA shop TO debezium")
        conn.execute("ALTER DEFAULT PRIVILEGES IN SCHEMA shop GRANT SELECT ON TABLES TO debezium")
    with psycopg.connect(commerce_admin, autocommit=True) as conn:
        exists = conn.execute("SELECT 1 FROM pg_publication WHERE pubname = 'rtdp_cdc'").fetchone()
        if not exists:
            conn.execute("CREATE PUBLICATION rtdp_cdc FOR TABLES IN SCHEMA shop")
    print("postgres: roles, databases, schema shop, publication rtdp_cdc ready")


def _policy(statements: list[dict]) -> dict:
    return {"Version": "2012-10-17", "Statement": statements}


def minio() -> None:
    s = settings()
    root_user, root_pw = os.environ["MINIO_ROOT_USER"], os.environ["MINIO_ROOT_PASSWORD"]
    client = Minio(s.s3_host, access_key=root_user, secret_key=root_pw, secure=s.s3_secure)
    for _ in range(60):
        try:
            client.list_buckets()
            break
        except Exception:  # noqa: BLE001 - MinIO still starting
            time.sleep(2)
    for bucket in (s.lake_bucket, s.warehouse_bucket, s.evidence_bucket):
        if not client.bucket_exists(bucket):
            client.make_bucket(bucket)
    admin = MinioAdmin(endpoint=s.s3_host, credentials=StaticProvider(root_user, root_pw), secure=s.s3_secure)
    buckets = [s.lake_bucket, s.warehouse_bucket, s.evidence_bucket]
    pipeline = _policy([{"Effect": "Allow", "Action": ["s3:*"],
                         "Resource": [f"arn:aws:s3:::{b}" for b in buckets] + [f"arn:aws:s3:::{b}/*" for b in buckets]}])
    _put_policy(admin, "rtdp-pipeline", pipeline)
    admin.user_add(s.s3_access_key, s.s3_secret_key)
    _attach(admin, "rtdp-pipeline", s.s3_access_key)
    for role in ROLES:
        policy = _policy([
            {"Effect": "Allow", "Action": ["s3:GetObject"],
             "Resource": [f"arn:aws:s3:::{s.warehouse_bucket}/serving/{role}/*"]},
            {"Effect": "Allow", "Action": ["s3:ListBucket"], "Resource": [f"arn:aws:s3:::{s.warehouse_bucket}"],
             "Condition": {"StringLike": {"s3:prefix": [f"serving/{role}/*"]}}},
        ])
        name = f"rtdp-serving-{role}"
        _put_policy(admin, name, policy)
        admin.user_add(name, os.environ[f"SERVING_{role.upper()}_SECRET"])
        _attach(admin, name, name)
    print("minio: buckets + users rtdp-pipeline, rtdp-serving-{admin,analyst,reader} ready")


def _attach(admin: MinioAdmin, policy: str, user: str) -> None:
    try:
        admin.attach_policy([policy], user=user)
    except Exception as exc:  # noqa: BLE001 - already attached is fine on re-runs
        if "already" not in str(exc).lower():
            raise


def _put_policy(admin: MinioAdmin, name: str, policy: dict) -> None:
    admin.policy_add(name, policy=policy)


def main() -> int:
    postgres(os.environ["ADMIN_PG_DSN"])
    minio()
    return 0


if __name__ == "__main__":
    sys.exit(main())
