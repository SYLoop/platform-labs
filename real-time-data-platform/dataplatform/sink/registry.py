"""Minimal Apicurio Registry v3 client: resolve a content id (from the
Confluent-style wire header the Apicurio converter writes: magic byte 0 +
4-byte id) to a parsed Avro schema, following schema references
(Debezium envelopes reference their Value/Source records by name)."""
from __future__ import annotations

import io
import json
import struct
from functools import lru_cache

import fastavro
import requests


class Registry:
    def __init__(self, url: str):
        self.base = url.rstrip("/") + "/apis/registry/v3"
        self._parsed: dict[int, dict] = {}
        self._raw: dict[int, dict] = {}
        self.named: dict[int, dict] = {}

    def _get(self, path: str):
        r = requests.get(self.base + path, timeout=10)
        r.raise_for_status()
        return r

    def raw_schema(self, content_id: int) -> dict:
        if content_id not in self._raw:
            self._raw[content_id] = self._get(f"/ids/contentIds/{content_id}").json()
        return self._raw[content_id]

    def _named(self, content_id: int, named: dict) -> None:
        refs = self._get(f"/ids/contentIds/{content_id}/references").json()
        for ref in refs:
            group = ref.get("groupId") or "default"
            if ref["name"] in named:
                continue
            path = f"/groups/{group}/artifacts/{ref['artifactId']}/versions/{ref['version']}"
            meta = self._get(path).json()
            self._named(meta["contentId"], named)
            content = self._get(path + "/content").json()
            fastavro.parse_schema(content, named_schemas=named)

    def schema(self, content_id: int) -> dict:
        if content_id not in self._parsed:
            named: dict = {}
            self._named(content_id, named)
            self._parsed[content_id] = fastavro.parse_schema(self.raw_schema(content_id), named_schemas=named)
            self.named[content_id] = named
        return self._parsed[content_id]

    def decode(self, payload: bytes | None):
        if payload is None:
            return None, None
        magic, content_id = struct.unpack(">bI", payload[:5])
        if magic != 0:
            raise ValueError(f"unexpected magic byte {magic}")
        schema = self.schema(content_id)
        return fastavro.schemaless_reader(io.BytesIO(payload[5:]), schema), (schema, self.named[content_id])


def value_fields(envelope_schema: dict, named: dict | None = None) -> list[dict]:
    """The table's column definitions (the 'Value' record inside the envelope);
    referenced records arrive as names and are resolved through `named`."""
    named = named or {}
    for f in envelope_schema["fields"]:
        if f["name"] == "after":
            for t in f["type"]:
                if isinstance(t, str) and t in named:
                    t = named[t]
                if isinstance(t, dict) and t.get("type") == "record":
                    return t["fields"]
    raise ValueError("no 'after' record in envelope schema")
