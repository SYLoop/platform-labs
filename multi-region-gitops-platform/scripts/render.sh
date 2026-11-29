#!/usr/bin/env bash
# Render every tenant x region exactly as the ApplicationSets do (same
# charts, values files and region parameter) into rendered/, for schema
# validation, policy checks and the guard-rail assertions in CI.
set -euo pipefail
cd "$(dirname "$0")/.."
out=${1:-rendered}
rm -rf "$out"; mkdir -p "$out"
regions="region-east region-west"
primary=$(sed -n 's/^primaryRegion: *//p' deploy/failover/primary.yaml)
for tf in deploy/tenants/*/tenant.yaml; do
  t=$(basename "$(dirname "$tf")")
  helm template "tenant-$t-project" deploy/charts/tenant-project -f "$tf" > "$out/tenant-$t-project.yaml"
  for r in $regions; do
    helm template "tenant-$t-foundation-$r" deploy/charts/tenant-foundation -f "$tf" --set region="$r" > "$out/tenant-$t-foundation-$r.yaml"
    helm template "tenant-$t-web-$r" deploy/charts/tenant-web -f "$tf" --set region="$r" > "$out/tenant-$t-web-$r.yaml"
  done
done
helm template "ledger-$primary" deploy/charts/ledger -f deploy/tenants/alpha/tenant.yaml --set region="$primary" > "$out/ledger-$primary.yaml"
helm template "backup-schedule-$primary" deploy/charts/backup-schedule --set region="$primary" > "$out/backup-schedule-$primary.yaml"
ls "$out"
