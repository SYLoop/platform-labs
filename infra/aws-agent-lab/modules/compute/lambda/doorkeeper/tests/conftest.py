"""Shared fixtures: moto-backed DynamoDB, SQS, and SSM for the doorkeeper."""

from __future__ import annotations

import json
import os
import sys
from pathlib import Path

import boto3
import pytest
from moto import mock_aws

ROOT = Path(__file__).resolve().parents[1]
if str(ROOT) not in sys.path:
    sys.path.insert(0, str(ROOT))

SESSION_TABLE = "agent-lab-baseline-sessions"
MESSAGE_TABLE = "agent-lab-baseline-messages"
TOKEN_PARAM = "/agent-lab/baseline/app/doorkeeper-token"
TOKEN = "test-token-value"
REGION = "ca-central-1"


@pytest.fixture
def aws_env():
    os.environ["AWS_DEFAULT_REGION"] = REGION
    os.environ["AWS_ACCESS_KEY_ID"] = "testing"
    os.environ["AWS_SECRET_ACCESS_KEY"] = "testing"
    os.environ["AWS_SECURITY_TOKEN"] = "testing"
    os.environ["AWS_SESSION_TOKEN"] = "testing"
    os.environ["SESSION_TABLE"] = SESSION_TABLE
    os.environ["MESSAGE_TABLE"] = MESSAGE_TABLE
    os.environ["DOORKEEPER_TOKEN_PARAM"] = TOKEN_PARAM

    with mock_aws():
        dynamodb = boto3.client("dynamodb", region_name=REGION)
        dynamodb.create_table(
            TableName=SESSION_TABLE,
            KeySchema=[{"AttributeName": "session_id", "KeyType": "HASH"}],
            AttributeDefinitions=[
                {"AttributeName": "session_id", "AttributeType": "S"},
                {"AttributeName": "owner_id", "AttributeType": "S"},
            ],
            GlobalSecondaryIndexes=[
                {
                    "IndexName": "owner-index",
                    "KeySchema": [{"AttributeName": "owner_id", "KeyType": "HASH"}],
                    "Projection": {"ProjectionType": "ALL"},
                }
            ],
            BillingMode="PAY_PER_REQUEST",
        )
        dynamodb.create_table(
            TableName=MESSAGE_TABLE,
            KeySchema=[
                {"AttributeName": "session_id", "KeyType": "HASH"},
                {"AttributeName": "sort_key", "KeyType": "RANGE"},
            ],
            AttributeDefinitions=[
                {"AttributeName": "session_id", "AttributeType": "S"},
                {"AttributeName": "sort_key", "AttributeType": "S"},
            ],
            BillingMode="PAY_PER_REQUEST",
        )
        sqs = boto3.client("sqs", region_name=REGION)
        queue_url = sqs.create_queue(QueueName="agent-lab-baseline-work")["QueueUrl"]
        os.environ["WORK_QUEUE_URL"] = queue_url
        ssm = boto3.client("ssm", region_name=REGION)
        ssm.put_parameter(Name=TOKEN_PARAM, Value=TOKEN, Type="SecureString")

        import handler

        handler.reset_token_cache()
        handler.reset_clients()
        # Bind clients to the moto session for this test.
        handler.dynamodb = boto3.resource("dynamodb", region_name=REGION)
        handler.sqs = boto3.client("sqs", region_name=REGION)
        handler.ssm = boto3.client("ssm", region_name=REGION)

        yield {
            "session_table": boto3.resource("dynamodb", region_name=REGION).Table(SESSION_TABLE),
            "message_table": boto3.resource("dynamodb", region_name=REGION).Table(MESSAGE_TABLE),
            "sqs": sqs,
            "queue_url": queue_url,
            "token": TOKEN,
        }
        handler.reset_token_cache()
