#!/usr/bin/env bash
# Build the doorkeeper Lambda deployment zip from source.
# Run before the first `tofu apply` that includes modules/compute.
set -euo pipefail

cd "$(dirname "$0")/.."
SRC="modules/compute/lambda/doorkeeper"
OUT="modules/compute/lambda/dist"

mkdir -p "$OUT"
rm -f "$OUT/doorkeeper.zip"
cd "$SRC"
zip -q -r "$OLDPWD/$OUT/doorkeeper.zip" handler.py
echo "built $OUT/doorkeeper.zip"
