"""Client for agent-governance services/spend (budget gate + pricing).

Before a model call the generator asks POST /v1/decisions whether the
session may spend (allow / warn / hold). After the call it reports the
token counts to POST /v1/usage; the spend service prices them with its
operator pricing table and returns cost_usd. The cost therefore comes
from the same ledger that enforces budgets, not from a second price list
inside this app.

Config (env):
  GOVERNANCE_SPEND_URL   base URL of the control plane, e.g. http://api:8080
                         (unset = no gate, no pricing; spans say priced=false)
  GOVERNANCE_TENANT_ID   control-plane tenant id (UUID from POST /v1/tenants)
  GOVERNANCE_ENDPOINT_ID default "agentic-retrieval"
  GOVERNANCE_HARNESS_ID  default "langgraph"
  GOVERNANCE_REPO        default "SYLoop/platform-labs"
A spend-service outage never takes the API down: the gate fails open
(action "unknown") and the cost is left unpriced.
"""
from __future__ import annotations

import json
import logging
import os
import urllib.error
import urllib.request
import uuid
from dataclasses import dataclass
from datetime import datetime, timezone

from opentelemetry import propagate

log = logging.getLogger(__name__)


@dataclass
class Decision:
    action: str  # allow | warn | hold | unknown
    reason: str = ""


@dataclass
class Priced:
    priced: bool
    cost_usd: float = 0.0
    duplicate: bool = False


def _post(url: str, body: dict, timeout: float = 5.0) -> dict:
    headers = {"Content-Type": "application/json"}
    if body.get("tenant_id"):
        headers["X-Tenant-ID"] = body["tenant_id"]  # control-plane tenant header
    # W3C traceparent, so the control plane's spend.decide / ingest spans join
    # the agent-session trace.
    propagate.inject(headers)
    req = urllib.request.Request(url, data=json.dumps(body).encode(), headers=headers, method="POST")
    with urllib.request.urlopen(req, timeout=timeout) as r:
        return json.loads(r.read() or b"{}")


class SpendClient:
    def __init__(self, base_url: str | None = None, transport=_post):
        self.base_url = (base_url if base_url is not None
                         else os.environ.get("GOVERNANCE_SPEND_URL", "")).rstrip("/")
        self.tenant = os.environ.get("GOVERNANCE_TENANT_ID", "local")
        self.endpoint = os.environ.get("GOVERNANCE_ENDPOINT_ID", "agentic-retrieval")
        self.harness = os.environ.get("GOVERNANCE_HARNESS_ID", "langgraph")
        self.repo = os.environ.get("GOVERNANCE_REPO", "SYLoop/platform-labs")
        self._post = transport

    @property
    def enabled(self) -> bool:
        return bool(self.base_url)

    def _who(self, session_id: str, user_id: str, model: str) -> dict:
        return {
            "tenant_id": self.tenant, "user_id": user_id, "endpoint_id": self.endpoint,
            "harness_id": self.harness, "model": model, "session_id": session_id,
            "repo": self.repo,
        }

    def decide(self, *, session_id: str, user_id: str, model: str) -> Decision:
        if not self.enabled:
            return Decision("unknown", "spend service not configured")
        body = self._who(session_id, user_id, model)
        body["at"] = datetime.now(timezone.utc).isoformat()
        try:
            got = self._post(f"{self.base_url}/v1/decisions", body)
        except (urllib.error.URLError, OSError, ValueError) as exc:
            log.warning("spend decide failed open: %s", exc)
            return Decision("unknown", f"spend service unavailable: {type(exc).__name__}")
        return Decision(str(got.get("action", "unknown")), str(got.get("reason", "")))

    def report(self, *, session_id: str, user_id: str, model: str,
               input_tokens: int, output_tokens: int, event_id: str | None = None) -> Priced:
        if not self.enabled:
            return Priced(False)
        body = self._who(session_id, user_id, model)
        body.update({
            "event_id": event_id or str(uuid.uuid4()),
            "input_tokens": int(input_tokens or 0), "output_tokens": int(output_tokens or 0),
            "cache_tokens": 0, "occurred_at": datetime.now(timezone.utc).isoformat(),
            "metering": "api_key",
        })
        try:
            got = self._post(f"{self.base_url}/v1/usage", body)
        except (urllib.error.URLError, OSError, ValueError) as exc:
            log.warning("spend usage report failed: %s", exc)
            return Priced(False)
        try:
            cost = float(got.get("cost_usd") or 0)
        except ValueError:
            cost = 0.0
        return Priced(bool(got.get("priced")), cost, bool(got.get("duplicate")))
