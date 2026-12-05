package itest

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/yansigit/platform-labs/agent-control-plane/internal/auth"
	"github.com/yansigit/platform-labs/agent-control-plane/internal/db"
	"github.com/yansigit/platform-labs/agent-control-plane/internal/store"
)

// twoTenants: A and B, each with one enrolled agent and telemetry.
func twoTenants(t *testing.T) (a, b store.Tenant, agentA, agentB uuid.UUID) {
	t.Helper()
	a, _ = newTenant(t, 30, "enforce")
	b, _ = newTenant(t, 30, "enforce")
	enroll := func(tn store.Tenant) uuid.UUID {
		tok, _ := auth.Parse(enrollToken(t, tn.ID, 1), auth.KindEnrollment)
		id, _, err := E.Store.Enroll(ctx(t), tn.ID, tok.ID, func(h []byte) bool { return auth.Verify(tok.Secret, h) },
			"host-"+tn.Name, "linux", "1.0.0", auth.Hash(auth.NewSecret()))
		if err != nil {
			t.Fatal(err)
		}
		if err := E.Store.InsertTelemetry(ctx(t), tn.ID, []store.TelemetryRow{{AgentID: id, TS: time.Now(), Seq: 1, Kind: "metrics", CPUPct: 1}}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	return a, b, enroll(a), enroll(b)
}

// TestCrossTenantAccessDenied_RepositoryLayer: every repository read
// that names another tenant's resource comes back not-found/empty.
func TestCrossTenantAccessDenied_RepositoryLayer(t *testing.T) {
	a, b, _, agentB := twoTenants(t)
	if _, err := E.Store.GetAgent(ctx(t), a.ID, agentB); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("tenant A read tenant B's agent: err=%v", err)
	}
	if _, err := E.Store.AgentAuth(ctx(t), a.ID, agentB); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("tenant A authenticated tenant B's agent: err=%v", err)
	}
	pts, err := E.Store.AgentTelemetry(ctx(t), a.ID, agentB, 24, 100)
	if err != nil || len(pts) != 0 {
		t.Fatalf("tenant A read %d of tenant B's telemetry points (err %v)", len(pts), err)
	}
	as, _ := E.Store.ListAgents(ctx(t), a.ID, "", 100)
	for _, ag := range as {
		if ag.ID == agentB {
			t.Fatal("tenant B's agent listed for tenant A")
		}
	}
	if _, err := E.Store.Tenant(ctx(t), b.ID); err != nil {
		t.Fatal(err)
	}
}

// TestCrossTenantAccessDenied_RowLevelSecurity: the database itself
// refuses, even for SQL that forgets the tenant predicate.
func TestCrossTenantAccessDenied_RowLevelSecurity(t *testing.T) {
	a, b, agentA, agentB := twoTenants(t)
	c := ctx(t)
	err := db.InTenantPool(c, E.DB.App, a.ID, func(tx pgx.Tx) error {
		// 1. No WHERE clause at all: only tenant A's rows are visible.
		for _, tbl := range []string{"agents", "telemetry_events", "audit_log", "policies", "api_keys"} {
			var foreign int
			if err := tx.QueryRow(c, fmt.Sprintf(`SELECT count(*) FROM %s WHERE tenant_id <> $1`, tbl), a.ID).Scan(&foreign); err != nil {
				return err
			}
			if foreign != 0 {
				return fmt.Errorf("%s: %d foreign rows visible", tbl, foreign)
			}
		}
		var n int
		if err := tx.QueryRow(c, `SELECT count(*) FROM agents WHERE id = $1`, agentB).Scan(&n); err != nil || n != 0 {
			return fmt.Errorf("explicit read of B's agent returned %d (err %v)", n, err)
		}
		if err := tx.QueryRow(c, `SELECT count(*) FROM tenants`).Scan(&n); err != nil || n != 1 {
			return fmt.Errorf("tenants visible: %d (err %v)", n, err)
		}
		// 2. UPDATE of B's row affects nothing.
		ct, err := tx.Exec(c, `UPDATE agents SET hostname = 'pwned' WHERE id = $1`, agentB)
		if err != nil || ct.RowsAffected() != 0 {
			return fmt.Errorf("update of B's agent affected %d (err %v)", ct.RowsAffected(), err)
		}
		_ = agentA
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// 3. Writing a row for B while scoped to A violates the policy.
	err = db.InTenantPool(c, E.DB.App, a.ID, func(tx pgx.Tx) error {
		_, err := tx.Exec(c, `INSERT INTO telemetry_events (tenant_id, agent_id, ts, seq, kind, cpu_pct, mem_mb, proc_count)
			VALUES ($1, $2, now(), 1, 'x', 0, 0, 0)`, b.ID, agentB)
		return err
	})
	var pe *pgconn.PgError
	if !errors.As(err, &pe) || pe.Code != "42501" {
		t.Fatalf("cross-tenant INSERT: want RLS violation 42501, got %v", err)
	}
	// 4. No tenant bound: fail closed, nothing visible.
	var n int
	if err := E.DB.App.QueryRow(c, `SELECT count(*) FROM agents`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("unscoped session saw %d agents (err %v)", n, err)
	}
	// 5. Partitions are not directly reachable by the app role.
	part := "telemetry_events_" + time.Now().UTC().Format("20060102")
	_, err = E.DB.App.Exec(c, fmt.Sprintf(`SELECT 1 FROM %s LIMIT 1`, part))
	if !errors.As(err, &pe) || pe.Code != "42501" {
		t.Fatalf("direct partition read: want permission denied, got %v", err)
	}
	// 6. The app role cannot switch off RLS or become another role.
	_, err = E.DB.App.Exec(c, `ALTER TABLE agents DISABLE ROW LEVEL SECURITY`)
	if err == nil {
		t.Fatal("app role disabled RLS")
	}
	_, err = E.DB.App.Exec(c, `SET ROLE acp_platform`)
	if err == nil {
		t.Fatal("app role assumed acp_platform")
	}
}

// TestRLSFlagsOnEveryTenantTable: every table with a tenant_id column
// has RLS enabled and a policy (guards against a new table shipping
// without one).
func TestRLSFlagsOnEveryTenantTable(t *testing.T) {
	rows, err := E.Super.Query(ctx(t), `SELECT c.relname, c.relrowsecurity, (SELECT count(*) FROM pg_policy p WHERE p.polrelid = c.oid)
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'public' AND c.relkind IN ('r', 'p') AND NOT c.relispartition
		  AND EXISTS (SELECT 1 FROM pg_attribute a WHERE a.attrelid = c.oid AND a.attname = 'tenant_id')
		  AND c.relname <> 'data_control_evidence'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var name string
		var rls bool
		var pols int
		_ = rows.Scan(&name, &rls, &pols)
		n++
		if !rls || pols == 0 {
			t.Errorf("%s: rls=%v policies=%d", name, rls, pols)
		}
	}
	if n < 12 {
		t.Fatalf("only %d tenant tables found", n)
	}
}
