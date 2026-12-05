-- Tuning pass (reports/tuning/README.md has the before/after plans and
-- timings that justify each change). Indexes on the partitioned parents
-- cascade to every existing and future daily partition.

-- Q1 fleet status rollup: per-tenant GROUP BY agent_version with an
-- online filter on last_seen. FKs do not get indexes automatically, so
-- the baseline scanned every tenant's agents.
CREATE INDEX agents_tenant_version_idx ON agents (tenant_id, agent_version) INCLUDE (last_seen, status);

-- Q2 telemetry window aggregation (last N minutes, one tenant). Rows
-- arrive in ts order, so a BRIN on ts is a few pages per partition and
-- turns a full-partition scan into a scan of the recent block ranges.
CREATE INDEX telemetry_events_ts_brin ON telemetry_events USING brin (ts) WITH (pages_per_range = 32);

-- Q3 one agent's recent telemetry (agent detail page). Composite btree
-- matching the equality columns then the sort; the query also gained a
-- ts lower bound (rewrite) so the planner prunes old partitions.
CREATE INDEX telemetry_events_agent_ts_idx ON telemetry_events (tenant_id, agent_id, ts DESC);

-- Q4 tool-call inventory over 7 days: the baseline aggregated raw
-- tool_call_events. Rewrite: ingest maintains a per-day rollup, the
-- query reads <= 7 rows per tool.
CREATE TABLE tool_usage_daily (
    tenant_id  uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    day        date NOT NULL,
    server     text NOT NULL,
    tool_name  text NOT NULL,
    calls      bigint NOT NULL DEFAULT 0,
    denied     bigint NOT NULL DEFAULT 0,
    PRIMARY KEY (tenant_id, day, server, tool_name)
);
ALTER TABLE tool_usage_daily ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON tool_usage_daily USING (tenant_id = acp_current_tenant())
    WITH CHECK (tenant_id = acp_current_tenant());
GRANT SELECT, INSERT, UPDATE ON tool_usage_daily TO acp_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON tool_usage_daily TO acp_platform;

INSERT INTO tool_usage_daily (tenant_id, day, server, tool_name, calls, denied)
SELECT tenant_id, (ts AT TIME ZONE 'UTC')::date, server, tool_name, count(*), count(*) FILTER (WHERE decision = 'deny')
FROM tool_call_events GROUP BY 1, 2, 3, 4;

CREATE INDEX tool_call_events_ts_brin ON tool_call_events USING brin (ts) WITH (pages_per_range = 32);

-- Q5 audit chain head (runs inside every audited write, under the
-- per-tenant advisory lock): ORDER BY id DESC LIMIT 1 per tenant walked
-- the global PK backwards past other tenants' rows.
CREATE INDEX audit_log_tenant_id_idx ON audit_log (tenant_id, id DESC);

-- Supporting indexes for tenant-scoped API listings (not part of the
-- measured hot set).
CREATE INDEX governance_findings_open_idx ON governance_findings (tenant_id, severity, kind) WHERE resolved_at IS NULL;
CREATE INDEX redaction_events_tenant_ts_idx ON redaction_events (tenant_id, ts DESC);
CREATE INDEX policies_tenant_group_idx ON policies (tenant_id, agent_group, version DESC);
