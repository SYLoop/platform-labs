"""Doorkeeper — the lab's only always-on ingress.

Accepts a work request, records the session, enqueues the work item,
and replies. It never runs the agent loop: workers (ECS/EKS/Batch)
pick items off the queue and checkpoint their step cursors into the
work_items table.

Env: SESSION_TABLE, WORK_QUEUE_URL.
"""

import json
import os
import time
import uuid

import boto3

dynamodb = boto3.resource("dynamodb")
sqs = boto3.client("sqs")

SESSION_TABLE = os.environ["SESSION_TABLE"]
WORK_QUEUE_URL = os.environ["WORK_QUEUE_URL"]
SESSION_TTL_SECONDS = 7 * 24 * 3600


def handler(event, _context):
    try:
        body = json.loads(event.get("body") or "{}")
    except json.JSONDecodeError:
        return _reply(400, {"error": "body must be JSON"})

    headers = {k.lower(): v for k, v in (event.get("headers") or {}).items()}
    idempotency_key = headers.get("idempotency-key") or uuid.uuid4().hex
    session_id = uuid.uuid4().hex
    now = int(time.time())

    table = dynamodb.Table(SESSION_TABLE)
    table.put_item(
        Item={
            "session_id": session_id,
            "owner_id": body.get("owner_id", "anonymous"),
            "status": "queued",
            "created_at": now,
            "expires_at": now + SESSION_TTL_SECONDS,
        }
    )

    sqs.send_message(
        QueueUrl=WORK_QUEUE_URL,
        MessageBody=json.dumps(
            {
                "session_id": session_id,
                "idempotency_key": idempotency_key,
                "input": body.get("input", {}),
            }
        ),
    )

    return _reply(202, {"session_id": session_id, "status": "queued"})


def _reply(status, payload):
    return {
        "statusCode": status,
        "headers": {"Content-Type": "application/json"},
        "body": json.dumps(payload),
    }
