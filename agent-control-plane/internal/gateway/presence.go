package gateway

import (
	"bytes"
	"context"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/yansigit/platform-labs/agent-control-plane/internal/store"
)

// presence buffers liveness/ack state and flushes it in one statement
// per tenant per interval, instead of one UPDATE per heartbeat.
type presence struct {
	mu      sync.Mutex
	pending map[uuid.UUID]map[uuid.UUID]store.Presence
}

func newPresence() *presence { return &presence{pending: map[uuid.UUID]map[uuid.UUID]store.Presence{}} }

func (p *presence) mark(t, a uuid.UUID, online bool, policyVersion int) {
	p.mu.Lock()
	m := p.pending[t]
	if m == nil {
		m = map[uuid.UUID]store.Presence{}
		p.pending[t] = m
	}
	prev := m[a]
	pv := policyVersion
	if pv == 0 {
		pv = prev.PolicyVersion
	}
	m[a] = store.Presence{AgentID: a, LastSeen: time.Now(), Online: online, PolicyVersion: pv}
	p.mu.Unlock()
}

func (p *presence) take() map[uuid.UUID]map[uuid.UUID]store.Presence {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := p.pending
	p.pending = map[uuid.UUID]map[uuid.UUID]store.Presence{}
	return out
}

func (p *presence) flush(ctx context.Context, s *store.Store, gateway string) error {
	var firstErr error
	for t, m := range p.take() {
		batch := make([]store.Presence, 0, len(m))
		for _, v := range m {
			batch = append(batch, v)
		}
		// Fixed lock order across gateways (no deadlocks between a
		// draining gateway's offline flush and the new gateway's online
		// flush of the same agents).
		sort.Slice(batch, func(i, j int) bool { return bytes.Compare(batch[i].AgentID[:], batch[j].AgentID[:]) < 0 })
		if err := s.FlushPresence(ctx, t, gateway, batch); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
