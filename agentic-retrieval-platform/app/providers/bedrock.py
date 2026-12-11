"""Amazon Bedrock adapter (Converse API).

Config (all env, see .env.example):
  BEDROCK_MODEL_ID   required, e.g. an Anthropic/Amazon/Meta model or an
                     inference-profile id enabled for the account
  AWS_REGION         region with that model access enabled
Credentials come from the standard boto3 chain (in-cluster: IRSA /
instance role / env). Nothing is read or stored by this module.
"""
from __future__ import annotations

import os

from .base import Completion, LLMGenerator, ProviderError

RETRYABLE_CODES = {
    "ThrottlingException", "ServiceUnavailableException",
    "ModelTimeoutException", "InternalServerException", "ModelNotReadyException",
}


class BedrockGenerator(LLMGenerator):
    name = "bedrock"
    provider_name = "aws.bedrock"

    def __init__(self, model_id: str | None = None, region: str | None = None,
                 client=None, **kw):
        super().__init__(**kw)
        self.model_id = model_id or os.environ.get("BEDROCK_MODEL_ID", "")
        if not self.model_id:
            raise ProviderError(self.name, "BEDROCK_MODEL_ID is not set")
        self.region = region or os.environ.get("AWS_REGION") or os.environ.get("AWS_DEFAULT_REGION")
        self._client = client

    @property
    def client(self):
        if self._client is None:
            import boto3
            from botocore.config import Config

            self._client = boto3.client(
                "bedrock-runtime", region_name=self.region,
                config=Config(retries={"max_attempts": 1}, read_timeout=60, connect_timeout=10),
            )
        return self._client

    def _complete(self, system: str, prompt: str) -> Completion:
        from botocore.exceptions import BotoCoreError, ClientError

        try:
            resp = self.client.converse(
                modelId=self.model_id,
                system=[{"text": system}],
                messages=[{"role": "user", "content": [{"text": prompt}]}],
                inferenceConfig={"maxTokens": self.max_tokens, "temperature": self.temperature},
            )
        except ClientError as exc:
            code = exc.response.get("Error", {}).get("Code", "ClientError")
            raise ProviderError(self.name, f"{code}: {exc.response.get('Error', {}).get('Message', '')}",
                                retryable=code in RETRYABLE_CODES) from None
        except BotoCoreError as exc:
            raise ProviderError(self.name, f"{type(exc).__name__}: {exc}", retryable=True) from None
        blocks = resp.get("output", {}).get("message", {}).get("content", [])
        text = "".join(b.get("text", "") for b in blocks)
        usage = resp.get("usage", {})
        return Completion(text, usage.get("inputTokens"), usage.get("outputTokens"),
                          resp.get("stopReason"))
