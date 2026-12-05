// Command acp-loadtest drives a fleet of simulated agents (in process)
// against two control-plane gateways and writes a measured report:
//
//	ramp -> steady state (ingest throughput, heartbeat health, pprof
//	under load, PgBouncer pools, replication lag) -> half-open freeze ->
//	fleet-wide policy push (propagation) -> gateway restart (drain and
//	reconnect) -> reconnect storm with the Redis cache on vs off.
//
// Secrets come from the environment (scripts/env.sh): ACP_PLATFORM_TOKEN,
// ACP_ADMIN_DATABASE_URL (replication stats), ACP_PLATFORM_PASSWORD
// (PgBouncer SHOW POOLS). Tenant API keys and agent tokens minted for
// the run are kept in -state (outside the repo, mode 0600) so repeat
// runs reuse the enrolled fleet.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/yansigit/platform-labs/agent-control-plane/internal/sim"
)

type tenantState struct {
	ID     string         `json:"id"`
	Name   string         `json:"name"`
	APIKey string         `json:"api_key"`
	Agents []sim.Identity `json:"agents"`
}

type state struct {
	Tenants []tenantState `json:"tenants"`
}

var (
	apiBase   = flag.String("api", "http://172.17.0.1:8081", "API base URL")
	gwList    = flag.String("gateways", "ws://172.17.0.1:8081,ws://172.17.0.1:8082", "gateway base URLs")
	adminList = flag.String("admins", "http://172.17.0.1:9091,http://172.17.0.1:9092", "admin (metrics/pprof) base URLs, same order as -gateways")
	nAgents   = flag.Int("n", 2000, "agents")
	nTenants  = flag.Int("tenants", 10, "tenants")
	ramp      = flag.Duration("ramp", 60*time.Second, "ramp-up time")
	steady    = flag.Duration("steady", 120*time.Second, "steady-state window")
	telEvery  = flag.Duration("telemetry", 5*time.Second, "telemetry interval per agent")
	telBatch  = flag.Int("batch", 5, "telemetry events per frame")
	toolEvery = flag.Duration("toolcalls", 30*time.Second, "tool-call interval per agent")
	freezeN   = flag.Int("freeze", 50, "agents frozen for the half-open phase")
	stormN    = flag.Int("storm", 1000, "agents reconnected at once in each cache storm")
	restart   = flag.String("restart", "sg docker -c 'docker restart -t 40 agent-control-plane-cp-a-1'", "command that restarts gateway 0 gracefully (SIGTERM)")
	pgbAddr   = flag.String("pgbouncer", "172.17.0.1:6432", "PgBouncer host:port for SHOW POOLS")
	stateFile = flag.String("state", filepath.Join(os.Getenv("HOME"), ".config/platform-labs/acp-loadtest-state.json"), "enrolled fleet (secrets; outside the repo)")
	outDir    = flag.String("out", "reports/load", "report directory")
	cpuSecs   = flag.Int("cpu", 30, "CPU profile seconds")
)

var client = &http.Client{Timeout: 60 * time.Second}

func main() {
	flag.Parse()
	log.SetFlags(log.Ltime | log.Lmicroseconds)
	ctx := context.Background()
	must(os.MkdirAll(*outDir, 0o755))
	r := &report{Started: time.Now(), Params: map[string]any{"agents": *nAgents, "tenants": *nTenants, "ramp": ramp.String(),
		"steady": steady.String(), "telemetry_interval": telEvery.String(), "telemetry_batch": *telBatch,
		"toolcall_interval": toolEvery.String(), "gateways": *gwList}}
	st := loadState(ctx)
	r.Params["state_reused"] = st.reused

	gws := strings.Split(*gwList, ",")
	admins := strings.Split(*adminList, ",")
	cfg := &sim.Config{Gateways: gws, Version: "1.4.2", TelemetryInterval: *telEvery, TelemetryBatch: *telBatch,
		ToolCallInterval: *toolEvery, ShadowFraction: 0.1, SecretFraction: 0.02, InjectionFraction: 0.01,
		BackoffBase: 250 * time.Millisecond, BackoffMax: 10 * time.Second}
	stats := sim.NewStats()
	var ids []sim.Identity
	tenantOf := map[string]int{}
	for ti, t := range st.Tenants {
		for _, a := range t.Agents {
			ids = append(ids, a)
			tenantOf[a.AgentID] = ti
		}
	}
	ids = ids[:*nAgents]

	// Agents, each with its own cancel so the storm phase can cycle them.
	type slot struct {
		a      *sim.Agent
		cancel context.CancelFunc
		done   chan struct{}
	}
	slots := make([]*slot, len(ids))
	start := func(i int) {
		c, cancel := context.WithCancel(ctx)
		s := &slot{a: sim.NewAgent(ids[i], cfg, stats, i), cancel: cancel, done: make(chan struct{})}
		slots[i] = s
		go func() { defer close(s.done); s.a.Run(c) }()
	}

	// ---- ramp
	log.Printf("ramp: %d agents over %s", len(ids), *ramp)
	t0 := time.Now()
	for i := range ids {
		start(i)
		time.Sleep(*ramp / time.Duration(len(ids)))
	}
	waitFor(func() bool { return stats.Connected.Load() >= int64(len(ids)) }, 2*time.Minute)
	r.Ramp = map[string]any{"connected": stats.Connected.Load(), "seconds_to_all_connected": secs(time.Since(t0)),
		"connect_ms": stats.ConnectMs.Summary(), "connect_failures": stats.Snapshot().ConnectFailures}
	log.Printf("ramp done: %d connected in %.1fs", stats.Connected.Load(), time.Since(t0).Seconds())

	// ---- steady state
	time.Sleep(10 * time.Second) // let presence/ingest settle
	stats.HeartbeatMs.Reset()
	m0 := scrapeAll(admins)
	snap0 := stats.Snapshot()
	dbRows0 := dbTelemetryCount(ctx)
	ts0 := time.Now()
	var samples []sample
	var pprofErr error
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		time.Sleep(*steady / 4)
		pprofErr = captureProfiles(admins[0])
	}()
	minConnected := int64(math.MaxInt64)
	for time.Since(ts0) < *steady {
		time.Sleep(5 * time.Second)
		s := takeSample(ctx, admins, stats, ts0)
		samples = append(samples, s)
		minConnected = min(minConnected, s.SimConnected)
	}
	wg.Wait()
	el := time.Since(ts0)
	m1 := scrapeAll(admins)
	snap1 := stats.Snapshot()
	dbRows1 := dbTelemetryCount(ctx)
	committedTel := m1.sum("acp_ingest_rows_committed_total", `stream="telemetry"`) - m0.sum("acp_ingest_rows_committed_total", `stream="telemetry"`)
	committedTool := m1.sum("acp_ingest_rows_committed_total", `stream="tool_calls"`) - m0.sum("acp_ingest_rows_committed_total", `stream="tool_calls"`)
	r.Steady = map[string]any{
		"window_seconds":                    secs(el),
		"min_connected_in_window":           minConnected,
		"telemetry_events_sent":             snap1.TelemetrySent - snap0.TelemetrySent,
		"telemetry_rows_committed_metric":   committedTel,
		"telemetry_rows_committed_per_s":    round(committedTel / el.Seconds()),
		"telemetry_rows_db_delta":           dbRows1 - dbRows0,
		"telemetry_rows_db_per_s":           round(float64(dbRows1-dbRows0) / el.Seconds()),
		"tool_call_rows_committed":          committedTool,
		"tool_call_rows_per_s":              round(committedTool / el.Seconds()),
		"ingest_errors":                     m1.sum("acp_ingest_errors_total", "") - m0.sum("acp_ingest_errors_total", ""),
		"heartbeats_sent":                   snap1.HeartbeatsSent - snap0.HeartbeatsSent,
		"heartbeat_acks":                    snap1.HeartbeatAcks - snap0.HeartbeatAcks,
		"heartbeat_rtt_ms":                  stats.HeartbeatMs.Summary(),
		"abnormal_disconnects":              snap1.Abnormal - snap0.Abnormal,
		"server_half_open_closes":           m1.sum("acp_gateway_disconnects_total", `reason="half_open"`) - m0.sum("acp_gateway_disconnects_total", `reason="half_open"`),
		"backpressure_waits":                m1.sum("acp_ingest_enqueue_wait_seconds_count", "") - m0.sum("acp_ingest_enqueue_wait_seconds_count", ""),
		"ingest_batch_seconds_mean":         safeDiv(m1.sum("acp_ingest_batch_seconds_sum", "")-m0.sum("acp_ingest_batch_seconds_sum", ""), m1.sum("acp_ingest_batch_seconds_count", "")-m0.sum("acp_ingest_batch_seconds_count", "")),
		"governance_tool_calls_by_decision": deltaBy(m0, m1, "acp_governance_tool_calls_total", "decision"),
		"governance_findings_by_kind":       deltaBy(m0, m1, "acp_governance_findings_total", "kind"),
		"pprof":                             errString(pprofErr),
		"samples_every_5s":                  samples,
	}
	log.Printf("steady: %.0f telemetry rows/s committed, %d abnormal", committedTel/el.Seconds(), snap1.Abnormal-snap0.Abnormal)

	// ---- half-open: freeze agents, the gateway must detect and close them
	m0 = scrapeAll(admins)
	frozen := slots[:*freezeN]
	tf := time.Now()
	for _, s := range frozen {
		s.a.Freeze()
	}
	hb := 10 * time.Second
	waitFor(func() bool {
		return scrapeAll(admins).sum("acp_gateway_disconnects_total", `reason="half_open"`)-m0.sum("acp_gateway_disconnects_total", `reason="half_open"`) >= float64(*freezeN)
	}, 6*hb)
	m1 = scrapeAll(admins)
	detected := m1.sum("acp_gateway_disconnects_total", `reason="half_open"`) - m0.sum("acp_gateway_disconnects_total", `reason="half_open"`)
	r.HalfOpen = map[string]any{"frozen": *freezeN, "detected_by_gateways": detected, "seconds_until_all_detected": secs(time.Since(tf)),
		"expected_liveness_seconds": "3 x 10s heartbeat = 30s (+ up to one 1s check tick)"}
	for _, s := range frozen {
		s.a.Thaw()
	}
	waitFor(func() bool { return stats.Connected.Load() >= int64(len(ids)) }, time.Minute)
	log.Printf("half-open: %v of %d detected in %.1fs", detected, *freezeN, time.Since(tf).Seconds())

	// ---- policy push to the whole fleet
	time.Sleep(5 * time.Second)
	stats.PolicyPushMs.Reset()
	connectedAtPush := stats.Connected.Load()
	tp := time.Now()
	var pushWG sync.WaitGroup
	var pushErr atomic.Int64
	for _, t := range st.Tenants {
		pushWG.Add(1)
		go func(t tenantState) {
			defer pushWG.Done()
			body := map[string]any{"agent_group": "*", "body": map[string]any{"heartbeat_interval_s": 10, "telemetry_interval_s": 5,
				"rollout": "loadtest-" + tp.Format("150405")}}
			if code, _ := call("POST", *apiBase+"/v1/policies", t.APIKey, body, nil); code != 201 {
				pushErr.Add(1)
			}
		}(t)
	}
	pushWG.Wait()
	apiDone := time.Since(tp)
	waitFor(func() bool { return int64(stats.PolicyPushMs.Summary().N) >= connectedAtPush }, time.Minute)
	full := time.Since(tp)
	ps := stats.PolicyPushMs.Summary()
	time.Sleep(3 * time.Second)
	m1 = scrapeAll(admins)
	r.PolicyPush = map[string]any{"tenants": len(st.Tenants), "connected_agents_at_push": connectedAtPush, "push_api_errors": pushErr.Load(),
		"all_push_api_calls_returned_s": secs(apiDone), "agents_received": ps.N, "time_to_100pct_s": secs(full),
		"pushed_at_to_agent_ms": ps}
	log.Printf("policy push: %d/%d agents in %.3fs (p95 %.1f ms)", ps.N, connectedAtPush, full.Seconds(), ps.P95)

	// ---- gateway restart (gateway 0 drains, agents move to gateway 1)
	time.Sleep(5 * time.Second)
	snap0 = stats.Snapshot()
	stats.ReconnectMs.Reset()
	stats.ConnectMs.Reset()
	stats.ResetWelcomeVersions()
	m0 = scrapeAll(admins[1:])
	tr := time.Now()
	restartOut := make(chan string, 1)
	go func() {
		out, err := exec.Command("sh", "-c", *restart).CombinedOutput()
		restartOut <- strings.TrimSpace(string(out)) + errString(err)
	}()
	minConn := int64(math.MaxInt64)
	var recovered time.Duration
	for time.Since(tr) < 3*time.Minute {
		c := stats.Connected.Load()
		minConn = min(minConn, c)
		if c >= int64(len(ids)) && stats.Snapshot().DrainNotices-snap0.DrainNotices > 0 && recovered == 0 {
			recovered = time.Since(tr)
		}
		select {
		case o := <-restartOut:
			restartOut <- o
			if recovered > 0 {
				goto restarted
			}
		default:
		}
		time.Sleep(100 * time.Millisecond)
	}
restarted:
	rout := <-restartOut
	restartTook := time.Since(tr)
	waitFor(func() bool { return httpOK(admins[0] + "/metrics") }, time.Minute)
	snap1 = stats.Snapshot()
	m1 = scrapeAll(admins[1:])
	r.Restart = map[string]any{"command": *restart, "command_output": rout, "restart_command_seconds": secs(restartTook),
		"drain_notices": snap1.DrainNotices - snap0.DrainNotices, "abnormal_disconnects": snap1.Abnormal - snap0.Abnormal,
		"close_codes_cumulative": snap1.CloseCodes, "connect_failures_cumulative": snap1.ConnectFailures,
		"min_connected": minConn, "seconds_until_fleet_reconnected": secs(recovered),
		"drain_notice_to_rewelcome_ms": stats.ReconnectMs.Summary(), "reconnect_connect_ms": stats.ConnectMs.Summary(),
		"policy_versions_in_rewelcome":        stats.WelcomeVersions(),
		"surviving_gateway_connections_after": m1.sum("acp_gateway_connections", "")}
	log.Printf("restart: %d drain notices, %d abnormal, min connected %d, reconnected in %.1fs", snap1.DrainNotices-snap0.DrainNotices,
		snap1.Abnormal-snap0.Abnormal, minConn, recovered.Seconds())

	// ---- reconnect storm, cache on vs off
	time.Sleep(10 * time.Second)
	storm := func(label string) map[string]any {
		mm0 := scrapeAll(admins)
		s0 := stats.Snapshot()
		stats.ConnectMs.Reset()
		n := min(*stormN, len(slots))
		for i := 0; i < n; i++ {
			slots[i].cancel()
		}
		for i := 0; i < n; i++ {
			<-slots[i].done
		}
		waitFor(func() bool { return stats.Connected.Load() <= int64(len(ids)-n) }, 30*time.Second)
		ts := time.Now()
		for i := 0; i < n; i++ {
			start(i)
		}
		waitFor(func() bool { return stats.Connected.Load() >= int64(len(ids)) }, 2*time.Minute)
		took := time.Since(ts)
		time.Sleep(2 * time.Second)
		mm1 := scrapeAll(admins)
		s1 := stats.Snapshot()
		return map[string]any{"cache": label, "agents_reconnected": n, "seconds_until_all_reconnected": secs(took),
			"client_connect_ms": stats.ConnectMs.Summary(),
			"server_connect_seconds_mean": safeDiv(mm1.sum("acp_gateway_connect_seconds_sum", "")-mm0.sum("acp_gateway_connect_seconds_sum", ""),
				mm1.sum("acp_gateway_connect_seconds_count", "")-mm0.sum("acp_gateway_connect_seconds_count", "")),
			"db_queries_by_op":     deltaBy(mm0, mm1, "acp_db_queries_total", "op"),
			"cache_requests":       deltaBy2(mm0, mm1, "acp_cache_requests_total", "cache", "result"),
			"connect_failures":     diffMap(s0.ConnectFailures, s1.ConnectFailures),
			"abnormal_disconnects": s1.Abnormal - s0.Abnormal}
	}
	setCache(admins, true)
	on := storm("on")
	time.Sleep(10 * time.Second)
	setCache(admins, false)
	off := storm("off")
	setCache(admins, true)
	r.CacheStorm = []map[string]any{on, off}
	log.Printf("storm: cache on %v s, off %v s", on["seconds_until_all_reconnected"], off["seconds_until_all_reconnected"])

	// ---- finish
	for _, s := range slots {
		s.cancel()
	}
	for _, s := range slots {
		<-s.done
	}
	r.Final = stats.Snapshot()
	r.Finished = time.Now()
	b, _ := json.MarshalIndent(r, "", "  ")
	must(os.WriteFile(filepath.Join(*outDir, "summary.json"), b, 0o644))
	must(os.WriteFile(filepath.Join(*outDir, "README.md"), []byte(r.markdown()), 0o644))
	log.Printf("wrote %s", *outDir)
}

// ---------- setup

type loaded struct {
	state
	reused bool
}

func loadState(ctx context.Context) loaded {
	var st state
	if b, err := os.ReadFile(*stateFile); err == nil && json.Unmarshal(b, &st) == nil {
		n := 0
		for _, t := range st.Tenants {
			n += len(t.Agents)
		}
		if n >= *nAgents && len(st.Tenants) == *nTenants {
			// The tenants must still exist (erasure tests may have run).
			if code, _ := call("GET", *apiBase+"/v1/me", st.Tenants[0].APIKey, nil, nil); code == 200 {
				return loaded{st, true}
			}
		}
	}
	plat := os.Getenv("ACP_PLATFORM_TOKEN")
	if plat == "" {
		log.Fatal("ACP_PLATFORM_TOKEN required (source scripts/env.sh)")
	}
	st = state{}
	per := int(math.Ceil(float64(*nAgents) / float64(*nTenants)))
	run := time.Now().Format("0102-1504")
	for i := 0; i < *nTenants; i++ {
		var tr struct {
			Tenant struct {
				ID string `json:"id"`
			} `json:"tenant"`
			Key string `json:"admin_api_key"`
		}
		name := fmt.Sprintf("load-%s-%02d", run, i)
		code, err := call("POST", *apiBase+"/v1/platform/tenants", plat, map[string]any{"name": name, "retention_days": 7}, &tr)
		if code != 201 {
			log.Fatalf("create tenant: %d %v", code, err)
		}
		t := tenantState{ID: tr.Tenant.ID, Name: name, APIKey: tr.Key}
		code, _ = call("PUT", *apiBase+"/v1/governance/allowlist", t.APIKey, map[string]any{"patterns": sim.DefaultAllowlist}, nil)
		if code/100 != 2 {
			log.Fatalf("allowlist: %d", code)
		}
		var er struct {
			Token string `json:"enrollment_token"`
		}
		if code, err := call("POST", *apiBase+"/v1/enrollment-tokens", t.APIKey, map[string]any{"max_uses": per, "ttl_minutes": 120}, &er); code != 201 {
			log.Fatalf("enrollment token: %d %v", code, err)
		}
		t.Agents = make([]sim.Identity, per)
		var wg sync.WaitGroup
		sem := make(chan struct{}, 16)
		var fails atomic.Int64
		for j := 0; j < per; j++ {
			wg.Add(1)
			sem <- struct{}{}
			go func(j int) {
				defer wg.Done()
				defer func() { <-sem }()
				id, err := sim.Enroll(ctx, client, *apiBase, er.Token, fmt.Sprintf("%s-host-%05d", name, j), "1.4.2")
				if err != nil {
					fails.Add(1)
					return
				}
				t.Agents[j] = id
			}(j)
		}
		wg.Wait()
		if fails.Load() > 0 {
			log.Fatalf("%d enrollments failed", fails.Load())
		}
		st.Tenants = append(st.Tenants, t)
		log.Printf("tenant %s: %d agents enrolled", name, per)
	}
	b, _ := json.MarshalIndent(st, "", " ")
	must(os.MkdirAll(filepath.Dir(*stateFile), 0o700))
	must(os.WriteFile(*stateFile, b, 0o600))
	return loaded{st, false}
}

func call(method, url, token string, in, out any) (int, error) {
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, url, body)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if out != nil {
		_ = json.Unmarshal(b, out)
	}
	if resp.StatusCode/100 != 2 {
		return resp.StatusCode, fmt.Errorf("%s", bytes.TrimSpace(b))
	}
	return resp.StatusCode, nil
}

// ---------- metrics

type metrics []metric
type metric struct {
	name, labels string
	v            float64
}

func scrape(base string) metrics {
	resp, err := client.Get(base + "/metrics")
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	var ms metrics
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		l := sc.Text()
		if l == "" || l[0] == '#' {
			continue
		}
		sp := strings.LastIndexByte(l, ' ')
		if sp < 0 {
			continue
		}
		v, err := strconv.ParseFloat(l[sp+1:], 64)
		if err != nil {
			continue
		}
		key := l[:sp]
		name, labels := key, ""
		if i := strings.IndexByte(key, '{'); i >= 0 {
			name, labels = key[:i], key[i:]
		}
		ms = append(ms, metric{name, labels, v})
	}
	return ms
}

func scrapeAll(bases []string) metrics {
	var all metrics
	for _, b := range bases {
		all = append(all, scrape(b)...)
	}
	return all
}

func (ms metrics) sum(name, contains string) float64 {
	t := 0.0
	for _, m := range ms {
		if m.name == name && strings.Contains(m.labels, contains) {
			t += m.v
		}
	}
	return t
}

func label(labels, k string) string {
	i := strings.Index(labels, k+`="`)
	if i < 0 {
		return ""
	}
	rest := labels[i+len(k)+2:]
	return rest[:strings.IndexByte(rest, '"')]
}

func deltaBy(a, b metrics, name, k string) map[string]float64 {
	out := map[string]float64{}
	for _, m := range b {
		if m.name == name {
			out[label(m.labels, k)] += m.v
		}
	}
	for _, m := range a {
		if m.name == name {
			out[label(m.labels, k)] -= m.v
		}
	}
	for key, v := range out {
		if v == 0 {
			delete(out, key)
		}
	}
	return out
}

func deltaBy2(a, b metrics, name, k1, k2 string) map[string]float64 {
	out := map[string]float64{}
	for _, m := range b {
		if m.name == name {
			out[label(m.labels, k1)+"/"+label(m.labels, k2)] += m.v
		}
	}
	for _, m := range a {
		if m.name == name {
			out[label(m.labels, k1)+"/"+label(m.labels, k2)] -= m.v
		}
	}
	for key, v := range out {
		if v == 0 {
			delete(out, key)
		}
	}
	return out
}

func diffMap(a, b map[string]int64) map[string]int64 {
	out := map[string]int64{}
	for k, v := range b {
		if d := v - a[k]; d != 0 {
			out[k] = d
		}
	}
	return out
}

func setCache(admins []string, on bool) {
	for _, a := range admins {
		resp, err := client.Post(fmt.Sprintf("%s/admin/cache?enabled=%t", a, on), "text/plain", nil)
		if err != nil || resp.StatusCode/100 != 2 {
			log.Fatalf("set cache %s: %v", a, err)
		}
		resp.Body.Close()
	}
}

func httpOK(url string) bool {
	resp, err := client.Get(url)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == 200
}

func captureProfiles(admin string) error {
	get := func(path, file string) error {
		resp, err := (&http.Client{Timeout: time.Duration(*cpuSecs+30) * time.Second}).Get(admin + path)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		f, err := os.Create(filepath.Join(*outDir, file))
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(f, resp.Body)
		return err
	}
	log.Printf("pprof: %ds CPU profile from %s", *cpuSecs, admin)
	if err := get(fmt.Sprintf("/debug/pprof/profile?seconds=%d", *cpuSecs), "cpu-under-load.pb.gz"); err != nil {
		return err
	}
	if err := get("/debug/pprof/heap", "heap-under-load.pb.gz"); err != nil {
		return err
	}
	return get("/debug/pprof/goroutine?debug=1", "goroutines-under-load.txt")
}

// ---------- samples

type sample struct {
	T                  float64            `json:"t_s"`
	SimConnected       int64              `json:"sim_connected"`
	GatewayConnections []float64          `json:"gateway_connections"`
	IngestCommitted    float64            `json:"ingest_rows_committed_total"`
	QueueDepth         float64            `json:"ingest_queue_depth"`
	RSSBytes           []float64          `json:"gateway_rss_bytes"`
	Goroutines         []float64          `json:"gateway_goroutines"`
	ReplayLagBytes     *int64             `json:"replica_replay_lag_bytes,omitempty"`
	ReplayLagMs        *float64           `json:"replica_replay_lag_ms,omitempty"`
	Pools              map[string]float64 `json:"pgbouncer,omitempty"`
}

func takeSample(ctx context.Context, admins []string, st *sim.Stats, t0 time.Time) sample {
	s := sample{T: secs(time.Since(t0)), SimConnected: st.Connected.Load()}
	for _, a := range admins {
		m := scrape(a)
		s.GatewayConnections = append(s.GatewayConnections, m.sum("acp_gateway_connections", ""))
		s.IngestCommitted += m.sum("acp_ingest_rows_committed_total", "")
		s.QueueDepth += m.sum("acp_ingest_queue_depth", "")
		s.RSSBytes = append(s.RSSBytes, m.sum("process_resident_memory_bytes", ""))
		s.Goroutines = append(s.Goroutines, m.sum("go_goroutines", ""))
	}
	s.ReplayLagBytes, s.ReplayLagMs = replicationLag(ctx)
	s.Pools = pgbouncerPools(ctx)
	return s
}

func replicationLag(ctx context.Context) (*int64, *float64) {
	dsn := os.Getenv("ACP_ADMIN_DATABASE_URL")
	if dsn == "" {
		return nil, nil
	}
	c, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return nil, nil
	}
	defer c.Close(ctx)
	var b int64
	var ms float64
	err = c.QueryRow(ctx, `SELECT pg_wal_lsn_diff(pg_current_wal_lsn(), replay_lsn)::bigint,
		COALESCE(EXTRACT(EPOCH FROM replay_lag) * 1000, 0)::float8 FROM pg_stat_replication WHERE application_name = 'acp_replica'`).Scan(&b, &ms)
	if err != nil {
		return nil, nil
	}
	return &b, &ms
}

func pgbouncerPools(ctx context.Context) map[string]float64 {
	pw := os.Getenv("ACP_PLATFORM_PASSWORD")
	if pw == "" {
		return nil
	}
	cfg, err := pgx.ParseConfig(fmt.Sprintf("postgres://acp_platform:%s@%s/pgbouncer?sslmode=disable", pw, *pgbAddr))
	if err != nil {
		return nil
	}
	cfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil
	}
	defer c.Close(ctx)
	rows, err := c.Query(ctx, "SHOW POOLS")
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := map[string]float64{}
	for rows.Next() {
		vals, _ := rows.Values()
		fds := rows.FieldDescriptions()
		var db, user string
		row := map[string]float64{}
		for i, f := range fds {
			switch f.Name {
			case "database":
				db = fmt.Sprint(vals[i])
			case "user":
				user = fmt.Sprint(vals[i])
			case "cl_active", "cl_waiting", "sv_active", "sv_idle", "maxwait", "maxwait_us":
				if v, err := strconv.ParseFloat(fmt.Sprint(vals[i]), 64); err == nil {
					row[f.Name] = v
				}
			}
		}
		if db != "agent_control_plane" {
			continue
		}
		for k, v := range row {
			out[user+"."+k] = v
		}
	}
	return out
}

func dbTelemetryCount(ctx context.Context) int64 {
	dsn := os.Getenv("ACP_ADMIN_DATABASE_URL")
	if dsn == "" {
		return 0
	}
	dsn = strings.Replace(dsn, "/"+os.Getenv("POSTGRES_DB")+"?", "/agent_control_plane?", 1)
	c, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return 0
	}
	defer c.Close(ctx)
	var n int64
	_ = c.QueryRow(ctx, `SELECT count(*) FROM telemetry_events WHERE ts > now() - interval '1 day'`).Scan(&n)
	return n
}

// ---------- report

type report struct {
	Started    time.Time        `json:"started"`
	Finished   time.Time        `json:"finished"`
	Params     map[string]any   `json:"params"`
	Ramp       map[string]any   `json:"ramp"`
	Steady     map[string]any   `json:"steady"`
	HalfOpen   map[string]any   `json:"half_open"`
	PolicyPush map[string]any   `json:"policy_push"`
	Restart    map[string]any   `json:"gateway_restart"`
	CacheStorm []map[string]any `json:"cache_storm"`
	Final      sim.Snapshot     `json:"final_sim_counters"`
}

func (r *report) markdown() string {
	var b strings.Builder
	j := func(v any) string { x, _ := json.Marshal(v); return string(x) }
	fmt.Fprintf(&b, "# Load test — measured\n\nGenerated by `go run ./cmd/acp-loadtest` (%s → %s, America/Resolute = UTC-6; times below are the box clock).\n\n",
		r.Started.Format("2006-01-02 15:04:05 MST"), r.Finished.Format("15:04:05 MST"))
	fmt.Fprintf(&b, "Topology: simulated agents (one process, real WebSocket connections) → 2 control-plane containers (cp-a, cp-b) → PgBouncer (transaction mode) → shared PostgreSQL 16 (1 CPU / 1 GiB) with a streaming replica; shared Redis. All on one box.\n\nParameters: `%s`\n\n", j(r.Params))
	fmt.Fprintf(&b, "## Ramp\n\n`%s`\n\n", j(r.Ramp))
	keys := []string{"window_seconds", "min_connected_in_window", "telemetry_events_sent", "telemetry_rows_committed_metric", "telemetry_rows_committed_per_s",
		"telemetry_rows_db_delta", "telemetry_rows_db_per_s", "tool_call_rows_committed", "tool_call_rows_per_s", "ingest_errors", "heartbeats_sent",
		"heartbeat_acks", "heartbeat_rtt_ms", "abnormal_disconnects", "server_half_open_closes", "backpressure_waits", "ingest_batch_seconds_mean",
		"governance_tool_calls_by_decision", "governance_findings_by_kind", "pprof"}
	fmt.Fprintf(&b, "## Steady state\n\n| metric | value |\n|---|---|\n")
	for _, k := range keys {
		fmt.Fprintf(&b, "| %s | `%s` |\n", k, j(r.Steady[k]))
	}
	if ss, ok := r.Steady["samples_every_5s"].([]sample); ok && len(ss) > 0 {
		var lagB, lagMs []float64
		var maxWait float64
		for _, s := range ss {
			if s.ReplayLagBytes != nil {
				lagB = append(lagB, float64(*s.ReplayLagBytes))
				lagMs = append(lagMs, *s.ReplayLagMs)
			}
			for k, v := range s.Pools {
				if strings.HasSuffix(k, ".maxwait") || strings.HasSuffix(k, "maxwait_us") {
					maxWait = math.Max(maxWait, v)
				}
			}
		}
		fmt.Fprintf(&b, "\nReplication lag under this load (pg_stat_replication on the primary, %d samples): bytes `%s`, replay_lag ms `%s`.\n\n", len(lagB), j(sim.Summarize(lagB)), j(sim.Summarize(lagMs)))
		fmt.Fprintf(&b, "PgBouncer pools, last sample: `%s` (max maxwait seen: %v).\n\nPer-5s samples are in `summary.json`.\n\n", j(ss[len(ss)-1].Pools), maxWait)
	}
	fmt.Fprintf(&b, "Profiles captured from cp-a during the steady window: `cpu-under-load.pb.gz`, `heap-under-load.pb.gz`, `goroutines-under-load.txt` (top: `cpu-top.txt`, `heap-top.txt`).\n\n")
	fmt.Fprintf(&b, "## Half-open detection\n\n`%s`\n\n## Fleet-wide policy push\n\n`%s`\n\n## Gateway restart (cp-a, SIGTERM → drain)\n\n`%s`\n\n## Reconnect storm, Redis cache on vs off\n\n",
		j(r.HalfOpen), j(r.PolicyPush), j(r.Restart))
	for _, s := range r.CacheStorm {
		fmt.Fprintf(&b, "- `%s`\n", j(s))
	}
	fmt.Fprintf(&b, "\n## Final simulator counters\n\n`%s`\n", j(r.Final))
	return b.String()
}

func waitFor(f func() bool, d time.Duration) bool {
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		if f() {
			return true
		}
		time.Sleep(200 * time.Millisecond)
	}
	return f()
}

func secs(d time.Duration) float64 { return round(d.Seconds()) }
func round(x float64) float64      { return math.Round(x*1000) / 1000 }
func safeDiv(a, b float64) float64 {
	if b == 0 {
		return 0
	}
	return round(a / b)
}
func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

var _ = sort.Strings
