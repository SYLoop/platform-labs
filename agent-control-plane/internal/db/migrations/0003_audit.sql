-- Append-only, tamper-evident audit log.
--  * acp_app has INSERT/SELECT only (0002); these triggers additionally
--    reject UPDATE and DELETE for every role, except DELETE during a
--    tenant erasure run by acp_platform (session flag acp.erasure=on),
--    which itself leaves a data_control_evidence record.
--  * Each row carries hash = sha256(prev_hash || canonical row), chained
--    per tenant; a per-tenant advisory lock serializes the chain.
--    GET /v1/audit/export recomputes the chain (internal/compliance).

CREATE FUNCTION acp_audit_chain() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    prev bytea;
BEGIN
    PERFORM pg_advisory_xact_lock(hashtextextended('audit:' || NEW.tenant_id::text, 0));
    SELECT hash INTO prev FROM audit_log WHERE tenant_id = NEW.tenant_id ORDER BY id DESC LIMIT 1;
    NEW.ts := date_trunc('milliseconds', NEW.ts);
    NEW.prev_hash := coalesce(prev, '\x'::bytea);
    NEW.hash := sha256(NEW.prev_hash || convert_to(
        concat_ws('|', NEW.tenant_id::text, (extract(epoch FROM NEW.ts) * 1000)::bigint::text,
                  NEW.actor, NEW.actor_role, NEW.action, NEW.resource_type, NEW.resource_id,
                  NEW.request_id, NEW.detail::text), 'UTF8'));
    RETURN NEW;
END $$;

CREATE TRIGGER audit_chain BEFORE INSERT ON audit_log
    FOR EACH ROW EXECUTE FUNCTION acp_audit_chain();

CREATE FUNCTION acp_audit_immutable() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' AND current_setting('acp.erasure', true) = 'on'
       AND session_user IN ('acp_platform', 'acp_owner') THEN
        RETURN OLD;
    END IF;
    RAISE EXCEPTION 'audit_log is append-only (% rejected)', TG_OP USING ERRCODE = 'insufficient_privilege';
END $$;

CREATE TRIGGER audit_immutable BEFORE UPDATE OR DELETE ON audit_log
    FOR EACH ROW EXECUTE FUNCTION acp_audit_immutable();
CREATE TRIGGER audit_no_truncate BEFORE TRUNCATE ON audit_log
    FOR EACH STATEMENT EXECUTE FUNCTION acp_audit_immutable();
