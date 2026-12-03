"""Adapter-specific API-shape and config tests (offline)."""
import json

import pytest

from app import graph
from app.graph import ExtractiveGenerator
from app.providers import get_generator
from app.providers.base import ProviderError
from app.providers.bedrock import BedrockGenerator
from app.providers.vertex import VertexGenerator
from app.seed import SAMPLE_DOCS
from eval.mock_providers import mock_bedrock, mock_vertex

DOCS = [dict(d) for d in SAMPLE_DOCS[:2]]


def test_bedrock_uses_converse_with_expected_shape():
    g = mock_bedrock(model_id="mock.model-v1")
    g.generate("q?", DOCS)
    r = g.mock_faults.requests[0]
    assert r["operation"] == "Converse"
    assert r["url"].endswith("/model/mock.model-v1/converse")
    assert r["body"]["system"][0]["text"]
    assert r["body"]["messages"][0]["role"] == "user"
    assert r["body"]["inferenceConfig"] == {"maxTokens": 400, "temperature": 0.0}


def test_vertex_url_and_body_shape():
    g = mock_vertex()
    g.generate("q?", DOCS)
    r = g.mock_faults.requests[0]
    assert r["url"] == ("https://us-central1-aiplatform.googleapis.com/v1/projects/mock-project/"
                        "locations/us-central1/publishers/google/models/mock-model:generateContent")
    assert r["body"]["generationConfig"] == {"maxOutputTokens": 400, "temperature": 0.0}
    assert r["headers"]["Authorization"] == "Bearer mock-token"


def test_vertex_global_location_host():
    g = VertexGenerator(project="p", location="global", model="m", transport=None,
                        token_provider=lambda: "t")
    assert g.url.startswith("https://aiplatform.googleapis.com/v1/projects/p/locations/global/")


def test_vertex_safety_block_without_candidates_is_error():
    g = VertexGenerator(project="p", model="m", token_provider=lambda: "t",
                        transport=lambda *a, **k: (200, json.dumps(
                            {"promptFeedback": {"blockReason": "SAFETY"}}).encode()))
    with pytest.raises(ProviderError):
        g.generate("q", DOCS)


def test_vertex_auth_failure_is_normalised():
    def boom():
        raise RuntimeError("DefaultCredentialsError: no ADC")
    g = VertexGenerator(project="p", model="m", token_provider=boom, transport=lambda *a, **k: (200, b""))
    with pytest.raises(ProviderError, match="no ADC"):
        g.generate("q", DOCS)


def test_empty_model_answer_is_error():
    g = VertexGenerator(project="p", model="m", token_provider=lambda: "t",
                        transport=lambda *a, **k: (200, json.dumps({"candidates": [
                            {"content": {"parts": [{"text": "  "}]}}]}).encode()))
    with pytest.raises(ProviderError, match="empty"):
        g.generate("q", DOCS)


def test_missing_config_fails_with_clear_message(monkeypatch):
    for v in ("BEDROCK_MODEL_ID", "VERTEX_PROJECT", "VERTEX_MODEL"):
        monkeypatch.delenv(v, raising=False)
    with pytest.raises(ProviderError, match="BEDROCK_MODEL_ID"):
        BedrockGenerator()
    with pytest.raises(ProviderError, match="VERTEX_PROJECT"):
        VertexGenerator()


class TestSelectionByConfig:
    def test_default_is_extractive(self, monkeypatch):
        monkeypatch.delenv("LLM_PROVIDER", raising=False)
        assert isinstance(get_generator(), ExtractiveGenerator)

    def test_env_selects_bedrock(self, monkeypatch):
        monkeypatch.setenv("LLM_PROVIDER", "bedrock")
        monkeypatch.setenv("BEDROCK_MODEL_ID", "x.model")
        monkeypatch.setenv("AWS_REGION", "us-west-2")
        g = get_generator()
        assert isinstance(g, BedrockGenerator) and g.region == "us-west-2"

    def test_env_selects_vertex(self, monkeypatch):
        monkeypatch.setenv("LLM_PROVIDER", "VERTEX")
        monkeypatch.setenv("VERTEX_PROJECT", "p")
        monkeypatch.setenv("VERTEX_MODEL", "m")
        assert isinstance(get_generator(), VertexGenerator)

    def test_unknown_provider_rejected(self, monkeypatch):
        monkeypatch.setenv("LLM_PROVIDER", "nope")
        with pytest.raises(ValueError):
            get_generator()


def test_graph_runs_end_to_end_with_each_adapter():
    for mk in (mock_bedrock, mock_vertex):
        graph.set_generator(mk())
        try:
            out = graph.run_rag("How does pgvector store embeddings and search them?")
        finally:
            graph.set_generator(None)
        assert out["answer"] and out["eval_score"] >= graph.GROUNDING_THRESHOLD


def test_provider_outage_falls_back_to_extractive():
    from eval.mock_providers import Faults
    g = mock_vertex(faults=Faults(*[{"status": 403, "code": "PERMISSION_DENIED"}]))
    graph.set_generator(g)
    try:
        out = graph.run_rag("How does pgvector store embeddings and search them?")
    finally:
        graph.set_generator(None)
    assert out["answer"] and g.calls == 1
