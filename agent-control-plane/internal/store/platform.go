package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// DefaultPolicyBody is version 1 of every new tenant's fleet policy.
var DefaultPolicyBody = json.RawMessage(`{"heartbeat_interval_s":10,"telemetry_interval_s":5,"collect":["cpu","mem","procs"]}`)

// CreateTenant creates a tenant with its first tenant_admin key, the
// default fleet policy (v1, group "*") and the first audit entries.
// Platform pool: there is no tenant yet to scope to.
func (s *Store) CreateTenant(ctx context.Context, a Actor, name string, retentionDays int, mode string, adminKeyHash []byte) (Tenant, uuid.UUID, error) {
	defer observe("tenant_create")()
	var t Tenant
	var keyID uuid.UUID
	err := pgx.BeginFunc(ctx, s.DB.Platform, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO tenants (name, retention_days, governance_mode) VALUES ($1, $2, $3)
			RETURNING id, name, retention_days, governance_mode, created_at`, name, retentionDays, mode).
			Scan(&t.ID, &t.Name, &t.RetentionDays, &t.GovernanceMode, &t.CreatedAt); err != nil {
			return err
		}
		if err := audit(ctx, tx, t.ID, a, "tenant.create", "tenant", t.ID.String(),
			map[string]any{"name": name, "retention_days": retentionDays, "governance_mode": mode}); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO api_keys (tenant_id, name, role, secret_hash) VALUES ($1, 'bootstrap-admin', 'tenant_admin', $2)
			RETURNING id`, t.ID, adminKeyHash).Scan(&keyID); err != nil {
			return err
		}
		if err := audit(ctx, tx, t.ID, a, "apikey.create", "api_key", keyID.String(), map[string]any{"name": "bootstrap-admin", "role": "tenant_admin"}); err != nil {
			return err
		}
		p, err := newVersion(ctx, tx, t.ID, "*", DefaultPolicyBody, a.Name)
		if err != nil {
			return err
		}
		return audit(ctx, tx, t.ID, a, "policy.push", "policy", p.ID.String(), map[string]any{"version": p.Version, "agent_group": "*", "body": DefaultPolicyBody})
	})
	if isUnique(err) {
		return t, keyID, ErrConflict
	}
	return t, keyID, err
}

// ListTenants (platform).
func (s *Store) ListTenants(ctx context.Context) ([]Tenant, error) {
	defer observe("tenant_list")()
	rows, err := s.DB.Platform.Query(ctx, `SELECT id, name, retention_days, governance_mode, created_at FROM tenants ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Tenant, error) {
		var t Tenant
		return t, r.Scan(&t.ID, &t.Name, &t.RetentionDays, &t.GovernanceMode, &t.CreatedAt)
	})
}

// Evidence is one data_control_evidence record.
type Evidence struct {
	ID         uuid.UUID       `json:"id"`
	Kind       string          `json:"kind"`
	TenantID   *uuid.UUID      `json:"tenant_id,omitempty"`
	TenantName *string         `json:"tenant_name,omitempty"`
	Rule       json.RawMessage `json:"rule"`
	Removed    json.RawMessage `json:"removed"`
	Actor      string          `json:"actor"`
	StartedAt  time.Time       `json:"started_at"`
	FinishedAt time.Time       `json:"finished_at"`
}

func insertEvidence(ctx context.Context, tx pgx.Tx, e *Evidence) error {
	return tx.QueryRow(ctx, `INSERT INTO data_control_evidence (kind, tenant_id, tenant_name, rule, removed, actor, started_at, finished_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, clock_timestamp()) RETURNING id, finished_at`,
		e.Kind, e.TenantID, e.TenantName, e.Rule, e.Removed, e.Actor, e.StartedAt).Scan(&e.ID, &e.FinishedAt)
}

// erasureTables lists every tenant-owned table, children first.
var erasureTables = []string{"telemetry_events", "tool_call_events", "redaction_events", "governance_findings",
	"tool_usage_daily", "tool_inventory", "tool_allowlist", "policy_assignments", "policies", "agents",
	"enrollment_tokens", "api_keys", "audit_log"}

// EraseTenant removes every row a tenant owns, then the tenant, in one
// transaction, and records what was removed. The audit log's
// append-only trigger permits the delete only inside this transaction
// (acp.erasure=on, platform role). The evidence record keeps the
// tenant's id, name, per-table row counts and the final audit chain
// head hash, so the erasure is provable after the data is gone.
func (s *Store) EraseTenant(ctx context.Context, tenant uuid.UUID, actor, reason string) (Evidence, error) {
	defer observe("tenant_erase")()
	e := Evidence{Kind: "tenant_erasure", TenantID: &tenant, Actor: actor, StartedAt: time.Now()}
	err := pgx.BeginFunc(ctx, s.DB.Platform, func(tx pgx.Tx) error {
		var name string
		if err := tx.QueryRow(ctx, `SELECT name FROM tenants WHERE id = $1 FOR UPDATE`, tenant).Scan(&name); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		e.TenantName = &name
		var head []byte
		_ = tx.QueryRow(ctx, QAuditHead, tenant).Scan(&head)
		if _, err := tx.Exec(ctx, `SET LOCAL acp.erasure = 'on'`); err != nil {
			return err
		}
		removed := map[string]int64{}
		for _, tbl := range erasureTables {
			ct, err := tx.Exec(ctx, fmt.Sprintf(`DELETE FROM %s WHERE tenant_id = $1`, tbl), tenant)
			if err != nil {
				return fmt.Errorf("erase %s: %w", tbl, err)
			}
			removed[tbl] = ct.RowsAffected()
		}
		if _, err := tx.Exec(ctx, `DELETE FROM tenants WHERE id = $1`, tenant); err != nil {
			return err
		}
		removed["tenants"] = 1
		var left int64
		for _, tbl := range erasureTables {
			var n int64
			if err := tx.QueryRow(ctx, fmt.Sprintf(`SELECT count(*) FROM %s WHERE tenant_id = $1`, tbl), tenant).Scan(&n); err != nil {
				return err
			}
			left += n
		}
		if left != 0 {
			return fmt.Errorf("erasure verification failed: %d rows remain", left)
		}
		e.Rule, _ = json.Marshal(map[string]any{"rule": "tenant_erasure", "reason": reason, "scope": "all tenant-owned tables",
			"verification": "post-delete count of tenant rows = 0 in the same transaction"})
		e.Removed, _ = json.Marshal(map[string]any{"rows": removed, "audit_chain_head_sha256": fmt.Sprintf("%x", head)})
		return insertEvidence(ctx, tx, &e)
	})
	return e, err
}

// PurgeRetention enforces every tenant's telemetry retention window
// (row deletes inside the window of the longest-retention tenant), then
// drops whole daily partitions older than every tenant's window. One
// evidence record per tenant plus one for the partition drops.
func (s *Store) PurgeRetention(ctx context.Context, actor string, now time.Time) ([]Evidence, error) {
	defer observe("retention_purge")()
	tenants, err := s.ListTenants(ctx)
	if err != nil {
		return nil, err
	}
	var out []Evidence
	maxDays := 1
	for _, t := range tenants {
		if t.RetentionDays > maxDays {
			maxDays = t.RetentionDays
		}
		cutoff := now.Add(-time.Duration(t.RetentionDays) * 24 * time.Hour)
		tid, tname := t.ID, t.Name
		e := Evidence{Kind: "retention_purge", TenantID: &tid, TenantName: &tname, Actor: actor, StartedAt: time.Now()}
		err := pgx.BeginFunc(ctx, s.DB.Platform, func(tx pgx.Tx) error {
			removed := map[string]int64{}
			for _, tbl := range []string{"telemetry_events", "tool_call_events", "redaction_events"} {
				ct, err := tx.Exec(ctx, fmt.Sprintf(`DELETE FROM %s WHERE tenant_id = $1 AND ts < $2`, tbl), t.ID, cutoff)
				if err != nil {
					return err
				}
				removed[tbl] = ct.RowsAffected()
			}
			ct, err := tx.Exec(ctx, `DELETE FROM tool_usage_daily WHERE tenant_id = $1 AND day < ($2::timestamptz AT TIME ZONE 'UTC')::date`, t.ID, cutoff)
			if err != nil {
				return err
			}
			removed["tool_usage_daily"] = ct.RowsAffected()
			e.Rule, _ = json.Marshal(map[string]any{"rule": "tenant_retention_window", "retention_days": t.RetentionDays,
				"cutoff": cutoff.UTC().Format(time.RFC3339), "tables": []string{"telemetry_events", "tool_call_events", "redaction_events", "tool_usage_daily"}})
			e.Removed, _ = json.Marshal(map[string]any{"rows": removed})
			return insertEvidence(ctx, tx, &e)
		})
		if err != nil {
			return out, fmt.Errorf("purge tenant %s: %w", t.Name, err)
		}
		out = append(out, e)
	}
	// Whole-partition drop: every tenant's window has passed for these.
	cutoffDay := now.UTC().AddDate(0, 0, -maxDays)
	e := Evidence{Kind: "retention_purge", Actor: actor, StartedAt: time.Now()}
	err = pgx.BeginFunc(ctx, s.DB.Platform, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT partition_name, row_count FROM acp_drop_partitions_before($1::date)`, cutoffDay.Format("2006-01-02"))
		if err != nil {
			return err
		}
		type dropped struct {
			Name string `json:"partition"`
			Rows int64  `json:"rows"`
		}
		ds, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (dropped, error) {
			var d dropped
			return d, r.Scan(&d.Name, &d.Rows)
		})
		if err != nil {
			return err
		}
		if ds == nil {
			ds = []dropped{}
		}
		e.Rule, _ = json.Marshal(map[string]any{"rule": "partition_drop_beyond_longest_retention", "longest_retention_days": maxDays,
			"drop_partitions_ending_on_or_before": cutoffDay.Format("2006-01-02")})
		e.Removed, _ = json.Marshal(map[string]any{"partitions": ds})
		return insertEvidence(ctx, tx, &e)
	})
	if err != nil {
		return out, err
	}
	return append(out, e), nil
}

// EvidenceList returns evidence records; tenant=nil means all (platform).
func (s *Store) EvidenceList(ctx context.Context, tenant *uuid.UUID, limit int) ([]Evidence, error) {
	defer observe("evidence_list")()
	rows, err := s.DB.Platform.Query(ctx, `SELECT id, kind, tenant_id, tenant_name, rule, removed, actor, started_at, finished_at
		FROM data_control_evidence WHERE ($1::uuid IS NULL OR tenant_id = $1) ORDER BY finished_at DESC LIMIT $2`, tenant, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Evidence, error) {
		var e Evidence
		return e, r.Scan(&e.ID, &e.Kind, &e.TenantID, &e.TenantName, &e.Rule, &e.Removed, &e.Actor, &e.StartedAt, &e.FinishedAt)
	})
}

func isUnique(err error) bool {
	var pe interface{ SQLState() string }
	return errors.As(err, &pe) && pe.SQLState() == "23505"
}
