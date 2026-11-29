#!/usr/bin/env bash
# One-time bootstrap for the AWS agent lab's remote state.
#
# Creates the S3 bucket and DynamoDB lock table that backend.tf
# points at. These two resources cannot be managed by the state they
# store, so they live outside OpenTofu by design.
#
# STATUS: outline. The commands below are the intended shape; they
# have not been run (no AWS account exists for the lab yet). Review
# before first use.
#
# Usage:
#   AWS_REGION=ca-central-1 ./bootstrap-state.sh
#
# Teardown (lab end): empty and delete the bucket, delete the table,
# by hand. They are lab scaffolding, not permanent assets.
set -euo pipefail

REGION="${AWS_REGION:-ca-central-1}"
ACCOUNT_ID="$(aws sts get-caller-identity --query Account --output text)"
BUCKET="aws-agent-lab-tfstate-${ACCOUNT_ID}-${REGION}"
TABLE="aws-agent-lab-tfstate-lock"

echo "TODO: create state bucket: ${BUCKET} (${REGION})"
# aws s3api create-bucket --bucket "${BUCKET}" --region "${REGION}" \
#   --create-bucket-configuration LocationConstraint="${REGION}"
# aws s3api put-bucket-versioning --bucket "${BUCKET}" \
#   --versioning-configuration Status=Enabled
# aws s3api put-bucket-encryption --bucket "${BUCKET}" \
#   --server-side-encryption-configuration \
#   '{"Rules":[{"ApplyServerSideEncryptionByDefault":{"SSEAlgorithm":"AES256"}}]}'
# aws s3api put-public-access-block --bucket "${BUCKET}" \
#   --public-access-block-configuration \
#   BlockPublicAcls=true,IgnorePublicAcls=true,BlockPublicPolicy=true,RestrictPublicBuckets=true

echo "TODO: create lock table: ${TABLE}"
# aws dynamodb create-table --table-name "${TABLE}" \
#   --attribute-definitions AttributeName=LockID,AttributeType=S \
#   --key-schema AttributeName=LockID,KeyType=HASH \
#   --billing-mode PAY_PER_REQUEST --region "${REGION}"

cat <<EOF

Next steps:
  1. cp backend.tf.example backend.tf
  2. Fill in: bucket = ${BUCKET}, dynamodb_table = ${TABLE}, region = ${REGION}
  3. tofu init
EOF
