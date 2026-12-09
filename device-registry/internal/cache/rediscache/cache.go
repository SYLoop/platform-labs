// Package rediscache is the read-through device cache. Keys expire after
// CACHE_TTL as a backstop; the registry deletes them explicitly on every write.
package rediscache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/SYProds/platform-labs/device-registry/internal/config"
	"github.com/SYProds/platform-labs/device-registry/internal/device"
	"github.com/google/wire"
	"github.com/redis/go-redis/v9"
)

var ProviderSet = wire.NewSet(Open)

type Cache struct {
	rdb *redis.Client
	ttl time.Duration
}

// Open does not ping: Redis is optional for reads, so startup must not depend on it.
func Open(cfg config.Config) (*Cache, func(), error) {
	opts, err := redis.ParseURL(cfg.RedisURL)
	if err != nil {
		return nil, nil, fmt.Errorf("redis url: %w", err)
	}
	// Short timeouts: a slow Redis should cost a store read, not a stalled request.
	opts.DialTimeout = time.Second
	opts.ReadTimeout = 500 * time.Millisecond
	opts.WriteTimeout = 500 * time.Millisecond
	rdb := redis.NewClient(opts)
	return &Cache{rdb: rdb, ttl: cfg.CacheTTL}, func() { _ = rdb.Close() }, nil
}

func (c *Cache) Get(ctx context.Context, key string) (device.Device, bool, error) {
	b, err := c.rdb.Get(ctx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		return device.Device{}, false, nil
	}
	if err != nil {
		return device.Device{}, false, err
	}
	var d device.Device
	if err := json.Unmarshal(b, &d); err != nil {
		return device.Device{}, false, err
	}
	return d, true, nil
}

func (c *Cache) Set(ctx context.Context, key string, d device.Device) error {
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	return c.rdb.Set(ctx, key, b, c.ttl).Err()
}

func (c *Cache) Delete(ctx context.Context, key string) error {
	return c.rdb.Del(ctx, key).Err()
}
