// Package db owns the PostgreSQL pools, schema migrations and the
// tenant-scoped transaction helper that every repository call goes
// through.
package db

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"time"

	"github.com/exaring/otelpgx"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// ErrNoTenant is returned when a tenant-scoped call has no tenant.
var ErrNoTenant = errors.New("db: tenant id required")

// DB holds the two application pools.
//
//	App      role acp_app: tenant-scoped traffic, row-level security applies.
//	Platform role acp_platform (BYPASSRLS): tenant lifecycle, retention,
//	         erasure, partition maintenance. Never used for request paths
//	         that act on behalf of a tenant user.
type DB struct {
	App      *pgxpool.Pool
	Platform *pgxpool.Pool
}

// PoolConfig parses a DSN and applies the pool limits.
func PoolConfig(dsn string, maxConns int32) (*pgxpool.Config, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	if maxConns > 0 {
		cfg.MaxConns = maxConns
	}
	cfg.MinConns = 2
	cfg.MaxConnIdleTime = 2 * time.Minute
	cfg.HealthCheckPeriod = 30 * time.Second
	cfg.ConnConfig.Tracer = otelpgx.NewTracer() // query spans; no-op without a tracer provider
	return cfg, nil
}

// Open connects both pools.
func Open(ctx context.Context, appDSN, platformDSN string, appMax, platformMax int32) (*DB, error) {
	appCfg, err := PoolConfig(appDSN, appMax)
	if err != nil {
		return nil, fmt.Errorf("app dsn: %w", err)
	}
	platCfg, err := PoolConfig(platformDSN, platformMax)
	if err != nil {
		return nil, fmt.Errorf("platform dsn: %w", err)
	}
	app, err := pgxpool.NewWithConfig(ctx, appCfg)
	if err != nil {
		return nil, err
	}
	plat, err := pgxpool.NewWithConfig(ctx, platCfg)
	if err != nil {
		app.Close()
		return nil, err
	}
	return &DB{App: app, Platform: plat}, nil
}

func (d *DB) Close() {
	d.App.Close()
	d.Platform.Close()
}

// InTenant runs fn in one transaction on the app pool with the tenant
// bound transaction-locally (safe behind PgBouncer transaction mode).
// The context deadline from the API/gateway entry point bounds the whole
// transaction; cancellation rolls it back.
func (d *DB) InTenant(ctx context.Context, tenant uuid.UUID, fn func(pgx.Tx) error) error {
	if tenant == uuid.Nil {
		return ErrNoTenant
	}
	return InTenantPool(ctx, d.App, tenant, fn)
}

// InTenantPool is InTenant for an arbitrary pool (tests use it).
func InTenantPool(ctx context.Context, pool *pgxpool.Pool, tenant uuid.UUID, fn func(pgx.Tx) error) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.WithoutCancel(ctx)) //nolint:errcheck // no-op after commit
	if _, err := tx.Exec(ctx, "SELECT set_config('app.tenant_id', $1, true)", tenant.String()); err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Migration is one embedded SQL file.
type Migration struct {
	Version string
	SQL     string
}

// Migrations lists the embedded migrations in order.
func Migrations() ([]Migration, error) {
	entries, err := fs.ReadDir(migrationFS, "migrations")
	if err != nil {
		return nil, err
	}
	var out []Migration
	for _, e := range entries {
		b, err := migrationFS.ReadFile("migrations/" + e.Name())
		if err != nil {
			return nil, err
		}
		out = append(out, Migration{Version: strings.TrimSuffix(e.Name(), ".sql"), SQL: string(b)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	return out, nil
}

// Migrate applies pending migrations (as the owner role) up to and
// including `upTo` ("" = all). Each migration runs in its own
// transaction; a session advisory lock serializes concurrent migrators.
func Migrate(ctx context.Context, conn *pgx.Conn, upTo string) ([]string, error) {
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock(7213001)`); err != nil {
		return nil, err
	}
	defer conn.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock(7213001)`) //nolint:errcheck
	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return nil, err
	}
	ms, err := Migrations()
	if err != nil {
		return nil, err
	}
	var applied []string
	for _, m := range ms {
		if upTo != "" && m.Version > upTo {
			break
		}
		var exists bool
		if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = $1)`, m.Version).Scan(&exists); err != nil {
			return applied, err
		}
		if exists {
			continue
		}
		tx, err := conn.Begin(ctx)
		if err != nil {
			return applied, err
		}
		if _, err := tx.Exec(ctx, m.SQL); err != nil {
			_ = tx.Rollback(ctx)
			return applied, fmt.Errorf("migration %s: %w", m.Version, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1)`, m.Version); err != nil {
			_ = tx.Rollback(ctx)
			return applied, err
		}
		if err := tx.Commit(ctx); err != nil {
			return applied, err
		}
		applied = append(applied, m.Version)
	}
	return applied, nil
}

// EnsurePartitions creates the daily partitions around today.
func EnsurePartitions(ctx context.Context, pool *pgxpool.Pool, daysBack, daysAhead int) (int, error) {
	var n int
	err := pool.QueryRow(ctx, `SELECT acp_ensure_partitions($1, $2)`, daysBack, daysAhead).Scan(&n)
	return n, err
}
