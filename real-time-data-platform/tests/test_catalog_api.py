"""Masking generator reads its rules from the data-catalog API at a pinned version.

A local stub answers like the API (GET /api/v1/catalog_versions/<id>, bearer
auth, document + sha256). The generated Snowflake policies must match the
file-sourced ones; only the sha256 header line may differ, since it names the source.
"""
import hashlib
import json
import threading
import urllib.error
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path

import pytest
import yaml

from dataplatform.governance import enforce
from dataplatform.governance.catalog import Catalog

ROOT = Path(__file__).resolve().parents[1]
FILE = ROOT / "catalog" / "classification.yaml"
TOKEN = "dcat_test_token"
VERSION_ID = 7


def _canonical_sha(doc) -> str:
    return hashlib.sha256(json.dumps(doc, sort_keys=True, separators=(",", ":"), ensure_ascii=False).encode()).hexdigest()


@pytest.fixture
def api_url():
    doc = yaml.safe_load(FILE.read_text())
    # sort_keys: like the API's jsonb-stored document, the served key order is not the file's.
    body = json.dumps({"id": VERSION_ID, "sha256": _canonical_sha(doc), "document": doc}, sort_keys=True).encode()

    class Handler(BaseHTTPRequestHandler):
        def do_GET(self):
            if self.headers.get("Authorization") != f"Bearer {TOKEN}":
                self.send_response(401)
            elif self.path != f"/api/v1/catalog_versions/{VERSION_ID}":
                self.send_response(404)
            else:
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.end_headers()
                self.wfile.write(body)
                return
            self.end_headers()

        def log_message(self, *args):
            pass

    server = HTTPServer(("127.0.0.1", 0), Handler)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    yield f"http://127.0.0.1:{server.server_address[1]}"
    server.shutdown()
    server.server_close()


def test_api_source_loads_the_pinned_version(api_url):
    cat = Catalog.from_api(api_url, str(VERSION_ID), TOKEN)

    assert cat.source == "api"
    assert cat.report() == {"source": "api", "version": VERSION_ID, "sha256": cat.sha256}
    assert "customers" in cat.tables


def test_api_rejects_a_wrong_token(api_url):
    with pytest.raises(urllib.error.HTTPError) as err:
        Catalog.from_api(api_url, str(VERSION_ID), "dcat_wrong")
    assert err.value.code == 401


def test_env_switch_selects_the_source_and_file_stays_the_default(api_url, monkeypatch):
    monkeypatch.delenv("CATALOG_SOURCE", raising=False)
    assert Catalog.load().source == "file"

    monkeypatch.setenv("CATALOG_SOURCE", "api")
    monkeypatch.setenv("CATALOG_API_URL", api_url)
    monkeypatch.setenv("CATALOG_API_VERSION", str(VERSION_ID))
    monkeypatch.setenv("CATALOG_API_TOKEN", TOKEN)
    assert Catalog.load().report()["version"] == VERSION_ID


def test_generated_policies_match_the_file_source(api_url):
    from_file = enforce.snowflake_sql(Catalog.load(str(FILE)))
    from_api = enforce.snowflake_sql(Catalog.from_api(api_url, str(VERSION_ID), TOKEN))

    def statements(sql: str) -> list[str]:
        # The API stores the document as jsonb, which does not keep key order, so
        # the ALTER statements can come out in another order. The set must match.
        return sorted(line for line in sql.splitlines() if not line.startswith("-- catalog sha256:"))

    assert statements(from_api) == statements(from_file)
