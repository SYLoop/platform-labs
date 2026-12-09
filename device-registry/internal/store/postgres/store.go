// Package postgres is the device store: one table keyed by (fleet_id, id).
package postgres

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/SYProds/platform-labs/device-registry/internal/config"
	"github.com/SYProds/platform-labs/device-registry/internal/device"
	"github.com/google/wire"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrations embed.FS

var ProviderSet = wire.NewSet(Open)

type Store struct {
	pool *pgxpool.Pool
}

// Open connects and verifies the database. The returned cleanup closes the pool.
func Open(cfg config.Config) (*Store, func(), error) {
	pool, err := pgxpool.New(context.Background(), cfg.DatabaseURL)
	if err != nil {
		return nil, nil, fmt.Errorf("postgres: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, nil, fmt.Errorf("postgres ping: %w", err)
	}
	return &Store{pool: pool}, pool.Close, nil
}

// Migrate applies the embedded SQL files in name order.
// shortcut: migrations are idempotent and there is no version table, add schema_migrations before the first non-idempotent migration.
func (s *Store) Migrate(ctx context.Context) error {
	entries, err := fs.ReadDir(migrations, "migrations")
	if err != nil {
		return err
	}
	for _, e := range entries {
		sql, err := migrations.ReadFile("migrations/" + e.Name())
		if err != nil {
			return err
		}
		if _, err := s.pool.Exec(ctx, string(sql)); err != nil {
			return fmt.Errorf("migrate %s: %w", e.Name(), err)
		}
	}
	return nil
}

const cols = "fleet_id, id, name, kind, status, battery, x, y, error, created_at, updated_at"

func (s *Store) Insert(ctx context.Context, d device.Device) error {
	_, err := s.pool.Exec(ctx, "insert into devices ("+cols+") values ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)",
		d.FleetID, d.ID, d.Name, d.Kind, string(d.State.Status), d.State.Battery,
		d.State.Position.X, d.State.Position.Y, d.State.Error, d.CreatedAt, d.UpdatedAt)
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return fmt.Errorf("%w: device %q already registered", device.ErrConflict, d.ID)
	}
	return err
}

func (s *Store) Get(ctx context.Context, fleet, id string) (device.Device, error) {
	d, err := scan(s.pool.QueryRow(ctx, "select "+cols+" from devices where fleet_id=$1 and id=$2", fleet, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return device.Device{}, device.ErrNotFound
	}
	return d, err
}

// shortcut: List returns at most 500 rows, no cursor. Add paging when a fleet outgrows it.
func (s *Store) List(ctx context.Context, fleet string, status device.Status) ([]device.Device, error) {
	rows, err := s.pool.Query(ctx,
		"select "+cols+" from devices where fleet_id=$1 and ($2 = '' or status=$2) order by id limit 500",
		fleet, string(status))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []device.Device{}
	for rows.Next() {
		d, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Update writes the mutable columns and returns the stored row.
func (s *Store) Update(ctx context.Context, d device.Device) (device.Device, error) {
	row := s.pool.QueryRow(ctx,
		"update devices set status=$3, battery=$4, x=$5, y=$6, error=$7, updated_at=$8 where fleet_id=$1 and id=$2 returning "+cols,
		d.FleetID, d.ID, string(d.State.Status), d.State.Battery,
		d.State.Position.X, d.State.Position.Y, d.State.Error, d.UpdatedAt)
	out, err := scan(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return device.Device{}, device.ErrNotFound
	}
	return out, err
}

type scanner interface {
	Scan(dest ...any) error
}

func scan(r scanner) (device.Device, error) {
	var d device.Device
	var status string
	err := r.Scan(&d.FleetID, &d.ID, &d.Name, &d.Kind, &status, &d.State.Battery,
		&d.State.Position.X, &d.State.Position.Y, &d.State.Error, &d.CreatedAt, &d.UpdatedAt)
	d.State.Status = device.Status(status)
	return d, err
}
