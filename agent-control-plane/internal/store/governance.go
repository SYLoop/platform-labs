package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// InventoryRow is one Q4 row.
type InventoryRow struct {
	Server      string    `json:"server"`
	Tool        string    `json:"tool"`
	Risk        string    `json:"risk_level"`
	FirstSeen   time.Time `json:"first_seen"`
	LastSeen    time.Time `json:"last_seen"`
	CallCount   int64     `json:"call_count"`
	Calls7d     int64     `json:"calls_7d"`
	Denied7d    int64     `json:"denied_7d"`
	Allowlisted bool      `json:"allowlisted"`
}

func (s *Store) ToolInventory(ctx context.Context, t uuid.UUID) ([]InventoryRow, error) {
	var out []InventoryRow
	err := s.inTenant(ctx, t, "q4_tool_inventory", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, QToolInventory, t)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (InventoryRow, error) {
			var x InventoryRow
			return x, r.Scan(&x.Server, &x.Tool, &x.Risk, &x.FirstSeen, &x.LastSeen, &x.CallCount, &x.Calls7d, &x.Denied7d)
		})
		return err
	})
	return out, err
}

// Finding is a stored governance finding.
type Finding struct {
	ID          uuid.UUID       `json:"id"`
	AgentID     uuid.UUID       `json:"agent_id"`
	Kind        string          `json:"kind"`
	Severity    string          `json:"severity"`
	Server      string          `json:"server"`
	Tool        string          `json:"tool"`
	Detail      json.RawMessage `json:"detail"`
	FirstSeen   time.Time       `json:"first_seen"`
	LastSeen    time.Time       `json:"last_seen"`
	Occurrences int64           `json:"occurrences"`
}

func (s *Store) Findings(ctx context.Context, t uuid.UUID, kind string, limit int) ([]Finding, error) {
	var out []Finding
	err := s.inTenant(ctx, t, "findings_list", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id, agent_id, kind, severity, server, tool_name, detail, first_seen, last_seen, occurrences
			FROM governance_findings WHERE tenant_id = $1 AND resolved_at IS NULL AND ($2 = '' OR kind = $2)
			ORDER BY last_seen DESC LIMIT $3`, t, kind, limit)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Finding, error) {
			var f Finding
			return f, r.Scan(&f.ID, &f.AgentID, &f.Kind, &f.Severity, &f.Server, &f.Tool, &f.Detail, &f.FirstSeen, &f.LastSeen, &f.Occurrences)
		})
		return err
	})
	return out, err
}

// FindingCounts groups open findings by kind and severity.
func (s *Store) FindingCounts(ctx context.Context, t uuid.UUID) (map[string]map[string]int64, error) {
	out := map[string]map[string]int64{}
	err := s.inTenant(ctx, t, "findings_counts", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT kind, severity, count(*) FROM governance_findings
			WHERE tenant_id = $1 AND resolved_at IS NULL GROUP BY 1, 2`, t)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var k, sv string
			var n int64
			if err := rows.Scan(&k, &sv, &n); err != nil {
				return err
			}
			if out[k] == nil {
				out[k] = map[string]int64{}
			}
			out[k][sv] = n
		}
		return rows.Err()
	})
	return out, err
}

// RedactionEvent is one logged redaction.
type RedactionEvent struct {
	ToolCallID uuid.UUID `json:"tool_call_id"`
	AgentID    uuid.UUID `json:"agent_id"`
	TS         time.Time `json:"ts"`
	Field      string    `json:"field"`
	Detector   string    `json:"detector"`
	Count      int       `json:"match_count"`
}

func (s *Store) Redactions(ctx context.Context, t uuid.UUID, limit int) ([]RedactionEvent, error) {
	var out []RedactionEvent
	err := s.inTenant(ctx, t, "redactions_list", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT tool_call_id, agent_id, ts, field, detector, match_count FROM redaction_events
			WHERE tenant_id = $1 ORDER BY ts DESC LIMIT $2`, t, limit)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (RedactionEvent, error) {
			var x RedactionEvent
			return x, r.Scan(&x.ToolCallID, &x.AgentID, &x.TS, &x.Field, &x.Detector, &x.Count)
		})
		return err
	})
	return out, err
}

// StoredToolCall is the stored (redacted) form of a tool call.
type StoredToolCall struct {
	ID             uuid.UUID       `json:"id"`
	AgentID        uuid.UUID       `json:"agent_id"`
	TS             time.Time       `json:"ts"`
	Server         string          `json:"server"`
	Tool           string          `json:"tool"`
	Decision       string          `json:"decision"`
	Allowlisted    bool            `json:"allowlisted"`
	Risk           string          `json:"risk_level"`
	ArgsRedacted   json.RawMessage `json:"args_redacted"`
	ResultRedacted json.RawMessage `json:"result_redacted"`
	RedactionCount int             `json:"redaction_count"`
}

// ToolCall loads one stored tool call (evidence: what was persisted).
func (s *Store) ToolCall(ctx context.Context, t, id uuid.UUID) (StoredToolCall, error) {
	var x StoredToolCall
	err := s.inTenant(ctx, t, "toolcall_get", func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT id, agent_id, ts, server, tool_name, decision, allowlisted, risk_level,
				coalesce(args_redacted, 'null'), coalesce(result_redacted, 'null'), redaction_count
			FROM tool_call_events WHERE tenant_id = $1 AND id = $2`, t, id).
			Scan(&x.ID, &x.AgentID, &x.TS, &x.Server, &x.Tool, &x.Decision, &x.Allowlisted, &x.Risk, &x.ArgsRedacted, &x.ResultRedacted, &x.RedactionCount)
	})
	if err == pgx.ErrNoRows {
		return x, ErrNotFound
	}
	return x, err
}
