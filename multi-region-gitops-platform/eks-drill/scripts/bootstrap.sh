#!/usr/bin/env bash
# After tofu apply: kubeconfig, default StorageClass, Argo CD (core) and the
# app-of-apps root. Everything after this is Git-driven.
#   scripts/bootstrap.sh
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"
need aws kubectl helm jq
ARGOCD_VERSION=${ARGOCD_VERSION:-v3.6.3}  # same version as infra/local/cluster.sh
REPO_URL=${REPO_URL:-https://github.com/yansigit/platform-labs.git}
REVISION=${REVISION:-main}

T0=$(now_ms)
aws eks update-kubeconfig --name "$CLUSTER" --region "$DRILL_REGION" --alias "$CLUSTER" >/dev/null
ev "waiting for 2 Ready nodes"
kubectl wait --for=condition=Ready node --all --timeout=600s
[ "$(kubectl get nodes --no-headers | wc -l)" -eq 2 ] || die "expected 2 nodes"
T1=$(now_ms); ev "NODES READY duration_s=$(( (T1 - T0) / 1000 ))"

# gp2 (in-tree provisioner) must stop being the default; gp3 (EBS CSI) is
# created by Argo CD from gitops/platform and takes over.
if kubectl get sc gp2 >/dev/null 2>&1; then
  kubectl annotate sc gp2 storageclass.kubernetes.io/is-default-class=false --overwrite
fi

kubectl create namespace argocd --dry-run=client -o yaml | kubectl apply -f -
# core-install: application controller, repo server, redis, applicationset
# controller. The full install (UI, dex, server) does not leave room on two
# t3.medium nodes (17 pods each) next to the add-ons.
kubectl apply -n argocd --server-side --force-conflicts \
  -f "https://raw.githubusercontent.com/argoproj/argo-cd/${ARGOCD_VERSION}/manifests/core-install.yaml"
kubectl -n argocd rollout status deploy/argocd-repo-server --timeout=300s
kubectl -n argocd rollout status statefulset/argocd-application-controller --timeout=300s

out() { tofu -chdir="$DRILL_ROOT/tofu" output -raw "$1"; }
VPC_ID=$(out vpc_id); IRSA=$(out irsa_role_arn); LBC=$(out lbc_role_arn)
BUCKET=$(out drill_bucket); EXPIRES=$(out expires_at)
OPERATOR=$(sed -n 's/^operator_cidr *= *"\(.*\)"/\1/p' "$DRILL_ROOT/tofu/drill.auto.tfvars")
SVC_CIDR=$(aws eks describe-cluster --name "$CLUSTER" --query 'cluster.kubernetesNetworkConfig.serviceIpv4Cidr' --output text)
ALB_CIDRS=$(aws ec2 describe-subnets --filters "Name=vpc-id,Values=$VPC_ID" "Name=map-public-ip-on-launch,Values=true" \
  --query 'Subnets[].CidrBlock' --output json)

# Root Application: the only object not applied by Argo CD itself.
kubectl apply -f - <<YAML
apiVersion: argoproj.io/v1alpha1
kind: Application
metadata:
  name: eks-drill-root
  namespace: argocd
spec:
  project: default
  source:
    repoURL: ${REPO_URL}
    targetRevision: ${REVISION}
    path: multi-region-gitops-platform/eks-drill/gitops/drill-apps
    helm:
      parameters:
        - {name: repoURL, value: "${REPO_URL}"}
        - {name: targetRevision, value: "${REVISION}"}
        - {name: region, value: "${DRILL_REGION}"}
        - {name: vpcId, value: "${VPC_ID}"}
        - {name: serviceCidr, value: "${SVC_CIDR}"}
        - {name: irsaRoleArn, value: "${IRSA}"}
        - {name: lbcRoleArn, value: "${LBC}"}
        - {name: drillBucket, value: "${BUCKET}"}
        - {name: operatorCidr, value: "${OPERATOR}"}
        - {name: expiresAt, value: "${EXPIRES}"}
$(jq -r 'to_entries[] | "        - {name: \"albSubnetCidrs[\(.key)]\", value: \"\(.value)\"}"' <<<"$ALB_CIDRS")
  destination:
    server: https://kubernetes.default.svc
    namespace: argocd
  syncPolicy:
    automated: {prune: true, selfHeal: true}
YAML
ev "root Application applied; waiting for all child Applications Synced/Healthy"
deadline=$(( $(date +%s) + 900 ))
until [ "$(kubectl -n argocd get applications.argoproj.io -o json | jq '[.items[] | select(.status.sync.status=="Synced" and .status.health.status=="Healthy")] | length')" -ge 8 ]; do
  [ "$(date +%s)" -lt "$deadline" ] || { kubectl -n argocd get applications.argoproj.io; die "applications not healthy in 15 min"; }
  sleep 10
done
T2=$(now_ms); ev "ARGOCD APPS HEALTHY (8) duration_s=$(( (T2 - T1) / 1000 ))"
kubectl -n argocd get applications.argoproj.io
