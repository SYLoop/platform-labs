import pytest
from fastapi.testclient import TestClient

from mlplatform import data, train
from mlplatform.serving import main

KEYS = "admin:k-admin,scorer:k-scorer,viewer:k-viewer"
RECORD = {"age": 41, "job": "technician", "marital": "married", "education": "university.degree",
          "default": "no", "housing": "yes", "loan": "no", "contact": "cellular", "month": "may",
          "day_of_week": "thu", "campaign": 2, "pdays": 999, "previous": 0, "poutcome": "nonexistent",
          "emp.var.rate": -1.8, "cons.price.idx": 92.893, "cons.conf.idx": -46.2, "euribor3m": 1.3,
          "nr.employed": 5099.1}


@pytest.fixture
def client(monkeypatch, raw_df):
    monkeypatch.setenv("API_KEYS", KEYS)
    c = train.fit_family("logreg", data.add_time_axis(raw_df, 10), seed=1)

    def fake_load(self):
        self.model = c.model
        self.info = {"name": "m", "alias": "champion", "version": "3", "family": "logreg", "threshold": 0.3}

    monkeypatch.setattr(main.Champion, "_load", fake_load)
    main.champion = main.Champion()
    return TestClient(main.app)


def test_health_needs_no_key(client):
    assert client.get("/health").json() == {"status": "ok"}
    assert client.get("/ready").json()["version"] == "3"


def test_rbac(client):
    assert client.get("/v1/model").status_code == 401
    assert client.get("/v1/model", headers={"X-API-Key": "nope"}).status_code == 401
    assert client.get("/v1/model", headers={"X-API-Key": "k-viewer"}).status_code == 200
    body = {"records": [RECORD]}
    assert client.post("/v1/predict", json=body, headers={"X-API-Key": "k-viewer"}).status_code == 403
    assert client.post("/v1/predict", json=body, headers={"X-API-Key": "k-scorer"}).status_code == 200
    assert client.post("/v1/admin/reload", headers={"X-API-Key": "k-scorer"}).status_code == 403
    assert client.post("/v1/admin/reload", headers={"X-API-Key": "k-admin"}).json()["reloaded"] is True


def test_predict_shape(client):
    r = client.post("/v1/predict", json={"records": [RECORD, RECORD | {"poutcome": "success"}]},
                    headers={"X-API-Key": "k-scorer"}).json()
    assert r["model"]["version"] == "3" and len(r["predictions"]) == 2
    p = [x["probability"] for x in r["predictions"]]
    assert all(0 <= x <= 1 for x in p) and p[1] > p[0]
    assert all(x["label"] == ("yes" if x["probability"] >= 0.3 else "no") for x in r["predictions"])


@pytest.mark.parametrize("bad", [
    {"job": "astronaut"}, {"age": 5}, {"pdays": -1}, {"euribor3m": "high"}, {"duration": 120},
])
def test_input_validation(client, bad):
    r = client.post("/v1/predict", json={"records": [RECORD | bad]}, headers={"X-API-Key": "k-scorer"})
    assert r.status_code == 422


def test_batch_limits(client):
    h = {"X-API-Key": "k-scorer"}
    assert client.post("/v1/predict", json={"records": []}, headers=h).status_code == 422
    assert client.post("/v1/predict", json={"records": [RECORD] * 1001}, headers=h).status_code == 422
