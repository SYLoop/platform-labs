#!/usr/bin/env bash
# Scripted teardown. Order matters: the controllers must delete what they
# created (ALB, target groups, EBS volumes) BEFORE the cluster goes, or
# those resources are orphaned and keep billing.
#   scripts/teardown.sh --yes
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"
need aws kubectl tofu jq
[ "${1:-}" = "--yes" ] || { echo "teardown.sh --yes   (deletes the drill cluster and everything in it)"; exit 0; }
T0=$(now_ms); ev "TEARDOWN START epoch_ms=$T0"
aws eks update-kubeconfig --name "$CLUSTER" --alias "$CLUSTER" >/dev/null 2>&1 || true

if kubectl get ns argocd >/dev/null 2>&1; then
  # Stop Argo CD from recreating anything, then let the controllers clean up.
  kubectl -n argocd delete application eks-drill-root --wait=false >/dev/null 2>&1 || true
  kubectl -n argocd patch applications.argoproj.io --all --type merge -p '{"spec":{"syncPolicy":null}}' >/dev/null 2>&1 || true
  kubectl -n "$NS" delete ingress --all --wait=true --timeout=300s || true
  kubectl -n "$NS" delete pvc --all --wait=true --timeout=300s || true
  # Applications carry no finalizers here, so remove them explicitly.
  kubectl -n argocd delete applications.argoproj.io --all --wait=false >/dev/null 2>&1 || true
fi

# The LBC deletes the ALB asynchronously once the Ingress is gone.
for _ in $(seq 1 60); do
  n=$(aws elbv2 describe-load-balancers --query "length(LoadBalancers[?contains(LoadBalancerName, 'k8s-')])" --output text 2>/dev/null || echo 0)
  [ "$n" = "0" ] && break; sleep 5
done
ev "ALB count after ingress delete: $n"

T1=$(now_ms); ev "in-cluster cleanup done duration_s=$(( (T1 - T0) / 1000 ))"
cd "$DRILL_ROOT/tofu"
tofu destroy -input=false -auto-approve
T2=$(now_ms); ev "TOFU DESTROY DONE duration_s=$(( (T2 - T1) / 1000 )); total teardown_s=$(( (T2 - T0) / 1000 ))"
"$DRILL_ROOT/scripts/verify-teardown.sh"
