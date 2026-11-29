"""Text embedders.

The service only depends on the `Embedder` interface. The default
implementation, `HashingEmbedder`, is a deterministic local stub (feature
hashing over word tokens) so the service runs with no model downloads and no
API keys. To use a real model, implement `Embedder.embed` with e.g.
sentence-transformers or a hosted embeddings API and return vectors of
the same dimension the `documents` table was created with.
"""
from __future__ import annotations

import hashlib
import math
import os
import re

_TOKEN_RE = re.compile(r"[a-z0-9]+")
DEFAULT_DIM = int(os.environ.get("EMBED_DIM", "384"))


def tokenize(text: str) -> list[str]:
    return _TOKEN_RE.findall(text.lower())


class Embedder:
    """Interface every embedder must satisfy."""

    dim: int = DEFAULT_DIM

    def embed(self, text: str) -> list[float]:
        raise NotImplementedError

    def embed_batch(self, texts: list[str]) -> list[list[float]]:
        return [self.embed(t) for t in texts]


class HashingEmbedder(Embedder):
    """Deterministic feature-hashing embedder (stub for a real model).

    Each token votes +/-1 into one bucket chosen by its hash; the result
    is L2-normalised, so cosine similarity reduces to a dot product.
    Documents and queries sharing vocabulary land close together, which
    is all the demo and the eval harness need.
    """

    def __init__(self, dim: int = DEFAULT_DIM):
        self.dim = dim

    def embed(self, text: str) -> list[float]:
        vec = [0.0] * self.dim
        for tok in tokenize(text):
            digest = hashlib.md5(tok.encode("utf-8")).digest()
            idx = int.from_bytes(digest[:4], "little") % self.dim
            vec[idx] += 1.0 if digest[4] % 2 == 0 else -1.0
        norm = math.sqrt(sum(v * v for v in vec)) or 1.0
        return [v / norm for v in vec]


def vector_literal(vec: list[float]) -> str:
    """Format a vector as a pgvector literal: '[0.1,0.2,...]'."""
    return "[" + ",".join(f"{v:.6f}" for v in vec) + "]"
