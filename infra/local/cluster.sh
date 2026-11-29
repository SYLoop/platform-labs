#!/usr/bin/env bash
# Throwaway single-node k3s (in Docker) for verifying Progressive Delivery Platform locally.
#
#   ./cluster.sh up              start k3s, install Argo CD, apply the progressive-delivery-platform-root app
#   ./cluster.sh import <image>  load a locally built image into the cluster
#   ./cluster.sh down            delete the cluster container
#
# Only Argo CD itself and the progressive-delivery-platform-root Application are applied by
# hand; Argo CD installs Argo Rollouts, Prometheus and the progressive-delivery-platform
# workload from this repository. Versions match infra/ansible.
set -euo pipefail

NAME=${NAME:-platform-labs-k3s}
K3S_IMAGE=${K3S_IMAGE:-rancher/k3s:v1.37.2-k3s1}
ARGOCD_VERSION=${ARGOCD_VERSION:-v3.6.3}
KUBECONFIG_OUT=${KUBECONFIG_OUT:-$HOME/.kube/platform-labs.yaml}
HERE=$(cd "$(dirname "$0")" && pwd)

case "${1:-}" in
  up)
    # host-gw: vxlan is not available in every Docker host kernel.
    # nftables kube-proxy: the iptables mode needs xt_statistic for
    # multi-endpoint Services, which some kernels lack (nft numgen works).
    docker run -d --privileged --name "$NAME" \
      --tmpfs /run --tmpfs /var/run \
      -p 127.0.0.1:6443:6443 \
      "$K3S_IMAGE" server --disable=traefik --flannel-backend=host-gw \
      --kube-proxy-arg=proxy-mode=nftables \
      --tls-san 127.0.0.1 --write-kubeconfig-mode 644
    until docker exec "$NAME" kubectl get nodes >/dev/null 2>&1; do sleep 2; done
    mkdir -p "$(dirname "$KUBECONFIG_OUT")"
    docker exec "$NAME" cat /etc/rancher/k3s/k3s.yaml | sed 's/: default/: platform-labs/' > "$KUBECONFIG_OUT"
    export KUBECONFIG=$KUBECONFIG_OUT
    kubectl create namespace argocd --dry-run=client -o yaml | kubectl apply -f -
    kubectl apply -n argocd --server-side --force-conflicts \
      -f "https://raw.githubusercontent.com/argoproj/argo-cd/${ARGOCD_VERSION}/manifests/install.yaml"
    kubectl -n argocd rollout status deploy/argocd-repo-server --timeout=300s
    kubectl apply -f "$HERE/../argocd/progressive-delivery-platform-root.yaml"
    echo "KUBECONFIG=$KUBECONFIG_OUT"
    ;;
  import)
    docker save "${2:?image}" | docker exec -i "$NAME" ctr -n k8s.io images import -
    ;;
  down)
    docker rm -f -v "$NAME"   # -v: also drop k3s anonymous volumes
    ;;
  *)
    echo "usage: $0 up|import <image>|down" >&2
    exit 2
    ;;
esac
