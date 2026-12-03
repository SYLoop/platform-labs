"""Offline stand-ins for the Bedrock and Vertex endpoints.

The adapters under test are the REAL classes. Only the network edge is
replaced:
  * Bedrock: a real boto3 `bedrock-runtime` client with dummy static
    credentials; a `before-call` hook short-circuits the HTTP request
    after botocore has validated the Converse parameters against the AWS
    service model, and returns a response in the documented Converse
    shape. No socket is opened.
  * Vertex: an injected transport that validates the request body shape
    and returns a documented generateContent response.
The simulated "model" re-reads the numbered passages out of the prompt
and answers extractively, so parity numbers measure adapter/plumbing
parity, NOT model quality. Live numbers need the gated accounts.
"""
from __future__ import annotations

import json
import re

from app.graph import ExtractiveGenerator
from app.providers.bedrock import BedrockGenerator
from app.providers.vertex import VertexGenerator

_PASSAGE = re.compile(r"\[(\d+)\] (.*?)\n(.*?)(?=\n\n\[\d+\] |\n\nQuestion: )", re.S)


def simulated_model(prompt: str) -> str:
    docs = [{"title": t, "content": c} for _, t, c in _PASSAGE.findall(prompt)]
    q = prompt.rsplit("Question: ", 1)[1].rsplit("\nAnswer:", 1)[0]
    return ExtractiveGenerator().generate(q, docs)


def _tokens(text: str) -> int:
    return max(1, round(len(text.split()) * 1.3))  # rough, mock only


class Faults:
    """Queue of failures to inject before the next successful reply."""

    def __init__(self, *faults):
        self.queue = list(faults)
        self.requests: list[dict] = []


def mock_bedrock(model_id: str = "mock.model-v1", region: str = "us-east-1",
                 faults: Faults | None = None) -> BedrockGenerator:
    import boto3
    from botocore.awsrequest import AWSResponse

    faults = faults or Faults()
    client = boto3.client("bedrock-runtime", region_name=region,
                          aws_access_key_id="MOCKKEY", aws_secret_access_key="MOCKSECRET")

    def hook(model, params, request_signer, context, **_):
        body = json.loads(params["body"])
        faults.requests.append({"operation": model.name, "url": params["url_path"], "body": body})
        if faults.queue:
            f = faults.queue.pop(0)
            return AWSResponse(params["url"], f["status"], {}, None), {
                "Error": {"Code": f["code"], "Message": "injected"},
                "ResponseMetadata": {"HTTPStatusCode": f["status"]}}
        prompt = body["messages"][0]["content"][0]["text"]
        text = simulated_model(prompt)
        return AWSResponse(params["url"], 200, {}, None), {
            "output": {"message": {"role": "assistant", "content": [{"text": text}]}},
            "stopReason": "end_turn",
            "usage": {"inputTokens": _tokens(prompt), "outputTokens": _tokens(text),
                      "totalTokens": _tokens(prompt) + _tokens(text)},
            "metrics": {"latencyMs": 1}}

    client.meta.events.register("before-call.bedrock-runtime.Converse", hook)
    gen = BedrockGenerator(model_id=model_id, region=region, client=client, sleep=lambda s: None)
    gen.mock_faults = faults
    return gen


def mock_vertex(faults: Faults | None = None) -> VertexGenerator:
    faults = faults or Faults()

    def transport(url, headers, body, timeout=60.0):
        data = json.loads(body)
        faults.requests.append({"url": url, "headers": headers, "body": data})
        assert headers["Authorization"].startswith("Bearer "), "missing bearer token"
        assert data["contents"][0]["role"] == "user"
        assert data["systemInstruction"]["parts"][0]["text"]
        if faults.queue:
            f = faults.queue.pop(0)
            return f["status"], json.dumps({"error": {"code": f["status"], "message": "injected",
                                                      "status": f["code"]}}).encode()
        prompt = data["contents"][0]["parts"][0]["text"]
        text = simulated_model(prompt)
        return 200, json.dumps({
            "candidates": [{"content": {"role": "model", "parts": [{"text": text}]},
                            "finishReason": "STOP"}],
            "usageMetadata": {"promptTokenCount": _tokens(prompt),
                              "candidatesTokenCount": _tokens(text),
                              "totalTokenCount": _tokens(prompt) + _tokens(text)}}).encode()

    gen = VertexGenerator(project="mock-project", location="us-central1", model="mock-model",
                          transport=transport, token_provider=lambda: "mock-token",
                          sleep=lambda s: None)
    gen.mock_faults = faults
    return gen
