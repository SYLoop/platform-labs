#!/usr/bin/env bash
# Local two-region fleet for the Multi-Region GitOps Platform: the same
# shape as the cloud design (multi-region-gitops-platform/README.md) on
# k3s-in-Docker, for exercising GitOps fan-out and the DR drill.
#
#   management cluster  platform-labs-k3s  Argo CD (cluster.sh up)
#   region-east         region-east        tenants + Velero, NodePorts on 127.0.0.1:1808x
#   region-west         region-west        tenants + Velero, NodePorts on 127.0.0.1:2808x
#   global entry        HAProxy (host network) on 127.0.0.1:8081-8083
#   backups             the ONE shared-services MinIO, bucket velero-fleet
#
#   ./multi-region.sh up          everything above + the GitOps root
#   ./multi-region.sh register <region>   (re)register a region with Argo CD
#   ./multi-region.sh down        remove clusters, global entry, local creds
#                                 (shared services stay: ./shared-services.sh down)
#
# Credentials (MinIO root, the generated Velero key, ServiceAccount
# tokens) are read from files/env and piped to kubectl/mc; they are never
# printed or written to the repo.
set -euo pipefail

HERE=$(cd "$(dirname "$0")" && pwd)
REPO=$(cd "$HERE/../.." && pwd)
CONF=${CONF:-$HOME/.config/platform-labs}
SS_ENV=$CONF/shared-services.env
VELERO_ENV=$CONF/velero.env
MGMT=${MGMT:-platform-labs-k3s}
MGMT_KUBECONFIG=$HOME/.kube/platform-labs.yaml
MC_IMAGE=chainguard/minio-client:latest
BUCKET=velero-fleet
S3_URL=http://172.17.0.1:9000   # MinIO published on the default-bridge gateway

region_port_prefix() { case "$1" in region-east) echo 180 ;; region-west) echo 280 ;; *) echo "unknown region $1" >&2; exit 2 ;; esac; }
region_api_port()    { case "$1" in region-east) echo 6444 ;; region-west) echo 6445 ;; esac; }
kc_region()          { kubectl --kubeconfig "$HOME/.kube/$1.yaml" "${@:2}"; }
kc_mgmt()            { kubectl --kubeconfig "$MGMT_KUBECONFIG" "$@"; }

mc() {  # mc against the shared MinIO, root credentials via env only
  ( set -a; . "$SS_ENV"; set +a
    MC_HOST_fleet="http://${MINIO_ROOT_USER:-minioadmin}:${MINIO_ROOT_PASSWORD}@127.0.0.1:9000" \
      docker run --rm -i --network host -e MC_HOST_fleet "$MC_IMAGE" "$@" )
}

setup_backup_store() {
  if [ ! -s "$VELERO_ENV" ]; then
    umask 077
    printf 'VELERO_ACCESS_KEY=velero-fleet\nVELERO_SECRET_KEY=%s\n' "$(openssl rand -hex 24)" > "$VELERO_ENV"
  fi
  mc mb --ignore-existing "fleet/$BUCKET" >/dev/null
  printf '%s' '{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":["s3:*"],"Resource":["arn:aws:s3:::'"$BUCKET"'","arn:aws:s3:::'"$BUCKET"'/*"]}]}' \
    | mc admin policy create fleet velero-fleet /dev/stdin >/dev/null
  ( . "$VELERO_ENV"
    # mc takes the key pair as arguments (inside the throwaway container only).
    mc admin user add fleet "$VELERO_ACCESS_KEY" "$VELERO_SECRET_KEY" >/dev/null
    mc admin policy attach fleet velero-fleet --user "$VELERO_ACCESS_KEY" >/dev/null 2>&1 || true )
  echo "backup store: bucket $BUCKET, scoped user ready"
}

start_region() {
  local r=$1 p; p=$(region_port_prefix "$r")
  docker inspect "$r" >/dev/null 2>&1 && return 0
  NAME=$r API_PORT=$(region_api_port "$r") KUBECONFIG_OUT=$HOME/.kube/$r.yaml INSTALL_ARGOCD=0 \
    PUBLISH="127.0.0.1:${p}81:30081 127.0.0.1:${p}82:30082 127.0.0.1:${p}83:30083" \
    "$HERE/cluster.sh" up
}

register_region() {
  local r=$1 ip
  ip=$(docker inspect -f '{{.NetworkSettings.Networks.bridge.IPAddress}}' "$r")
  # Argo CD's identity in the region: a ServiceAccount with a long-lived token.
  kc_region "$r" -n kube-system create serviceaccount argocd-manager --dry-run=client -o yaml | kc_region "$r" apply -f - >/dev/null
  kc_region "$r" create clusterrolebinding argocd-manager --clusterrole=cluster-admin \
    --serviceaccount=kube-system:argocd-manager --dry-run=client -o yaml | kc_region "$r" apply -f - >/dev/null
  kc_region "$r" apply -f - >/dev/null <<YAML
apiVersion: v1
kind: Secret
metadata:
  name: argocd-manager-token
  namespace: kube-system
  annotations:
    kubernetes.io/service-account.name: argocd-manager
type: kubernetes.io/service-account-token
YAML
  until [ -n "$(kc_region "$r" -n kube-system get secret argocd-manager-token -o jsonpath='{.data.token}' 2>/dev/null)" ]; do sleep 1; done
  # Velero's object-store credentials (scoped MinIO user).
  kc_region "$r" create namespace velero --dry-run=client -o yaml | kc_region "$r" apply -f - >/dev/null
  ( . "$VELERO_ENV"
    kc_region "$r" -n velero create secret generic velero-credentials \
      --from-file=cloud=<(printf '[default]\naws_access_key_id=%s\naws_secret_access_key=%s\n' "$VELERO_ACCESS_KEY" "$VELERO_SECRET_KEY") \
      --dry-run=client -o yaml | kc_region "$r" apply -f - >/dev/null )
  # Argo CD cluster Secret in the management cluster, built in-process.
  REGION=$r SERVER="https://${ip}:6443" S3_URL=$S3_URL \
  TOKEN_B64=$(kc_region "$r" -n kube-system get secret argocd-manager-token -o jsonpath='{.data.token}') \
  CA_B64=$(kc_region "$r" -n kube-system get secret argocd-manager-token -o jsonpath='{.data.ca\.crt}') \
  python3 - <<'PY' | kc_mgmt apply -f - >/dev/null
import base64, json, os
token = base64.b64decode(os.environ["TOKEN_B64"]).decode()
cfg = {"bearerToken": token, "tlsClientConfig": {"insecure": False, "caData": os.environ["CA_B64"]}}
print(json.dumps({
  "apiVersion": "v1", "kind": "Secret", "type": "Opaque",
  "metadata": {"name": "cluster-" + os.environ["REGION"], "namespace": "argocd",
    "labels": {"argocd.argoproj.io/secret-type": "cluster",
               "platform-labs.dev/fleet": "multi-region",
               "platform-labs.dev/region": os.environ["REGION"]},
    "annotations": {"platform-labs.dev/backup-s3-url": os.environ["S3_URL"]}},
  "stringData": {"name": os.environ["REGION"], "server": os.environ["SERVER"], "config": json.dumps(cfg)}}))
PY
  echo "registered $r (https://${ip}:6443) with Argo CD"
}

case "${1:-}" in
  up)
    # Three k3s nodes in one kernel exhaust the default inotify instance
    # limit (128): kubelet/containerd then fail with "too many open files"
    # and the node never turns Ready.
    if [ "$(cat /proc/sys/fs/inotify/max_user_instances)" -lt 512 ]; then
      echo "raise fs.inotify.max_user_instances first, e.g.:" >&2
      echo "  sudo sysctl -w fs.inotify.max_user_instances=1024 fs.inotify.max_user_watches=524288" >&2
      exit 1
    fi
    "$HERE/shared-services.sh" up
    setup_backup_store
    docker inspect "$MGMT" >/dev/null 2>&1 || "$HERE/cluster.sh" up
    for r in region-east region-west; do start_region "$r"; done
    for r in region-east region-west; do register_region "$r"; done
    kc_mgmt apply -f "$REPO/infra/argocd/multi-region-gitops-platform-root.yaml"
    docker compose -f "$REPO/multi-region-gitops-platform/global-entry/docker-compose.yml" up -d
    ;;
  register)
    register_region "${2:?region}"
    ;;
  down)
    docker compose -f "$REPO/multi-region-gitops-platform/global-entry/docker-compose.yml" down || true
    for r in region-east region-west; do
      docker rm -f -v "$r" >/dev/null 2>&1 || true
      rm -f "$HOME/.kube/$r.yaml"
    done
    "$HERE/cluster.sh" down || true
    rm -f "$VELERO_ENV"
    ;;
  *)
    echo "usage: $0 up | register <region> | down" >&2
    exit 2
    ;;
esac
