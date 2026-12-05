package itest

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/yansigit/platform-labs/agent-control-plane/internal/compliance"
	"github.com/yansigit/platform-labs/agent-control-plane/internal/store"
)

func verifyChain(t *testing.T, tn uuid.UUID) error {
	t.Helper()
	es, err := E.Store.AuditPage(ctx(t), tn, 0, 10000)
	if err != nil {
		t.Fatal(err)
	}
	var v compliance.Verifier
	for _, e := range es {
		if err := v.Next(e); err != nil {
			return err
		}
	}
	return nil
}

// TestAuditAppendOnlyAndTamperEvident: the app role cannot UPDATE or
// DELETE audit rows, the trigger rejects it even for the platform role,
// and a row altered behind the triggers' back fails chain verification.
func TestAuditAppendOnlyAndTamperEvident(t *testing.T) {
	tn, _ := newTenant(t, 30, "enforce")
	for i := 0; i < 5; i++ {
		if _, err := E.Store.CreatePolicy(ctx(t), tn.ID, store.Actor{Name: "op", Role: "operator"}, "*", json.RawMessage(`{"heartbeat_interval_s":10}`)); err != nil {
			t.Fatal(err)
		}
	}
	if err := verifyChain(t, tn.ID); err != nil {
		t.Fatalf("fresh chain: %v", err)
	}
	c := ctx(t)
	if _, err := E.DB.App.Exec(c, `UPDATE audit_log SET actor = 'x'`); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("app UPDATE: %v", err)
	}
	if _, err := E.DB.App.Exec(c, `DELETE FROM audit_log`); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("app DELETE: %v", err)
	}
	if _, err := E.DB.Platform.Exec(c, `UPDATE audit_log SET actor = 'x' WHERE tenant_id = $1`, tn.ID); err == nil || !strings.Contains(err.Error(), "append-only") {
		t.Fatalf("platform UPDATE: %v", err)
	}
	if _, err := E.DB.Platform.Exec(c, `DELETE FROM audit_log WHERE tenant_id = $1`, tn.ID); err == nil || !strings.Contains(err.Error(), "append-only") {
		t.Fatalf("platform DELETE outside erasure: %v", err)
	}
	// Superuser bypasses triggers (session_replication_role) and edits a row.
	tx, err := E.Super.Begin(c)
	if err != nil {
		t.Fatal(err)
	}
	tx.Exec(c, `SET LOCAL session_replication_role = replica`)
	if _, err := tx.Exec(c, `UPDATE audit_log SET detail = '{"version":999}' WHERE id = (SELECT id FROM audit_log WHERE tenant_id = $1 ORDER BY id OFFSET 3 LIMIT 1)`, tn.ID); err != nil {
		t.Fatal(err)
	}
	tx.Commit(c)
	err = verifyChain(t, tn.ID)
	if err == nil || !strings.Contains(err.Error(), "hash mismatch") {
		t.Fatalf("tampered row not detected: %v", err)
	}
	t.Logf("tamper detected: %v", err)
}

// TestRetentionPurgeEvidence: rows past each tenant's window are
// deleted, whole partitions past the longest window are dropped, and
// every step leaves an evidence record with counts and the rule.
func TestRetentionPurgeEvidence(t *testing.T) {
	short, _ := newTenant(t, 7, "enforce")
	long, _ := newTenant(t, 30, "enforce")
	now := time.Now()
	agent := uuid.New()
	rows := func(days ...int) []store.TelemetryRow {
		var out []store.TelemetryRow
		for i, d := range days {
			out = append(out, store.TelemetryRow{AgentID: agent, TS: now.Add(-time.Duration(d)*24*time.Hour + time.Hour), Seq: int64(i), Kind: "m"})
		}
		return out
	}
	E.Store.InsertTelemetry(ctx(t), short.ID, rows(1, 2, 10, 12, 20))
	E.Store.InsertTelemetry(ctx(t), long.ID, rows(1, 10, 20))
	// Rows older than every window (other tenants' retention may be
	// 30 days in this database): put them 40 days back.
	E.Store.InsertTelemetry(ctx(t), long.ID, rows(40, 41))
	es, err := E.Store.PurgeRetention(ctx(t), "itest", now)
	if err != nil {
		t.Fatal(err)
	}
	var shortEv, dropEv *store.Evidence
	for i := range es {
		if es[i].TenantID != nil && *es[i].TenantID == short.ID {
			shortEv = &es[i]
		}
		if es[i].TenantID == nil {
			dropEv = &es[i]
		}
	}
	if shortEv == nil || dropEv == nil {
		t.Fatalf("evidence records missing: %+v", es)
	}
	var removed struct {
		Rows map[string]int64 `json:"rows"`
	}
	json.Unmarshal(shortEv.Removed, &removed)
	if removed.Rows["telemetry_events"] != 3 {
		t.Fatalf("short tenant removed %d telemetry rows, want 3 (10,12,20 days): %s", removed.Rows["telemetry_events"], shortEv.Removed)
	}
	if !strings.Contains(string(shortEv.Rule), `"retention_days":7`) {
		t.Fatalf("rule not recorded: %s", shortEv.Rule)
	}
	var drop struct {
		Partitions []struct {
			Name string `json:"partition"`
			Rows int64  `json:"rows"`
		} `json:"partitions"`
	}
	json.Unmarshal(dropEv.Removed, &drop)
	if len(drop.Partitions) == 0 {
		t.Fatalf("no partitions dropped: %s", dropEv.Removed)
	}
	pts, _ := E.Store.AgentTelemetry(ctx(t), long.ID, agent, 24*60, 100)
	if len(pts) != 3 {
		t.Fatalf("long tenant kept %d rows, want 3", len(pts))
	}
	t.Logf("short-tenant evidence: rule=%s removed=%s", shortEv.Rule, shortEv.Removed)
	t.Logf("partition-drop evidence: %d partitions", len(drop.Partitions))
}

// TestTenantErasureEvidence: erasure removes every row of the tenant
// (audit log included, only inside the erasure transaction), leaves the
// other tenant untouched, and writes an evidence record that survives.
func TestTenantErasureEvidence(t *testing.T) {
	a, b, _, _ := twoTenants(t)
	ev, err := E.Svc.EraseTenant(ctx(t), a.ID, "itest", "offboarding test")
	if err != nil {
		t.Fatal(err)
	}
	var removed struct {
		Rows map[string]int64 `json:"rows"`
		Head string           `json:"audit_chain_head_sha256"`
	}
	json.Unmarshal(ev.Removed, &removed)
	if removed.Rows["agents"] != 1 || removed.Rows["telemetry_events"] != 1 || removed.Rows["audit_log"] < 3 || removed.Rows["tenants"] != 1 || len(removed.Head) != 64 {
		t.Fatalf("erasure evidence: %s", ev.Removed)
	}
	var left int
	E.Super.QueryRow(ctx(t), `SELECT (SELECT count(*) FROM agents WHERE tenant_id=$1)+(SELECT count(*) FROM audit_log WHERE tenant_id=$1)+
		(SELECT count(*) FROM telemetry_events WHERE tenant_id=$1)+(SELECT count(*) FROM tenants WHERE id=$1)`, a.ID).Scan(&left)
	if left != 0 {
		t.Fatalf("%d rows left", left)
	}
	if _, err := E.Store.Tenant(ctx(t), b.ID); err != nil {
		t.Fatalf("other tenant affected: %v", err)
	}
	if err := verifyChain(t, b.ID); err != nil {
		t.Fatalf("other tenant's chain: %v", err)
	}
	all, _ := E.Store.EvidenceList(ctx(t), &a.ID, 10)
	if len(all) != 1 || all[0].Kind != "tenant_erasure" {
		t.Fatalf("evidence not retrievable after erasure: %+v", all)
	}
	t.Logf("erasure evidence: %s", ev.Removed)
}
