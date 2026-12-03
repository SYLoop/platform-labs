#!/usr/bin/env bash
# Render every drill manifest (app-of-apps plus each child chart as the
# Applications would, with dummy values) into $1 (default rendered/).
set -euo pipefail
cd "$(dirname "$0")/.."
out=${1:-rendered}
rm -rf "$out"; mkdir -p "$out"
TV=gitops/test-values.yaml
helm template eks-drill-apps gitops/drill-apps -f "$TV" -n argocd >"$out/drill-apps.yaml"
helm template drill-platform gitops/platform >"$out/platform.yaml"
helm template drill-irsa-probe gitops/irsa-probe -n irsa-probe \
  --set roleArn="$(sed -n 's/^irsaRoleArn: //p' $TV)" --set bucket="$(sed -n 's/^drillBucket: //p' $TV)" >"$out/irsa-probe.yaml"
helm template drill-edge gitops/edge -n tenant-alpha \
  --set operatorCidr=203.0.113.7/32 --set expiresAt=2026-12-04T18:00:00Z \
  --set 'albSubnetCidrs[0]=10.20.48.0/24' --set 'albSubnetCidrs[1]=10.20.49.0/24' >"$out/edge.yaml"
# The existing charts, exactly as the Applications parameterise them.
D=../deploy
helm template foundation $D/charts/tenant-foundation -f $D/tenants/alpha/tenant.yaml \
  --set region=eks-drill --set clusterPodCidr=10.20.0.0/16 --set clusterServiceCidr=172.20.0.0/16 >"$out/tenant-alpha-foundation.yaml"
helm template web $D/charts/tenant-web -f $D/tenants/alpha/tenant.yaml --set region=eks-drill >"$out/tenant-alpha-web.yaml"
helm template ledger $D/charts/ledger -f $D/tenants/alpha/tenant.yaml --set region=eks-drill >"$out/tenant-alpha-ledger.yaml"
ls "$out"
