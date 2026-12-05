package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// AuditEntry is one audit_log row as exported.
type AuditEntry struct {
	ID           int64           `json:"id"`
	TenantID     uuid.UUID       `json:"tenant_id"`
	TS           time.Time       `json:"ts"`
	TSMillis     int64           `json:"ts_ms"`
	Actor        string          `json:"actor"`
	ActorRole    string          `json:"actor_role"`
	Action       string          `json:"action"`
	ResourceType string          `json:"resource_type"`
	ResourceID   string          `json:"resource_id"`
	RequestID    string          `json:"request_id"`
	Detail       json.RawMessage `json:"detail"`
	// DetailText is the exact jsonb text the chain hash was computed over.
	DetailText string `json:"-"`
	PrevHash   []byte `json:"prev_hash"`
	Hash       []byte `json:"hash"`
}

// AuditPage lists audit entries after `afterID` (ascending).
func (s *Store) AuditPage(ctx context.Context, t uuid.UUID, afterID int64, limit int) ([]AuditEntry, error) {
	var out []AuditEntry
	err := s.inTenant(ctx, t, "audit_page", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id, tenant_id, ts, (extract(epoch FROM ts) * 1000)::bigint, actor, actor_role, action,
				resource_type, resource_id, request_id, detail::text, prev_hash, hash
			FROM audit_log WHERE tenant_id = $1 AND id > $2 ORDER BY id LIMIT $3`, t, afterID, limit)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (AuditEntry, error) {
			var e AuditEntry
			err := r.Scan(&e.ID, &e.TenantID, &e.TS, &e.TSMillis, &e.Actor, &e.ActorRole, &e.Action, &e.ResourceType,
				&e.ResourceID, &e.RequestID, &e.DetailText, &e.PrevHash, &e.Hash)
			e.Detail = json.RawMessage(e.DetailText)
			return e, err
		})
		return err
	})
	return out, err
}

// Audit records a non-mutating but security-relevant action (e.g. an
// audit export) in its own transaction.
func (s *Store) Audit(ctx context.Context, t uuid.UUID, a Actor, action, rtype, rid string, detail any) error {
	return s.inTenant(ctx, t, "audit_insert", func(tx pgx.Tx) error {
		return audit(ctx, tx, t, a, action, rtype, rid, detail)
	})
}
