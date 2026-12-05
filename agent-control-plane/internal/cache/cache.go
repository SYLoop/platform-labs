// Package cache is the Redis cache-aside layer for the hot read paths
// (agent inventory/auth lookups, effective policy, tenant config) plus
// the cross-gateway event bus (policy pushes, tenant erasure).
//
// Coherence on policy push: the writer commits to PostgreSQL first,
// then INCRs the tenant's policy generation, then publishes. Effective
// policy entries are keyed by generation, so the INCR atomically
// orphans every cached entry of that tenant; no SCAN/DEL fan-out and
// no window where a reader can see a pre-push entry under the new
// generation (a reader racing the push can only write under the old
// generation, which no one reads again).
package cache

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/yansigit/platform-labs/agent-control-plane/internal/metrics"
)

const (
	agentTTL  = 15 * time.Minute
	policyTTL = time.Hour
	tenantTTL = 5 * time.Minute
	// EventsChannel carries Event messages between gateways.
	EventsChannel = "acp:events"
)

// Cache wraps a Redis client. A nil *Cache or a disabled one behaves as
// an always-miss cache (the service still works, from PostgreSQL).
type Cache struct {
	R       *redis.Client
	enabled atomic.Bool
}

func New(r *redis.Client) *Cache {
	c := &Cache{R: r}
	c.enabled.Store(true)
	return c
}

// SetEnabled toggles caching at runtime (admin listener; used by the
// cache on/off comparison in the load test).
func (c *Cache) SetEnabled(v bool) { c.enabled.Store(v) }
func (c *Cache) Enabled() bool     { return c != nil && c.enabled.Load() }

func count(cache, result string) { metrics.CacheRequests.WithLabelValues(cache, result).Inc() }

func (c *Cache) get(ctx context.Context, name, key string, v any) bool {
	if !c.Enabled() {
		count(name, "bypass")
		return false
	}
	b, err := c.R.Get(ctx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		count(name, "miss")
		return false
	}
	if err != nil {
		count(name, "error")
		return false
	}
	if json.Unmarshal(b, v) != nil {
		count(name, "error")
		return false
	}
	count(name, "hit")
	return true
}

func (c *Cache) set(ctx context.Context, key string, v any, ttl time.Duration) {
	if !c.Enabled() {
		return
	}
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	c.R.Set(ctx, key, b, ttl)
}

func agentKey(t, a uuid.UUID) string { return "acp:agent:" + t.String() + ":" + a.String() }

// GetAgent / SetAgent / DelAgent: agent auth+inventory record.
func (c *Cache) GetAgent(ctx context.Context, t, a uuid.UUID, v any) bool {
	return c.get(ctx, "agent", agentKey(t, a), v)
}
func (c *Cache) SetAgent(ctx context.Context, t, a uuid.UUID, v any) {
	c.set(ctx, agentKey(t, a), v, agentTTL)
}
func (c *Cache) DelAgent(ctx context.Context, t, a uuid.UUID) {
	if c != nil {
		c.R.Del(ctx, agentKey(t, a))
	}
}

func genKey(t uuid.UUID) string { return "acp:pgen:" + t.String() }

// PolicyGen returns the tenant's current policy generation.
func (c *Cache) PolicyGen(ctx context.Context, t uuid.UUID) (int64, error) {
	n, err := c.R.Get(ctx, genKey(t)).Int64()
	if errors.Is(err, redis.Nil) {
		return 0, nil
	}
	return n, err
}

// BumpPolicyGen invalidates every cached effective policy of a tenant.
func (c *Cache) BumpPolicyGen(ctx context.Context, t uuid.UUID) error {
	return c.R.Incr(ctx, genKey(t)).Err()
}

func effKey(t uuid.UUID, gen int64, group string) string {
	return "acp:eff:" + t.String() + ":" + strconv.FormatInt(gen, 10) + ":" + group
}

func (c *Cache) GetEffective(ctx context.Context, t uuid.UUID, gen int64, group string, v any) bool {
	return c.get(ctx, "effective_policy", effKey(t, gen, group), v)
}
func (c *Cache) SetEffective(ctx context.Context, t uuid.UUID, gen int64, group string, v any) {
	c.set(ctx, effKey(t, gen, group), v, policyTTL)
}

func tenantKey(t uuid.UUID) string { return "acp:tenant:" + t.String() }

func (c *Cache) GetTenant(ctx context.Context, t uuid.UUID, v any) bool {
	return c.get(ctx, "tenant", tenantKey(t), v)
}
func (c *Cache) SetTenant(ctx context.Context, t uuid.UUID, v any) {
	c.set(ctx, tenantKey(t), v, tenantTTL)
}
func (c *Cache) DelTenant(ctx context.Context, t uuid.UUID) {
	if c != nil {
		c.R.Del(ctx, tenantKey(t))
	}
}

// ToolDescription records a tool's description hash and returns the
// previous one ("" if first seen). Used for tool-definition change
// (rug-pull) detection across gateways.
func (c *Cache) ToolDescription(ctx context.Context, t uuid.UUID, server, tool, hash string) (string, error) {
	key := "acp:tooldesc:" + t.String()
	prev, err := c.R.HGet(ctx, key, server+"/"+tool).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return "", err
	}
	if prev != hash {
		c.R.HSet(ctx, key, server+"/"+tool, hash)
	}
	return prev, nil
}

// PurgeTenant deletes every cache key of a tenant (erasure).
func (c *Cache) PurgeTenant(ctx context.Context, t uuid.UUID) (int, error) {
	n := 0
	for _, pat := range []string{"acp:agent:" + t.String() + ":*", "acp:eff:" + t.String() + ":*"} {
		iter := c.R.Scan(ctx, 0, pat, 1000).Iterator()
		var keys []string
		for iter.Next(ctx) {
			keys = append(keys, iter.Val())
		}
		if err := iter.Err(); err != nil {
			return n, err
		}
		if len(keys) > 0 {
			c.R.Del(ctx, keys...)
			n += len(keys)
		}
	}
	c.R.Del(ctx, tenantKey(t), genKey(t), "acp:tooldesc:"+t.String())
	return n + 3, nil
}

// Event is a cross-gateway notification.
type Event struct {
	Type     string    `json:"type"` // policy | tenant_erased
	Tenant   uuid.UUID `json:"tenant"`
	Group    string    `json:"group,omitempty"`
	Version  int       `json:"version,omitempty"`
	PushedAt time.Time `json:"pushed_at"`
}

func (c *Cache) Publish(ctx context.Context, e Event) error {
	b, _ := json.Marshal(e)
	return c.R.Publish(ctx, EventsChannel, b).Err()
}

// Subscribe delivers events until ctx ends.
func (c *Cache) Subscribe(ctx context.Context, fn func(Event)) error {
	sub := c.R.Subscribe(ctx, EventsChannel)
	defer sub.Close()
	if _, err := sub.Receive(ctx); err != nil {
		return err
	}
	ch := sub.Channel()
	for {
		select {
		case <-ctx.Done():
			return nil
		case m, ok := <-ch:
			if !ok {
				return nil
			}
			var e Event
			if json.Unmarshal([]byte(m.Payload), &e) == nil {
				fn(e)
			}
		}
	}
}

// GatewayPresence: each gateway publishes its live connection count
// (TTL'd) so fleet queries can fan out across gateways.
func (c *Cache) SetGatewayPresence(ctx context.Context, id string, conns int) {
	c.R.Set(ctx, "acp:gw:"+id, conns, 30*time.Second)
}

func (c *Cache) GatewayPresence(ctx context.Context) (map[string]int, error) {
	out := map[string]int{}
	iter := c.R.Scan(ctx, 0, "acp:gw:*", 100).Iterator()
	for iter.Next(ctx) {
		n, err := c.R.Get(ctx, iter.Val()).Int()
		if err == nil {
			out[iter.Val()[len("acp:gw:"):]] = n
		}
	}
	return out, iter.Err()
}
