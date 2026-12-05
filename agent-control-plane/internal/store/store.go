// Package store is the repository layer. Every tenant-facing method
// takes the tenant id explicitly and runs inside db.InTenant, so the
// tenant boundary is enforced twice: by the WHERE clauses here and by
// PostgreSQL row-level security underneath (internal/db/migrations).
package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/yansigit/platform-labs/agent-control-plane/internal/db"
	"github.com/yansigit/platform-labs/agent-control-plane/internal/metrics"
)

var (
	ErrNotFound   = errors.New("store: not found")
	ErrForbidden  = errors.New("store: credential rejected")
	ErrConflict   = errors.New("store: conflict")
	ErrValidation = errors.New("store: invalid input")
)

// Store wraps the pools.
type Store struct {
	DB *db.DB
}

func New(d *db.DB) *Store { return &Store{DB: d} }

// Actor identifies who performs a mutating action (audit log).
type Actor struct {
	Name      string
	Role      string
	RequestID string
}

// observe counts a repository call and times it.
func observe(op string) func() {
	start := time.Now()
	metrics.DBQueries.WithLabelValues(op).Inc()
	return func() { metrics.DBQuerySeconds.WithLabelValues(op).Observe(time.Since(start).Seconds()) }
}

// audit appends one audit row inside the caller's transaction, so the
// mutation and its audit record commit or roll back together.
func audit(ctx context.Context, tx pgx.Tx, tenant uuid.UUID, a Actor, action, rtype, rid string, detail any) error {
	b, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	if detail == nil {
		b = []byte(`{}`)
	}
	_, err = tx.Exec(ctx, `INSERT INTO audit_log (tenant_id, actor, actor_role, action, resource_type, resource_id, request_id, detail)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, tenant, a.Name, a.Role, action, rtype, rid, a.RequestID, b)
	return err
}

// Tenant is a customer account.
type Tenant struct {
	ID             uuid.UUID `json:"id"`
	Name           string    `json:"name"`
	RetentionDays  int       `json:"retention_days"`
	GovernanceMode string    `json:"governance_mode"`
	CreatedAt      time.Time `json:"created_at"`
}

func (s *Store) inTenant(ctx context.Context, t uuid.UUID, op string, fn func(pgx.Tx) error) error {
	defer observe(op)()
	return s.DB.InTenant(ctx, t, fn)
}

// Tenant returns the caller's tenant (RLS: only its own row is visible).
func (s *Store) Tenant(ctx context.Context, t uuid.UUID) (Tenant, error) {
	var out Tenant
	err := s.inTenant(ctx, t, "tenant_get", func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT id, name, retention_days, governance_mode, created_at FROM tenants WHERE id = $1`, t).
			Scan(&out.ID, &out.Name, &out.RetentionDays, &out.GovernanceMode, &out.CreatedAt)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return out, ErrNotFound
	}
	return out, err
}

// UpdateTenantSettings changes retention and/or governance mode.
func (s *Store) UpdateTenantSettings(ctx context.Context, t uuid.UUID, a Actor, retention *int, mode *string) (Tenant, error) {
	var out Tenant
	err := s.inTenant(ctx, t, "tenant_update", func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `UPDATE tenants SET retention_days = coalesce($2, retention_days),
				governance_mode = coalesce($3, governance_mode)
			WHERE id = $1 RETURNING id, name, retention_days, governance_mode, created_at`, t, retention, mode).
			Scan(&out.ID, &out.Name, &out.RetentionDays, &out.GovernanceMode, &out.CreatedAt)
		if err != nil {
			return err
		}
		return audit(ctx, tx, t, a, "tenant.settings.update", "tenant", t.String(),
			map[string]any{"retention_days": out.RetentionDays, "governance_mode": out.GovernanceMode})
	})
	return out, err
}

// APIKey is a stored key (no secret).
type APIKey struct {
	ID         uuid.UUID  `json:"id"`
	Name       string     `json:"name"`
	Role       string     `json:"role"`
	SecretHash []byte     `json:"-"`
	CreatedAt  time.Time  `json:"created_at"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
}

// CreateAPIKey stores a new key; the caller formats the token.
func (s *Store) CreateAPIKey(ctx context.Context, t uuid.UUID, a Actor, name, role string, secretHash []byte) (APIKey, error) {
	k := APIKey{Name: name, Role: role}
	err := s.inTenant(ctx, t, "apikey_create", func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO api_keys (tenant_id, name, role, secret_hash) VALUES ($1, $2, $3, $4)
			RETURNING id, created_at`, t, name, role, secretHash).Scan(&k.ID, &k.CreatedAt); err != nil {
			return err
		}
		return audit(ctx, tx, t, a, "apikey.create", "api_key", k.ID.String(), map[string]any{"name": name, "role": role})
	})
	return k, err
}

// LookupAPIKey loads a key for authentication.
func (s *Store) LookupAPIKey(ctx context.Context, t, id uuid.UUID) (APIKey, error) {
	var k APIKey
	err := s.inTenant(ctx, t, "apikey_lookup", func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT id, name, role, secret_hash, created_at, revoked_at FROM api_keys WHERE tenant_id = $1 AND id = $2`, t, id).
			Scan(&k.ID, &k.Name, &k.Role, &k.SecretHash, &k.CreatedAt, &k.RevokedAt)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return k, ErrNotFound
	}
	return k, err
}

// CreateEnrollmentToken stores a new enrollment token.
func (s *Store) CreateEnrollmentToken(ctx context.Context, t uuid.UUID, a Actor, group string, maxUses int, ttl time.Duration, secretHash []byte) (uuid.UUID, time.Time, error) {
	var id uuid.UUID
	var exp time.Time
	err := s.inTenant(ctx, t, "enrollment_create", func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO enrollment_tokens (tenant_id, secret_hash, agent_group, max_uses, expires_at)
			VALUES ($1, $2, $3, $4, now() + $5::interval) RETURNING id, expires_at`,
			t, secretHash, group, maxUses, ttl.String()).Scan(&id, &exp); err != nil {
			return err
		}
		return audit(ctx, tx, t, a, "enrollment_token.create", "enrollment_token", id.String(),
			map[string]any{"agent_group": group, "max_uses": maxUses, "expires_at": exp})
	})
	return id, exp, err
}

// Enroll consumes one use of an enrollment token and registers an agent.
func (s *Store) Enroll(ctx context.Context, t, tokenID uuid.UUID, secret func([]byte) bool,
	hostname, osName, version string, agentSecretHash []byte) (agentID uuid.UUID, group string, err error) {
	err = s.inTenant(ctx, t, "enroll", func(tx pgx.Tx) error {
		var hash []byte
		var uses, maxUses int
		var exp time.Time
		if err := tx.QueryRow(ctx, `SELECT secret_hash, uses, max_uses, expires_at, agent_group FROM enrollment_tokens
			WHERE tenant_id = $1 AND id = $2 FOR UPDATE`, t, tokenID).Scan(&hash, &uses, &maxUses, &exp, &group); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrForbidden
			}
			return err
		}
		if !secret(hash) || uses >= maxUses || time.Now().After(exp) {
			return ErrForbidden
		}
		if _, err := tx.Exec(ctx, `UPDATE enrollment_tokens SET uses = uses + 1 WHERE tenant_id = $1 AND id = $2`, t, tokenID); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO agents (tenant_id, hostname, os, agent_version, agent_group, secret_hash)
			VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`, t, hostname, osName, version, group, agentSecretHash).Scan(&agentID); err != nil {
			return err
		}
		return audit(ctx, tx, t, Actor{Name: "enrollment:" + tokenID.String(), Role: "agent"}, "agent.enroll", "agent",
			agentID.String(), map[string]any{"hostname": hostname, "agent_version": version, "agent_group": group})
	})
	return agentID, group, err
}

// AgentAuth is what the gateway needs to authenticate a connection.
type AgentAuth struct {
	Tenant     uuid.UUID `json:"t"`
	ID         uuid.UUID `json:"a"`
	Group      string    `json:"g"`
	Version    string    `json:"v"`
	SecretHash []byte    `json:"h"`
}

func (s *Store) AgentAuth(ctx context.Context, t, id uuid.UUID) (AgentAuth, error) {
	out := AgentAuth{Tenant: t, ID: id}
	err := s.inTenant(ctx, t, "agent_auth", func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT agent_group, agent_version, secret_hash FROM agents WHERE tenant_id = $1 AND id = $2`, t, id).
			Scan(&out.Group, &out.Version, &out.SecretHash)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return out, ErrNotFound
	}
	return out, err
}

// SetAgentVersion records an agent version change (version inventory).
func (s *Store) SetAgentVersion(ctx context.Context, t, id uuid.UUID, version string) error {
	return s.inTenant(ctx, t, "agent_version", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE agents SET agent_version = $3 WHERE tenant_id = $1 AND id = $2`, t, id, version)
		return err
	})
}

// Agent is the inventory view of an endpoint agent.
type Agent struct {
	ID                   uuid.UUID  `json:"id"`
	Hostname             string     `json:"hostname"`
	OS                   string     `json:"os"`
	AgentVersion         string     `json:"agent_version"`
	Group                string     `json:"agent_group"`
	Status               string     `json:"status"`
	EnrolledAt           time.Time  `json:"enrolled_at"`
	LastSeen             *time.Time `json:"last_seen,omitempty"`
	AppliedPolicyVersion *int       `json:"applied_policy_version,omitempty"`
	ConnectedGateway     *string    `json:"connected_gateway,omitempty"`
}

const agentCols = `id, hostname, os, agent_version, agent_group, status, enrolled_at, last_seen, applied_policy_version, connected_gateway`

func scanAgent(r pgx.Row, a *Agent) error {
	return r.Scan(&a.ID, &a.Hostname, &a.OS, &a.AgentVersion, &a.Group, &a.Status, &a.EnrolledAt, &a.LastSeen,
		&a.AppliedPolicyVersion, &a.ConnectedGateway)
}

func (s *Store) GetAgent(ctx context.Context, t, id uuid.UUID) (Agent, error) {
	var a Agent
	err := s.inTenant(ctx, t, "agent_get", func(tx pgx.Tx) error {
		return scanAgent(tx.QueryRow(ctx, `SELECT `+agentCols+` FROM agents WHERE tenant_id = $1 AND id = $2`, t, id), &a)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return a, ErrNotFound
	}
	return a, err
}

func (s *Store) ListAgents(ctx context.Context, t uuid.UUID, status string, limit int) ([]Agent, error) {
	var out []Agent
	err := s.inTenant(ctx, t, "agent_list", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+agentCols+` FROM agents WHERE tenant_id = $1 AND ($2 = '' OR status = $2)
			ORDER BY enrolled_at, id LIMIT $3`, t, status, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var a Agent
			if err := scanAgent(rows, &a); err != nil {
				return err
			}
			out = append(out, a)
		}
		return rows.Err()
	})
	return out, err
}

// Presence is one agent's latest liveness state from a gateway.
type Presence struct {
	AgentID       uuid.UUID
	LastSeen      time.Time
	Online        bool
	PolicyVersion int // 0 = unchanged
}

// FlushPresence writes a batch of presence updates in ONE statement per
// tenant (transaction-boundary fix: the baseline wrote one autocommit
// UPDATE per heartbeat; reports/tuning/). Going offline only applies if
// this gateway still owns the connection, so a drained agent that
// already reconnected elsewhere is not marked offline.
func (s *Store) FlushPresence(ctx context.Context, t uuid.UUID, gateway string, ps []Presence) error {
	ids := make([]uuid.UUID, len(ps))
	seen := make([]time.Time, len(ps))
	online := make([]bool, len(ps))
	pv := make([]int32, len(ps))
	for i, p := range ps {
		ids[i], seen[i], online[i], pv[i] = p.AgentID, p.LastSeen, p.Online, int32(p.PolicyVersion)
	}
	return s.inTenant(ctx, t, "presence_flush", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE agents a SET
				last_seen = greatest(a.last_seen, v.seen),
				status = CASE WHEN v.online THEN 'online' ELSE 'offline' END,
				connected_gateway = CASE WHEN v.online THEN $2 ELSE NULL END,
				applied_policy_version = CASE WHEN v.pv > 0 THEN v.pv ELSE a.applied_policy_version END
			FROM unnest($3::uuid[], $4::timestamptz[], $5::bool[], $6::int[]) AS v(id, seen, online, pv)
			WHERE a.tenant_id = $1 AND a.id = v.id
			  AND (v.online OR a.connected_gateway IS NULL OR a.connected_gateway = $2)`,
			t, gateway, ids, seen, online, pv)
		return err
	})
}
