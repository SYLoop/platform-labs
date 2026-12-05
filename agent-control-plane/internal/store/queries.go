package store

// Hot queries, tuned versions. reports/tuning/README.md shows each one's
// baseline (cmd/acp-tune holds the baseline SQL) against these, with
// EXPLAIN (ANALYZE, BUFFERS) output before and after 0004_tuning.sql.

// Q1 fleet status rollup.
const QFleetStatus = `SELECT agent_version, count(*) AS agents,
	count(*) FILTER (WHERE status = 'online' AND last_seen > now() - interval '90 seconds') AS online
FROM agents WHERE tenant_id = $1
GROUP BY agent_version ORDER BY agents DESC`

// Q2 telemetry window aggregation: per-minute fleet CPU/memory for the
// last $2 minutes.
const QTelemetryWindow = `SELECT date_trunc('minute', ts) AS minute, count(*) AS events,
	avg(cpu_pct)::float8 AS avg_cpu, max(mem_mb) AS max_mem_mb, count(DISTINCT agent_id) AS agents
FROM telemetry_events
WHERE tenant_id = $1 AND ts >= now() - make_interval(mins => $2)
GROUP BY 1 ORDER BY 1`

// Q3 one agent's recent telemetry. Rewrite vs baseline: an explicit ts
// lower bound ($3 hours) lets the planner prune partitions; the
// composite index serves the ORDER BY ts DESC LIMIT.
const QAgentTelemetry = `SELECT ts, seq, kind, cpu_pct, mem_mb, proc_count FROM telemetry_events
WHERE tenant_id = $1 AND agent_id = $2 AND ts >= now() - make_interval(hours => $3)
ORDER BY ts DESC LIMIT $4`

// Q4 tool-call inventory over 7 days. Rewrite vs baseline: reads the
// per-day rollup maintained at ingest instead of aggregating raw
// tool_call_events.
const QToolInventory = `SELECT i.server, i.tool_name, i.risk_level, i.first_seen, i.last_seen, i.call_count,
	coalesce(u.calls_7d, 0) AS calls_7d, coalesce(u.denied_7d, 0) AS denied_7d
FROM tool_inventory i
LEFT JOIN (SELECT server, tool_name, sum(calls) AS calls_7d, sum(denied) AS denied_7d
           FROM tool_usage_daily WHERE tenant_id = $1 AND day >= current_date - 6
           GROUP BY 1, 2) u USING (server, tool_name)
WHERE i.tenant_id = $1
ORDER BY calls_7d DESC, i.server, i.tool_name`

// Q5 audit chain head: the lookup inside acp_audit_chain() (SQL trigger),
// measured standalone by acp-tune.
const QAuditHead = `SELECT hash FROM audit_log WHERE tenant_id = $1 ORDER BY id DESC LIMIT 1`
