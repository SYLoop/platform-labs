import re
from pathlib import Path

from dataplatform.governance.catalog import Catalog

ROOT = Path(__file__).resolve().parents[1]


def source_columns() -> dict[str, list[str]]:
    sql = (ROOT / "dataplatform/source/schema.sql").read_text()
    out = {}
    for table, body in re.findall(r"CREATE TABLE IF NOT EXISTS shop\.(\w+) \((.*?)\n\);", sql, re.S):
        out[table] = [line.split()[0] for line in body.strip().splitlines() if line.strip()]
    return out


def test_every_source_column_is_classified():
    cat = Catalog.load()
    cols = source_columns()
    assert set(cols) == set(cat.tables)
    for table, names in cols.items():
        assert sorted(names) == sorted(cat.tables[table]["columns"]), table


def test_classes_and_roles_are_consistent():
    cat = Catalog.load()
    classes = set(cat.raw["classes"])
    for role, treat in cat.raw["roles"].items():
        assert set(treat) == classes, role
    for table, t in cat.tables.items():
        for col, spec in t["columns"].items():
            assert spec["class"] in classes, f"{table}.{col}"
        assert t["retention"]["action"] in ("delete", "anonymize")


def test_mart_columns_classified():
    cat = Catalog.load()
    for model in ("mart_daily_revenue", "mart_customer_risk"):
        sql = (ROOT / f"dbt/models/marts/{model}.sql").read_text()
        final = sql.rsplit("select", 1)[-1].split("from", 1)[0]
        aliases = re.findall(r"\bas (\w+)\s*(?:,|$)", final, re.M) + re.findall(r"^\s+c\.(\w+),?$", final, re.M)
        assert aliases, model
        for col in aliases:
            assert cat.column(model, col) is not None, f"{model}.{col}"
