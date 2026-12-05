#!/bin/sh
# Streaming-replication standby of the shared PostgreSQL.
# First start: pg_basebackup over the replication protocol into an
# empty PGDATA, writing standby.signal + primary_conninfo (-R) and using
# the physical slot acp_replica (created by scripts/replica.sh), then
# run as a hot standby. Later starts reuse PGDATA.
set -eu
export PGDATA=${PGDATA:-/var/lib/postgresql/data}
if [ ! -s "$PGDATA/PG_VERSION" ]; then
  mkdir -p "$PGDATA" && chown -R postgres:postgres "$PGDATA" && chmod 700 "$PGDATA"
  printf '%s:%s:*:%s:%s\n' "$PRIMARY_HOST" 5432 acp_replicator "$ACP_REPLICATOR_PASSWORD" > /tmp/pgpass
  chown postgres /tmp/pgpass && chmod 600 /tmp/pgpass
  gosu postgres env PGPASSFILE=/tmp/pgpass pg_basebackup -h "$PRIMARY_HOST" -p 5432 -U acp_replicator \
    -D "$PGDATA" -R -X stream -S acp_replica -c fast -P
  # primary_conninfo written by -R references the passfile, not the password.
  sed -i "s#passfile=''/tmp/pgpass''##; s#password=[^ ']*##" "$PGDATA/postgresql.auto.conf"
  printf "primary_conninfo = 'host=%s port=5432 user=acp_replicator passfile=/var/lib/postgresql/data/.pgpass application_name=acp_replica'\n" \
    "$PRIMARY_HOST" >> "$PGDATA/postgresql.auto.conf"
  cp /tmp/pgpass "$PGDATA/.pgpass" && chown postgres "$PGDATA/.pgpass" && chmod 600 "$PGDATA/.pgpass"
fi
# A standby must have max_connections / max_wal_senders /
# max_worker_processes >= the primary's (PG refuses recovery otherwise);
# the primary runs 100 / 10 / 8. Override via REPLICA_MAX_CONNECTIONS etc.
exec gosu postgres postgres -c hot_standby=on -c hot_standby_feedback=on \
  -c max_connections="${REPLICA_MAX_CONNECTIONS:-100}" -c max_wal_senders="${REPLICA_MAX_WAL_SENDERS:-10}" \
  -c max_worker_processes="${REPLICA_MAX_WORKER_PROCESSES:-8}" -c shared_buffers=128MB -c wal_level=replica
