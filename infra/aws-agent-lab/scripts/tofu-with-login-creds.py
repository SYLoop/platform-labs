#!/usr/bin/env python3
"""Run OpenTofu with credentials from the `aws login` session.

The aws CLI v2 bundle cannot reach this VM's IPv6-only egress
proxy, and the tofu AWS provider's chain may not know the Login
credential provider — so resolve the login session through boto3
(which supports it natively) and hand tofu the frozen session
credentials as environment variables. Values never print.

Usage: scripts/tofu-with-login-creds.py <tofu args...>
Requires: boto3 with botocore[crt] installed, and a live
`aws login` session (~/apps/bin/aws login --remote).
"""

import os
import subprocess
import sys

import boto3


def main() -> int:
    session = boto3.session.Session()
    creds = session.get_credentials()
    if creds is None:
        print("no AWS credentials resolved — run `aws login` first", file=sys.stderr)
        return 1
    frozen = creds.get_frozen_credentials()
    env = dict(os.environ)
    env["AWS_ACCESS_KEY_ID"] = frozen.access_key
    env["AWS_SECRET_ACCESS_KEY"] = frozen.secret_key
    if frozen.token:
        env["AWS_SESSION_TOKEN"] = frozen.token
    env.setdefault("AWS_REGION", "ca-central-1")
    env.setdefault("AWS_DEFAULT_REGION", "ca-central-1")
    tofu = os.path.expanduser("~/apps/bin/tofu")
    return subprocess.run([tofu, *sys.argv[1:]], env=env).returncode


if __name__ == "__main__":
    sys.exit(main())
