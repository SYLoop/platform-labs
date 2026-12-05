package gateway

import (
	"sync"
	"sync/atomic"

	"github.com/google/uuid"
)

// registry tracks live connections, sharded by tenant: a policy push or
// an erasure touches one tenant's shard without locking the others.
type registry struct {
	mu     sync.RWMutex
	shards map[uuid.UUID]*shard
	n      atomic.Int64
}

type shard struct {
	mu    sync.RWMutex
	conns map[uuid.UUID]*Conn
}

func newRegistry() *registry { return &registry{shards: map[uuid.UUID]*shard{}} }

func (r *registry) shard(t uuid.UUID, create bool) *shard {
	r.mu.RLock()
	s := r.shards[t]
	r.mu.RUnlock()
	if s != nil || !create {
		return s
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if s = r.shards[t]; s == nil {
		s = &shard{conns: map[uuid.UUID]*Conn{}}
		r.shards[t] = s
	}
	return s
}

// add registers c and returns the connection it superseded, if any.
func (r *registry) add(c *Conn) *Conn {
	s := r.shard(c.Tenant, true)
	s.mu.Lock()
	old := s.conns[c.Agent]
	s.conns[c.Agent] = c
	s.mu.Unlock()
	if old == nil {
		r.n.Add(1)
	}
	return old
}

// remove unregisters c if it is still the registered connection.
func (r *registry) remove(c *Conn) bool {
	s := r.shard(c.Tenant, false)
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conns[c.Agent] == c {
		delete(s.conns, c.Agent)
		r.n.Add(-1)
		return true
	}
	return false
}

func (r *registry) tenant(t uuid.UUID) []*Conn {
	s := r.shard(t, false)
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*Conn, 0, len(s.conns))
	for _, c := range s.conns {
		out = append(out, c)
	}
	return out
}

func (r *registry) all() []*Conn {
	r.mu.RLock()
	ss := make([]*shard, 0, len(r.shards))
	for _, s := range r.shards {
		ss = append(ss, s)
	}
	r.mu.RUnlock()
	var out []*Conn
	for _, s := range ss {
		s.mu.RLock()
		for _, c := range s.conns {
			out = append(out, c)
		}
		s.mu.RUnlock()
	}
	return out
}

func (r *registry) count() int { return int(r.n.Load()) }
