"""Kill switch — fired by the budget SNS topic at the stop threshold.

Stops the drill fleet, in the design's order:
  1. terminate EC2 instances tagged project=aws-agent-lab &
     kill_switch=true (drill resources carry the tag);
  2. set ECS worker service desired counts to 0 in the lab cluster
     (the doorkeeper-critical service is left alone);
  3. set reserved concurrency 0 on worker Lambdas — the fastest
     kill lever, and the only one that stops a recursive loop. The
     doorkeeper is deliberately NOT throttled: it is ~$0 idle and
     is how the user learns the switch fired;
  4. drive the doorkeeper API's stage throttling to a minimal rate
     (when DOORKEEPER_API_ID is configured);
  5. write the fail-closed SSM flag. The drill apply path refuses
     to provision while it is set; it is cleared MANUALLY only.

Env: LAB_ENVIRONMENT, DOORKEEPER_API_ID (optional).
"""

import os

import boto3
from botocore.exceptions import ClientError

ENV = os.environ["LAB_ENVIRONMENT"]
PREFIX = f"agent-lab-{ENV}"
API_ID = os.environ.get("DOORKEEPER_API_ID", "")

ec2 = boto3.client("ec2")
ecs = boto3.client("ecs")
lam = boto3.client("lambda")
ssm = boto3.client("ssm")
apigw = boto3.client("apigatewayv2")


def handler(_event, _context):
    done = []

    # 1. EC2 drill fleet.
    reservations = ec2.describe_instances(
        Filters=[
            {"Name": "tag:project", "Values": ["aws-agent-lab"]},
            {"Name": "tag:kill_switch", "Values": ["true"]},
            {
                "Name": "instance-state-name",
                "Values": ["pending", "running", "stopping", "stopped"],
            },
        ]
    )["Reservations"]
    ids = [i["InstanceId"] for r in reservations for i in r["Instances"]]
    if ids:
        ec2.terminate_instances(InstanceIds=ids)
        done.append(f"terminated {len(ids)} EC2 instances")

    # 2. ECS worker services to zero.
    try:
        arns = ecs.list_services(cluster=PREFIX)["serviceArns"]
        for arn in arns:
            svc = ecs.describe_services(cluster=PREFIX, services=[arn])["services"][0]
            if "doorkeeper" in svc["serviceName"]:
                continue
            ecs.update_service(cluster=PREFIX, service=arn, desiredCount=0)
            done.append(f"scaled {svc['serviceName']} to 0")
    except ClientError:
        pass  # cluster may not exist in this stack

    # 3. Worker Lambda concurrency to zero.
    paginator = lam.get_paginator("list_functions")
    for page in paginator.paginate():
        for fn in page["Functions"]:
            name = fn["FunctionName"]
            if name.startswith(PREFIX) and "doorkeeper" not in name and "kill" not in name:
                lam.put_function_concurrency(
                    FunctionName=name, ReservedConcurrentExecutions=0
                )
                done.append(f"concurrency 0 on {name}")

    # 4. Front-door throttling.
    if API_ID:
        apigw.update_stage(
            ApiId=API_ID,
            StageName="$default",
            PatchOperations=[
                {
                    "op": "replace",
                    "path": "/defaultRouteSettings/throttlingRateLimit",
                    "value": "1",
                },
                {
                    "op": "replace",
                    "path": "/defaultRouteSettings/throttlingBurstLimit",
                    "value": "1",
                },
            ],
        )
        done.append("doorkeeper API throttled to 1 rps")

    # 5. Fail-closed flag (cleared manually only).
    ssm.put_parameter(
        Name=f"/aws-agent-lab/{ENV}/kill-switch-tripped",
        Value="true",
        Type="String",
        Overwrite=True,
    )
    done.append("kill-switch-tripped flag set")

    return {"tripped": True, "actions": done}
