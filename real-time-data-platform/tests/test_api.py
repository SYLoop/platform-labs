import duckdb
from fastapi.testclient import TestClient

from dataplatform.api import main as api


def fake_db(role):
    con = duckdb.connect()
    email = "avery.kim1@example.com" if role == "admin" else "a***@example.com"
    con.execute(f"CREATE TABLE mart_customer_risk AS SELECT 1 AS customer_id, '{email}' AS email, "
                "'high' AS risk_flag, 95 AS max_risk_score")
    con.execute("CREATE TABLE mart_daily_revenue AS SELECT current_date AS order_date, 'CAD' AS currency, 3 AS orders")
    return con.cursor()


def client(monkeypatch):
    monkeypatch.setenv("API_KEYS", "admin:ka,reader:kr")
    api.app.dependency_overrides[api.db] = lambda role=api.Depends(api.role_of): fake_db(role)
    return TestClient(api.app)


def test_auth_required(monkeypatch):
    c = client(monkeypatch)
    assert c.get("/health").status_code == 200
    assert c.get("/v1/customers/1").status_code == 401
    assert c.get("/v1/customers/1", headers={"X-API-Key": "nope"}).status_code == 401


def test_activation_reads_the_product_table(monkeypatch):
    c = client(monkeypatch)
    monkeypatch.setattr(api, "fetch_activation", lambda customer_id, dsn: {
        "customer_id": customer_id, "risk_flag": "high", "segment": "consumer",
    } if customer_id == 1 else None)
    body = c.get("/v1/accounts/1/activation", headers={"X-API-Key": "kr"}).json()
    assert body["source"] == "product.account_risk"
    assert body["row"]["risk_flag"] == "high"
    assert c.get("/v1/accounts/2/activation", headers={"X-API-Key": "kr"}).status_code == 404
    assert c.get("/v1/accounts/1/activation").status_code == 401


def test_role_routing(monkeypatch):
    c = client(monkeypatch)
    r = c.get("/v1/customers/1", headers={"X-API-Key": "kr"}).json()
    assert r["role"] == "reader" and r["row"]["email"] == "a***@example.com"
    a = c.get("/v1/customers/1", headers={"X-API-Key": "ka"}).json()
    assert a["role"] == "admin" and a["row"]["email"] == "avery.kim1@example.com"
    d = c.get("/v1/daily-revenue?currency=CAD", headers={"X-API-Key": "kr"}).json()
    assert d["rows"][0]["orders"] == 3
    assert c.get("/v1/customers/risk?flag=bogus", headers={"X-API-Key": "kr"}).status_code == 422
