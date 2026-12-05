// Package gateway holds the persistent agent connections: one WebSocket
// per agent, a tenant-sharded registry, heartbeats and half-open
// detection, policy push fan-out, and connection draining on shutdown.
//
// Why WebSocket rather than gRPC server-streaming: the channel is
// bidirectional by nature (telemetry and tool-call events up, policy and
// verdicts down), it passes through ordinary HTTP load balancers and
// Traefik without h2c/HTTP/2 configuration, and an upgrade is a normal
// HTTP request, so authentication and the draining 503 use plain HTTP
// semantics. JSON frames keep the protocol inspectable; the cost is
// measured in the benchmarks and pprof profiles under reports/.
package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"github.com/yansigit/platform-labs/agent-control-plane/internal/auth"
	"github.com/yansigit/platform-labs/agent-control-plane/internal/cache"
	"github.com/yansigit/platform-labs/agent-control-plane/internal/governance"
	"github.com/yansigit/platform-labs/agent-control-plane/internal/ingest"
	"github.com/yansigit/platform-labs/agent-control-plane/internal/metrics"
	"github.com/yansigit/platform-labs/agent-control-plane/internal/protocol"
	"github.com/yansigit/platform-labs/agent-control-plane/internal/service"
	"github.com/yansigit/platform-labs/agent-control-plane/internal/store"
)

// Close code for agents of an erased tenant.
const CloseRevoked = 4004

type Config struct {
	ID                string
	HeartbeatInterval time.Duration // advertised to agents; default 10s
	LivenessFactor    int           // missed intervals before half-open; default 3
	PingInterval      time.Duration // transport ping; default 20s
	PresenceFlush     time.Duration // default 5s
	SendQueue         int           // per-connection frames; default 64
}

type Gateway struct {
	cfg      Config
	svc      *service.Service
	ing      *ingest.Pipeline
	log      *slog.Logger
	reg      *registry
	pres     *presence
	draining atomic.Bool
	base     context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup // live connection handlers
}

func New(cfg Config, svc *service.Service, ing *ingest.Pipeline, log *slog.Logger) *Gateway {
	if cfg.HeartbeatInterval <= 0 {
		cfg.HeartbeatInterval = 10 * time.Second
	}
	if cfg.LivenessFactor <= 0 {
		cfg.LivenessFactor = 3
	}
	if cfg.PingInterval <= 0 {
		cfg.PingInterval = 20 * time.Second
	}
	if cfg.PresenceFlush <= 0 {
		cfg.PresenceFlush = 5 * time.Second
	}
	if cfg.SendQueue <= 0 {
		cfg.SendQueue = 64
	}
	base, cancel := context.WithCancel(context.Background())
	return &Gateway{cfg: cfg, svc: svc, ing: ing, log: log, reg: newRegistry(), pres: newPresence(), base: base, cancel: cancel}
}

// Count returns live connections.
func (g *Gateway) Count() int { return g.reg.count() }

// Draining reports whether the gateway refuses new connections.
func (g *Gateway) Draining() bool { return g.draining.Load() }

// Conn is one agent connection.
type Conn struct {
	Tenant uuid.UUID
	Agent  uuid.UUID
	Group  string

	ws        *websocket.Conn
	send      chan []byte
	ctx       context.Context
	cancel    context.CancelFunc
	policy    atomic.Pointer[protocol.PolicyDoc]
	drainSent atomic.Bool
	reason    atomic.Value // string: why the server closed it
	closeOnce sync.Once
}

func (c *Conn) setReason(r string) { c.reason.CompareAndSwap(nil, r) }

// enqueue sends a frame without blocking; a full queue means the agent
// is not reading, and it is disconnected as a slow consumer.
func (c *Conn) enqueue(frame []byte) bool {
	select {
	case c.send <- frame:
		return true
	default:
		c.closeWith(protocol.CloseSlowConsumer, "slow_consumer")
		return false
	}
}

func (c *Conn) closeWith(code int, reason string) {
	c.setReason(reason)
	c.closeOnce.Do(func() {
		go func() {
			_ = c.ws.Close(websocket.StatusCode(code), reason)
			c.cancel()
		}()
	})
}

// ServeHTTP upgrades an authenticated agent to a persistent connection.
func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	if g.draining.Load() {
		metrics.ConnectsTotal.WithLabelValues("rejected_draining").Inc()
		w.Header().Set("Retry-After", "1")
		http.Error(w, "gateway draining", http.StatusServiceUnavailable)
		return
	}
	actx, acancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer acancel()
	ag, err := g.svc.AuthenticateAgent(actx, auth.BearerToken(r.Header.Get("Authorization")))
	if err != nil {
		if errors.Is(err, store.ErrForbidden) {
			metrics.ConnectsTotal.WithLabelValues("unauthorized").Inc()
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		metrics.ConnectsTotal.WithLabelValues("error").Inc()
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	if v := r.Header.Get("X-ACP-Agent-Version"); v != "" && v != ag.Version {
		if err := g.svc.AgentVersionChanged(actx, ag.Tenant, ag.ID, v); err != nil {
			g.log.Warn("version update", "err", err)
		}
	}
	doc, err := g.svc.EffectivePolicy(actx, ag.Tenant, ag.Group)
	if err != nil {
		metrics.ConnectsTotal.WithLabelValues("error").Inc()
		http.Error(w, "policy unavailable", http.StatusServiceUnavailable)
		return
	}
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		metrics.ConnectsTotal.WithLabelValues("upgrade_failed").Inc()
		return
	}
	ws.SetReadLimit(1 << 20)
	ctx, cancel := context.WithCancel(g.base)
	c := &Conn{Tenant: ag.Tenant, Agent: ag.ID, Group: ag.Group, ws: ws, send: make(chan []byte, g.cfg.SendQueue), ctx: ctx, cancel: cancel}
	c.policy.Store(&doc)
	if old := g.reg.add(c); old != nil {
		old.closeWith(protocol.CloseSuperseded, "superseded")
	}
	g.wg.Add(1)
	defer g.wg.Done()
	metrics.Connections.Inc()
	metrics.ConnectsTotal.WithLabelValues("ok").Inc()
	reported, _ := strconv.Atoi(r.Header.Get("X-ACP-Policy-Version"))
	g.pres.mark(c.Tenant, c.Agent, true, reported)

	welcome, _ := protocol.Encode(protocol.TypeWelcome, protocol.Welcome{AgentID: ag.ID.String(), GatewayID: g.cfg.ID,
		HeartbeatInterval: int(g.heartbeat(&doc) / time.Second), Policy: doc})
	c.enqueue(welcome)
	metrics.ConnectSeconds.Observe(time.Since(start).Seconds())

	go g.writer(c)
	reason := g.reader(c)
	c.setReason(reason)
	c.cancel()
	final, _ := c.reason.Load().(string)
	if g.reg.remove(c) {
		g.pres.mark(c.Tenant, c.Agent, false, 0)
	}
	metrics.Connections.Dec()
	metrics.DisconnectsTotal.WithLabelValues(final).Inc()
}

// heartbeat interval from the policy body, else the gateway default.
func (g *Gateway) heartbeat(doc *protocol.PolicyDoc) time.Duration {
	var b struct {
		HB int `json:"heartbeat_interval_s"`
	}
	if json.Unmarshal(doc.Body, &b) == nil && b.HB > 0 {
		return time.Duration(b.HB) * time.Second
	}
	return g.cfg.HeartbeatInterval
}

func (g *Gateway) writer(c *Conn) {
	ping := time.NewTicker(g.cfg.PingInterval)
	defer ping.Stop()
	for {
		select {
		case <-c.ctx.Done():
			return
		case f := <-c.send:
			wctx, cancel := context.WithTimeout(c.ctx, 10*time.Second)
			err := c.ws.Write(wctx, websocket.MessageText, f)
			cancel()
			if err != nil {
				c.closeWith(int(websocket.StatusGoingAway), "write_error")
				return
			}
		case <-ping.C:
			pctx, cancel := context.WithTimeout(c.ctx, 10*time.Second)
			err := c.ws.Ping(pctx)
			cancel()
			if err != nil && c.ctx.Err() == nil {
				c.closeWith(protocol.CloseHalfOpen, "half_open")
				return
			}
		}
	}
}

// reader handles frames until the connection ends and returns why.
func (g *Gateway) reader(c *Conn) string {
	for {
		liveness := time.Duration(g.cfg.LivenessFactor) * g.heartbeat(c.policy.Load())
		rctx, cancel := context.WithTimeout(c.ctx, liveness)
		_, data, err := c.ws.Read(rctx)
		deadline := errors.Is(rctx.Err(), context.DeadlineExceeded)
		cancel()
		if err != nil {
			if r, ok := c.reason.Load().(string); ok {
				return r
			}
			if deadline && c.ctx.Err() == nil {
				c.closeWith(protocol.CloseHalfOpen, "half_open")
				return "half_open"
			}
			switch websocket.CloseStatus(err) {
			case websocket.StatusNormalClosure, websocket.StatusGoingAway:
				if c.drainSent.Load() {
					return "drained"
				}
				return "agent_closed"
			}
			if c.drainSent.Load() {
				return "drained"
			}
			return "dropped"
		}
		var env protocol.Envelope
		if json.Unmarshal(data, &env) != nil {
			continue
		}
		metrics.FramesTotal.WithLabelValues(env.Type).Inc()
		g.handle(c, env)
	}
}

func (g *Gateway) handle(c *Conn, env protocol.Envelope) {
	switch env.Type {
	case protocol.TypeHeartbeat:
		var hb protocol.Heartbeat
		if json.Unmarshal(env.Data, &hb) != nil {
			return
		}
		g.pres.mark(c.Tenant, c.Agent, true, 0)
		f, _ := protocol.Encode(protocol.TypeHeartbeatAck, protocol.HeartbeatAck{Seq: hb.Seq, SentAtNs: hb.SentAtNs})
		c.enqueue(f)
	case protocol.TypeTelemetry:
		var t protocol.Telemetry
		if json.Unmarshal(env.Data, &t) != nil {
			return
		}
		now := time.Now()
		ectx, cancel := context.WithTimeout(c.ctx, 5*time.Second)
		defer cancel()
		for _, e := range t.Events {
			ts := e.TS
			if ts.IsZero() || ts.After(now.Add(time.Minute)) || ts.Before(now.Add(-24*time.Hour)) {
				ts = now // clamp clock skew into the live partitions
			}
			row := store.TelemetryRow{AgentID: c.Agent, TS: ts, Seq: e.Seq, Kind: e.Kind, CPUPct: e.CPUPct, MemMB: e.MemMB,
				ProcCount: e.ProcCount, Payload: e.Payload}
			if err := g.ing.Enqueue(ectx, ingest.Item{Tenant: c.Tenant, Telemetry: &row}); err != nil {
				metrics.IngestErrors.WithLabelValues("enqueue").Inc()
				return
			}
		}
	case protocol.TypePolicyAck:
		var a protocol.PolicyAck
		if json.Unmarshal(env.Data, &a) != nil {
			return
		}
		g.pres.mark(c.Tenant, c.Agent, true, a.Version)
		if p := c.policy.Load(); p != nil && p.Version == a.Version && !p.PushedAt.IsZero() {
			metrics.PolicyPropagation.Observe(time.Since(p.PushedAt).Seconds())
		}
	case protocol.TypeToolCall:
		var tc protocol.ToolCall
		if json.Unmarshal(env.Data, &tc) != nil {
			return
		}
		g.toolCall(c, tc)
	}
}

// toolCall is the governance point for one MCP tool call.
func (g *Gateway) toolCall(c *Conn, tc protocol.ToolCall) {
	p := c.policy.Load()
	res := governance.Evaluate(governance.Policy{Mode: p.Mode, Allowlist: p.Allow}, governance.Call{
		Server: tc.Server, Tool: tc.Tool, Description: tc.Description, Arguments: tc.Arguments, Result: tc.Result})
	if res.DescHash != "" {
		cctx, cancel := context.WithTimeout(c.ctx, 2*time.Second)
		prev, err := g.svc.Cache.ToolDescription(cctx, c.Tenant, tc.Server, tc.Tool, res.DescHash)
		cancel()
		if err == nil && prev != "" && prev != res.DescHash {
			res.Findings = append(res.Findings, governance.Finding{Kind: governance.FindingDefinitionChanged, Severity: governance.RiskHigh,
				Detail: map[string]any{"previous_hash": prev, "new_hash": res.DescHash}})
		}
	}
	id, err := uuid.Parse(tc.ID)
	if err != nil {
		id = uuid.New()
	}
	verdict := protocol.ToolVerdict{ID: id.String(), Decision: res.Decision}
	rec := store.ToolCallRecord{ID: id, AgentID: c.Agent, TS: time.Now(), Server: tc.Server, Tool: tc.Tool, Decision: res.Decision,
		Allowlisted: res.Allowlisted, Risk: res.Risk, DescHash: res.DescHash, ArgsRedacted: res.ArgsRedacted,
		ResultRedacted: res.ResultRedacted, DurationMs: tc.DurationMs}
	for _, r := range res.Redactions {
		rec.Redactions = append(rec.Redactions, store.RedactionRecord{Field: r.Field, Detector: r.Detector, Count: r.Count})
		verdict.Redactions += r.Count
		metrics.Redactions.WithLabelValues(r.Detector).Add(float64(r.Count))
	}
	for _, f := range res.Findings {
		d, _ := json.Marshal(f.Detail)
		rec.Findings = append(rec.Findings, store.FindingRecord{Kind: f.Kind, Severity: f.Severity, Detail: d})
		verdict.Findings = append(verdict.Findings, protocol.Finding{Kind: f.Kind, Severity: f.Severity})
		metrics.GovernanceFindings.WithLabelValues(f.Kind, f.Severity).Inc()
	}
	metrics.ToolDecisions.WithLabelValues(res.Decision).Inc()
	f, _ := protocol.Encode(protocol.TypeToolVerdict, verdict)
	c.enqueue(f)
	ectx, cancel := context.WithTimeout(c.ctx, 5*time.Second)
	defer cancel()
	if err := g.ing.Enqueue(ectx, ingest.Item{Tenant: c.Tenant, ToolCall: &rec}); err != nil {
		metrics.IngestErrors.WithLabelValues("enqueue").Inc()
	}
}

// OnEvent applies a cross-gateway event (Redis pub/sub).
func (g *Gateway) OnEvent(e cache.Event) {
	switch e.Type {
	case "policy":
		g.pushPolicy(e.Tenant)
	case "tenant_erased":
		for _, c := range g.reg.tenant(e.Tenant) {
			c.closeWith(CloseRevoked, "tenant_erased")
		}
	}
}

// pushPolicy re-resolves the effective policy once per agent group of
// the tenant and sends it to every connection whose policy changed.
func (g *Gateway) pushPolicy(t uuid.UUID) {
	conns := g.reg.tenant(t)
	if len(conns) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(g.base, 10*time.Second)
	defer cancel()
	docs := map[string]*protocol.PolicyDoc{}
	frames := map[string][]byte{}
	for _, c := range conns {
		d, ok := docs[c.Group]
		if !ok {
			doc, err := g.svc.EffectivePolicy(ctx, t, c.Group)
			if err != nil {
				g.log.Error("policy resolve for push", "tenant", t, "group", c.Group, "err", err)
				docs[c.Group] = nil
				continue
			}
			d = &doc
			docs[c.Group] = d
			frames[c.Group], _ = protocol.Encode(protocol.TypePolicy, doc)
		}
		if d == nil {
			continue
		}
		cur := c.policy.Load()
		if cur != nil && cur.Version == d.Version && cur.Mode == d.Mode && len(cur.Allow) == len(d.Allow) && d.Version != 0 {
			continue
		}
		c.policy.Store(d)
		if c.enqueue(frames[c.Group]) {
			metrics.PolicyPushes.Inc()
		}
	}
}

// Run starts the background loops (event subscription, presence flush,
// gateway presence) until ctx ends.
func (g *Gateway) Run(ctx context.Context) {
	go func() {
		for ctx.Err() == nil {
			if err := g.svc.Cache.Subscribe(ctx, g.OnEvent); err != nil && ctx.Err() == nil {
				g.log.Error("event subscription", "err", err)
				time.Sleep(time.Second)
			}
		}
	}()
	t := time.NewTicker(g.cfg.PresenceFlush)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			fctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			if err := g.pres.flush(fctx, g.svc.Store, g.cfg.ID); err != nil {
				g.log.Error("presence flush", "err", err)
			}
			g.svc.Cache.SetGatewayPresence(fctx, g.cfg.ID, g.reg.count())
			cancel()
		}
	}
}

// DrainResult summarizes a drain.
type DrainResult struct {
	Notified    int           `json:"notified"`
	LeftOnTime  int           `json:"left_on_time"`
	ForceClosed int           `json:"force_closed"`
	Took        time.Duration `json:"took_ns"`
}

// Drain stops accepting connections, tells every agent to reconnect
// after a jittered delay within `spread` (so the fleet does not
// stampede the remaining gateways), waits for them to leave until ctx
// ends, and closes the rest with the drain close code.
func (g *Gateway) Drain(ctx context.Context, spread time.Duration) DrainResult {
	start := time.Now()
	g.draining.Store(true)
	metrics.Draining.Set(1)
	conns := g.reg.all()
	res := DrainResult{Notified: len(conns)}
	for _, c := range conns {
		ms := 0
		if spread > 0 {
			ms = rand.IntN(int(spread / time.Millisecond))
		}
		f, _ := protocol.Encode(protocol.TypeDrain, protocol.Drain{Reason: "gateway shutdown", ReconnectAfterMs: ms})
		c.drainSent.Store(true)
		c.enqueue(f)
	}
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
wait:
	for g.reg.count() > 0 {
		select {
		case <-ctx.Done():
			break wait
		case <-tick.C:
		}
	}
	left := g.reg.all()
	res.ForceClosed = len(left)
	res.LeftOnTime = res.Notified - res.ForceClosed
	for _, c := range left {
		c.closeWith(protocol.CloseDrain, "drain_timeout")
	}
	res.Took = time.Since(start)
	return res
}

// Shutdown waits for connection handlers, flushes presence and stops
// background work. Call after Drain and before closing the ingest
// pipeline.
func (g *Gateway) Shutdown(ctx context.Context) {
	done := make(chan struct{})
	go func() { g.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
	}
	g.cancel()
	_ = g.pres.flush(context.WithoutCancel(ctx), g.svc.Store, g.cfg.ID)
}
