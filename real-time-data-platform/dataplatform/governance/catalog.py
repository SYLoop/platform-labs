"""Load the classification catalog and answer: what class is this column,
and what does role R see for it.

Two sources, chosen by CATALOG_SOURCE:
  file (default)  catalog/classification.yaml (frozen; see its header comment)
  api             the data-catalog service, at the version this consumer pins:
                  CATALOG_API_URL, CATALOG_API_VERSION (version id), CATALOG_API_TOKEN
"""
from __future__ import annotations

import hashlib
import json
import os
import urllib.request
from dataclasses import dataclass
from pathlib import Path

import yaml

from dataplatform.config import settings


@dataclass
class Catalog:
    raw: dict
    sha256: str
    source: str = "file"
    version: int | None = None

    @classmethod
    def load(cls, path: str | None = None) -> "Catalog":
        if path is None and os.environ.get("CATALOG_SOURCE", "file") == "api":
            return cls.from_api()
        p = Path(path or settings().catalog_path)
        body = p.read_bytes()
        return cls(yaml.safe_load(body), hashlib.sha256(body).hexdigest())

    @classmethod
    def from_api(cls, base_url: str | None = None, version: str | None = None,
                 token: str | None = None, timeout: float = 10.0) -> "Catalog":
        base = (base_url or os.environ["CATALOG_API_URL"]).rstrip("/")
        pinned = version or os.environ["CATALOG_API_VERSION"]
        key = token or os.environ["CATALOG_API_TOKEN"]
        request = urllib.request.Request(f"{base}/api/v1/catalog_versions/{pinned}",
                                         headers={"Authorization": f"Bearer {key}"})
        with urllib.request.urlopen(request, timeout=timeout) as response:
            body = json.load(response)
        return cls(body["document"], body["sha256"], source="api", version=body["id"])

    def report(self) -> dict:
        """What a run report states about the catalog it used."""
        return {"source": self.source, "version": self.version, "sha256": self.sha256}

    @property
    def roles(self) -> list[str]:
        return list(self.raw["roles"])

    @property
    def tables(self) -> dict:
        return self.raw["tables"]

    def column(self, model: str, column: str) -> dict | None:
        """Classification for a source table or warehouse model column."""
        if model in self.tables:
            return self.tables[model]["columns"].get(column)
        spec = self.raw.get("models", {}).get(model)
        if spec is None:
            return None
        if column in (spec.get("columns") or {}):
            return spec["columns"][column]
        if spec.get("from"):
            return self.tables[spec["from"]]["columns"].get(column)
        return None

    def treatment(self, role: str, cls_name: str) -> str:
        return self.raw["roles"][role][cls_name]

    def pii_columns(self, table: str) -> list[str]:
        return [c for c, v in self.tables[table]["columns"].items() if v["class"] == "pii"]
