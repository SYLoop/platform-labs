-- Tenant isolation, defense in depth. The repository layer scopes every
-- query by tenant; row-level security makes the database enforce the
-- same boundary, so a missing WHERE clause returns nothing instead of
-- another tenant's rows.
--
-- The tenant is a transaction-local setting (set_config(..., true)),
-- which is safe behind PgBouncer in transaction pooling mode. An unset
-- tenant resolves to NULL and matches no row (fail closed).

CREATE FUNCTION acp_current_tenant() RETURNS uuid
LANGUAGE sql STABLE PARALLEL SAFE AS $$
    SELECT NULLIF(current_setting('app.tenant_id', true), '')::uuid
$$;

DO $$
DECLARE
    t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['api_keys', 'enrollment_tokens', 'agents', 'policies', 'policy_assignments',
                             'tool_allowlist', 'telemetry_events', 'tool_call_events', 'tool_inventory',
                             'governance_findings', 'redaction_events', 'audit_log'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY tenant_isolation ON %I USING (tenant_id = acp_current_tenant()) '
                       'WITH CHECK (tenant_id = acp_current_tenant())', t);
    END LOOP;
END $$;

ALTER TABLE tenants ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON tenants USING (id = acp_current_tenant()) WITH CHECK (id = acp_current_tenant());

-- Grants. acp_app: tenant-scoped application traffic, subject to RLS.
-- acp_platform: platform operations (tenant lifecycle, retention,
-- erasure, partition maintenance); BYPASSRLS is set on the role itself
-- by the bootstrap, and it only gets the privileges those jobs need.
GRANT USAGE ON SCHEMA public TO acp_app, acp_platform;

GRANT SELECT, UPDATE ON tenants TO acp_app;
GRANT SELECT, INSERT, UPDATE ON api_keys, enrollment_tokens, agents, governance_findings TO acp_app;
GRANT SELECT, INSERT ON policies, telemetry_events, tool_call_events, redaction_events TO acp_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON policy_assignments, tool_allowlist TO acp_app;
GRANT SELECT, INSERT, UPDATE ON tool_inventory TO acp_app;
GRANT SELECT, INSERT ON audit_log TO acp_app;   -- never UPDATE/DELETE

GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO acp_platform;
GRANT EXECUTE ON FUNCTION acp_ensure_partitions(int, int), acp_drop_partitions_before(date) TO acp_platform;
REVOKE EXECUTE ON FUNCTION acp_ensure_partitions(int, int), acp_drop_partitions_before(date) FROM PUBLIC;
