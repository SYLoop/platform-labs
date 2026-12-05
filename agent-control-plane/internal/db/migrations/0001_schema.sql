-- Agent Control Plane schema, baseline. Applied by the migration role
-- (acp_owner), which owns every object. The application role (acp_app)
-- never owns anything, so row-level security always applies to it.
--
-- Indexing here is deliberately the "first version" a team would ship:
-- primary keys and uniqueness constraints only. The tuning pass
-- (0004_tuning.sql, reports/tuning/) adds the indexes and summary
-- tables the hot queries need, with before/after EXPLAIN ANALYZE plans.

CREATE TABLE tenants (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name             text NOT NULL UNIQUE,
    retention_days   int  NOT NULL DEFAULT 30 CHECK (retention_days BETWEEN 1 AND 365),
    governance_mode  text NOT NULL DEFAULT 'enforce' CHECK (governance_mode IN ('monitor', 'enforce')),
    created_at       timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE api_keys (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id    uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    name         text NOT NULL,
    role         text NOT NULL CHECK (role IN ('tenant_admin', 'operator', 'viewer', 'auditor')),
    secret_hash  bytea NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    revoked_at   timestamptz
);

CREATE TABLE enrollment_tokens (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id    uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    secret_hash  bytea NOT NULL,
    agent_group  text NOT NULL DEFAULT 'default',
    max_uses     int  NOT NULL DEFAULT 1 CHECK (max_uses > 0),
    uses         int  NOT NULL DEFAULT 0,
    expires_at   timestamptz NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE agents (
    id                      uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id               uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    hostname                text NOT NULL,
    os                      text NOT NULL DEFAULT '',
    agent_version           text NOT NULL,
    agent_group             text NOT NULL DEFAULT 'default',
    secret_hash             bytea NOT NULL,
    status                  text NOT NULL DEFAULT 'enrolled' CHECK (status IN ('enrolled', 'online', 'offline')),
    enrolled_at             timestamptz NOT NULL DEFAULT now(),
    last_seen               timestamptz,
    applied_policy_version  int,
    connected_gateway       text
);

-- Versioned policies: every push is a new immutable row. The version is
-- per tenant and monotonically increasing (allocated under a row lock on
-- the tenant, see store.CreatePolicy).
CREATE TABLE policies (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id    uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    version      int  NOT NULL,
    agent_group  text NOT NULL,
    body         jsonb NOT NULL,
    created_by   text NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, version)
);

-- Which policy version applies to which agent group ('*' = every agent
-- without a group-specific assignment).
CREATE TABLE policy_assignments (
    tenant_id    uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    agent_group  text NOT NULL,
    policy_id    uuid NOT NULL REFERENCES policies (id) ON DELETE CASCADE,
    assigned_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, agent_group)
);

-- Per-tenant MCP tool allowlist. Patterns are "server/tool" with a
-- trailing "*" wildcard allowed ("github/*", "*/read_file").
CREATE TABLE tool_allowlist (
    tenant_id  uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    pattern    text NOT NULL,
    added_by   text NOT NULL,
    added_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, pattern)
);

-- High-volume telemetry: declarative range partitioning by day. Daily
-- partitions are created ahead by acp_ensure_partitions() and dropped by
-- the retention job (acp_drop_partitions_before()). No foreign keys on
-- the event tables: erasure deletes explicitly, and an FK check per
-- ingested row is cost without benefit here.
CREATE TABLE telemetry_events (
    tenant_id   uuid        NOT NULL,
    agent_id    uuid        NOT NULL,
    ts          timestamptz NOT NULL,
    seq         bigint      NOT NULL,
    kind        text        NOT NULL,
    cpu_pct     real        NOT NULL,
    mem_mb      int         NOT NULL,
    proc_count  int         NOT NULL,
    payload     jsonb
) PARTITION BY RANGE (ts);

CREATE TABLE tool_call_events (
    id               uuid        NOT NULL,
    tenant_id        uuid        NOT NULL,
    agent_id         uuid        NOT NULL,
    ts               timestamptz NOT NULL,
    server           text        NOT NULL,
    tool_name        text        NOT NULL,
    decision         text        NOT NULL CHECK (decision IN ('allow', 'deny')),
    allowlisted      boolean     NOT NULL,
    risk_level       text        NOT NULL,
    args_redacted    jsonb,
    result_redacted  jsonb,
    redaction_count  int         NOT NULL DEFAULT 0,
    duration_ms      int         NOT NULL DEFAULT 0
) PARTITION BY RANGE (ts);

-- Every distinct tool observed per tenant (shadow-AI inventory).
CREATE TABLE tool_inventory (
    tenant_id         uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    server            text NOT NULL,
    tool_name         text NOT NULL,
    risk_level        text NOT NULL,
    description_hash  text NOT NULL DEFAULT '',
    first_seen        timestamptz NOT NULL,
    last_seen         timestamptz NOT NULL,
    first_agent_id    uuid NOT NULL,
    call_count        bigint NOT NULL DEFAULT 0,
    PRIMARY KEY (tenant_id, server, tool_name)
);

CREATE TABLE governance_findings (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id    uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    agent_id     uuid NOT NULL,
    kind         text NOT NULL CHECK (kind IN ('shadow_ai', 'allowlist_violation', 'sensitive_data',
                                                'tool_result_injection', 'tool_definition_changed')),
    severity     text NOT NULL CHECK (severity IN ('low', 'medium', 'high', 'critical')),
    server       text NOT NULL,
    tool_name    text NOT NULL,
    detail       jsonb NOT NULL DEFAULT '{}',
    first_seen   timestamptz NOT NULL,
    last_seen    timestamptz NOT NULL,
    occurrences  bigint NOT NULL DEFAULT 1,
    resolved_at  timestamptz,
    UNIQUE (tenant_id, kind, agent_id, server, tool_name)
);

-- One row per redaction applied before storage (what, where, which
-- detector), never the redacted value itself.
CREATE TABLE redaction_events (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    tenant_id     uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    agent_id      uuid NOT NULL,
    tool_call_id  uuid NOT NULL,
    ts            timestamptz NOT NULL,
    field         text NOT NULL,
    detector      text NOT NULL,
    match_count   int  NOT NULL
);

-- Append-only, hash-chained audit log (0003_audit.sql adds the chain and
-- the no-update/no-delete triggers).
CREATE TABLE audit_log (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    tenant_id      uuid NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    ts             timestamptz NOT NULL DEFAULT clock_timestamp(),
    actor          text NOT NULL,
    actor_role     text NOT NULL,
    action         text NOT NULL,
    resource_type  text NOT NULL,
    resource_id    text NOT NULL,
    request_id     text NOT NULL DEFAULT '',
    detail         jsonb NOT NULL DEFAULT '{}',
    prev_hash      bytea,
    hash           bytea
);

-- Platform-level evidence of data-control runs (retention purge, tenant
-- erasure). Deliberately NOT tenant-owned and without a foreign key: the
-- erasure record must outlive the tenant it describes.
CREATE TABLE data_control_evidence (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    kind         text NOT NULL CHECK (kind IN ('retention_purge', 'tenant_erasure')),
    tenant_id    uuid,
    tenant_name  text,
    rule         jsonb NOT NULL,
    removed      jsonb NOT NULL,
    actor        text NOT NULL,
    started_at   timestamptz NOT NULL,
    finished_at  timestamptz NOT NULL
);

-- Partition maintenance. SECURITY DEFINER so the platform role can run
-- them without owning the tables; search_path pinned.
CREATE FUNCTION acp_ensure_partitions(days_back int, days_ahead int) RETURNS int
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
    d date;
    created int := 0;
    t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['telemetry_events', 'tool_call_events'] LOOP
        FOR d IN SELECT generate_series(current_date - days_back, current_date + days_ahead, interval '1 day')::date LOOP
            IF to_regclass(format('%s_%s', t, to_char(d, 'YYYYMMDD'))) IS NULL THEN
                EXECUTE format('CREATE TABLE %I PARTITION OF %I FOR VALUES FROM (%L) TO (%L)',
                               format('%s_%s', t, to_char(d, 'YYYYMMDD')), t, d, d + 1);
                created := created + 1;
            END IF;
        END LOOP;
    END LOOP;
    RETURN created;
END $$;

-- Drops whole daily partitions that end on or before `cutoff`. Returns
-- the dropped partition names with their row counts (for the evidence
-- record).
CREATE FUNCTION acp_drop_partitions_before(cutoff date)
RETURNS TABLE (partition_name text, row_count bigint)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
    r record;
    n bigint;
BEGIN
    FOR r IN
        SELECT c.relname, p.relname AS parent
        FROM pg_inherits i
        JOIN pg_class c ON c.oid = i.inhrelid
        JOIN pg_class p ON p.oid = i.inhparent
        WHERE p.relname IN ('telemetry_events', 'tool_call_events')
          AND c.relname ~ '_[0-9]{8}$'
          AND to_date(right(c.relname, 8), 'YYYYMMDD') + 1 <= cutoff
        ORDER BY c.relname
    LOOP
        EXECUTE format('SELECT count(*) FROM %I', r.relname) INTO n;
        EXECUTE format('DROP TABLE %I', r.relname);
        partition_name := r.relname;
        row_count := n;
        RETURN NEXT;
    END LOOP;
END $$;
