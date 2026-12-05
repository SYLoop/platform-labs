# Runbook: streaming replica and failover

Scope: the PostgreSQL that Agent Control Plane uses is the **shared** instance
(`shared-services-postgres-1`, PostgreSQL 16). Physical streaming replication
copies the whole instance, so the replica also holds the other projects'
databases. That is why the replica is read-only and only reachable from the
box. Agent Control Plane is a side project; this runbook is written for its
local and k3s setup.

## Topology

```
cp-a / cp-b ──► PgBouncer (transaction mode) ──► primary: shared-services-postgres-1:5432
                                                   │  WAL over replication protocol, slot acp_replica
                                                   ▼
                                     standby: agent-control-plane-pg-replica-1 (hot_standby=on)
                                     published 172.17.0.1:5433 (HOST_GATEWAY mode)
```

- Replication role: `acp_replicator` (REPLICATION, LOGIN). It is created by
  `control-plane bootstrap` with its password from `ACP_REPLICATOR_PASSWORD`
  in `~/.config/platform-labs/agent-control-plane.env`.
- Physical slot `acp_replica`. The primary keeps WAL until the standby has
  consumed it, so the standby can always catch up. The cost: if the standby
  is down for a long time, WAL builds up on the primary (see "Slot hygiene").
- Asynchronous replication (`sync_state = async`). A committed transaction on
  the primary may be missing from the standby for the duration of the lag
  shown below.

## Setup

```bash
cd agent-control-plane
sg docker -c "scripts/replica.sh up"
```

The script does the following:

1. Appends `host replication acp_replicator 172.16.0.0/12 scram-sha-256` to
   the primary's `pg_hba.conf` (Docker-internal addresses only) and runs
   `pg_reload_conf()`.
2. Creates the physical slot `acp_replica` if it is missing.
3. Starts the `pg-replica` compose service (profile `replica`). On an empty
   volume, `deploy/replica/entrypoint.sh` runs
   `pg_basebackup -R -X stream -S acp_replica`. That writes
   `standby.signal` and `primary_conninfo`; the password goes in a
   `.pgpass` inside PGDATA, not in the config. Postgres then starts as a
   hot standby.

The standby must have `max_connections`, `max_wal_senders` and
`max_worker_processes` greater than or equal to the primary's (100 / 10 / 8).
Otherwise PostgreSQL aborts recovery with "insufficient parameter settings".
That happened on the first attempt here; the entrypoint now defaults to the
primary's values.

## Check health and lag

```bash
sg docker -c "scripts/replica.sh status"
```

- On the primary, `pg_stat_replication` should show `state=streaming` and
  report `write_lag`, `flush_lag`, `replay_lag`, plus bytes behind
  (`pg_current_wal_lsn() - replay_lsn`).
- On the standby, `pg_is_in_recovery()` should be `t` and
  `now() - pg_last_xact_replay_timestamp()` gives the replay age.

During the load test, `cmd/acp-loadtest` samples bytes behind and
`replay_lag` every 5 s. The results are in `reports/load/README.md` and
`reports/load/summary.json` (`replica_replay_lag_bytes`,
`replica_replay_lag_ms`). Alert threshold for this setup: bytes behind
> 64 MB, or replay age > 30 s while the primary is taking writes.

## Failover (primary lost)

This is a manual, operator-driven promotion. There is no automatic
leader election (Patroni/repmgr would add that; it is out of scope).

1. **Confirm the primary is really gone.** Run
   `docker ps` / `pg_isready -h 172.17.0.1 -p 5432`. Don't promote while
   the old primary may still accept writes (split brain).
2. **Stop writers.** Scale the control planes down, or stop them:
   `scripts/local.sh compose stop cp-a cp-b`. On SIGTERM the gateways drain,
   so agents back off and retry with jitter.
3. **Check how much data the standby has.** On the standby:
   `SELECT pg_last_wal_receive_lsn(), pg_last_wal_replay_lsn(), pg_last_xact_replay_timestamp();`
   With async replication, anything committed after
   `pg_last_xact_replay_timestamp()` is lost (RPO = the lag at failure
   time; see the measured lag).
4. **Promote:**
   `docker exec agent-control-plane-pg-replica-1 psql -U platform -d postgres -c "SELECT pg_promote(wait => true)"`.
   `pg_is_in_recovery()` should now return `f`.
5. **Point PgBouncer at the new primary.** Set `[databases]` in
   `deploy/k8s/pgbouncer/pgbouncer.ini` to `host=pg-replica port=5432` (in k8s, point
   the `postgres` bridge at the new primary: `SHARED_HOST` in
   `deploy/targets/<target>/kustomization.yaml`, or the bridge container's
   target port), then restart PgBouncer. The
   application DSNs point at PgBouncer, so cp-a and cp-b need no change.
6. **Start the writers:** `scripts/local.sh compose start cp-a cp-b`.
   Check `GET /readyz`, `acp_gateway_connections` and an audit export.
   The export re-verifies the hash chain, which proves no audit rows
   were lost mid-chain.
7. **Rebuild redundancy.** The old primary must not rejoin as a primary.
   Rebuild it as a standby of the new primary. Use `pg_rewind` if its
   timeline is close; otherwise take a fresh `pg_basebackup` into an empty
   data directory.

Because the replica copies the whole shared instance, promotion also moves
the other shared-services databases. Tell the owners of those projects
before step 4.

## Slot hygiene

If the standby is going away for good, drop its slot. Otherwise the primary
keeps WAL forever and its disk fills:

```bash
sg docker -c "scripts/replica.sh down"   # stops the standby, drops its volume and the slot
```

Watch the WAL that slots are holding:
`SELECT slot_name, active, pg_size_pretty(pg_wal_lsn_diff(pg_current_wal_lsn(), restart_lsn)) FROM pg_replication_slots;`

## What was exercised here

- **Setup, streaming, and lag under load:** done on the real replica of the
  shared instance. See `reports/replication/status.txt` and
  `reports/load/README.md` (36 samples during the 3,000-agent run).
- **Promotion:** rehearsed on **throwaway** containers by
  `scripts/promote-demo.sh`, so the shared primary was never touched.
  Transcript: `reports/replication/promote-demo.txt`. The rehearsal:
  1. Primary plus a slot-based standby.
  2. A write on the primary is visible on the standby, and a write on the
     standby is refused.
  3. Primary stopped.
  4. `pg_promote(wait => true)` took 182 ms.
  5. The promoted node accepts writes and holds every row.
- **Not exercised:** PgBouncer repointing and rebuilding the old primary as
  a standby (steps 5 and 7). They are documented only.

## Current state on the verification box

After the lag measurement, the replica was taken down with
`scripts/replica.sh down`. That removed the container, its volume, the
`acp_replica` slot and the `pg_hba` replication line. An unattended slot
on the shared primary would hold WAL indefinitely if the standby stopped,
which would put the other projects at risk. `scripts/replica.sh up`
recreates all of it in about 20 s.
