#!/usr/bin/env bash
# Local stack for the Real-Time Data Platform on top of the ONE shared
# services stack (infra/local/shared-services.sh up must be running).
#
#   scripts/local.sh up            build + start kafka, apicurio, connect, marquez, sink
#   scripts/local.sh run <args>    one-off job:  scripts/local.sh run python -m dataplatform.cli ...
#   scripts/local.sh api           start the read API (profile api)
#   scripts/local.sh compose ...   any docker compose command with the right env files
#   scripts/local.sh down          stop and DELETE this project's containers + volumes
#                                  (shared-services data is left alone)
#
# HOST_GATEWAY=1 adds docker-compose.host-gateway.yml (see that file).
#
# Secrets: generated on first `up` into $ENV_FILE (outside the repo, mode
# 600) and never printed. Shared-services credentials are read from the
# shared env file that infra/local/shared-services.sh wrote.
set -euo pipefail

HERE=$(cd "$(dirname "$0")/.." && pwd)
SHARED_ENV=${SHARED_ENV:-$HOME/.config/platform-labs/shared-services.env}
ENV_FILE=${ENV_FILE:-$HOME/.config/platform-labs/real-time-data-platform.env}

ensure_env() {
  [ -f "$SHARED_ENV" ] || { echo "missing $SHARED_ENV: run infra/local/shared-services.sh up first" >&2; exit 1; }
  if [ ! -f "$ENV_FILE" ]; then
    mkdir -p "$(dirname "$ENV_FILE")"
    umask 077
    {
      for v in COMMERCE_DB_PASSWORD DEBEZIUM_DB_PASSWORD MARQUEZ_DB_PASSWORD REGISTRY_DB_PASSWORD \
               PIPELINE_S3_SECRET SERVING_ADMIN_SECRET SERVING_ANALYST_SECRET SERVING_READER_SECRET \
               GOVERNANCE_HASH_SALT; do
        echo "$v=$(openssl rand -hex 24)"
      done
      echo "API_KEYS=admin:$(openssl rand -hex 16),analyst:$(openssl rand -hex 16),reader:$(openssl rand -hex 16)"
    } > "$ENV_FILE"
  fi
  # Variables added after the file was first written.
  grep -q '^GOVERNANCE_HASH_SALT=' "$ENV_FILE" || echo "GOVERNANCE_HASH_SALT=$(openssl rand -hex 24)" >> "$ENV_FILE"
}

compose() {
  local files=(-f "$HERE/docker-compose.yml")
  # Hosts where user-defined bridges carry no container-to-container
  # traffic: route everything through the default-bridge gateway.
  [ "${HOST_GATEWAY:-0}" = 1 ] && files+=(-f "$HERE/docker-compose.host-gateway.yml")
  docker compose "${files[@]}" --env-file "$SHARED_ENV" --env-file "$ENV_FILE" "$@"
}

ensure_env
case "${1:-}" in
  up)      compose build && compose up -d --wait kafka apicurio connect marquez marquez-web \
             && compose up -d sink && compose ps ;;
  api)     compose --profile api up -d --wait api ;;
  run)     shift; compose --profile jobs run --rm -T jobs "$@" ;;
  compose) shift; compose "$@" ;;
  down)    compose --profile api --profile jobs down --volumes --remove-orphans ;;
  *)       sed -n '2,15p' "$0"; exit 2 ;;
esac
