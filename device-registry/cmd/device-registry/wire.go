//go:build wireinject

// The injectors are the whole dependency graph. `wire gen ./cmd/device-registry`
// regenerates wire_gen.go from this file; CI fails if the committed file drifts.
package main

import (
	"github.com/SYProds/platform-labs/device-registry/internal/cache/rediscache"
	"github.com/SYProds/platform-labs/device-registry/internal/config"
	"github.com/SYProds/platform-labs/device-registry/internal/events/natsbus"
	"github.com/SYProds/platform-labs/device-registry/internal/httpapi"
	"github.com/SYProds/platform-labs/device-registry/internal/registry"
	"github.com/SYProds/platform-labs/device-registry/internal/store/postgres"
	"github.com/SYProds/platform-labs/device-registry/internal/telemetry"
	"github.com/google/wire"
)

// appSet binds each consumer-owned interface to its implementation. The
// bindings live here, in the composition root, so no layer imports another's implementation.
var appSet = wire.NewSet(
	config.ProviderSet,
	telemetry.ProviderSet,
	postgres.ProviderSet,
	rediscache.ProviderSet,
	natsbus.ProviderSet,
	registry.ProviderSet,
	httpapi.ProviderSet,
	NewApp,
	wire.Bind(new(registry.Store), new(*postgres.Store)),
	wire.Bind(new(registry.Cache), new(*rediscache.Cache)),
	wire.Bind(new(registry.Publisher), new(*natsbus.Publisher)),
	wire.Bind(new(httpapi.Registry), new(*registry.Service)),
)

func InitializeApp() (*App, func(), error) {
	wire.Build(appSet)
	return nil, nil, nil
}

func InitializeStore() (*postgres.Store, func(), error) {
	wire.Build(config.ProviderSet, postgres.ProviderSet)
	return nil, nil, nil
}
