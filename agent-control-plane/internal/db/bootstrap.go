package db

import (
	"context"
	"fmt"
	"net/url"
	"regexp"

	"github.com/jackc/pgx/v5"
)

// Role names (fixed; RLS policies and triggers refer to them).
const (
	RoleOwner      = "acp_owner"
	RoleApp        = "acp_app"
	RolePlatform   = "acp_platform"
	RoleReplicator = "acp_replicator"
)

var safeSecret = regexp.MustCompile(`^[A-Za-z0-9]{16,128}$`)

// BootstrapPasswords for the project roles (generated, never in git).
type BootstrapPasswords struct {
	Owner, App, Platform, Replicator string
}

// Bootstrap creates (or re-keys) the project roles and database on the
// shared PostgreSQL using the shared-services admin DSN. Idempotent.
//
//	acp_owner      owns the database and every object; runs migrations
//	acp_app        NOBYPASSRLS application role (row-level security applies)
//	acp_platform   BYPASSRLS, platform jobs only (tenant lifecycle, retention, erasure)
//	acp_replicator REPLICATION, for the streaming replica
func Bootstrap(ctx context.Context, adminDSN, dbName string, pw BootstrapPasswords) error {
	for _, p := range []string{pw.Owner, pw.App, pw.Platform, pw.Replicator} {
		if !safeSecret.MatchString(p) {
			return fmt.Errorf("bootstrap: passwords must be 16-128 alphanumeric characters")
		}
	}
	if !regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`).MatchString(dbName) {
		return fmt.Errorf("bootstrap: invalid database name")
	}
	conn, err := pgx.Connect(ctx, adminDSN)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	roles := []struct{ name, attrs, pw string }{
		{RoleOwner, "LOGIN NOSUPERUSER NOCREATEROLE NOCREATEDB NOBYPASSRLS", pw.Owner},
		{RoleApp, "LOGIN NOSUPERUSER NOCREATEROLE NOCREATEDB NOBYPASSRLS CONNECTION LIMIT 200", pw.App},
		{RolePlatform, "LOGIN NOSUPERUSER NOCREATEROLE NOCREATEDB BYPASSRLS CONNECTION LIMIT 50", pw.Platform},
		{RoleReplicator, "LOGIN REPLICATION NOSUPERUSER NOCREATEROLE NOCREATEDB CONNECTION LIMIT 5", pw.Replicator},
	}
	for _, r := range roles {
		var exists bool
		if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1)`, r.name).Scan(&exists); err != nil {
			return err
		}
		verb := "CREATE"
		if exists {
			verb = "ALTER"
		}
		if _, err := conn.Exec(ctx, fmt.Sprintf(`%s ROLE %s %s PASSWORD '%s'`, verb, r.name, r.attrs, r.pw)); err != nil {
			return fmt.Errorf("role %s: %w", r.name, err)
		}
	}
	var exists bool
	if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, dbName).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		if _, err := conn.Exec(ctx, fmt.Sprintf(`CREATE DATABASE %s OWNER %s`, dbName, RoleOwner)); err != nil {
			return err
		}
	}
	if _, err := conn.Exec(ctx, fmt.Sprintf(`REVOKE ALL ON DATABASE %s FROM PUBLIC; GRANT CONNECT ON DATABASE %s TO %s, %s`,
		dbName, dbName, RoleApp, RolePlatform)); err != nil {
		return err
	}
	// Inside the project database: nobody but the owner creates objects.
	u, err := url.Parse(adminDSN)
	if err != nil {
		return err
	}
	u.Path = "/" + dbName
	c2, err := pgx.Connect(ctx, u.String())
	if err != nil {
		return err
	}
	defer c2.Close(ctx)
	_, err = c2.Exec(ctx, fmt.Sprintf(`ALTER SCHEMA public OWNER TO %s; REVOKE CREATE ON SCHEMA public FROM PUBLIC`, RoleOwner))
	return err
}
