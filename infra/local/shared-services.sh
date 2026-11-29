#!/usr/bin/env bash
# Run the ONE shared-services stack (shared-services/docker-compose.yml)
# on this machine, for local verification. Every project consumes it
# over the network; nothing here is per project.
#
#   ./shared-services.sh up      create shared-net, start the stack (reuses it if running),
#                                also published on 172.17.0.1 for local clusters
#   ./shared-services.sh down    stop the stack and DELETE its volumes and env file
#
# Passwords: generated on first `up` into $ENV_FILE (outside the repo,
# mode 600) and never printed. Servers keep their .env server-side
# (Ansible only checks it exists).
set -euo pipefail

HERE=$(cd "$(dirname "$0")" && pwd)
COMPOSE_DIR="$HERE/../../shared-services"
ENV_FILE=${ENV_FILE:-$HOME/.config/platform-labs/shared-services.env}
# Local clusters (cluster.sh, deploy target k3s-in-docker) reach the
# stack on the Docker default-bridge gateway; the target's bridge
# Service points there.
CLUSTER_BRIDGE_ADDR=${CLUSTER_BRIDGE_ADDR:-172.17.0.1}
export CLUSTER_BRIDGE_ADDR

compose() {
  docker compose -p shared-services --env-file "$ENV_FILE" \
    -f "$COMPOSE_DIR/docker-compose.yml" \
    -f "$COMPOSE_DIR/docker-compose.cluster-bridge.yml" "$@"
}

case "${1:-}" in
  up)
    gw=$(docker network inspect bridge -f '{{range .IPAM.Config}}{{.Gateway}}{{end}}')
    if [ "$gw" != "$CLUSTER_BRIDGE_ADDR" ]; then
      echo "Docker default-bridge gateway is $gw, expected $CLUSTER_BRIDGE_ADDR" >&2
      echo "(the k3s-in-docker target's bridge Service points at $CLUSTER_BRIDGE_ADDR)" >&2
      exit 1
    fi
    docker network inspect shared-net >/dev/null 2>&1 || docker network create shared-net >/dev/null
    if [ ! -f "$ENV_FILE" ]; then
      mkdir -p "$(dirname "$ENV_FILE")"
      umask 077
      {
        grep -vE '^(POSTGRES_PASSWORD|MINIO_ROOT_PASSWORD)=' "$COMPOSE_DIR/.env.example"
        echo "POSTGRES_PASSWORD=$(openssl rand -hex 24)"
        echo "MINIO_ROOT_PASSWORD=$(openssl rand -hex 24)"
      } > "$ENV_FILE"
    fi
    compose up -d --wait
    compose ps
    ;;
  down)
    compose down --volumes --remove-orphans
    rm -f "$ENV_FILE"
    docker network rm shared-net 2>/dev/null || true
    ;;
  *)
    echo "usage: $0 up | down" >&2
    exit 2
    ;;
esac
