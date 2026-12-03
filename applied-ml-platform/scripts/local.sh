#!/usr/bin/env bash
# Local stack for the Applied ML Platform on top of the ONE shared
# services stack (infra/local/shared-services.sh up must be running).
#
#   scripts/local.sh up            build, bootstrap the shared-services footprint, start MLflow
#   scripts/local.sh run <args>    one-off job, e.g. scripts/local.sh run python -m mlplatform.retrain
#   scripts/local.sh api           start the prediction API (profile api)
#   scripts/local.sh compose ...   any docker compose command with the right env files
#   scripts/local.sh down          stop and DELETE this project's containers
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
ENV_FILE=${ENV_FILE:-$HOME/.config/platform-labs/applied-ml-platform.env}

ensure_env() {
  [ -f "$SHARED_ENV" ] || { echo "missing $SHARED_ENV: run infra/local/shared-services.sh up first" >&2; exit 1; }
  if [ ! -f "$ENV_FILE" ]; then
    mkdir -p "$(dirname "$ENV_FILE")"
    umask 077
    {
      for v in MLFLOW_DB_PASSWORD PIPELINE_S3_SECRET MLFLOW_S3_SECRET; do
        echo "$v=$(openssl rand -hex 24)"
      done
      echo "API_KEYS=admin:$(openssl rand -hex 16),scorer:$(openssl rand -hex 16),viewer:$(openssl rand -hex 16)"
    } > "$ENV_FILE"
  fi
}

compose() {
  local files=(-f "$HERE/docker-compose.yml")
  [ "${HOST_GATEWAY:-0}" = 1 ] && files+=(-f "$HERE/docker-compose.host-gateway.yml")
  docker compose "${files[@]}" --env-file "$SHARED_ENV" --env-file "$ENV_FILE" "$@"
}

ensure_env
case "${1:-}" in
  up)      compose build \
             && compose --profile jobs run --rm -T jobs python -m mlplatform.bootstrap \
             && compose up -d --wait mlflow && compose ps ;;
  api)     compose --profile api up -d --wait api ;;
  run)     shift; compose --profile jobs run --rm -T jobs "$@" ;;
  compose) shift; compose "$@" ;;
  down)    compose --profile api --profile jobs down --remove-orphans ;;
  *)       sed -n '2,15p' "$0"; exit 2 ;;
esac
