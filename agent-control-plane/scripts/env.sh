# Sourced by the local scripts: loads the shared-services credentials and
# this project's generated secrets (both outside the repo) and derives
# the DSNs. Hosts are overridable: PG_HOST (direct PostgreSQL),
# PGB_HOST/PGB_PORT (PgBouncer), REDIS_HOST.
SHARED_ENV=${SHARED_ENV:-$HOME/.config/platform-labs/shared-services.env}
ACP_ENV=${ACP_ENV:-$HOME/.config/platform-labs/agent-control-plane.env}
[ -f "$SHARED_ENV" ] || { echo "missing $SHARED_ENV (run infra/local/shared-services.sh up)" >&2; return 1; }
if [ ! -f "$ACP_ENV" ]; then
  mkdir -p "$(dirname "$ACP_ENV")"
  ( umask 077
    for v in ACP_OWNER_PASSWORD ACP_APP_PASSWORD ACP_PLATFORM_PASSWORD ACP_REPLICATOR_PASSWORD ACP_PLATFORM_TOKEN; do
      echo "$v=$(openssl rand -hex 24)"
    done > "$ACP_ENV" )
fi
set -a
# shellcheck disable=SC1090
. "$SHARED_ENV"
# shellcheck disable=SC1090
. "$ACP_ENV"
set +a
PG_HOST=${PG_HOST:-127.0.0.1}
PGB_HOST=${PGB_HOST:-127.0.0.1}
PGB_PORT=${PGB_PORT:-6432}
REDIS_HOST=${REDIS_HOST:-127.0.0.1}
ACP_DB=${ACP_DATABASE_NAME:-agent_control_plane}
export ACP_ADMIN_DATABASE_URL="postgres://${POSTGRES_USER:-platform}:${POSTGRES_PASSWORD}@${PG_HOST}:5432/${POSTGRES_DB:-agentic_retrieval}?sslmode=disable"
export ACP_OWNER_DATABASE_URL="postgres://acp_owner:${ACP_OWNER_PASSWORD}@${PG_HOST}:5432/${ACP_DB}?sslmode=disable"
export ACP_DATABASE_URL="postgres://acp_app:${ACP_APP_PASSWORD}@${PGB_HOST}:${PGB_PORT}/${ACP_DB}?sslmode=disable"
export ACP_PLATFORM_DATABASE_URL="postgres://acp_platform:${ACP_PLATFORM_PASSWORD}@${PGB_HOST}:${PGB_PORT}/${ACP_DB}?sslmode=disable"
export ACP_DIRECT_APP_DATABASE_URL="postgres://acp_app:${ACP_APP_PASSWORD}@${PG_HOST}:5432/${ACP_DB}?sslmode=disable"
export ACP_DIRECT_PLATFORM_DATABASE_URL="postgres://acp_platform:${ACP_PLATFORM_PASSWORD}@${PG_HOST}:5432/${ACP_DB}?sslmode=disable"
export ACP_REDIS_URL="redis://${REDIS_HOST}:6379/3"
