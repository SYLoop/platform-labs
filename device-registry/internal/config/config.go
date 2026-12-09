// Package config loads the service configuration from the environment.
package config

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/SYProds/platform-labs/device-registry/internal/device"
	"github.com/google/wire"
)

type Config struct {
	HTTPAddr     string
	AdminAddr    string
	DatabaseURL  string
	RedisURL     string
	NATSURL      string
	APIKeys      map[string]string // API key -> the one fleet it may access
	CacheTTL     time.Duration     // backstop only; writes invalidate explicitly
	OTLPEndpoint string            // tracing is exported only when this is set
}

// ProviderSet is the config layer: one provider, no globals.
var ProviderSet = wire.NewSet(Load)

// Load reads the environment. API_KEYS is a comma-separated list of fleet:key pairs.
func Load() (Config, error) {
	c := Config{
		HTTPAddr:     env("HTTP_ADDR", ":8080"),
		AdminAddr:    env("ADMIN_ADDR", ":9090"),
		DatabaseURL:  os.Getenv("DATABASE_URL"),
		RedisURL:     env("REDIS_URL", "redis://localhost:6379/0"),
		NATSURL:      env("NATS_URL", "nats://localhost:4222"),
		OTLPEndpoint: os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT"),
		APIKeys:      map[string]string{},
	}
	if c.DatabaseURL == "" {
		return Config{}, errors.New("DATABASE_URL is required")
	}
	ttl, err := time.ParseDuration(env("CACHE_TTL", "30s"))
	if err != nil {
		return Config{}, fmt.Errorf("CACHE_TTL: %w", err)
	}
	c.CacheTTL = ttl
	for _, entry := range strings.Split(os.Getenv("API_KEYS"), ",") {
		fleet, key, ok := strings.Cut(strings.TrimSpace(entry), ":")
		if !ok || key == "" || device.ValidID(fleet) != nil {
			return Config{}, errors.New("API_KEYS must be a comma-separated list of fleet:key pairs")
		}
		c.APIKeys[key] = fleet
	}
	if len(c.APIKeys) == 0 {
		return Config{}, errors.New("API_KEYS is required")
	}
	return c, nil
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
