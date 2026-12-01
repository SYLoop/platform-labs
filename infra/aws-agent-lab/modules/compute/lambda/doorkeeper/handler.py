"""Doorkeeper — the lab's only always-on ingress.

A small sessions HTTP API in front of DynamoDB and SQS. It records
sessions and messages and enqueues work; it never runs the agent loop.
Workers (ECS/EKS/Batch) pick items off the queue and checkpoint their
step cursors into the work_items table. Until a consumer exists,
sessions remain in status "queued".

Auth: every route requires `Authorization: Bearer <token>`. The token
is stored in SSM; DOORKEEPER_TOKEN_PARAM is the parameter name. The
value is fetched with decryption and cached for the life of the
container (cold start / first request).

Env: SESSION_TABLE, MESSAGE_TABLE, WORK_QUEUE_URL, DOORKEEPER_TOKEN_PARAM.
"""

from __future__ import annotations

import hmac
import json
import os
import re
import time
import uuid
from decimal import Decimal

import boto3
from boto3.dynamodb.conditions import Key

# Clients are created lazily so tests can bind moto before the first
# call, and so importing this module does not require a region.
dynamodb = None
sqs = None
ssm = None


def _clients():
    """Return (dynamodb resource, sqs client, ssm client), creating them once."""
    global dynamodb, sqs, ssm
    if dynamodb is None:
        dynamodb = boto3.resource("dynamodb")
        sqs = boto3.client("sqs")
        ssm = boto3.client("ssm")
    return dynamodb, sqs, ssm

SESSION_TTL_SECONDS = 7 * 24 * 3600
TITLE_MAX_CHARS = 40
PREVIEW_MAX_CHARS = 200
OWNER_INDEX = "owner-index"

# tie-breaker so two messages in the same Unix second stay ordered
_clock_ns = 0

# Cached after the first successful SSM read in this container.
_cached_token: str | None = None

_SESSION_ID_RE = re.compile(r"^/sessions/([^/]+)$")
_MESSAGES_RE = re.compile(r"^/sessions/([^/]+)/messages$")


def handler(event, _context):
    if not _authorized(event):
        return _reply(401, {"error": "unauthorized"})

    method, path, route_key = _request_line(event)
    path_params = event.get("pathParameters") or {}

    try:
        if route_key == "POST /sessions" or (method == "POST" and path == "/sessions"):
            return _create_session(event)
        if route_key == "GET /sessions" or (method == "GET" and path == "/sessions"):
            return _list_sessions(event)
        if route_key == "GET /sessions/{session_id}" or (
            method == "GET" and _SESSION_ID_RE.match(path)
        ):
            session_id = path_params.get("session_id") or _SESSION_ID_RE.match(path).group(1)
            return _get_session(session_id)
        if route_key == "POST /sessions/{session_id}/messages" or (
            method == "POST" and _MESSAGES_RE.match(path)
        ):
            session_id = path_params.get("session_id") or _MESSAGES_RE.match(path).group(1)
            return _post_message(event, session_id)
    except json.JSONDecodeError:
        return _reply(400, {"error": "body must be JSON"})

    return _reply(404, {"error": "not found"})


# ---------------------------------------------------------------------
# Auth
# ---------------------------------------------------------------------


def _authorized(event) -> bool:
    headers = _headers(event)
    authorization = headers.get("authorization") or ""
    if not authorization.lower().startswith("bearer "):
        return False
    provided = authorization[7:].strip()
    if not provided:
        return False
    try:
        expected = _expected_token()
    except Exception:
        # Missing env, missing parameter, or SSM failure: treat as
        # unauthorized rather than leaking internal errors.
        return False
    return _tokens_match(provided, expected)


def _expected_token() -> str:
    """Fetch and cache the SSM token once per container."""
    global _cached_token
    if _cached_token is None:
        name = os.environ["DOORKEEPER_TOKEN_PARAM"]
        _, _, ssm_client = _clients()
        response = ssm_client.get_parameter(Name=name, WithDecryption=True)
        _cached_token = response["Parameter"]["Value"]
    return _cached_token


def _tokens_match(provided: str, expected: str) -> bool:
    """Constant-time comparison; length mismatches are simply a miss."""
    provided_b = provided.encode("utf-8")
    expected_b = expected.encode("utf-8")
    if len(provided_b) != len(expected_b):
        hmac.compare_digest(expected_b, expected_b)
        return False
    return hmac.compare_digest(provided_b, expected_b)


def reset_token_cache() -> None:
    """Test helper: drop the cached token so the next call hits SSM."""
    global _cached_token
    _cached_token = None


def reset_clients() -> None:
    """Test helper: drop cached boto3 clients (e.g. between moto sessions)."""
    global dynamodb, sqs, ssm
    dynamodb = None
    sqs = None
    ssm = None


# ---------------------------------------------------------------------
# Routes
# ---------------------------------------------------------------------


def _create_session(event):
    body = _json_body(event)
    headers = _headers(event)
    idempotency_key = headers.get("idempotency-key") or uuid.uuid4().hex
    session_id = uuid.uuid4().hex
    now = int(time.time())
    owner_id = body.get("owner_id") or "anonymous"
    raw_input = body.get("input") or {}
    if not isinstance(raw_input, dict):
        raw_input = {}
    text = _optional_text(raw_input.get("text"))

    item = {
        "session_id": session_id,
        "owner_id": owner_id,
        "status": "queued",
        "title": _title_from(text) if text else "",
        "created_at": now,
        "updated_at": now,
        "expires_at": now + SESSION_TTL_SECONDS,
        "last_message_preview": _preview(text) if text else "",
    }
    _sessions().put_item(Item=item)

    if text:
        _put_message(session_id, role="user", text=text, now=now)

    _, sqs_client, _ = _clients()
    sqs_client.send_message(
        QueueUrl=os.environ["WORK_QUEUE_URL"],
        MessageBody=json.dumps(
            {
                "session_id": session_id,
                "idempotency_key": idempotency_key,
                "input": raw_input,
            }
        ),
    )
    return _reply(202, {"session_id": session_id, "status": "queued"})


def _list_sessions(event):
    params = event.get("queryStringParameters") or {}
    owner_id = (params.get("owner_id") or "").strip()
    if not owner_id:
        return _reply(400, {"error": "owner_id is required"})

    items = []
    query = {
        "IndexName": OWNER_INDEX,
        "KeyConditionExpression": Key("owner_id").eq(owner_id),
    }
    while True:
        response = _sessions().query(**query)
        items.extend(response.get("Items") or [])
        last = response.get("LastEvaluatedKey")
        if not last:
            break
        query["ExclusiveStartKey"] = last

    items.sort(key=lambda row: int(row.get("updated_at") or row.get("created_at") or 0), reverse=True)
    sessions = [
        {
            "session_id": row["session_id"],
            "title": row.get("title") or "",
            "status": row.get("status") or "queued",
            "created_at": _as_int(row.get("created_at")),
            "updated_at": _as_int(row.get("updated_at") or row.get("created_at")),
            "last_message_preview": row.get("last_message_preview") or "",
        }
        for row in items
    ]
    return _reply(200, {"sessions": sessions})


def _get_session(session_id: str):
    session = _sessions().get_item(Key={"session_id": session_id}).get("Item")
    if not session:
        return _reply(404, {"error": "not found"})

    messages = []
    query = {
        "KeyConditionExpression": Key("session_id").eq(session_id),
        "ScanIndexForward": True,
    }
    while True:
        response = _messages().query(**query)
        messages.extend(response.get("Items") or [])
        last = response.get("LastEvaluatedKey")
        if not last:
            break
        query["ExclusiveStartKey"] = last

    return _reply(
        200,
        {
            "session_id": session["session_id"],
            "status": session.get("status") or "queued",
            "title": session.get("title") or "",
            "created_at": _as_int(session.get("created_at")),
            "updated_at": _as_int(session.get("updated_at") or session.get("created_at")),
            "messages": [
                {
                    "message_id": row["message_id"],
                    "role": row["role"],
                    "text": row.get("text") or "",
                    "created_at": _as_int(row.get("created_at")),
                }
                for row in messages
            ],
        },
    )


def _post_message(event, session_id: str):
    body = _json_body(event)
    text = _optional_text(body.get("text"))
    if not text:
        return _reply(400, {"error": "text is required"})

    session = _sessions().get_item(Key={"session_id": session_id}).get("Item")
    if not session:
        return _reply(404, {"error": "not found"})

    now = _now(after=session.get("updated_at") or session.get("created_at"))
    message_id = _put_message(session_id, role="user", text=text, now=now)
    update = {
        "Key": {"session_id": session_id},
        "UpdateExpression": (
            "SET #status = :queued, updated_at = :now, expires_at = :exp, "
            "last_message_preview = :preview"
        ),
        "ExpressionAttributeNames": {"#status": "status"},
        "ExpressionAttributeValues": {
            ":queued": "queued",
            ":now": now,
            ":exp": now + SESSION_TTL_SECONDS,
            ":preview": _preview(text),
        },
    }
    if not (session.get("title") or "").strip():
        update["UpdateExpression"] += ", title = :title"
        update["ExpressionAttributeValues"][":title"] = _title_from(text)
    _sessions().update_item(**update)

    headers = _headers(event)
    idempotency_key = headers.get("idempotency-key") or uuid.uuid4().hex
    _, sqs_client, _ = _clients()
    sqs_client.send_message(
        QueueUrl=os.environ["WORK_QUEUE_URL"],
        MessageBody=json.dumps(
            {
                "session_id": session_id,
                "message_id": message_id,
                "idempotency_key": idempotency_key,
                "input": {"text": text},
            }
        ),
    )
    return _reply(202, {"message_id": message_id, "status": "queued"})


# ---------------------------------------------------------------------
# Persistence helpers
# ---------------------------------------------------------------------


def _next_sort_ns() -> int:
    """Monotonic nanoseconds, used inside sort_key so same-second messages stay ordered."""
    global _clock_ns
    ns = time.time_ns()
    if ns <= _clock_ns:
        ns = _clock_ns + 1
    _clock_ns = ns
    return ns


def _put_message(session_id: str, *, role: str, text: str, now: int) -> str:
    message_id = uuid.uuid4().hex
    # sort_key is "<created_at>#<nanos>#<message_id>". The nanosecond
    # component is required because created_at is Unix seconds and two
    # messages in the same second would otherwise sort by message_id.
    sort_key = f"{now:010d}#{_next_sort_ns():019d}#{message_id}"
    _messages().put_item(
        Item={
            "session_id": session_id,
            "sort_key": sort_key,
            "message_id": message_id,
            "role": role,
            "text": text,
            "created_at": now,
            "expires_at": now + SESSION_TTL_SECONDS,
        }
    )
    return message_id


def _sessions():
    resource, _, _ = _clients()
    return resource.Table(os.environ["SESSION_TABLE"])


def _messages():
    resource, _, _ = _clients()
    return resource.Table(os.environ["MESSAGE_TABLE"])


# ---------------------------------------------------------------------
# HTTP helpers
# ---------------------------------------------------------------------


def _json_body(event) -> dict:
    raw = event.get("body") or "{}"
    if event.get("isBase64Encoded"):
        import base64

        raw = base64.b64decode(raw).decode("utf-8")
    parsed = json.loads(raw)
    if not isinstance(parsed, dict):
        raise json.JSONDecodeError("body must be an object", raw, 0)
    return parsed


def _headers(event) -> dict:
    return {str(k).lower(): v for k, v in (event.get("headers") or {}).items()}


def _request_line(event) -> tuple[str, str, str]:
    route_key = event.get("routeKey") or ""
    ctx = (event.get("requestContext") or {}).get("http") or {}
    method = (ctx.get("method") or event.get("httpMethod") or "GET").upper()
    path = event.get("rawPath") or ctx.get("path") or event.get("path") or "/"
    return method, path, route_key


def _optional_text(value) -> str | None:
    if value is None:
        return None
    text = str(value).strip()
    return text or None


def _title_from(text: str) -> str:
    return text[:TITLE_MAX_CHARS]


def _preview(text: str) -> str:
    return text[:PREVIEW_MAX_CHARS]


def _as_int(value) -> int:
    if value is None:
        return 0
    if isinstance(value, Decimal):
        return int(value)
    return int(value)


def _now(*, after=None) -> int:
    """Unix seconds, strictly greater than `after` so same-second writes still sort."""
    now = int(time.time())
    if after is not None and now <= _as_int(after):
        now = _as_int(after) + 1
    return now




def _reply(status: int, payload: dict) -> dict:
    return {
        "statusCode": status,
        "headers": {"Content-Type": "application/json"},
        "body": json.dumps(payload),
    }
