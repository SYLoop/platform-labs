#!/usr/bin/env bash
# Surface 1: IRSA. The probe pod's ServiceAccount maps to a role that can
# read exactly one bucket.
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"
need kubectl
run() { kubectl -n irsa-probe exec deploy/irsa-probe -- "$@" 2>&1 || true; }

ev "== surface 1: IRSA =="
check "sa annotation" 'arn:aws:iam::[0-9]+:role/eks-drill-irsa-s3-reader' \
  "$(kubectl -n irsa-probe get sa s3-reader -o jsonpath='{.metadata.annotations.eks\.amazonaws\.com/role-arn}')"
check "projected token env" 'AWS_WEB_IDENTITY_TOKEN_FILE=/var/run/secrets/eks.amazonaws.com/serviceaccount/token' \
  "$(run env)"
check "sts identity is the assumed role" 'assumed-role/eks-drill-irsa-s3-reader/' \
  "$(run aws sts get-caller-identity --query Arn --output text)"
check "read the drill object" '^irsa-ok eks-drill' \
  "$(run sh -c 'aws s3 cp "s3://$DRILL_BUCKET/drill/hello.txt" -')"
check "list the drill bucket" 'drill/hello.txt|hello.txt' \
  "$(run sh -c 'aws s3 ls "s3://$DRILL_BUCKET/drill/"')"
check "write is denied (read-only)" 'AccessDenied|Forbidden|denied' \
  "$(run sh -c 'echo x | aws s3 cp - "s3://$DRILL_BUCKET/drill/should-fail.txt"')"
check "listing all buckets is denied (scoped to one)" 'AccessDenied|not authorized' \
  "$(run aws s3api list-buckets)"
finish irsa
