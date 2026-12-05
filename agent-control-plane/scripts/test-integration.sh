#!/usr/bin/env bash
# Integration suites against THROWAWAY PostgreSQL/Redis containers
# (never the shared instance: the suite re-keys the project roles).
#   scripts/test-integration.sh [go test args]
set -euo pipefail
cd "$(dirname "$0")/.."
if ! docker inspect acp-test-pg >/dev/null 2>&1; then
  docker run -d --name acp-test-pg -e POSTGRES_PASSWORD=testonly -p 127.0.0.1:55432:5432 pgvector/pgvector:pg16 >/dev/null
  docker run -d --name acp-test-redis -p 127.0.0.1:56379:6379 redis:7-alpine >/dev/null
  until docker exec acp-test-pg pg_isready -U postgres >/dev/null 2>&1; do sleep 1; done
fi
export ACP_TEST_ADMIN_DATABASE_URL=postgres://postgres:testonly@127.0.0.1:55432/postgres?sslmode=disable
export ACP_TEST_REDIS_URL=redis://127.0.0.1:56379/0
go test -count=1 "${@:--v}" ./internal/itest/
