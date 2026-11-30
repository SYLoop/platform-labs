#!/usr/bin/env bash
# Build the guardrails Lambda deployment zips (kill switch, sweeper).
# Run before the first `tofu apply` that includes modules/guardrails.
set -euo pipefail

cd "$(dirname "$0")/.."
BASE="modules/guardrails/lambda"
mkdir -p "$BASE/dist"

for fn in kill_switch sweeper; do
  rm -f "$BASE/dist/$fn.zip"
  (cd "$BASE/$fn" && zip -q -r "$OLDPWD/$BASE/dist/$fn.zip" handler.py)
  echo "built $BASE/dist/$fn.zip"
done
