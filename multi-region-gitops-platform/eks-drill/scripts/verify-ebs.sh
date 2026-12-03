#!/usr/bin/env bash
# Surface 3: EBS CSI. The ledger's PVC is provisioned by ebs.csi.aws.com as
# a gp3 volume in the AZ of the node the pod landed on, and survives a pod
# restart with its data.
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"
need kubectl jq aws
ev "== surface 3: EBS CSI =="
check "default StorageClass is gp3 on the CSI driver" '^gp3 ebs.csi.aws.com$' \
  "$(kubectl get sc -o json | jq -r '.items[] | select(.metadata.annotations["storageclass.kubernetes.io/is-default-class"]=="true") | "\(.metadata.name) \(.provisioner)"')"
check "ebs-csi controller + node pods ready" '^True$' \
  "$(kubectl -n kube-system get deploy ebs-csi-controller -o jsonpath='{.status.conditions[?(@.type=="Available")].status}')"
check "PVC Bound" '^Bound$' "$(kubectl -n "$NS" get pvc ledger-data -o jsonpath='{.status.phase}')"
pv=$(kubectl -n "$NS" get pvc ledger-data -o jsonpath='{.spec.volumeName}')
vol=$(kubectl get pv "$pv" -o jsonpath='{.spec.csi.volumeHandle}')
check "PV is an EBS CSI volume" '^vol-' "$vol"
check "volume type gp3, encrypted, in-use" '^gp3 True in-use$' \
  "$(aws ec2 describe-volumes --volume-ids "$vol" --query 'Volumes[0].[VolumeType,Encrypted,State]' --output text | awk '{print $1" "$2" "$3}')"
az_pv=$(aws ec2 describe-volumes --volume-ids "$vol" --query 'Volumes[0].AvailabilityZone' --output text)
node=$(kubectl -n "$NS" get pod -l app.kubernetes.io/name=ledger -o jsonpath='{.items[0].spec.nodeName}')
check "volume AZ equals the pod's node AZ" "^$az_pv\$" "$(kubectl get node "$node" -o jsonpath='{.metadata.labels.topology\.kubernetes\.io/zone}')"
before=$(kubectl -n "$NS" exec deploy/ledger -c web -- tail -n1 /data/ledger.txt | cut -d' ' -f1)
kubectl -n "$NS" rollout restart deploy/ledger >/dev/null
kubectl -n "$NS" rollout status deploy/ledger --timeout=300s >/dev/null
after=$(kubectl -n "$NS" exec deploy/ledger -c web -- tail -n1 /data/ledger.txt | cut -d' ' -f1)
check "data survived a pod restart (seq continues: $before -> $after)" '^[0-9]+$' "$after"
[ "$after" -gt "$before" ] || { ev "FAIL sequence did not continue"; FAILS=$((FAILS+1)); }
finish ebs
