package store

import (
	"context"
	"encoding/json"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// TelemetryRow is one telemetry event to store.
type TelemetryRow struct {
	AgentID   uuid.UUID
	TS        time.Time
	Seq       int64
	Kind      string
	CPUPct    float32
	MemMB     int32
	ProcCount int32
	Payload   json.RawMessage
}

// InsertTelemetry writes a batch for one tenant with a single
// INSERT ... SELECT FROM unnest (COPY FROM is not available on tables
// with row-level security; one multi-row statement per batch is the
// closest equivalent).
func (s *Store) InsertTelemetry(ctx context.Context, t uuid.UUID, rows []TelemetryRow) error {
	n := len(rows)
	agents := make([]uuid.UUID, n)
	ts := make([]time.Time, n)
	seq := make([]int64, n)
	kind := make([]string, n)
	cpu := make([]float32, n)
	mem := make([]int32, n)
	procs := make([]int32, n)
	payload := make([]*string, n)
	for i, r := range rows {
		agents[i], ts[i], seq[i], kind[i], cpu[i], mem[i], procs[i] = r.AgentID, r.TS, r.Seq, r.Kind, r.CPUPct, r.MemMB, r.ProcCount
		if len(r.Payload) > 0 {
			p := string(r.Payload)
			payload[i] = &p
		}
	}
	return s.inTenant(ctx, t, "telemetry_insert", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO telemetry_events (tenant_id, agent_id, ts, seq, kind, cpu_pct, mem_mb, proc_count, payload)
			SELECT $1, a, ts, s, k, c, m, p, pl::jsonb
			FROM unnest($2::uuid[], $3::timestamptz[], $4::bigint[], $5::text[], $6::real[], $7::int[], $8::int[], $9::text[])
			  AS v(a, ts, s, k, c, m, p, pl)`, t, agents, ts, seq, kind, cpu, mem, procs, payload)
		return err
	})
}

// FleetStatusRow is one Q1 row.
type FleetStatusRow struct {
	AgentVersion string `json:"agent_version"`
	Agents       int    `json:"agents"`
	Online       int    `json:"online"`
}

func (s *Store) FleetStatus(ctx context.Context, t uuid.UUID) ([]FleetStatusRow, error) {
	var out []FleetStatusRow
	err := s.inTenant(ctx, t, "q1_fleet_status", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, QFleetStatus, t)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (FleetStatusRow, error) {
			var x FleetStatusRow
			return x, r.Scan(&x.AgentVersion, &x.Agents, &x.Online)
		})
		return err
	})
	return out, err
}

// WindowRow is one Q2 row.
type WindowRow struct {
	Minute   time.Time `json:"minute"`
	Events   int64     `json:"events"`
	AvgCPU   float64   `json:"avg_cpu"`
	MaxMemMB int32     `json:"max_mem_mb"`
	Agents   int64     `json:"agents"`
}

func (s *Store) TelemetryWindow(ctx context.Context, t uuid.UUID, minutes int) ([]WindowRow, error) {
	var out []WindowRow
	err := s.inTenant(ctx, t, "q2_telemetry_window", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, QTelemetryWindow, t, minutes)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (WindowRow, error) {
			var x WindowRow
			return x, r.Scan(&x.Minute, &x.Events, &x.AvgCPU, &x.MaxMemMB, &x.Agents)
		})
		return err
	})
	return out, err
}

// TelemetryPoint is one Q3 row.
type TelemetryPoint struct {
	TS        time.Time `json:"ts"`
	Seq       int64     `json:"seq"`
	Kind      string    `json:"kind"`
	CPUPct    float32   `json:"cpu_pct"`
	MemMB     int32     `json:"mem_mb"`
	ProcCount int32     `json:"proc_count"`
}

func (s *Store) AgentTelemetry(ctx context.Context, t, agent uuid.UUID, hours, limit int) ([]TelemetryPoint, error) {
	var out []TelemetryPoint
	err := s.inTenant(ctx, t, "q3_agent_telemetry", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, QAgentTelemetry, t, agent, hours, limit)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (TelemetryPoint, error) {
			var x TelemetryPoint
			return x, r.Scan(&x.TS, &x.Seq, &x.Kind, &x.CPUPct, &x.MemMB, &x.ProcCount)
		})
		return err
	})
	return out, err
}

// ToolCallRecord is one evaluated tool call ready for storage.
type ToolCallRecord struct {
	ID             uuid.UUID
	AgentID        uuid.UUID
	TS             time.Time
	Server         string
	Tool           string
	Decision       string
	Allowlisted    bool
	Risk           string
	DescHash       string
	ArgsRedacted   json.RawMessage
	ResultRedacted json.RawMessage
	Redactions     []RedactionRecord
	Findings       []FindingRecord
	DurationMs     int
}

type RedactionRecord struct {
	Field    string
	Detector string
	Count    int
}

type FindingRecord struct {
	Kind     string
	Severity string
	Detail   json.RawMessage
}

type invKey struct{ server, tool string }

type findKey struct {
	kind   string
	agent  uuid.UUID
	server string
	tool   string
}

// InsertToolCalls stores a batch of evaluated tool calls for one tenant
// in one transaction: raw (redacted) events, redaction events, the
// inventory and daily rollups, and deduplicated findings. Upserts are
// pre-aggregated and key-sorted so concurrent writers lock rows in the
// same order (no deadlocks).
func (s *Store) InsertToolCalls(ctx context.Context, t uuid.UUID, recs []ToolCallRecord) error {
	type inv struct {
		risk, desc  string
		first, last time.Time
		agent       uuid.UUID
		calls       int64
	}
	type day struct {
		day          time.Time
		server, tool string
	}
	type fnd struct {
		sev         string
		detail      json.RawMessage
		first, last time.Time
		n           int64
	}
	invs := map[invKey]*inv{}
	days := map[day]*[2]int64{}
	finds := map[findKey]*fnd{}

	n := len(recs)
	ids, agents := make([]uuid.UUID, n), make([]uuid.UUID, n)
	ts := make([]time.Time, n)
	server, tool, decision, risk := make([]string, n), make([]string, n), make([]string, n), make([]string, n)
	allow := make([]bool, n)
	args, res := make([]*string, n), make([]*string, n)
	rc, dur := make([]int32, n), make([]int32, n)
	var rTC, rAgent []uuid.UUID
	var rTS []time.Time
	var rField, rDet []string
	var rCount []int32
	for i, r := range recs {
		ids[i], agents[i], ts[i], server[i], tool[i] = r.ID, r.AgentID, r.TS, r.Server, r.Tool
		decision[i], risk[i], allow[i], dur[i] = r.Decision, r.Risk, r.Allowlisted, int32(r.DurationMs)
		if len(r.ArgsRedacted) > 0 {
			a := string(r.ArgsRedacted)
			args[i] = &a
		}
		if len(r.ResultRedacted) > 0 {
			x := string(r.ResultRedacted)
			res[i] = &x
		}
		cnt := 0
		for _, rd := range r.Redactions {
			cnt += rd.Count
			rTC, rAgent, rTS = append(rTC, r.ID), append(rAgent, r.AgentID), append(rTS, r.TS)
			rField, rDet, rCount = append(rField, rd.Field), append(rDet, rd.Detector), append(rCount, int32(rd.Count))
		}
		rc[i] = int32(cnt)

		k := invKey{r.Server, r.Tool}
		if v, ok := invs[k]; ok {
			v.calls++
			if r.TS.After(v.last) {
				v.last = r.TS
			}
			if r.DescHash != "" {
				v.desc = r.DescHash
			}
		} else {
			invs[k] = &inv{risk: r.Risk, desc: r.DescHash, first: r.TS, last: r.TS, agent: r.AgentID, calls: 1}
		}
		dk := day{r.TS.UTC().Truncate(24 * time.Hour), r.Server, r.Tool}
		if days[dk] == nil {
			days[dk] = &[2]int64{}
		}
		days[dk][0]++
		if r.Decision == "deny" {
			days[dk][1]++
		}
		for _, f := range r.Findings {
			fk := findKey{f.Kind, r.AgentID, r.Server, r.Tool}
			if v, ok := finds[fk]; ok {
				v.n++
				v.last = r.TS
				v.detail = f.Detail
				if sevRank(f.Severity) > sevRank(v.sev) {
					v.sev = f.Severity
				}
			} else {
				finds[fk] = &fnd{sev: f.Severity, detail: f.Detail, first: r.TS, last: r.TS, n: 1}
			}
		}
	}

	return s.inTenant(ctx, t, "toolcall_insert", func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO tool_call_events (id, tenant_id, agent_id, ts, server, tool_name, decision,
				allowlisted, risk_level, args_redacted, result_redacted, redaction_count, duration_ms)
			SELECT id, $1, a, ts, s, tn, d, al, rk, ar::jsonb, rr::jsonb, rc, du
			FROM unnest($2::uuid[], $3::uuid[], $4::timestamptz[], $5::text[], $6::text[], $7::text[], $8::bool[], $9::text[],
			            $10::text[], $11::text[], $12::int[], $13::int[]) AS v(id, a, ts, s, tn, d, al, rk, ar, rr, rc, du)`,
			t, ids, agents, ts, server, tool, decision, allow, risk, args, res, rc, dur); err != nil {
			return err
		}
		if len(rTC) > 0 {
			if _, err := tx.Exec(ctx, `INSERT INTO redaction_events (tenant_id, tool_call_id, agent_id, ts, field, detector, match_count)
				SELECT $1, c, a, ts, f, d, n FROM unnest($2::uuid[], $3::uuid[], $4::timestamptz[], $5::text[], $6::text[], $7::int[])
				AS v(c, a, ts, f, d, n)`, t, rTC, rAgent, rTS, rField, rDet, rCount); err != nil {
				return err
			}
		}
		// Inventory upsert, sorted.
		ik := make([]invKey, 0, len(invs))
		for k := range invs {
			ik = append(ik, k)
		}
		sort.Slice(ik, func(i, j int) bool {
			return ik[i].server < ik[j].server || (ik[i].server == ik[j].server && ik[i].tool < ik[j].tool)
		})
		var is, it, ir, idh []string
		var ifs, ils []time.Time
		var ia []uuid.UUID
		var ic []int64
		for _, k := range ik {
			v := invs[k]
			is, it, ir, idh = append(is, k.server), append(it, k.tool), append(ir, v.risk), append(idh, v.desc)
			ifs, ils, ia, ic = append(ifs, v.first), append(ils, v.last), append(ia, v.agent), append(ic, v.calls)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO tool_inventory AS ti (tenant_id, server, tool_name, risk_level, description_hash,
				first_seen, last_seen, first_agent_id, call_count)
			SELECT $1, s, tn, r, dh, f, l, a, c FROM unnest($2::text[], $3::text[], $4::text[], $5::text[], $6::timestamptz[],
				$7::timestamptz[], $8::uuid[], $9::bigint[]) AS v(s, tn, r, dh, f, l, a, c)
			ON CONFLICT (tenant_id, server, tool_name) DO UPDATE SET
				last_seen = greatest(ti.last_seen, EXCLUDED.last_seen),
				call_count = ti.call_count + EXCLUDED.call_count,
				risk_level = EXCLUDED.risk_level,
				description_hash = CASE WHEN EXCLUDED.description_hash <> '' THEN EXCLUDED.description_hash ELSE ti.description_hash END`,
			t, is, it, ir, idh, ifs, ils, ia, ic); err != nil {
			return err
		}
		// Daily rollup (Q4 tuning), sorted.
		dk := make([]day, 0, len(days))
		for k := range days {
			dk = append(dk, k)
		}
		sort.Slice(dk, func(i, j int) bool {
			a, b := dk[i], dk[j]
			if !a.day.Equal(b.day) {
				return a.day.Before(b.day)
			}
			return a.server < b.server || (a.server == b.server && a.tool < b.tool)
		})
		var dd []time.Time
		var ds, dt []string
		var dc, dn []int64
		for _, k := range dk {
			dd, ds, dt = append(dd, k.day), append(ds, k.server), append(dt, k.tool)
			dc, dn = append(dc, days[k][0]), append(dn, days[k][1])
		}
		if _, err := tx.Exec(ctx, `INSERT INTO tool_usage_daily AS u (tenant_id, day, server, tool_name, calls, denied)
			SELECT $1, (d AT TIME ZONE 'UTC')::date, s, tn, c, n FROM unnest($2::timestamptz[], $3::text[], $4::text[], $5::bigint[], $6::bigint[])
			AS v(d, s, tn, c, n)
			ON CONFLICT (tenant_id, day, server, tool_name) DO UPDATE SET calls = u.calls + EXCLUDED.calls, denied = u.denied + EXCLUDED.denied`,
			t, dd, ds, dt, dc, dn); err != nil {
			return err
		}
		if len(finds) == 0 {
			return nil
		}
		fk := make([]findKey, 0, len(finds))
		for k := range finds {
			fk = append(fk, k)
		}
		sort.Slice(fk, func(i, j int) bool {
			a, b := fk[i], fk[j]
			if a.kind != b.kind {
				return a.kind < b.kind
			}
			if a.agent != b.agent {
				return a.agent.String() < b.agent.String()
			}
			if a.server != b.server {
				return a.server < b.server
			}
			return a.tool < b.tool
		})
		var fkind, fsev, fsrv, ftool, fdet []string
		var fag []uuid.UUID
		var ff, fl []time.Time
		var fn []int64
		for _, k := range fk {
			v := finds[k]
			fkind, fsev, fsrv, ftool = append(fkind, k.kind), append(fsev, v.sev), append(fsrv, k.server), append(ftool, k.tool)
			fdet, fag, ff, fl, fn = append(fdet, string(v.detail)), append(fag, k.agent), append(ff, v.first), append(fl, v.last), append(fn, v.n)
		}
		_, err := tx.Exec(ctx, `INSERT INTO governance_findings AS g (tenant_id, kind, severity, agent_id, server, tool_name, detail,
				first_seen, last_seen, occurrences)
			SELECT $1, k, sv, a, s, tn, d::jsonb, f, l, n FROM unnest($2::text[], $3::text[], $4::uuid[], $5::text[], $6::text[],
				$7::text[], $8::timestamptz[], $9::timestamptz[], $10::bigint[]) AS v(k, sv, a, s, tn, d, f, l, n)
			ON CONFLICT (tenant_id, kind, agent_id, server, tool_name) DO UPDATE SET
				last_seen = greatest(g.last_seen, EXCLUDED.last_seen),
				occurrences = g.occurrences + EXCLUDED.occurrences,
				detail = EXCLUDED.detail,
				resolved_at = NULL,
				severity = CASE WHEN array_position(ARRAY['low','medium','high','critical'], EXCLUDED.severity)
				                   > array_position(ARRAY['low','medium','high','critical'], g.severity)
				                THEN EXCLUDED.severity ELSE g.severity END`,
			t, fkind, fsev, fag, fsrv, ftool, fdet, ff, fl, fn)
		return err
	})
}

func sevRank(s string) int {
	switch s {
	case "critical":
		return 3
	case "high":
		return 2
	case "medium":
		return 1
	}
	return 0
}
