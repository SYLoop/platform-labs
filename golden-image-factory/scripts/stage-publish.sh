#!/usr/bin/env bash
# Publish stage: write BUILD-REPORT.md (versions, checksums, sizes, scan
# summaries, smoke results, stage results) and copy images/manifest.json next
# to it under reports/publish/ as the pipeline artifact.
set -euo pipefail
cd "$(dirname "$0")/.."
mkdir -p reports/publish
python3 scripts/build-report.py "$@"
cp images/manifest.json reports/publish/manifest.json
echo "Publish: BUILD-REPORT.md + reports/publish/manifest.json written"
