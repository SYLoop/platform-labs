"""Layer 2 of the eval harness: Jev-based claim verification.

Modeled on the Jev-style evaluator in the job-hunt pipeline (atomic
claims, one snap judgment per question, gates computed in code), but
implemented standalone here: no imports from any other repo.

For each sampled RAG answer this module asks model jev-1.14 (OpenCode
Go route, POST https://opencode.ai/zen/go/v1/systemone) three families
of atomic questions:

- groundedness: one Choice per atomic claim in the answer —
  "How does `context` relate to `claims[i]`?"
  (supports / contradicts / says_nothing)
- relevance: one Noul per retrieved document —
  "Is `context[j]` relevant to `query`?"
- completeness: one Noul per sub-question of the query —
  "Does `answer` address `sub_questions[k]`?" (or a single overall
  Noul when the case defines no sub-questions)

Per-claim verdicts are aggregated in code into pass rates
(Choice supports counts as pass at confidence >= 0.8; Noul passes at
P(true) >= 0.7; 0.3-0.7 is the review band, per the TypeSafe starting
points the pipeline already uses).

The API key comes ONLY from the OPENCODE_API_KEY environment variable.
When it is unset, `evaluate_answer` returns status "skipped" and the
deterministic layer still runs. Transport failure returns status
"unavailable" (fail closed: layer 2 reports no verdicts rather than
inventing them).
"""
from __future__ import annotations

import http.client
import json
import os
import random
import re
import time
import urllib.error
import urllib.request
import uuid

URL = "https://opencode.ai/zen/go/v1/systemone"
MODEL = "jev-1.14"
CHOICE_ACCEPT = 0.8
NOUL_YES = 0.7
NOUL_NO = 0.3
RETRY_STATUSES = {408, 429, 500, 502, 503, 504, 529}
UA = (
    "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) "
    "Chrome/150.0.7871.186 Safari/537.36"
)


class JevUnavailableError(RuntimeError):
    """Transport/HTTP failure after retries. Fail closed."""


# ---------------------------------------------------------------- client
class JevClient:
    """Minimal standalone System One client for the OpenCode Go route."""

    def __init__(
        self,
        api_key: str,
        model: str = MODEL,
        timeout: int = 15,
        max_attempts: int = 3,
        total_budget_s: int = 60,
    ):
        self.api_key = api_key
        self.model = model
        self.timeout = timeout
        self.max_attempts = max_attempts
        self.total_budget_s = total_budget_s
        self.session = str(uuid.uuid4())  # one session per client

    def call(self, state: dict, questions: dict) -> dict:
        """POST one call; returns the parsed response dict.
        Raises JevUnavailableError when retries are exhausted."""
        body = json.dumps(
            {"model": self.model, "state": state, "questions": questions}
        ).encode()
        req = urllib.request.Request(
            URL,
            data=body,
            headers={
                "Authorization": "Bearer " + self.api_key,
                "Content-Type": "application/json",
                "x-opencode-session": self.session,
                "User-Agent": UA,
            },
            method="POST",
        )
        deadline = time.monotonic() + self.total_budget_s
        delay = 0.5
        last_err: object = None
        for attempt in range(self.max_attempts):
            try:
                with urllib.request.urlopen(req, timeout=self.timeout) as r:
                    return json.loads(r.read().decode())
            except urllib.error.HTTPError as e:
                detail = e.read().decode()[:300]
                last_err = f"HTTP {e.code}: {detail}"
                if e.code in RETRY_STATUSES and attempt < self.max_attempts - 1:
                    wait = delay + random.uniform(0, 0.25)
                    if time.monotonic() + wait > deadline:
                        break
                    time.sleep(wait)
                    delay *= 2
                    continue
                raise JevUnavailableError(f"Jev HTTP {e.code}: {detail}")
            except (urllib.error.URLError, http.client.HTTPException,
                    ConnectionError, TimeoutError) as e:
                last_err = e
                if attempt < self.max_attempts - 1:
                    wait = delay + random.uniform(0, 0.25)
                    if time.monotonic() + wait > deadline:
                        break
                    time.sleep(wait)
                    delay *= 2
                    continue
                raise JevUnavailableError(
                    f"Jev request failed after {self.max_attempts} attempts: {e}"
                )
        raise JevUnavailableError(f"Jev request failed: {last_err}")


def parse_answers(result: dict) -> tuple[dict, dict]:
    """Split a System One response into choices {qid: (choice,
    confidence)} and nouls {qid: P(true)}."""
    choices: dict[str, tuple] = {}
    nouls: dict[str, float] = {}
    for qid, ans in (result.get("answers") or {}).items():
        if ans.get("type") == "choice":
            choices[qid] = (ans.get("choice"), ans.get("confidence"))
        elif ans.get("type") == "noul":
            nouls[qid] = ans.get("noul")
    return choices, nouls


# ---------------------------------------------------------------- claims
def decompose_claims(answer: str) -> list[str]:
    """Split an answer into atomic claims.

    The POC generator is extractive (its answers are sentences lifted
    from retrieved documents), so sentence-level decomposition is a
    faithful atomic split here. For a free-form LLM generator, replace
    this with a model-based decomposer behind the same signature.
    """
    parts = re.split(r"(?<=[.!?])\s+", answer.strip())
    claims: list[str] = []
    for part in parts:
        part = part.strip()
        if len(part) >= 15 and part not in claims:
            claims.append(part)
    return claims


def _choice_q(index: int) -> dict:
    return {
        "type": "choice",
        "instructions": f"How does `context` relate to `claims[{index}]`?",
        "criteria": {
            "supports": "The context states the claim or directly implies it is true",
            "contradicts": "The context states the opposite of the claim or implies it is false",
            "says_nothing": "The context does not address what the claim asserts, either way",
        },
    }


def _noul_q(instructions: str, true_c: str, false_c: str) -> dict:
    return {
        "type": "noul",
        "instructions": instructions,
        "criteria": {"true": true_c, "false": false_c},
    }


# ---------------------------------------------------------------- evaluate
def evaluate_answer(
    query: str,
    answer: str,
    documents: list[dict],
    sub_questions: list[str] | None = None,
    client: JevClient | None = None,
) -> dict:
    """Run the Jev layer over one RAG answer.

    Returns a dict with status "ok" | "skipped" | "unavailable" |
    "no_claims" and, on "ok", per-dimension pass rates plus the raw
    per-claim verdicts.
    """
    if client is None:
        api_key = os.environ.get("OPENCODE_API_KEY", "").strip()
        if not api_key:
            return {
                "status": "skipped",
                "reason": "OPENCODE_API_KEY not set; Jev layer skipped",
            }
        client = JevClient(api_key)

    claims = decompose_claims(answer)
    if not claims:
        return {"status": "no_claims", "reason": "answer produced no atomic claims"}

    sub_questions = sub_questions or []
    state = {
        "query": query,
        "answer": answer,
        "claims": claims,
        "context": [f"{d['title']}: {d['content']}" for d in documents],
        "sub_questions": sub_questions,
    }
    questions: dict[str, dict] = {}
    for i in range(len(claims)):
        questions[f"claim_{i}"] = _choice_q(i)
    for j in range(len(documents)):
        questions[f"doc_{j}"] = _noul_q(
            f"Is `context[{j}]` relevant to `query`?",
            "The document addresses the query's topic or a part of it",
            "The document is about a different topic than the query",
        )
    if sub_questions:
        for k in range(len(sub_questions)):
            questions[f"subq_{k}"] = _noul_q(
                f"Does `answer` address `sub_questions[{k}]`?",
                "The answer covers the sub-question with substantive content",
                "The answer ignores the sub-question or only mentions it in passing",
            )
    else:
        questions["complete_0"] = _noul_q(
            "Does `answer` fully address `query`?",
            "The answer covers everything the query asks",
            "The answer misses a material part of the query",
        )

    try:
        result = client.call(state, questions)
    except JevUnavailableError as e:
        return {"status": "unavailable", "reason": str(e)}

    choices, nouls = parse_answers(result)

    claim_verdicts = []
    grounded_pass = 0
    for i, claim in enumerate(claims):
        choice, conf = choices.get(f"claim_{i}", (None, None))
        passed = choice == "supports" and (conf or 0) >= CHOICE_ACCEPT
        grounded_pass += 1 if passed else 0
        claim_verdicts.append(
            {"claim": claim, "choice": choice, "confidence": conf, "pass": passed}
        )

    doc_verdicts = []
    relevant_pass = 0
    for j, doc in enumerate(documents):
        p = nouls.get(f"doc_{j}")
        passed = p is not None and p >= NOUL_YES
        relevant_pass += 1 if passed else 0
        doc_verdicts.append({"doc_id": doc["id"], "noul": p, "pass": passed})

    comp_keys = [q for q in questions if q.startswith(("subq_", "complete_"))]
    comp_scores = [nouls[q] for q in comp_keys if nouls.get(q) is not None]
    comp_pass = sum(1 for s in comp_scores if s >= NOUL_YES)

    return {
        "status": "ok",
        "model": result.get("model", client.model),
        "groundedness": {
            "pass_rate": grounded_pass / len(claims),
            "claims": claim_verdicts,
        },
        "relevance": {
            "pass_rate": (relevant_pass / len(documents)) if documents else None,
            "documents": doc_verdicts,
        },
        "completeness": {
            "pass_rate": (comp_pass / len(comp_scores)) if comp_scores else None,
            "scores": comp_scores,
        },
    }
