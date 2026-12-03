#!/usr/bin/env bash
# Structural `tofu plan` of tofu/ with NO AWS account and NO credentials:
# every AWS API call goes to a local moto mock server (127.0.0.1), the
# access keys are the literal string "dummy", and nothing leaves the box.
# Plan only; there is no apply path in this script.
#
#   scripts/offline-plan.sh            # starts moto, plans, stops moto
#
# Needs: tofu, python3 with `moto[server]` (pip install 'moto[server]').
set -euo pipefail
HERE=$(cd "$(dirname "$0")/.." && pwd)
PORT=${MOTO_PORT:-5055}
WORK=$(mktemp -d)
trap 'kill "$MOTO_PID" 2>/dev/null || true; rm -rf "$WORK"' EXIT

command -v moto_server >/dev/null || { echo "moto_server not found (pip install 'moto[server]')" >&2; exit 2; }
moto_server -H 127.0.0.1 -p "$PORT" >"$WORK/moto.log" 2>&1 &
MOTO_PID=$!
for _ in $(seq 1 50); do
  curl -s "http://127.0.0.1:$PORT/moto-api/" >/dev/null 2>&1 && break
  sleep 0.2
done

# Copy the root and add an override of the provider block (never committed).
cp -r "$HERE/tofu/." "$WORK/tofu/"
rm -rf "$WORK/tofu/.terraform"
cat >"$WORK/tofu/zz_offline_override.tf" <<HCL
provider "aws" {
  region                      = "us-west-2"
  access_key                  = "dummy"
  secret_key                  = "dummy"
  skip_credentials_validation = true
  skip_requesting_account_id  = true
  skip_metadata_api_check     = true
  s3_use_path_style           = true
  endpoints {
    ec2 = "http://127.0.0.1:$PORT"
    eks = "http://127.0.0.1:$PORT"
    iam = "http://127.0.0.1:$PORT"
    s3  = "http://127.0.0.1:$PORT"
    sts = "http://127.0.0.1:$PORT"
    logs = "http://127.0.0.1:$PORT"
    kms = "http://127.0.0.1:$PORT"
  }
}
HCL

export AWS_ACCESS_KEY_ID=dummy AWS_SECRET_ACCESS_KEY=dummy AWS_EC2_METADATA_DISABLED=true AWS_DEFAULT_REGION=us-west-2
cd "$WORK/tofu"
# init needs the public registry (providers + modules); the plan does not.
tofu init -backend=false -input=false -no-color >/dev/null

# Guard: from here on any HTTPS request that is not to the mock fails
# (a dead proxy), so a missed endpoint override cannot reach real AWS.
export HTTPS_PROXY=http://127.0.0.1:9 HTTP_PROXY=http://127.0.0.1:9 NO_PROXY=127.0.0.1,localhost
tofu plan -input=false -no-color -refresh=false -out="$WORK/plan.bin" \
  -var operator_cidr=203.0.113.7/32 \
  -var expires_at=2026-12-04T18:00:00Z \
  -var bucket_suffix=123456789012 | tee "$WORK/plan.txt" >/dev/null
tofu show -no-color "$WORK/plan.bin" | grep -E '^Plan:' || true
echo "--- planned resources by type ---"
tofu show -json "$WORK/plan.bin" | python3 -c '
import json, sys, collections
p = json.load(sys.stdin)
c = collections.Counter(r["type"] for r in p["resource_changes"] if "create" in r["change"]["actions"])
for k, v in sorted(c.items(), key=lambda kv: (-kv[1], kv[0])): print(f"{v:3d}  {k}")
print(f"{sum(c.values()):3d}  TOTAL")'

