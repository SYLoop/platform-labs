#!/usr/bin/env bash
# Local stack for the Agent Control Plane on top of the ONE shared
# services stack (infra/local/shared-services.sh up must be running).
#
#   scripts/local.sh up          build, bootstrap roles/db, migrate, start PgBouncer + cp-a + cp-b
#   scripts/local.sh job <cmd>   one-off control-plane command (bootstrap|migrate|retention|partitions)
#   scripts/local.sh compose ... any docker compose command with the env files
#   scripts/local.sh down        stop and delete this project's containers (shared data untouched)
#
# HOST_GATEWAY=1 adds docker-compose.host-gateway.yml. Secrets live in
# ~/.config/platform-labs/agent-control-plane.env (mode 600, generated
# on first use, never printed, never committed).
set -euo pipefail
HERE=$(cd "$(dirname "$0")/.." && pwd)
# shellcheck disable=SC1091
. "$HERE/scripts/env.sh"

compose() {
  local files=(-f "$HERE/docker-compose.yml")
  [ "${HOST_GATEWAY:-0}" = 1 ] && files+=(-f "$HERE/docker-compose.host-gateway.yml")
  docker compose "${files[@]}" --env-file "$SHARED_ENV" --env-file "$ACP_ENV" "$@"
}

case "${1:-}" in
  up)      compose build cp-a \
             && compose --profile jobs run --rm -T jobs bootstrap \
             && compose --profile jobs run --rm -T jobs migrate \
             && compose up -d pgbouncer cp-a cp-b && compose ps ;;
  job)     shift; compose --profile jobs run --rm -T jobs "$@" ;;
  compose) shift; compose "$@" ;;
  down)    compose --profile jobs --profile replica down --remove-orphans ;;
  *)       sed -n '2,13p' "$0"; exit 2 ;;
esac
