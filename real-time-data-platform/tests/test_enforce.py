import duckdb

from dataplatform.governance import enforce
from dataplatform.governance.catalog import Catalog


def _eval(expr: str, value: str) -> str:
    con = duckdb.connect()
    con.execute("CREATE TABLE t (email VARCHAR, full_name VARCHAR, phone VARCHAR, card_last4 VARCHAR)")
    con.execute("INSERT INTO t VALUES (?, ?, ?, ?)", [value] * 4)
    return con.execute(f"SELECT {expr} FROM t").fetchone()[0]


def test_masks():
    assert _eval(enforce.duck_expr("email", {"mask": "email"}, "mask"), "avery.kim12@example.com") == "a***@example.com"
    assert _eval(enforce.duck_expr("full_name", {"mask": "name"}, "mask"), "Avery Kim") == "A*** K***"
    assert _eval(enforce.duck_expr("phone", {"mask": "phone"}, "mask"), "+1-604-555-0112") == "***-***-0112"
    assert _eval(enforce.duck_expr("card_last4", {"mask": "last4"}, "mask"), "4242") == "****"


def test_hash_is_stable_pseudonym(monkeypatch):
    monkeypatch.setenv("GOVERNANCE_HASH_SALT", "s1")
    e = enforce.duck_expr("email", {"mask": "email"}, "hash")
    a, b = _eval(e, "x@example.com"), _eval(e, "x@example.com")
    assert a == b and a.startswith("h_") and "x@" not in a
    monkeypatch.setenv("GOVERNANCE_HASH_SALT", "s2")
    assert _eval(enforce.duck_expr("email", {"mask": "email"}, "hash"), "x@example.com") != a


def test_governed_views_per_role():
    cat = Catalog.load()
    con = duckdb.connect()
    con.execute("CREATE SCHEMA marts")
    con.execute("CREATE TABLE marts.mart_customer_risk AS SELECT 1 AS customer_id, 'avery.kim1@example.com' AS email, "
                "'Avery Kim' AS full_name, '+1-604-555-0101' AS phone, 'CA' AS country, 'consumer' AS segment, "
                "2 AS lifetime_orders, 10.5 AS lifetime_captured, 0 AS failed_payments, 12 AS max_risk_score, "
                "'none' AS risk_flag")
    models = enforce.warehouse_models(con)
    assert enforce.unclassified(cat, models) == []
    for st in enforce.governed_sql(cat, models):
        con.execute(st)
    q = "SELECT email, full_name, lifetime_captured FROM gov_{}.mart_customer_risk"
    assert con.execute(q.format("admin")).fetchone() == ("avery.kim1@example.com", "Avery Kim", 10.5)
    assert con.execute(q.format("reader")).fetchone()[:2] == ("a***@example.com", "A*** K***")
    assert con.execute(q.format("analyst")).fetchone()[0].startswith("h_")


def test_unclassified_column_is_reported():
    cat = Catalog.load()
    con = duckdb.connect()
    con.execute("CREATE SCHEMA marts")
    con.execute("CREATE TABLE marts.mart_daily_revenue AS SELECT 1 AS orders, 'x' AS surprise_column")
    assert enforce.unclassified(cat, enforce.warehouse_models(con)) == ["marts.mart_daily_revenue.surprise_column"]


def test_snowflake_policies_generated_from_catalog():
    sql = enforce.snowflake_sql(Catalog.load())
    for m in ("email", "name", "phone", "last4"):
        assert f"MASKING POLICY pii_{m}" in sql
    assert "MODIFY COLUMN EMAIL SET MASKING POLICY RTDP.GOVERNANCE.pii_email" in sql
    assert "IS_ROLE_IN_SESSION('RTDP_ADMIN')" in sql
