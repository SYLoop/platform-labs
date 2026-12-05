#!/usr/bin/env bash
# Failover rehearsal on THROWAWAY containers (never the shared primary):
# primary -> streaming standby (slot, pg_basebackup -R) -> write on primary
# -> verify on standby -> stop primary -> pg_promote() -> write on the
# promoted node. Prints a transcript (reports/replication/promote-demo.txt).
set -euo pipefail
IMG=pgvector/pgvector:pg16
P=acp-demo-primary S=acp-demo-standby PW=demo-only-not-secret
cleanup() { docker rm -f "$P" "$S" >/dev/null 2>&1 || true; }
trap cleanup EXIT
cleanup
step() { echo; echo "## $(date '+%T %Z') $*"; }
step "start primary on 172.17.0.1:55433"
docker run -d --name "$P" -e POSTGRES_PASSWORD=$PW -p 172.17.0.1:55433:5432 $IMG \
  -c wal_level=replica -c max_wal_senders=5 -c max_replication_slots=5 >/dev/null
until docker exec "$P" pg_isready -U postgres >/dev/null 2>&1; do sleep 1; done; sleep 2
docker exec "$P" psql -qAt -U postgres -c "CREATE ROLE repl REPLICATION LOGIN PASSWORD '$PW'" \
  -c "SELECT 'slot', slot_name FROM pg_create_physical_replication_slot('demo')" \
  -c "CREATE TABLE fo(id int, note text)" -c "INSERT INTO fo VALUES (1,'before-basebackup')"
docker exec "$P" sh -c "echo 'host replication repl 0.0.0.0/0 scram-sha-256' >> \$PGDATA/pg_hba.conf"
docker exec "$P" psql -qAt -U postgres -c "SELECT pg_reload_conf()"
step "standby: pg_basebackup -R -X stream -S demo, then hot standby"
docker run -d --name "$S" -e PGPASSWORD=$PW -p 172.17.0.1:55434:5432 --entrypoint sh $IMG -c \
  "set -e; mkdir -p /tmp/d; chown postgres /tmp/d; chmod 700 /tmp/d;
   gosu postgres env PGPASSWORD=$PW pg_basebackup -h 172.17.0.1 -p 55433 -U repl -D /tmp/d -R -X stream -S demo;
   exec gosu postgres postgres -D /tmp/d -c hot_standby=on" >/dev/null
until docker exec "$S" pg_isready -U postgres >/dev/null 2>&1; do sleep 1; done; sleep 2
docker exec "$P" psql -qAt -U postgres -c "SELECT application_name, state, sync_state FROM pg_stat_replication"
step "write on primary, read on standby"
docker exec "$P" psql -qAt -U postgres -c "INSERT INTO fo VALUES (2,'after-basebackup')"
sleep 1
docker exec "$S" psql -qAt -U postgres -c "SELECT pg_is_in_recovery() AS standby, count(*) AS rows FROM fo"
docker exec "$S" psql -qAt -U postgres -c "INSERT INTO fo VALUES (99,'must fail')" 2>&1 | sed 's/^/standby write: /' || true
step "primary lost (docker stop)"
docker stop "$P" >/dev/null
docker exec "$S" psql -qAt -U postgres -c "SELECT 'last replay', pg_last_wal_replay_lsn(), pg_last_xact_replay_timestamp()"
step "promote: SELECT pg_promote(wait => true)"
t0=$(date +%s%N)
docker exec "$S" psql -qAt -U postgres -c "SELECT pg_promote(wait => true)"
echo "promote took $(( ($(date +%s%N)-t0)/1000000 )) ms"
docker exec "$S" psql -qAt -U postgres -c "SELECT pg_is_in_recovery() AS standby" \
  -c "INSERT INTO fo VALUES (3,'written on promoted node')" -c "SELECT id, note FROM fo ORDER BY id"
step "done (containers removed on exit)"
