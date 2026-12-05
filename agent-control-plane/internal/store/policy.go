package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Policy is one immutable policy version.
type Policy struct {
	ID        uuid.UUID       `json:"id"`
	Version   int             `json:"version"`
	Group     string          `json:"agent_group"`
	Body      json.RawMessage `json:"body"`
	CreatedBy string          `json:"created_by"`
	CreatedAt time.Time       `json:"created_at"`
}

// Effective is the resolved policy for one agent group plus the
// tenant-wide governance settings it carries.
type Effective struct {
	Policy    Policy   `json:"policy"`
	Mode      string   `json:"mode"`
	Allowlist []string `json:"allowlist"`
}

// newVersion inserts a policy version and assigns it to the group.
// The tenant row lock serializes version allocation per tenant.
func newVersion(ctx context.Context, tx pgx.Tx, t uuid.UUID, group string, body json.RawMessage, by string) (Policy, error) {
	p := Policy{Group: group, Body: body, CreatedBy: by}
	if _, err := tx.Exec(ctx, `SELECT 1 FROM tenants WHERE id = $1 FOR UPDATE`, t); err != nil {
		return p, err
	}
	if err := tx.QueryRow(ctx, `INSERT INTO policies (tenant_id, version, agent_group, body, created_by)
		SELECT $1, coalesce(max(version), 0) + 1, $2, $3, $4 FROM policies WHERE tenant_id = $1
		RETURNING id, version, created_at`, t, group, body, by).Scan(&p.ID, &p.Version, &p.CreatedAt); err != nil {
		return p, err
	}
	_, err := tx.Exec(ctx, `INSERT INTO policy_assignments (tenant_id, agent_group, policy_id) VALUES ($1, $2, $3)
		ON CONFLICT (tenant_id, agent_group) DO UPDATE SET policy_id = EXCLUDED.policy_id, assigned_at = now()`, t, group, p.ID)
	return p, err
}

// CreatePolicy pushes a new policy version for an agent group ("*" =
// fleet default) and audits it, in one transaction.
func (s *Store) CreatePolicy(ctx context.Context, t uuid.UUID, a Actor, group string, body json.RawMessage) (Policy, error) {
	var p Policy
	err := s.inTenant(ctx, t, "policy_create", func(tx pgx.Tx) error {
		var err error
		if p, err = newVersion(ctx, tx, t, group, body, a.Name); err != nil {
			return err
		}
		return audit(ctx, tx, t, a, "policy.push", "policy", p.ID.String(),
			map[string]any{"version": p.Version, "agent_group": group, "body": json.RawMessage(body)})
	})
	return p, err
}

// SetAllowlist replaces the tenant's MCP tool allowlist. An allowlist
// change is a policy change: every assigned group gets a new immutable
// version carrying the same body, so agents receive and ack it like
// any other push.
func (s *Store) SetAllowlist(ctx context.Context, t uuid.UUID, a Actor, patterns []string) ([]Policy, error) {
	var out []Policy
	err := s.inTenant(ctx, t, "allowlist_set", func(tx pgx.Tx) error {
		var before []string
		rows, err := tx.Query(ctx, `SELECT pattern FROM tool_allowlist WHERE tenant_id = $1 ORDER BY pattern`, t)
		if err != nil {
			return err
		}
		before, err = pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM tool_allowlist WHERE tenant_id = $1`, t); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO tool_allowlist (tenant_id, pattern, added_by) SELECT $1, p, $3 FROM unnest($2::text[]) p
			ON CONFLICT DO NOTHING`, t, patterns, a.Name); err != nil {
			return err
		}
		type cur struct {
			group string
			body  json.RawMessage
		}
		rows, err = tx.Query(ctx, `SELECT pa.agent_group, p.body FROM policy_assignments pa JOIN policies p ON p.id = pa.policy_id
			WHERE pa.tenant_id = $1 ORDER BY pa.agent_group`, t)
		if err != nil {
			return err
		}
		curs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (cur, error) {
			var c cur
			return c, r.Scan(&c.group, &c.body)
		})
		if err != nil {
			return err
		}
		for _, c := range curs {
			p, err := newVersion(ctx, tx, t, c.group, c.body, a.Name)
			if err != nil {
				return err
			}
			out = append(out, p)
		}
		return audit(ctx, tx, t, a, "allowlist.replace", "tool_allowlist", t.String(),
			map[string]any{"before": before, "after": patterns, "new_policy_versions": len(out)})
	})
	return out, err
}

// Allowlist returns the tenant's patterns.
func (s *Store) Allowlist(ctx context.Context, t uuid.UUID) ([]string, error) {
	var out []string
	err := s.inTenant(ctx, t, "allowlist_get", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT pattern FROM tool_allowlist WHERE tenant_id = $1 ORDER BY pattern`, t)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	return out, err
}

// EffectivePolicy resolves the policy for an agent group: the group's
// own assignment if any, else the fleet default ("*").
func (s *Store) EffectivePolicy(ctx context.Context, t uuid.UUID, group string) (Effective, error) {
	var e Effective
	err := s.inTenant(ctx, t, "policy_effective", func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT p.id, p.version, p.agent_group, p.body, p.created_by, p.created_at, t.governance_mode
			FROM policy_assignments pa
			JOIN policies p ON p.id = pa.policy_id
			JOIN tenants t ON t.id = pa.tenant_id
			WHERE pa.tenant_id = $1 AND pa.agent_group IN ($2, '*')
			ORDER BY (pa.agent_group = '*') LIMIT 1`, t, group).
			Scan(&e.Policy.ID, &e.Policy.Version, &e.Policy.Group, &e.Policy.Body, &e.Policy.CreatedBy, &e.Policy.CreatedAt, &e.Mode)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT pattern FROM tool_allowlist WHERE tenant_id = $1 ORDER BY pattern`, t)
		if err != nil {
			return err
		}
		e.Allowlist, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return e, ErrNotFound
	}
	if e.Allowlist == nil {
		e.Allowlist = []string{}
	}
	return e, err
}

func (s *Store) ListPolicies(ctx context.Context, t uuid.UUID, limit int) ([]Policy, error) {
	var out []Policy
	err := s.inTenant(ctx, t, "policy_list", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id, version, agent_group, body, created_by, created_at FROM policies
			WHERE tenant_id = $1 ORDER BY version DESC LIMIT $2`, t, limit)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Policy, error) {
			var p Policy
			return p, r.Scan(&p.ID, &p.Version, &p.Group, &p.Body, &p.CreatedBy, &p.CreatedAt)
		})
		return err
	})
	return out, err
}

// Rollout reports how many agents have acked at least `version`.
type Rollout struct {
	Version int `json:"version"`
	Agents  int `json:"agents"`
	Online  int `json:"online"`
	Acked   int `json:"acked"`
}

func (s *Store) PolicyRollout(ctx context.Context, t uuid.UUID, version int) (Rollout, error) {
	r := Rollout{Version: version}
	err := s.inTenant(ctx, t, "policy_rollout", func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE status = 'online'),
				count(*) FILTER (WHERE applied_policy_version >= $2)
			FROM agents WHERE tenant_id = $1`, t, version).Scan(&r.Agents, &r.Online, &r.Acked)
	})
	return r, err
}
