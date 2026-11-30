"""TTL sweeper — hourly backstop for a forgotten `tofu destroy`.

  - EC2 instances tagged project=aws-agent-lab whose ttl tag
    (RFC 3339) is in the past are terminated.
  - Drill EKS clusters (name contains "drill") older than 72 h are
    deleted on sight — a forgotten control plane bills ~$73/mo.
    Node groups are deleted first; deletion is async, so a cluster
    may take several sweeps to fully disappear. That is fine: this
    is the backstop, the scheduled drill-end destroy is primary.
"""

import os
from datetime import datetime, timedelta, timezone

import boto3
from botocore.exceptions import ClientError

ENV = os.environ.get("LAB_ENVIRONMENT", "")
MAX_CLUSTER_AGE = timedelta(hours=72)

ec2 = boto3.client("ec2")
eks = boto3.client("eks")


def handler(_event, _context):
    done = []
    now = datetime.now(timezone.utc)

    reservations = ec2.describe_instances(
        Filters=[
            {"Name": "tag:project", "Values": ["aws-agent-lab"]},
            {"Name": "instance-state-name", "Values": ["pending", "running"]},
        ]
    )["Reservations"]
    for reservation in reservations:
        for instance in reservation["Instances"]:
            tags = {t["Key"]: t["Value"] for t in instance.get("Tags", [])}
            ttl = tags.get("ttl")
            if not ttl:
                continue
            try:
                expiry = datetime.fromisoformat(ttl.replace("Z", "+00:00"))
            except ValueError:
                continue
            if expiry < now:
                ec2.terminate_instances(InstanceIds=[instance["InstanceId"]])
                done.append(f"ttl-expired {instance['InstanceId']}")

    for name in eks.list_clusters()["clusters"]:
        if "drill" not in name:
            continue
        cluster = eks.describe_cluster(name=name)["cluster"]
        created = cluster.get("createdAt")
        if not created or now - created < MAX_CLUSTER_AGE:
            continue
        try:
            nodegroups = eks.list_nodegroups(clusterName=name)["nodegroups"]
            for ng in nodegroups:
                eks.delete_nodegroup(clusterName=name, nodegroupName=ng)
            if not nodegroups:
                eks.delete_cluster(name=name)
            done.append(f"deleting stale drill cluster {name}")
        except ClientError:
            pass  # mid-deletion states retry next sweep

    return {"swept": True, "actions": done}
