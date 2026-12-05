// Package service composes the store and the cache: cache-aside reads
// for the hot paths and the write paths whose cache invalidation and
// fleet notification must follow the database commit.
package service

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/yansigit/platform-labs/agent-control-plane/internal/auth"
	"github.com/yansigit/platform-labs/agent-control-plane/internal/cache"
	"github.com/yansigit/platform-labs/agent-control-plane/internal/protocol"
	"github.com/yansigit/platform-labs/agent-control-plane/internal/store"
)

type Service struct {
	Store *store.Store
	Cache *cache.Cache
}

func New(s *store.Store, c *cache.Cache) *Service { return &Service{Store: s, Cache: c} }

// AuthenticateAgent verifies an agent token (cache-aside on the agent
// record; the secret is checked against the stored hash either way).
func (s *Service) AuthenticateAgent(ctx context.Context, token string) (store.AgentAuth, error) {
	tok, err := auth.Parse(token, auth.KindAgent)
	if err != nil {
		return store.AgentAuth{}, store.ErrForbidden
	}
	var a store.AgentAuth
	if !s.Cache.GetAgent(ctx, tok.Tenant, tok.ID, &a) {
		a, err = s.Store.AgentAuth(ctx, tok.Tenant, tok.ID)
		if err != nil {
			if err == store.ErrNotFound {
				return a, store.ErrForbidden
			}
			return a, err
		}
		s.Cache.SetAgent(ctx, tok.Tenant, tok.ID, a)
	}
	if !auth.Verify(tok.Secret, a.SecretHash) {
		return store.AgentAuth{}, store.ErrForbidden
	}
	return a, nil
}

// AgentVersionChanged updates the version inventory and invalidates the
// cached agent record.
func (s *Service) AgentVersionChanged(ctx context.Context, t, a uuid.UUID, version string) error {
	if err := s.Store.SetAgentVersion(ctx, t, a, version); err != nil {
		return err
	}
	s.Cache.DelAgent(ctx, t, a)
	return nil
}

// EffectivePolicy resolves an agent group's policy document
// (cache-aside, generation-keyed).
func (s *Service) EffectivePolicy(ctx context.Context, t uuid.UUID, group string) (protocol.PolicyDoc, error) {
	var doc protocol.PolicyDoc
	var gen int64
	if s.Cache.Enabled() {
		g, err := s.Cache.PolicyGen(ctx, t)
		if err == nil {
			gen = g
			if s.Cache.GetEffective(ctx, t, gen, group, &doc) {
				return doc, nil
			}
		}
	} else {
		s.Cache.GetEffective(ctx, t, 0, group, &doc) // counts the bypass
	}
	e, err := s.Store.EffectivePolicy(ctx, t, group)
	if err != nil {
		return doc, err
	}
	doc = protocol.PolicyDoc{Version: e.Policy.Version, Group: e.Policy.Group, Body: e.Policy.Body, Mode: e.Mode,
		Allow: e.Allowlist, PushedAt: e.Policy.CreatedAt}
	s.Cache.SetEffective(ctx, t, gen, group, doc)
	return doc, nil
}

// Tenant returns tenant config (cache-aside).
func (s *Service) Tenant(ctx context.Context, t uuid.UUID) (store.Tenant, error) {
	var out store.Tenant
	if s.Cache.GetTenant(ctx, t, &out) {
		return out, nil
	}
	out, err := s.Store.Tenant(ctx, t)
	if err != nil {
		return out, err
	}
	s.Cache.SetTenant(ctx, t, out)
	return out, nil
}

// afterPolicyChange: commit happened; invalidate then notify the fleet.
func (s *Service) afterPolicyChange(ctx context.Context, t uuid.UUID, group string, version int, at time.Time) {
	ctx = context.WithoutCancel(ctx)
	_ = s.Cache.BumpPolicyGen(ctx, t)
	_ = s.Cache.Publish(ctx, cache.Event{Type: "policy", Tenant: t, Group: group, Version: version, PushedAt: at})
}

// PushPolicy creates a new policy version and pushes it to the fleet.
func (s *Service) PushPolicy(ctx context.Context, t uuid.UUID, a store.Actor, group string, body json.RawMessage) (store.Policy, error) {
	p, err := s.Store.CreatePolicy(ctx, t, a, group, body)
	if err != nil {
		return p, err
	}
	s.afterPolicyChange(ctx, t, group, p.Version, p.CreatedAt)
	return p, nil
}

// SetAllowlist replaces the MCP allowlist (a policy change).
func (s *Service) SetAllowlist(ctx context.Context, t uuid.UUID, a store.Actor, patterns []string) ([]store.Policy, error) {
	ps, err := s.Store.SetAllowlist(ctx, t, a, patterns)
	if err != nil {
		return ps, err
	}
	v, at := 0, time.Now()
	for _, p := range ps {
		if p.Version > v {
			v, at = p.Version, p.CreatedAt
		}
	}
	s.afterPolicyChange(ctx, t, "*", v, at)
	return ps, nil
}

// UpdateTenantSettings changes retention/mode; mode is part of the
// effective policy, so it also invalidates and notifies.
func (s *Service) UpdateTenantSettings(ctx context.Context, t uuid.UUID, a store.Actor, retention *int, mode *string) (store.Tenant, error) {
	out, err := s.Store.UpdateTenantSettings(ctx, t, a, retention, mode)
	if err != nil {
		return out, err
	}
	s.Cache.DelTenant(context.WithoutCancel(ctx), t)
	if mode != nil {
		s.afterPolicyChange(ctx, t, "*", 0, time.Now())
	}
	return out, nil
}

// EraseTenant deletes the tenant's data, purges its cache keys and
// tells every gateway to disconnect its agents.
func (s *Service) EraseTenant(ctx context.Context, t uuid.UUID, actor, reason string) (store.Evidence, error) {
	e, err := s.Store.EraseTenant(ctx, t, actor, reason)
	if err != nil {
		return e, err
	}
	ctx = context.WithoutCancel(ctx)
	_, _ = s.Cache.PurgeTenant(ctx, t)
	_ = s.Cache.Publish(ctx, cache.Event{Type: "tenant_erased", Tenant: t, PushedAt: time.Now()})
	return e, nil
}
