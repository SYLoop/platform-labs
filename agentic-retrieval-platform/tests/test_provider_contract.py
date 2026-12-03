"""Provider contract: every Generator implementation must satisfy these.

Parametrised over the existing generator (extractive) and both new
adapters (Bedrock, Vertex) running over offline network stand-ins.
Live variants of the same contract run only when the gating env from
docs/runbook-live-providers.md exists; otherwise they are SKIPPED with
the reason shown.
"""
import os

import pytest

from app.graph import ExtractiveGenerator, Generator
from app.providers import get_generator
from app.providers.base import NO_DOCS_ANSWER, LLMGenerator, ProviderError
from app.retrieval import Doc
from app.seed import SAMPLE_DOCS
from eval.mock_providers import Faults, mock_bedrock, mock_vertex

DOCS = [dict(d) for d in SAMPLE_DOCS[:3]]
Q = "How does pgvector store embeddings and search them?"


def _live(name, envs):
    missing = [e for e in envs if not os.environ.get(e)]
    return pytest.param(
        lambda: get_generator(name), id=f"{name}-live",
        marks=pytest.mark.skipif(bool(missing), reason=f"gated: set {', '.join(missing)}"))


PROVIDERS = [
    pytest.param(ExtractiveGenerator, id="extractive"),
    pytest.param(mock_bedrock, id="bedrock-mock"),
    pytest.param(mock_vertex, id="vertex-mock"),
    _live("bedrock", ["LLM_PROVIDER_LIVE_BEDROCK", "BEDROCK_MODEL_ID", "AWS_REGION"]),
    _live("vertex", ["LLM_PROVIDER_LIVE_VERTEX", "VERTEX_PROJECT", "VERTEX_MODEL"]),
]


@pytest.fixture(params=PROVIDERS)
def gen(request):
    return request.param()


def test_implements_existing_interface(gen):
    assert isinstance(gen, Generator)


def test_returns_nonempty_string(gen):
    out = gen.generate(Q, DOCS)
    assert isinstance(out, str) and out.strip()


def test_no_documents_returns_guard_message(gen):
    assert gen.generate(Q, []) == NO_DOCS_ANSWER
    if isinstance(gen, LLMGenerator):
        before = gen.calls
        gen.generate(Q, [])
        assert gen.calls == before, "must not call the model without context"


def test_does_not_mutate_inputs(gen):
    import copy
    docs = copy.deepcopy(DOCS)
    gen.generate(Q, docs)
    assert docs == DOCS


def test_accepts_retrieval_output_shape(gen):
    # hybrid_search_local returns dicts with id/title/content/score keys
    from app import retrieval
    from app.embedder import HashingEmbedder
    top = retrieval.hybrid_search_local(Q, [Doc(**d) for d in SAMPLE_DOCS], limit=5,
                                        embedder=HashingEmbedder())
    assert gen.generate(Q, top).strip()


@pytest.mark.parametrize("mk", [mock_bedrock, mock_vertex], ids=["bedrock", "vertex"])
class TestLLMAdapters:
    def test_prompt_carries_question_and_all_documents(self, mk):
        g = mk()
        g.generate(Q, DOCS)
        sent = str(g.mock_faults.requests[-1]["body"])
        assert Q in sent
        for d in DOCS:
            assert d["title"] in sent

    def test_usage_metadata_captured(self, mk):
        g = mk()
        g.generate(Q, DOCS)
        assert g.last_usage["input_tokens"] > 0 and g.last_usage["output_tokens"] > 0
        assert g.last_usage["stop_reason"] in {"end_turn", "STOP"}

    def test_deterministic_request_for_same_input(self, mk):
        g = mk()
        a = g.generate(Q, DOCS)
        b = g.generate(Q, DOCS)
        r = g.mock_faults.requests
        assert a == b and r[-1]["body"] == r[-2]["body"]

    def test_transient_error_retried_then_succeeds(self, mk):
        g = mk(faults=Faults({"status": 429,
                              "code": "ThrottlingException"}))
        assert g.generate(Q, DOCS).strip()
        assert g.calls == 2

    def test_retry_budget_exhausted_raises_normalised_error(self, mk):
        f = Faults(*[{"status": 429, "code": "ThrottlingException"}] * 5)
        g = mk(faults=f)
        with pytest.raises(ProviderError) as e:
            g.generate(Q, DOCS)
        assert e.value.retryable and e.value.provider == g.name
        assert g.calls == g.max_attempts

    def test_non_retryable_error_fails_fast(self, mk):
        code = "AccessDeniedException" if mk is mock_bedrock else "PERMISSION_DENIED"
        g = mk(faults=Faults({"status": 403, "code": code}))
        with pytest.raises(ProviderError) as e:
            g.generate(Q, DOCS)
        assert not e.value.retryable and g.calls == 1

    def test_no_secret_material_in_repr_or_error(self, mk):
        g = mk(faults=Faults({"status": 403, "code": "AccessDeniedException"}))
        with pytest.raises(ProviderError) as e:
            g.generate(Q, DOCS)
        blob = repr(g) + str(e.value)
        assert "MOCKSECRET" not in blob and "mock-token" not in blob
