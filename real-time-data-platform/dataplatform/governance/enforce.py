"""Enforcement generated FROM the catalog.

    python -m dataplatform.governance.enforce check      every warehouse column classified? (exit 1 if not)
    python -m dataplatform.governance.enforce apply      (re)create governed views gov_<role>.* in the warehouse
    python -m dataplatform.governance.enforce publish    materialize each role's governed marts into its own
                                                          DuckDB file at s3://<warehouse>/serving/<role>/warehouse.duckdb
    python -m dataplatform.governance.enforce snowflake  write snowflake/generated/governance.sql (phase 2)

Access control: DuckDB has no users or grants, so the boundary is
physical. Each role's serving file contains only that role's governed
(masked) data, and MinIO policies let the role's credential read only
serving/<role>/ (dataplatform.bootstrap). The raw warehouse file is only
mounted by the pipeline jobs.
"""
from __future__ import annotations

import io
import os
import sys
import tempfile
from pathlib import Path

from minio import Minio

from dataplatform.config import settings
from dataplatform.governance.catalog import Catalog
from dataplatform.warehouse.duck import connect

GOVERNED_SCHEMAS = ("staging", "marts")


def _salt() -> str:
    return os.environ.get("GOVERNANCE_HASH_SALT", "")


def duck_expr(col: str, cls_spec: dict, treatment: str) -> str | None:
    q = f'"{col}"'
    if treatment == "raw":
        return q
    if treatment == "deny":
        return None
    if treatment == "hash":
        salt = _salt().replace("'", "''")
        return f"CASE WHEN {q} IS NULL THEN NULL ELSE 'h_' || left(sha256('{salt}' || CAST({q} AS VARCHAR)), 16) END"
    mask = cls_spec.get("mask", "redact")
    return {
        "email": f"regexp_replace({q}, '^(.)[^@]*(@.*)$', '\\1***\\2')",
        "name": f"array_to_string(list_transform(string_split({q}, ' '), lambda w: left(w, 1) || '***'), ' ')",
        "phone": f"CASE WHEN {q} IS NULL THEN NULL ELSE '***-***-' || right({q}, 4) END",
        "last4": f"CASE WHEN {q} IS NULL THEN NULL ELSE '****' END",
    }.get(mask, f"CASE WHEN {q} IS NULL THEN NULL ELSE '[REDACTED]' END")


def warehouse_models(con) -> dict[str, list[tuple[str, str]]]:
    rows = con.execute(
        "SELECT table_schema, table_name, column_name FROM information_schema.columns "
        f"WHERE table_schema IN {GOVERNED_SCHEMAS} ORDER BY table_schema, table_name, ordinal_position").fetchall()
    out: dict[str, list[tuple[str, str]]] = {}
    for schema, table, col in rows:
        out.setdefault(f"{schema}.{table}", []).append((col, schema))
    return out


def unclassified(cat: Catalog, models: dict) -> list[str]:
    missing = []
    for fq, cols in models.items():
        model = fq.split(".", 1)[1]
        for col, _ in cols:
            if col.startswith("_"):  # pipeline metadata (_source_committed_at)
                continue
            if cat.column(model, col) is None:
                missing.append(f"{fq}.{col}")
    return missing


def governed_sql(cat: Catalog, models: dict) -> list[str]:
    stmts = []
    for role in cat.roles:
        stmts.append(f"CREATE SCHEMA IF NOT EXISTS gov_{role}")
        for fq, cols in models.items():
            model = fq.split(".", 1)[1]
            exprs = []
            for col, _ in cols:
                spec = cat.column(model, col) or {"class": "public"}
                e = duck_expr(col, spec, cat.treatment(role, spec["class"]))
                if e is not None:
                    exprs.append(f'{e} AS "{col}"')
            stmts.append(f"CREATE OR REPLACE VIEW gov_{role}.{model} AS SELECT {', '.join(exprs)} FROM {fq}")
    return stmts


def check(con=None) -> list[str]:
    con = con or connect(read_only=True)
    return unclassified(Catalog.load(), warehouse_models(con))


def apply(con=None) -> int:
    con = con or connect()
    cat = Catalog.load()
    models = warehouse_models(con)
    missing = unclassified(cat, models)
    if missing:
        raise SystemExit(f"unclassified columns (add them to the catalog): {missing}")
    stmts = governed_sql(cat, models)
    for st in stmts:
        con.execute(st)
    return len(stmts)


def publish(con=None) -> dict:
    s = settings()
    con = con or connect()
    cat = Catalog.load()
    client = Minio(s.s3_host, access_key=s.s3_access_key, secret_key=s.s3_secret_key, secure=s.s3_secure)
    out = {}
    for role in cat.roles:
        with tempfile.TemporaryDirectory() as d:
            path = Path(d) / "warehouse.duckdb"
            con.execute(f"ATTACH '{path}' AS srv")
            marts = [r[0] for r in con.execute(
                "SELECT table_name FROM information_schema.tables WHERE table_schema = ?", [f"gov_{role}"]).fetchall()
                if r[0].startswith("mart_")]
            for m in marts:
                con.execute(f"CREATE TABLE srv.{m} AS SELECT * FROM gov_{role}.{m}")
            con.execute("DETACH srv")
            data = path.read_bytes()
        key = f"serving/{role}/warehouse.duckdb"
        client.put_object(s.warehouse_bucket, key, io.BytesIO(data), len(data))
        out[role] = {"key": key, "bytes": len(data), "tables": marts}
    return out


SF_MASKS = {
    "email": "REGEXP_REPLACE(val, '^(.)[^@]*(@.*)$', '\\\\1***\\\\2')",
    "name": "REGEXP_REPLACE(val, '(\\\\w)\\\\w*', '\\\\1***')",
    "phone": "'***-***-' || RIGHT(val, 4)",
    "last4": "'****'",
}


def snowflake_sql(cat: Catalog) -> str:
    """Tags + masking policies for phase 2, generated from the same catalog."""
    lines = ["-- GENERATED from catalog/classification.yaml by",
             "-- `python -m dataplatform.governance.enforce snowflake`. Do not edit.",
             f"-- catalog sha256: {cat.sha256}", "",
             "USE ROLE RTDP_GOVERNANCE;", "USE SCHEMA RTDP.GOVERNANCE;", "",
             "CREATE TAG IF NOT EXISTS classification ALLOWED_VALUES 'pii', 'financial', 'public';", ""]
    masks = sorted({spec.get("mask", "redact") for t in cat.tables.values()
                    for spec in t["columns"].values() if spec["class"] == "pii"})
    for m in masks:
        expr = SF_MASKS.get(m, "'[REDACTED]'")
        lines += [f"CREATE OR REPLACE MASKING POLICY pii_{m} AS (val STRING) RETURNS STRING ->",
                  "  CASE",
                  "    WHEN IS_ROLE_IN_SESSION('RTDP_ADMIN') THEN val",
                  "    WHEN IS_ROLE_IN_SESSION('RTDP_ANALYST') THEN 'h_' || LEFT(SHA2(val), 16)",
                  f"    ELSE {expr}",
                  "  END;", ""]
    for table, t in cat.tables.items():
        for col, spec in t["columns"].items():
            fq = f"RTDP.RAW.{table.upper()}"
            lines.append(f"ALTER TABLE {fq} MODIFY COLUMN {col.upper()} "
                         f"SET TAG RTDP.GOVERNANCE.classification = '{spec['class']}';")
            if spec["class"] == "pii":
                lines.append(f"ALTER TABLE {fq} MODIFY COLUMN {col.upper()} "
                             f"SET MASKING POLICY RTDP.GOVERNANCE.pii_{spec.get('mask', 'redact')};")
    return "\n".join(lines) + "\n"


def main(argv: list[str]) -> int:
    cmd = argv[0] if argv else "check"
    if cmd == "check":
        missing = check()
        print({"unclassified": missing})
        return 1 if missing else 0
    if cmd == "apply":
        print({"statements": apply()})
        return 0
    if cmd == "publish":
        con = connect()
        apply(con)
        print(publish(con))
        return 0
    if cmd == "snowflake":
        out = Path(argv[1] if len(argv) > 1 else "snowflake/generated/governance.sql")
        out.parent.mkdir(parents=True, exist_ok=True)
        cat = Catalog.load()
        out.write_text(snowflake_sql(cat))
        print({"wrote": str(out), "catalog": cat.report()})
        return 0
    print(__doc__)
    return 2


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
