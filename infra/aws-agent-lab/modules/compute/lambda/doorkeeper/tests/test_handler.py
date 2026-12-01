"""Doorkeeper sessions API tests (boto3 stubbed with moto)."""

from __future__ import annotations

import json

from tests.conftest import TOKEN

import handler


def _event(method, path, *, route_key=None, body=None, headers=None, query=None, path_params=None):
    event = {
        "routeKey": route_key or f"{method} {path}",
        "rawPath": path,
        "requestContext": {"http": {"method": method, "path": path}},
        "headers": headers or {},
        "queryStringParameters": query,
        "pathParameters": path_params,
        "body": json.dumps(body) if body is not None and not isinstance(body, str) else body,
    }
    return event


def _auth(token=TOKEN, **headers):
    return {"Authorization": f"Bearer {token}", **headers}


def _call(aws_env, *args, **kwargs):
    return handler.handler(_event(*args, **kwargs), None)


def _payload(response):
    return json.loads(response["body"])


def _dequeue(aws_env):
    messages = aws_env["sqs"].receive_message(
        QueueUrl=aws_env["queue_url"], MaxNumberOfMessages=10
    ).get("Messages") or []
    return [json.loads(m["Body"]) for m in messages]


def test_missing_authorization_is_401(aws_env):
    response = _call(aws_env, "POST", "/sessions", body={"owner_id": "o"})
    assert response["statusCode"] == 401
    assert _payload(response) == {"error": "unauthorized"}


def test_wrong_token_is_401(aws_env):
    response = _call(
        aws_env, "GET", "/sessions", headers=_auth("wrong-token-value"), query={"owner_id": "o"}
    )
    assert response["statusCode"] == 401
    assert _payload(response) == {"error": "unauthorized"}


def test_non_bearer_scheme_is_401(aws_env):
    response = _call(
        aws_env, "GET", "/sessions", headers={"Authorization": f"Basic {TOKEN}"}, query={"owner_id": "o"}
    )
    assert response["statusCode"] == 401


def test_create_session_persists_first_message_and_enqueues(aws_env):
    response = _call(
        aws_env,
        "POST",
        "/sessions",
        headers=_auth(**{"Idempotency-Key": "create-key-1"}),
        body={"owner_id": "owner-a", "input": {"text": "Hello from the mobile client, please summarise this"}},
    )
    assert response["statusCode"] == 202
    body = _payload(response)
    assert body["status"] == "queued"
    session_id = body["session_id"]
    assert session_id

    session = aws_env["session_table"].get_item(Key={"session_id": session_id})["Item"]
    assert session["owner_id"] == "owner-a"
    assert session["status"] == "queued"
    expected_title = "Hello from the mobile client, please summarise this"[:40]
    assert session["title"] == expected_title
    assert len(session["title"]) == 40
    assert session["updated_at"] == session["created_at"]
    assert session["last_message_preview"].startswith("Hello from the mobile")

    messages = aws_env["message_table"].query(
        KeyConditionExpression="session_id = :s",
        ExpressionAttributeValues={":s": session_id},
    )["Items"]
    assert len(messages) == 1
    assert messages[0]["role"] == "user"
    assert messages[0]["text"].startswith("Hello from the mobile")
    assert messages[0]["sort_key"].startswith(f"{int(messages[0]['created_at']):010d}#")
    assert messages[0]["message_id"] in messages[0]["sort_key"]

    queued = _dequeue(aws_env)
    assert len(queued) == 1
    assert queued[0]["session_id"] == session_id
    assert queued[0]["idempotency_key"] == "create-key-1"
    assert queued[0]["input"]["text"].startswith("Hello from the mobile")


def test_create_session_without_text_skips_message(aws_env):
    response = _call(
        aws_env, "POST", "/sessions", headers=_auth(), body={"owner_id": "owner-a"}
    )
    session_id = _payload(response)["session_id"]
    session = aws_env["session_table"].get_item(Key={"session_id": session_id})["Item"]
    assert session["title"] == ""
    messages = aws_env["message_table"].query(
        KeyConditionExpression="session_id = :s",
        ExpressionAttributeValues={":s": session_id},
    )["Items"]
    assert messages == []
    queued = _dequeue(aws_env)
    assert queued[0]["session_id"] == session_id
    assert queued[0]["input"] == {}


def test_list_sessions_by_owner_newest_first(aws_env):
    first = _payload(_call(aws_env, "POST", "/sessions", headers=_auth(), body={
        "owner_id": "owner-a", "input": {"text": "older chat"}
    }))
    second = _payload(_call(aws_env, "POST", "/sessions", headers=_auth(), body={
        "owner_id": "owner-a", "input": {"text": "newer chat"}
    }))
    _call(aws_env, "POST", "/sessions", headers=_auth(), body={
        "owner_id": "owner-b", "input": {"text": "someone else"}
    })
    # Make "first" the most recently updated by posting a follow-up.
    _call(
        aws_env,
        "POST",
        f"/sessions/{first['session_id']}/messages",
        route_key="POST /sessions/{session_id}/messages",
        path_params={"session_id": first["session_id"]},
        headers=_auth(),
        body={"text": "a later message"},
    )

    response = _call(
        aws_env, "GET", "/sessions", headers=_auth(), query={"owner_id": "owner-a"}
    )
    assert response["statusCode"] == 200
    sessions = _payload(response)["sessions"]
    assert [s["session_id"] for s in sessions] == [first["session_id"], second["session_id"]]
    assert sessions[0]["last_message_preview"] == "a later message"
    assert sessions[0]["status"] == "queued"
    assert sessions[1]["title"] == "newer chat"
    assert "messages" not in sessions[0]


def test_list_sessions_requires_owner_id(aws_env):
    response = _call(aws_env, "GET", "/sessions", headers=_auth())
    assert response["statusCode"] == 400
    assert _payload(response)["error"] == "owner_id is required"


def test_get_session_returns_messages_oldest_first(aws_env):
    created = _payload(_call(aws_env, "POST", "/sessions", headers=_auth(), body={
        "owner_id": "owner-a", "input": {"text": "first"}
    }))
    session_id = created["session_id"]
    _call(
        aws_env,
        "POST",
        f"/sessions/{session_id}/messages",
        route_key="POST /sessions/{session_id}/messages",
        path_params={"session_id": session_id},
        headers=_auth(),
        body={"text": "second"},
    )
    response = _call(
        aws_env,
        "GET",
        f"/sessions/{session_id}",
        route_key="GET /sessions/{session_id}",
        path_params={"session_id": session_id},
        headers=_auth(),
    )
    assert response["statusCode"] == 200
    body = _payload(response)
    assert body["session_id"] == session_id
    assert body["status"] == "queued"
    assert body["title"] == "first"
    assert [m["text"] for m in body["messages"]] == ["first", "second"]
    assert body["messages"][0]["role"] == "user"
    assert "message_id" in body["messages"][0]
    assert "created_at" in body["messages"][0]


def test_get_unknown_session_is_404(aws_env):
    response = _call(
        aws_env,
        "GET",
        "/sessions/does-not-exist",
        route_key="GET /sessions/{session_id}",
        path_params={"session_id": "does-not-exist"},
        headers=_auth(),
    )
    assert response["statusCode"] == 404
    assert _payload(response) == {"error": "not found"}


def test_post_message_enqueues_and_flips_status_to_queued(aws_env):
    created = _payload(_call(aws_env, "POST", "/sessions", headers=_auth(), body={
        "owner_id": "owner-a", "input": {"text": "hello"}
    }))
    session_id = created["session_id"]
    aws_env["session_table"].update_item(
        Key={"session_id": session_id},
        UpdateExpression="SET #s = :s",
        ExpressionAttributeNames={"#s": "status"},
        ExpressionAttributeValues={":s": "completed"},
    )
    _dequeue(aws_env)  # drain the create enqueue

    response = _call(
        aws_env,
        "POST",
        f"/sessions/{session_id}/messages",
        route_key="POST /sessions/{session_id}/messages",
        path_params={"session_id": session_id},
        headers=_auth(**{"Idempotency-Key": "msg-key-9"}),
        body={"text": "  follow up  "},
    )
    assert response["statusCode"] == 202
    body = _payload(response)
    assert body["status"] == "queued"
    assert body["message_id"]

    session = aws_env["session_table"].get_item(Key={"session_id": session_id})["Item"]
    assert session["status"] == "queued"
    assert session["last_message_preview"] == "follow up"
    assert session["updated_at"] >= session["created_at"]

    messages = aws_env["message_table"].query(
        KeyConditionExpression="session_id = :s",
        ExpressionAttributeValues={":s": session_id},
    )["Items"]
    assert [m["text"] for m in messages] == ["hello", "follow up"]

    queued = _dequeue(aws_env)
    assert len(queued) == 1
    assert queued[0]["session_id"] == session_id
    assert queued[0]["message_id"] == body["message_id"]
    assert queued[0]["idempotency_key"] == "msg-key-9"
    assert queued[0]["input"] == {"text": "follow up"}


def test_post_message_unknown_session_is_404(aws_env):
    response = _call(
        aws_env,
        "POST",
        "/sessions/missing/messages",
        route_key="POST /sessions/{session_id}/messages",
        path_params={"session_id": "missing"},
        headers=_auth(),
        body={"text": "hello"},
    )
    assert response["statusCode"] == 404
    assert _payload(response) == {"error": "not found"}


def test_post_message_requires_text(aws_env):
    created = _payload(_call(aws_env, "POST", "/sessions", headers=_auth(), body={"owner_id": "o"}))
    response = _call(
        aws_env,
        "POST",
        f"/sessions/{created['session_id']}/messages",
        route_key="POST /sessions/{session_id}/messages",
        path_params={"session_id": created["session_id"]},
        headers=_auth(),
        body={"text": "   "},
    )
    assert response["statusCode"] == 400


def test_invalid_json_body_is_400(aws_env):
    response = _call(aws_env, "POST", "/sessions", headers=_auth(), body="{not-json")
    assert response["statusCode"] == 400
    assert _payload(response)["error"] == "body must be JSON"
