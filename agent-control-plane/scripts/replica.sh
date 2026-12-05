#!/usr/bin/env bash
# Streaming replica of the shared PostgreSQL (docs/replication-runbook.md).
#   scripts/replica.sh up      allow replication for acp_replicator, create the slot, start pg-replica
#   scripts/replica.sh status  pg_stat_replication on the primary + replay state on the replica
#   scripts/replica.sh down    stop the replica, drop its volume and the slot, remove the pg_hba line
set -euo pipefail
HERE=$(cd "$(dirname "$0")/.." && pwd)
# shellcheck disable=SC1091
. "$HERE/scripts/env.sh"
PRIMARY=${PRIMARY_CONTAINER:-shared-services-postgres-1}
psqlp() { docker exec -i "$PRIMARY" psql -v ON_ERROR_STOP=1 -qAt -U "${POSTGRES_USER:-platform}" -d "${POSTGRES_DB:-agentic_retrieval}" "$@"; }
case "${1:-}" in
  up)
    # Replication is not covered by "host all all" rules; add one line
    # for the replication role from Docker-internal addresses only.
    line='host replication acp_replicator 172.16.0.0/12 scram-sha-256'
    docker exec "$PRIMARY" sh -c "grep -qxF '$line' \"\$PGDATA/pg_hba.conf\" || echo '$line' >> \"\$PGDATA/pg_hba.conf\""
    psqlp -c "SELECT pg_reload_conf()" >/dev/null
    psqlp -c "SELECT pg_create_physical_replication_slot('acp_replica') WHERE NOT EXISTS (SELECT 1 FROM pg_replication_slots WHERE slot_name = 'acp_replica')" >/dev/null
    HOST_GATEWAY=${HOST_GATEWAY:-1} "$HERE/scripts/local.sh" compose --profile replica up -d pg-replica
    ;;
  status)
    psqlp -c "SELECT application_name, state, sync_state, write_lag, flush_lag, replay_lag, pg_wal_lsn_diff(pg_current_wal_lsn(), replay_lsn) AS replay_bytes_behind FROM pg_stat_replication"
    docker exec agent-control-plane-pg-replica-1 psql -qAt -U "${POSTGRES_USER:-platform}" -d "${POSTGRES_DB:-agentic_retrieval}" \
      -c "SELECT pg_is_in_recovery(), pg_last_wal_replay_lsn(), now() - pg_last_xact_replay_timestamp() AS replay_age"
    ;;
  down)
    HOST_GATEWAY=${HOST_GATEWAY:-1} "$HERE/scripts/local.sh" compose --profile replica rm -sfv pg-replica
    docker volume rm agent-control-plane_replicadata 2>/dev/null || true
    psqlp -c "SELECT pg_drop_replication_slot('acp_replica') FROM pg_replication_slots WHERE slot_name = 'acp_replica'" >/dev/null
    # Remove the replication line again so the shared primary is back to its own config.
    docker exec "$PRIMARY" sh -c "grep -vxF 'host replication acp_replicator 172.16.0.0/12 scram-sha-256' \"\$PGDATA/pg_hba.conf\" > /tmp/hba && cat /tmp/hba > \"\$PGDATA/pg_hba.conf\" && rm /tmp/hba"
    psqlp -c "SELECT pg_reload_conf()" >/dev/null
    ;;
  *) sed -n '2,5p' "$0"; exit 2 ;;
esac
