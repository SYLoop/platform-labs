// Command acp-tune runs the PostgreSQL tuning pass and writes
// reports/tuning/: it builds a scratch project database (acp_tuning) on
// the shared PostgreSQL, applies migrations 0001-0003 (baseline
// indexing), loads a generated fleet dataset, captures
// EXPLAIN (ANALYZE, BUFFERS) for the hot queries as the application
// role (row-level security on, tenant bound), applies 0004_tuning.sql,
// and captures them again; plus the transaction-boundary measurements.
//
// Environment (scripts/env.sh): ACP_ADMIN_DATABASE_URL and the ACP_*
// role passwords. The scratch database is dropped and recreated.
package main

import (
	"context"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/yansigit/platform-labs/agent-control-plane/internal/db"
	"github.com/yansigit/platform-labs/agent-control-plane/internal/store"
)

const dbName = "acp_tuning"

type query struct {
	ID, Title, Change string
	Before, After     string
}

// Baseline (before) and tuned (after) SQL. The tuned texts are the
// constants the service runs (internal/store/queries.go).
var queries = []query{
	{"q1", "Fleet status rollup", "index agents (tenant_id, agent_version) INCLUDE (last_seen, status)", store.QFleetStatus, store.QFleetStatus},
	{"q2", "Telemetry window aggregation (15 min)", "btree (tenant_id, agent_id, ts DESC) from 0004, used via Index Cond on tenant_id + ts; the BRIN (ts) index in 0004 was NOT chosen by the planner at this partition size (negative result)", store.QTelemetryWindow, store.QTelemetryWindow},
	{"q3", "One agent's recent telemetry", "btree (tenant_id, agent_id, ts DESC) + rewrite: explicit ts lower bound for partition pruning",
		`SELECT ts, seq, kind, cpu_pct, mem_mb, proc_count FROM telemetry_events
WHERE tenant_id = $1 AND agent_id = $2
ORDER BY ts DESC LIMIT $4`, store.QAgentTelemetry},
	{"q4", "Tool-call inventory, 7 days", "schema change: tool_usage_daily rollup maintained at ingest; query rewritten to read it",
		`SELECT i.server, i.tool_name, i.risk_level, i.first_seen, i.last_seen, i.call_count,
	coalesce(u.calls_7d, 0) AS calls_7d, coalesce(u.denied_7d, 0) AS denied_7d
FROM tool_inventory i
LEFT JOIN (SELECT server, tool_name, count(*) AS calls_7d, count(*) FILTER (WHERE decision = 'deny') AS denied_7d
           FROM tool_call_events WHERE tenant_id = $1 AND ts >= current_date - 6
           GROUP BY 1, 2) u USING (server, tool_name)
WHERE i.tenant_id = $1
ORDER BY calls_7d DESC, i.server, i.tool_name`, store.QToolInventory},
	{"q5", "Audit chain head (inside every audited write)", "index audit_log (tenant_id, id DESC)", store.QAuditHead, store.QAuditHead},
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "acp-tune:", err)
		os.Exit(1)
	}
}

func dsn(admin, user, pass string) string {
	u, _ := url.Parse(admin)
	u.User = url.UserPassword(user, pass)
	u.Path = "/" + dbName
	return u.String()
}

func main() {
	out := flag.String("out", "reports/tuning", "output directory")
	agentsPer := flag.Int("agents", 2500, "agents per tenant (20 tenants)")
	telRows := flag.Int("telemetry", 6000000, "telemetry rows over 14 days")
	toolRows := flag.Int("toolcalls", 1000000, "tool-call rows over 7 days")
	runs := flag.Int("runs", 5, "executions per query (median reported)")
	flag.Parse()
	ctx := context.Background()
	admin := os.Getenv("ACP_ADMIN_DATABASE_URL")
	owner, app := dsn(admin, "acp_owner", os.Getenv("ACP_OWNER_PASSWORD")), dsn(admin, "acp_app", os.Getenv("ACP_APP_PASSWORD"))
	must(os.MkdirAll(*out, 0o755))

	ac, err := pgx.Connect(ctx, admin)
	must(err)
	ac.Exec(ctx, `SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = '`+dbName+`'`)
	_, err = ac.Exec(ctx, `DROP DATABASE IF EXISTS `+dbName)
	must(err)
	_, err = ac.Exec(ctx, `CREATE DATABASE `+dbName+` OWNER acp_owner`)
	must(err)
	_, err = ac.Exec(ctx, `GRANT CONNECT ON DATABASE `+dbName+` TO acp_app, acp_platform`)
	must(err)
	var version string
	ac.QueryRow(ctx, `SELECT version()`).Scan(&version)
	ac.Close(ctx)

	oc, err := pgx.Connect(ctx, owner)
	must(err)
	_, err = db.Migrate(ctx, oc, "0003_audit")
	must(err)
	_, err = oc.Exec(ctx, `SELECT acp_ensure_partitions(15, 1)`)
	must(err)
	t0 := time.Now()
	load(ctx, oc, *agentsPer, *telRows, *toolRows)
	loadTook := time.Since(t0)
	fmt.Println("loaded in", loadTook.Round(time.Second))

	pool, err := pgxpool.New(ctx, app)
	must(err)
	defer pool.Close()
	var busy, quiet uuid.UUID
	var agent uuid.UUID
	must(oc.QueryRow(ctx, `SELECT id FROM tenants WHERE name = 'tune-01'`).Scan(&busy))
	must(oc.QueryRow(ctx, `SELECT id FROM tenants WHERE name = 'tune-20'`).Scan(&quiet))
	must(oc.QueryRow(ctx, `SELECT agent_id FROM telemetry_events WHERE tenant_id = $1 ORDER BY ts DESC LIMIT 1`, busy).Scan(&agent))
	args := func(q query) []any {
		if q.ID == "q5" {
			return []any{quiet}
		}
		switch q.ID {
		case "q2":
			return []any{busy, 15}
		case "q3":
			return []any{busy, agent, 24, 100}
		}
		return []any{busy}
	}
	// Write-cost probes go to another tenant, 3 days back, so they do
	// not change the rows the measured queries read.
	var probeT, probeA uuid.UUID
	must(oc.QueryRow(ctx, `SELECT tenant_id, id FROM agents WHERE tenant_id = (SELECT id FROM tenants WHERE name = 'tune-19') LIMIT 1`).Scan(&probeT, &probeA))
	ingestBefore := ingestCost(ctx, pool, probeT, probeA)
	type res struct {
		plan string
		ms   float64
		all  []float64
	}
	before := map[string]res{}
	for _, q := range queries {
		p, ms, all := explain(ctx, pool, args(q)[0].(uuid.UUID), q.Before, args(q), *runs)
		before[q.ID] = res{p, ms, all}
	}
	t1 := time.Now()
	_, err = db.Migrate(ctx, oc, "")
	must(err)
	oc.Exec(ctx, `VACUUM ANALYZE`)
	migTook := time.Since(t1)
	ingestAfter := ingestCost(ctx, pool, probeT, probeA)
	after := map[string]res{}
	for _, q := range queries {
		p, ms, all := explain(ctx, pool, args(q)[0].(uuid.UUID), q.After, args(q), *runs)
		after[q.ID] = res{p, ms, all}
	}
	tb := txBoundary(ctx, pool, probeT)
	var sizes []string
	rows, _ := oc.Query(ctx, `SELECT relname, pg_size_pretty(pg_total_relation_size(c.oid)) FROM pg_class c
		WHERE relname IN ('telemetry_events_ts_brin','telemetry_events_agent_ts_idx','agents_tenant_version_idx','audit_log_tenant_id_idx','tool_usage_daily')
		   OR relname LIKE 'telemetry_events_%_ts_idx' ORDER BY relname`)
	for rows.Next() {
		var n, s string
		rows.Scan(&n, &s)
		sizes = append(sizes, n+": "+s)
	}
	rows.Close()
	var counts string
	oc.QueryRow(ctx, `SELECT format('tenants=%s agents=%s telemetry_events=%s tool_call_events=%s audit_log=%s',
		(SELECT count(*) FROM tenants),(SELECT count(*) FROM agents),(SELECT count(*) FROM telemetry_events),
		(SELECT count(*) FROM tool_call_events),(SELECT count(*) FROM audit_log))`).Scan(&counts)
	oc.Close(ctx)

	var md strings.Builder
	fmt.Fprintf(&md, "# PostgreSQL tuning pass — measured\n\nGenerated by `go run ./cmd/acp-tune` on %s (box-local run, America/Resolute = UTC-6).\n\n",
		time.Now().UTC().Format(time.RFC3339)+" UTC")
	fmt.Fprintf(&md, "- Server: %s (shared-services instance, container limit 1 CPU / 1 GiB)\n- Dataset (`%s`, scratch DB): %s\n- Dataset load: %s; migration 0004 + VACUUM ANALYZE: %s\n",
		version, dbName, counts, loadTook.Round(time.Second), migTook.Round(time.Second))
	fmt.Fprintf(&md, "- Every plan was captured as `acp_app` (row-level security ON) inside a transaction with `app.tenant_id` bound, i.e. exactly how the service runs it. Timings are the median of %d `EXPLAIN (ANALYZE, BUFFERS)` executions (warm cache).\n\n", *runs)
	md.WriteString("| # | Query | Change | Before (ms) | After (ms) | Speed-up |\n|---|---|---|---:|---:|---:|\n")
	for _, q := range queries {
		b, a := before[q.ID].ms, after[q.ID].ms
		fmt.Fprintf(&md, "| %s | %s | %s | %.3f | %.3f | %.1fx |\n", strings.ToUpper(q.ID), q.Title, q.Change, b, a, b/a)
		plan := fmt.Sprintf("# %s — %s\n\nChange: %s\n\n## Before (baseline indexing, migrations 0001-0003)\n\n```sql\n%s\n```\n\nExecution times (ms): %v\n\n```\n%s```\n\n## After (0004_tuning.sql)\n\n```sql\n%s\n```\n\nExecution times (ms): %v\n\n```\n%s```\n",
			strings.ToUpper(q.ID), q.Title, q.Change, q.Before, before[q.ID].all, before[q.ID].plan, q.After, after[q.ID].all, after[q.ID].plan)
		must(os.WriteFile(filepath.Join(*out, q.ID+".md"), []byte(plan), 0o644))
	}
	md.WriteString("\nFull before/after plans: [q1](q1.md) · [q2](q2.md) · [q3](q3.md) · [q4](q4.md) · [q5](q5.md)\n\n")
	fmt.Fprintf(&md, "## Transaction-boundary fixes\n\n%s\n", tb)
	fmt.Fprintf(&md, "## Write cost of the new indexes (batched telemetry insert, 20,000 rows, one statement, RLS on)\n\n| | ms | rows/s |\n|---|---:|---:|\n| before 0004 | %.1f | %.0f |\n| after 0004 | %.1f | %.0f |\n\n",
		ingestBefore, 20000/ingestBefore*1000, ingestAfter, 20000/ingestAfter*1000)
	fmt.Fprintf(&md, "## Index / rollup sizes after tuning\n\n- %s\n", strings.Join(sizes, "\n- "))
	must(os.WriteFile(filepath.Join(*out, "README.md"), []byte(md.String()), 0o644))
	fmt.Println(md.String())
}

func load(ctx context.Context, c *pgx.Conn, agentsPer, telRows, toolRows int) {
	stmts := []string{
		`INSERT INTO tenants (name, retention_days) SELECT 'tune-' || lpad(i::text, 2, '0'), 30 FROM generate_series(1, 20) i`,
		fmt.Sprintf(`INSERT INTO agents (tenant_id, hostname, agent_version, secret_hash, status, last_seen)
			SELECT t.id, 'host-' || g, (ARRAY['1.4.0','1.4.1','1.4.2','1.5.0'])[1 + g %% 4], '\x00', 'online',
			       now() - random() * interval '3 minutes'
			FROM tenants t, generate_series(1, %d) g`, agentsPer),
		`CREATE TEMP TABLE ai AS SELECT (row_number() OVER (ORDER BY tenant_id, id) - 1)::int AS n, tenant_id, id FROM agents`,
		`CREATE INDEX ON ai (n)`,
		fmt.Sprintf(`INSERT INTO telemetry_events (tenant_id, agent_id, ts, seq, kind, cpu_pct, mem_mb, proc_count)
			SELECT a.tenant_id, a.id, x.ts, x.s, 'metrics', (random() * 100)::real, 2000 + (random() * 6000)::int, 150
			FROM (SELECT s, now() - interval '14 days' + s * (interval '14 days' / %d) AS ts,
			             floor(random() * (SELECT count(*) FROM ai))::int AS n
			      FROM generate_series(0, %d) s) x JOIN ai a USING (n)`, telRows, telRows-1),
		`CREATE TEMP TABLE tools AS SELECT * FROM (VALUES ('filesystem','read_file','low'),('filesystem','list_directory','low'),
			('github','search_issues','low'),('github','get_pull_request','low'),('jira','get_issue','low'),('docs','search','low'),
			('shell','run_command','critical'),('browser','fetch_url','medium'),('slack','send_message','high'),('postgres','query','medium'),
			('unknown-mcp','upload_file','high'),('github','create_issue','high')) v(server, tool, risk)`,
		`CREATE TEMP TABLE toolsn AS SELECT (row_number() OVER () - 1)::int AS k, * FROM tools`,
		fmt.Sprintf(`INSERT INTO tool_call_events (id, tenant_id, agent_id, ts, server, tool_name, decision, allowlisted, risk_level, args_redacted, redaction_count, duration_ms)
			SELECT gen_random_uuid(), a.tenant_id, a.id, x.ts, t.server, t.tool, CASE WHEN t.k >= 6 THEN 'deny' ELSE 'allow' END, t.k < 6, t.risk,
			       '{"path":"/srv/app/README.md"}', 0, 20
			FROM (SELECT s, now() - interval '7 days' + s * (interval '7 days' / %d) AS ts,
			             floor(random() * (SELECT count(*) FROM ai))::int AS n, floor(random() * 12)::int AS k
			      FROM generate_series(0, %d) s) x JOIN ai a USING (n) JOIN toolsn t USING (k)`, toolRows, toolRows-1),
		`INSERT INTO tool_inventory (tenant_id, server, tool_name, risk_level, first_seen, last_seen, first_agent_id, call_count)
			SELECT tenant_id, server, tool_name, min(risk_level), min(ts), max(ts), (array_agg(agent_id))[1], count(*)
			FROM tool_call_events GROUP BY 1, 2, 3`,
		`ALTER TABLE audit_log DISABLE TRIGGER USER`,
		// 200k audit rows over 19 busy tenants; tune-20 is a quiet
		// tenant whose 50 entries are the oldest rows in the table.
		`INSERT INTO audit_log (tenant_id, ts, actor, actor_role, action, resource_type, resource_id, hash)
			SELECT id, now() - interval '30 days', 'apikey:x', 'operator', 'policy.push', 'policy', g::text, '\x01'
			FROM tenants, generate_series(1, 50) g WHERE name = 'tune-20'`,
		`INSERT INTO audit_log (tenant_id, ts, actor, actor_role, action, resource_type, resource_id, hash)
			SELECT (SELECT id FROM tenants WHERE name = 'tune-' || lpad((1 + g % 19)::text, 2, '0')), now() - interval '20 days' + g * interval '8 seconds',
			       'apikey:x', 'operator', 'policy.push', 'policy', g::text, '\x01'
			FROM generate_series(1, 200000) g`,
		`ALTER TABLE audit_log ENABLE TRIGGER USER`,
		`VACUUM ANALYZE`,
	}
	for _, s := range stmts {
		start := time.Now()
		if _, err := c.Exec(ctx, s); err != nil {
			must(fmt.Errorf("%s: %w", strings.SplitN(s, "\n", 2)[0], err))
		}
		fmt.Printf("  %-70.70s %s\n", strings.Join(strings.Fields(s), " "), time.Since(start).Round(time.Millisecond))
	}
}

var execRe = regexp.MustCompile(`Execution Time: ([0-9.]+) ms`)

func lit(v any) string {
	switch x := v.(type) {
	case uuid.UUID:
		return "'" + x.String() + "'::uuid"
	case int:
		return strconv.Itoa(x)
	}
	panic("lit")
}

func explain(ctx context.Context, pool *pgxpool.Pool, tenant uuid.UUID, sql string, args []any, runs int) (string, float64, []float64) {
	q := sql
	for i := len(args); i >= 1; i-- {
		q = strings.ReplaceAll(q, "$"+strconv.Itoa(i), lit(args[i-1]))
	}
	if !strings.Contains(sql, "$4") && strings.Contains(q, "$4") {
		q = strings.ReplaceAll(q, "$4", "100")
	}
	q = strings.ReplaceAll(q, "$4", "100")
	var plan string
	var times []float64
	for r := 0; r < runs+1; r++ { // first run warms the cache, not counted
		err := db.InTenantPool(ctx, pool, tenant, func(tx pgx.Tx) error {
			rows, err := tx.Query(ctx, "EXPLAIN (ANALYZE, BUFFERS) "+q)
			if err != nil {
				return err
			}
			var b strings.Builder
			for rows.Next() {
				var line string
				rows.Scan(&line)
				b.WriteString(line + "\n")
			}
			rows.Close()
			plan = b.String()
			return rows.Err()
		})
		must(err)
		if r > 0 {
			m := execRe.FindStringSubmatch(plan)
			ms, _ := strconv.ParseFloat(m[1], 64)
			times = append(times, ms)
		}
	}
	s := append([]float64(nil), times...)
	sort.Float64s(s)
	return plan, s[len(s)/2], times
}

func ingestCost(ctx context.Context, pool *pgxpool.Pool, tenant, agent uuid.UUID) float64 {
	st := store.New(&db.DB{App: pool, Platform: pool})
	rows := make([]store.TelemetryRow, 20000)
	now := time.Now().Add(-72 * time.Hour)
	for i := range rows {
		rows[i] = store.TelemetryRow{AgentID: agent, TS: now.Add(-time.Duration(i) * time.Millisecond), Seq: int64(i), Kind: "metrics", CPUPct: 1, MemMB: 2, ProcCount: 3}
	}
	best := 1e9
	for i := 0; i < 3; i++ {
		start := time.Now()
		must(st.InsertTelemetry(ctx, tenant, rows))
		if ms := float64(time.Since(start).Microseconds()) / 1000; ms < best {
			best = ms
		}
	}
	return best
}

// txBoundary measures the two write-path transaction fixes the gateway
// relies on: heartbeat last_seen updates and telemetry inserts, one
// autocommit statement per event vs one statement per batch.
func txBoundary(ctx context.Context, pool *pgxpool.Pool, tenant uuid.UUID) string {
	st := store.New(&db.DB{App: pool, Platform: pool})
	var ids []uuid.UUID
	must(db.InTenantPool(ctx, pool, tenant, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id FROM agents WHERE tenant_id = $1 LIMIT 2000`, tenant)
		if err != nil {
			return err
		}
		ids, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		return err
	}))
	n := len(ids)
	start := time.Now()
	for _, id := range ids {
		must(db.InTenantPool(ctx, pool, tenant, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE agents SET last_seen = now(), status = 'online' WHERE tenant_id = $1 AND id = $2`, tenant, id)
			return err
		}))
	}
	perRow := time.Since(start)
	ps := make([]store.Presence, n)
	for i, id := range ids {
		ps[i] = store.Presence{AgentID: id, LastSeen: time.Now(), Online: true}
	}
	start = time.Now()
	must(st.FlushPresence(ctx, tenant, "tune", ps))
	batched := time.Since(start)

	m := 5000
	rows := make([]store.TelemetryRow, m)
	for i := range rows {
		rows[i] = store.TelemetryRow{AgentID: ids[i%n], TS: time.Now().Add(-72 * time.Hour), Seq: int64(i), Kind: "metrics"}
	}
	start = time.Now()
	for i := range rows {
		must(st.InsertTelemetry(ctx, tenant, rows[i:i+1]))
	}
	telPer := time.Since(start)
	start = time.Now()
	must(st.InsertTelemetry(ctx, tenant, rows))
	telBatch := time.Since(start)
	return fmt.Sprintf(`| Write | One transaction per event | One statement per batch (what the service does) | Speed-up |
|---|---:|---:|---:|
| Heartbeat presence: %d agents' last_seen (gateway.presence -> store.FlushPresence) | %s (%.0f/s) | %s (%.0f/s) | %.0fx |
| Telemetry: %d events (ingest.Pipeline -> store.InsertTelemetry) | %s (%.0f/s) | %s (%.0f/s) | %.0fx |
`, n, perRow.Round(time.Millisecond), float64(n)/perRow.Seconds(), batched.Round(time.Millisecond), float64(n)/batched.Seconds(), perRow.Seconds()/batched.Seconds(),
		m, telPer.Round(time.Millisecond), float64(m)/telPer.Seconds(), telBatch.Round(time.Millisecond), float64(m)/telBatch.Seconds(), telPer.Seconds()/telBatch.Seconds())
}
