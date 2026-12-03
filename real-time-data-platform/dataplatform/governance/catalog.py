"""Load catalog/classification.yaml and answer: what class is this column,
and what does role R see for it."""
from __future__ import annotations

import hashlib
from dataclasses import dataclass
from pathlib import Path

import yaml

from dataplatform.config import settings


@dataclass
class Catalog:
    raw: dict
    sha256: str

    @classmethod
    def load(cls, path: str | None = None) -> "Catalog":
        p = Path(path or settings().catalog_path)
        body = p.read_bytes()
        return cls(yaml.safe_load(body), hashlib.sha256(body).hexdigest())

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
