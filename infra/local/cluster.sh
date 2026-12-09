#!/usr/bin/env bash
# Throwaway single-node k3s (in Docker) + Argo CD for verifying any of
# this repo's GitOps roots locally. Deploy target: k3s-in-docker.
#
#   ./cluster.sh up [<root>...]      start k3s in Docker, install Argo CD, register
#                                    the cluster as target k3s-in-docker, then apply
#                                    the named roots (infra/argocd/<root>-root.yaml)
#   ./cluster.sh apply <root>...     apply roots to a running cluster, e.g.
#                                    observability, progressive-delivery-platform,
#                                    agentic-retrieval-platform, real-time-decisioning-platform,
#                                    real-time-data-platform, applied-ml-platform,
#                                    service-mesh-governance-platform, agent-control-plane,
#                                    fleet-live
#                                    build-infra (bazel-remote build cache; needs the
#                                    MinIO bucket bazel-remote-cache, see build-infra/RUNBOOK.md)
#                                    lgtm-observability
#   ./cluster.sh processing          create the rtdp-processing secrets and apply only the
#                                    Real-Time Data Platform processing layer (Airflow,
#                                    Flink, Spark); the substrate runs in compose
#   ./cluster.sh import <image>      load a locally built image into the cluster
#   ./cluster.sh down                delete the cluster container (and its volumes)
#
# Environment: NAME, API_PORT and KUBECONFIG_OUT select the cluster, so
# several can run side by side (infra/local/multi-region.sh starts a
# management cluster plus two region clusters). For a cluster that only
# runs workloads managed by another cluster's Argo CD, set
# INSTALL_ARGOCD=0 (no Argo CD, no self-registration). PUBLISH adds
# host port mappings, e.g. PUBLISH="127.0.0.1:18081:30081".
#
# Only Argo CD itself, the cluster registration and the root
# Applications are applied here; Argo CD installs everything else from
# the repository. Versions match infra/ansible/group_vars/all.yml.
#
# Networking notes (learned on hosts where k3d/kind networking broke):
#  - flannel host-gw: vxlan is not available in every Docker host kernel.
#  - kube-proxy nftables mode: iptables mode needs xt_statistic for
#    multi-endpoint Services, which some kernels lack (nft numgen works).
#  - the node stays on Docker's default bridge (user-defined bridges had
#    no egress and no container-to-container traffic on the verification
#    host). Pods reach the shared services (shared-services/) at the
#    default-bridge gateway 172.17.0.1, where shared-services.sh
#    publishes them (docker-compose.cluster-bridge.yml).
set -euo pipefail

NAME=${NAME:-platform-labs-k3s}
K3S_IMAGE=${K3S_IMAGE:-rancher/k3s:v1.37.2-k3s1}
ARGOCD_VERSION=${ARGOCD_VERSION:-v3.6.3}
API_PORT=${API_PORT:-6443}
KUBECONFIG_OUT=${KUBECONFIG_OUT:-$HOME/.kube/platform-labs.yaml}
INSTALL_ARGOCD=${INSTALL_ARGOCD:-1}
PUBLISH=${PUBLISH:-}
HERE=$(cd "$(dirname "$0")" && pwd)
ARGOCD_DIR="$HERE/../argocd"

# Batch & stream processing layer of the Real-Time Data Platform
# (namespace rtdp-processing). Its tasks reach the platform substrate, so
# they use the substrate's credentials: from the local compose substrate's
# env file (real-time-data-platform/scripts/local.sh) on this throwaway
# cluster. Generated once per cluster, never printed.
processing_secrets() {
  kubectl create namespace rtdp-processing --dry-run=client -o yaml | kubectl apply -f -
  kubectl -n rtdp-processing get secret rtdp-processing-secrets >/dev/null 2>&1 && return 0
  # shellcheck disable=SC1090
  ( set -a; . "${SHARED_ENV:-$HOME/.config/platform-labs/shared-services.env}"
    . "${RTDP_ENV:-$HOME/.config/platform-labs/real-time-data-platform.env}"
    r() { openssl rand -hex 24; }
    afpw=$(r)
    kubectl -n rtdp-processing create secret generic rtdp-processing-secrets \
      --from-env-file=<(printf '%s\n' \
        "admin-pg-dsn=postgresql://${POSTGRES_USER:-platform}:${POSTGRES_PASSWORD}@postgres:5432/${POSTGRES_DB:-agentic_retrieval}" \
        "airflow-db-password=${afpw}" "commerce-db-password=${COMMERCE_DB_PASSWORD}" \
        "pipeline-s3-secret=${PIPELINE_S3_SECRET}" "governance-hash-salt=${GOVERNANCE_HASH_SALT}" \
        "airflow-conn-lake-s3=aws://rtdp-pipeline:${PIPELINE_S3_SECRET}@/?endpoint_url=http%3A%2F%2Fminio%3A9000&region_name=us-east-1") >/dev/null
    kubectl -n rtdp-processing create secret generic airflow-metadata \
      --from-env-file=<(printf 'connection=postgresql://airflow:%s@postgres:5432/airflow\n' "$afpw") >/dev/null
    kubectl -n rtdp-processing create secret generic airflow-fernet-key \
      --from-env-file=<(printf 'fernet-key=%s\n' "$(openssl rand -base64 32 | tr '+/' '-_')") >/dev/null
    kubectl -n rtdp-processing create secret generic airflow-api-secret-key \
      --from-env-file=<(printf 'api-secret-key=%s\n' "$(r)") >/dev/null
    kubectl -n rtdp-processing create secret generic airflow-jwt-secret \
      --from-env-file=<(printf 'jwt-secret=%s\n' "$(r)") >/dev/null )
}

# Root-specific prerequisites that must not live in git, then the root.
apply_root() {
  if [ "$1" = observability ]; then
    # Grafana admin credentials: generated once per cluster, never printed.
    kubectl create namespace monitoring --dry-run=client -o yaml | kubectl apply -f -
    if ! kubectl -n monitoring get secret grafana-admin >/dev/null 2>&1; then
      # Through an fd: the value never appears in an argument list.
      kubectl -n monitoring create secret generic grafana-admin \
        --from-env-file=<(printf 'admin-user=admin\nadmin-password=%s\n' "$(openssl rand -hex 24)") >/dev/null
    fi
  fi
  if [ "$1" = real-time-data-platform ]; then
    # Project credentials on the shared services: generated once per
    # cluster, never printed. The shared-services admin credentials come
    # from the env file infra/local/shared-services.sh wrote.
    kubectl create namespace real-time-data-platform --dry-run=client -o yaml | kubectl apply -f -
    if ! kubectl -n real-time-data-platform get secret real-time-data-platform-secrets >/dev/null 2>&1; then
      # shellcheck disable=SC1090
      ( set -a; . "${SHARED_ENV:-$HOME/.config/platform-labs/shared-services.env}"
        r() { openssl rand -hex 24; }
        kubectl -n real-time-data-platform create secret generic real-time-data-platform-secrets \
          --from-env-file=<(printf '%s\n' \
            "admin-pg-dsn=postgresql://${POSTGRES_USER:-platform}:${POSTGRES_PASSWORD}@postgres:5432/${POSTGRES_DB:-agentic_retrieval}" \
            "minio-root-user=${MINIO_ROOT_USER:-minioadmin}" "minio-root-password=${MINIO_ROOT_PASSWORD}" \
            "commerce-db-password=$(r)" "debezium-db-password=$(r)" "marquez-db-password=$(r)" \
            "registry-db-password=$(r)" "pipeline-s3-secret=$(r)" "governance-hash-salt=$(r)" \
            "serving-admin-secret=$(r)" "serving-analyst-secret=$(r)" "serving-reader-secret=$(r)" \
            "api-keys=admin:$(r),analyst:$(r),reader:$(r)") >/dev/null )
    fi
  fi
  if [ "$1" = applied-ml-platform ]; then
    # Same pattern: generated once per cluster, never printed.
    kubectl create namespace applied-ml-platform --dry-run=client -o yaml | kubectl apply -f -
    if ! kubectl -n applied-ml-platform get secret applied-ml-platform-secrets >/dev/null 2>&1; then
      # shellcheck disable=SC1090
      ( set -a; . "${SHARED_ENV:-$HOME/.config/platform-labs/shared-services.env}"
        r() { openssl rand -hex 24; }
        kubectl -n applied-ml-platform create secret generic applied-ml-platform-secrets \
          --from-env-file=<(printf '%s\n' \
            "admin-pg-dsn=postgresql://${POSTGRES_USER:-platform}:${POSTGRES_PASSWORD}@postgres:5432/${POSTGRES_DB:-agentic_retrieval}" \
            "minio-root-user=${MINIO_ROOT_USER:-minioadmin}" "minio-root-password=${MINIO_ROOT_PASSWORD}" \
            "mlflow-db-password=$(r)" "pipeline-s3-secret=$(r)" "mlflow-s3-secret=$(r)" \
            "api-keys=admin:$(r),scorer:$(r),viewer:$(r)") >/dev/null )
    fi
  fi
  if [ "$1" = agent-control-plane ]; then
    # Project roles on the shared PostgreSQL + the platform API token:
    # generated once per cluster, never printed.
    kubectl create namespace agent-control-plane --dry-run=client -o yaml | kubectl apply -f -
    if ! kubectl -n agent-control-plane get secret agent-control-plane-secrets >/dev/null 2>&1; then
      # shellcheck disable=SC1090
      ( set -a; . "${SHARED_ENV:-$HOME/.config/platform-labs/shared-services.env}"
        r() { openssl rand -hex 24; }
        kubectl -n agent-control-plane create secret generic agent-control-plane-secrets \
          --from-env-file=<(printf '%s\n' \
            "admin-pg-dsn=postgresql://${POSTGRES_USER:-platform}:${POSTGRES_PASSWORD}@postgres:5432/${POSTGRES_DB:-agentic_retrieval}?sslmode=disable" \
            "owner-password=$(r)" "app-password=$(r)" "platform-password=$(r)" \
            "replicator-password=$(r)" "platform-token=$(r)") >/dev/null )
    fi
  fi
  if [ "$1" = fleet-live ]; then
    # Database URL on the shared PostgreSQL (its own database fleet_live) and the Phoenix
    # secret key base: generated once per cluster, never printed.
    kubectl create namespace fleet-live --dry-run=client -o yaml | kubectl apply -f -
    if ! kubectl -n fleet-live get secret fleet-live-secrets >/dev/null 2>&1; then
      # shellcheck disable=SC1090
      ( set -a; . "${SHARED_ENV:-$HOME/.config/platform-labs/shared-services.env}"
        r() { openssl rand -hex 48; }
        kubectl -n fleet-live create secret generic fleet-live-secrets \
          --from-env-file=<(printf '%s\n' \
            "database-url=ecto://${POSTGRES_USER}:${POSTGRES_PASSWORD}@172.17.0.1:${POSTGRES_PORT:-5432}/fleet_live" \
            "secret-key-base=$(r)") >/dev/null )
    fi
  fi
  if [ "$1" = data-catalog ]; then
    # Project role and database on the shared PostgreSQL, plus the Rails secrets:
    # generated once per cluster, never printed. The admin login comes from the env file;
    # the password reaches psql on stdin, not in an argument list.
    kubectl create namespace data-catalog --dry-run=client -o yaml | kubectl apply -f -
    if ! kubectl -n data-catalog get secret data-catalog-secrets >/dev/null 2>&1; then
      # shellcheck disable=SC1090
      ( set -a; . "${SHARED_ENV:-$HOME/.config/platform-labs/shared-services.env}"; set +a
        r() { openssl rand -hex 24; }
        dcpw=$(r)
        { printf "\\set pw '%s'\n" "$dcpw"; cat <<'SQL'; } | PGPASSWORD="$POSTGRES_PASSWORD" psql -h 127.0.0.1 -p "${POSTGRES_PORT:-5432}" \
            -U "$POSTGRES_USER" -d "$POSTGRES_DB" -v ON_ERROR_STOP=1 -q >/dev/null
SELECT format('CREATE ROLE data_catalog LOGIN PASSWORD %L', :'pw') WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'data_catalog') \gexec
SELECT format('ALTER ROLE data_catalog LOGIN PASSWORD %L', :'pw') \gexec
SELECT 'CREATE DATABASE data_catalog OWNER data_catalog' WHERE NOT EXISTS (SELECT 1 FROM pg_database WHERE datname = 'data_catalog') \gexec
SQL
        kubectl -n data-catalog create secret generic data-catalog-secrets \
          --from-env-file=<(printf '%s\n' \
            "database-url=postgres://data_catalog:${dcpw}@${SHARED_HOST:-172.17.0.1}:5432/data_catalog?sslmode=disable" \
            "redis-url=redis://${SHARED_HOST:-172.17.0.1}:6379/0" \
            "secret-key-base=$(r)$(r)") >/dev/null )
    fi
  fi
  if [ "$1" = build-infra ]; then
    # bazel-remote: the client token (htpasswd entry for the server, the
    # Authorization header for Bazel clients) and the MinIO credentials of
    # the cache bucket. Generated once per cluster, never printed.
    kubectl create namespace build-infra --dry-run=client -o yaml | kubectl apply -f -
    if ! kubectl -n build-infra get secret bazel-remote-secrets >/dev/null 2>&1; then
      # The {SHA} htpasswd form needs only openssl. The 192-bit random token
      # makes the unsalted digest unguessable.
      ( set -a; . "${SHARED_ENV:-$HOME/.config/platform-labs/shared-services.env}"
        token=$(openssl rand -hex 24)
        kubectl -n build-infra create secret generic bazel-remote-secrets \
          --from-env-file=<(printf '%s\n' \
            "s3-access-key-id=${MINIO_ROOT_USER:-minioadmin}" "s3-secret-access-key=${MINIO_ROOT_PASSWORD}" \
            "htpasswd=bazel:{SHA}$(printf '%s' "$token" | openssl dgst -sha1 -binary | base64 | tr -d '\n')" \
            "client-authorization=Basic $(printf 'bazel:%s' "$token" | base64 | tr -d '\n')") >/dev/null )
    fi
  fi
  if [ "$1" = device-registry ]; then
    # Database on the shared PostgreSQL (created once), API key for the sim-fleet tenant
    # (generated once per cluster, never printed).
    # shellcheck disable=SC1090
    ( set -a; . "${SHARED_ENV:-$HOME/.config/platform-labs/shared-services.env}"
      docker exec shared-services-postgres-1 psql -U "$POSTGRES_USER" -d postgres -tAc \
        "select 1 from pg_database where datname='device_registry'" | grep -q 1 || \
        docker exec shared-services-postgres-1 psql -U "$POSTGRES_USER" -d postgres \
          -c "create database device_registry" >/dev/null )
    kubectl create namespace device-registry --dry-run=client -o yaml | kubectl apply -f -
    if ! kubectl -n device-registry get secret device-registry-secrets >/dev/null 2>&1; then
      # shellcheck disable=SC1090
      ( set -a; . "${SHARED_ENV:-$HOME/.config/platform-labs/shared-services.env}"
        kubectl -n device-registry create secret generic device-registry-secrets \
          --from-env-file=<(printf '%s\n' \
            "database-url=postgres://${POSTGRES_USER:-platform}:${POSTGRES_PASSWORD}@postgres:5432/device_registry?sslmode=disable" \
            "api-keys=sim-fleet:$(openssl rand -hex 24)") >/dev/null )
    fi
  fi
  if [ "$1" = lgtm-observability ]; then
    # Object storage for Loki/Tempo/Mimir/Pyroscope: the shared MinIO, a
    # dedicated MinIO user (created by the lgtm-storage-init hook with the
    # root credentials). Generated once per cluster, never printed.
    kubectl create namespace monitoring --dry-run=client -o yaml | kubectl apply -f -
    if ! kubectl -n monitoring get secret lgtm-s3 >/dev/null 2>&1; then
      # shellcheck disable=SC1090
      ( set -a; . "${SHARED_ENV:-$HOME/.config/platform-labs/shared-services.env}"
        kubectl -n monitoring create secret generic lgtm-s3 \
          --from-env-file=<(printf '%s\n' \
            "S3_ENDPOINT=${CLUSTER_BRIDGE_ADDR:-172.17.0.1}:9000" \
            "S3_ACCESS_KEY=lgtm-observability" "S3_SECRET_KEY=$(openssl rand -hex 24)" \
            "MINIO_ROOT_USER=${MINIO_ROOT_USER:-minioadmin}" "MINIO_ROOT_PASSWORD=${MINIO_ROOT_PASSWORD}") >/dev/null )
    fi
  fi
  kubectl apply -f "$ARGOCD_DIR/${1}-root.yaml"
}

case "${1:-}" in
  up)
    publish_args=()
    for p in $PUBLISH; do publish_args+=(-p "$p"); done
    docker run -d --privileged --name "$NAME" --hostname "$NAME" \
      --tmpfs /run --tmpfs /var/run \
      -p "127.0.0.1:${API_PORT}:6443" "${publish_args[@]}" \
      "$K3S_IMAGE" server --disable=traefik --flannel-backend=host-gw \
      --kube-proxy-arg=proxy-mode=nftables \
      --tls-san 127.0.0.1 --write-kubeconfig-mode 644
    until docker exec "$NAME" kubectl get nodes >/dev/null 2>&1; do sleep 2; done
    mkdir -p "$(dirname "$KUBECONFIG_OUT")"
    docker exec "$NAME" cat /etc/rancher/k3s/k3s.yaml \
      | sed -e "s/: default/: platform-labs/" -e "s#127.0.0.1:6443#127.0.0.1:${API_PORT}#" > "$KUBECONFIG_OUT"
    export KUBECONFIG=$KUBECONFIG_OUT
    # The in-container check can pass before the published API port
    # serves reliably; wait for readiness through the host port too.
    until kubectl get --raw=/readyz >/dev/null 2>&1; do sleep 2; done
    if [ "$INSTALL_ARGOCD" != 1 ]; then
      echo "KUBECONFIG=$KUBECONFIG_OUT"
      exit 0
    fi
    kubectl create namespace argocd --dry-run=client -o yaml | kubectl apply -f -
    kubectl apply -n argocd --server-side --force-conflicts \
      -f "https://raw.githubusercontent.com/argoproj/argo-cd/${ARGOCD_VERSION}/manifests/install.yaml"
    for d in argocd-repo-server argocd-applicationset-controller argocd-server; do
      kubectl -n argocd rollout status "deploy/$d" --timeout=300s
    done
    kubectl apply -f "$ARGOCD_DIR/clusters/k3s-in-docker.yaml"
    shift
    for root in "$@"; do
      apply_root "$root"
    done
    echo "KUBECONFIG=$KUBECONFIG_OUT"
    ;;
  processing)
    # Only the processing layer (operators + workloads), for clusters where
    # the platform substrate runs in compose instead of in-cluster.
    export KUBECONFIG=$KUBECONFIG_OUT
    processing_secrets
    for f in processing-project processing-operators processing-workloads; do
      kubectl apply -f "$ARGOCD_DIR/real-time-data-platform/$f.yaml"
    done
    ;;
  apply)
    shift
    export KUBECONFIG=$KUBECONFIG_OUT
    for root in "$@"; do
      apply_root "$root"
    done
    ;;
  import)
    docker save "${2:?image}" | docker exec -i "$NAME" ctr -n k8s.io images import -
    ;;
  down)
    docker rm -f -v "$NAME"   # -v: also drop k3s anonymous volumes
    rm -f "$KUBECONFIG_OUT"
    ;;
  *)
    echo "usage: $0 up [<root>...] | apply <root>... | import <image> | down" >&2
    exit 2
    ;;
esac
