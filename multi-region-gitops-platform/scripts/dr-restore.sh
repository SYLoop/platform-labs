#!/usr/bin/env bash
# Restores the newest completed fleet backup of the stateful tier into a
# surviving region (step 3 of docs/dr-runbook.md).
#   KUBECONFIG=<target region> scripts/dr-restore.sh [backup-name]
# Uses the shared backup location, so it works for backups written by any
# region, and the dr-restore-modifiers ConfigMap that Argo CD keeps in
# every region's velero namespace.
set -euo pipefail
NS=${TENANT_NAMESPACE:-tenant-alpha}
SELECTOR=${SELECTOR:-app.kubernetes.io/name=ledger}
TIMEOUT=${TIMEOUT:-600}

backup=${1:-$(kubectl -n velero get backups.velero.io -o json | python3 -c '
import json, sys
items = [b for b in json.load(sys.stdin)["items"]
         if b.get("status", {}).get("phase") == "Completed"]
items.sort(key=lambda b: b["status"]["startTimestamp"])
print(items[-1]["metadata"]["name"] if items else "")')}
[ -n "$backup" ] || { echo "no completed backup visible in this region" >&2; exit 1; }

name="dr-$(date -u +%Y%m%d%H%M%S)"
echo "restoring $backup ($NS, $SELECTOR) as velero/$name"
kubectl create -f - <<YAML
apiVersion: velero.io/v1
kind: Restore
metadata:
  name: $name
  namespace: velero
spec:
  backupName: $backup
  includedNamespaces: [$NS]
  labelSelector:
    matchLabels: {${SELECTOR%%=*}: ${SELECTOR#*=}}
  existingResourcePolicy: none
  resourceModifier: {kind: ConfigMap, name: dr-restore-modifiers}
YAML

deadline=$((SECONDS + TIMEOUT))
while :; do
  phase=$(kubectl -n velero get restores.velero.io "$name" -o jsonpath='{.status.phase}')
  case "$phase" in
    Completed) break ;;
    PartiallyFailed|Failed|FailedValidation)
      kubectl -n velero get restores.velero.io "$name" -o yaml >&2; exit 1 ;;
  esac
  [ $SECONDS -lt $deadline ] || { echo "restore still $phase after ${TIMEOUT}s" >&2; exit 1; }
  sleep 2
done
echo "restore $name Completed"
kubectl -n "$NS" wait pod -l "$SELECTOR" --for=condition=Ready --timeout=300s
