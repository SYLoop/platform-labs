package api

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/errgroup"

	"github.com/yansigit/platform-labs/agent-control-plane/internal/auth"
	"github.com/yansigit/platform-labs/agent-control-plane/internal/compliance"
	"github.com/yansigit/platform-labs/agent-control-plane/internal/governance"
	"github.com/yansigit/platform-labs/agent-control-plane/internal/store"
)

// ---- platform ----

func (a *API) createTenant(w http.ResponseWriter, r *http.Request, p Principal) {
	var req struct {
		Name           string `json:"name"`
		RetentionDays  int    `json:"retention_days"`
		GovernanceMode string `json:"governance_mode"`
	}
	if err := decode(r, &req); err != nil {
		a.fail(w, r, err)
		return
	}
	if req.RetentionDays == 0 {
		req.RetentionDays = 30
	}
	if req.GovernanceMode == "" {
		req.GovernanceMode = governance.ModeEnforce
	}
	if !validName(req.Name, 100) || req.RetentionDays < 1 || req.RetentionDays > 365 ||
		(req.GovernanceMode != governance.ModeEnforce && req.GovernanceMode != governance.ModeMonitor) {
		writeErr(w, http.StatusBadRequest, "name (1-100 chars), retention_days 1-365, governance_mode monitor|enforce")
		return
	}
	secret := auth.NewSecret()
	t, keyID, err := a.Svc.Store.CreateTenant(r.Context(), p.actor(r), req.Name, req.RetentionDays, req.GovernanceMode, auth.Hash(secret))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"tenant": t, "admin_api_key": auth.Format(auth.KindAPIKey, t.ID, keyID, secret)})
}

func (a *API) listTenants(w http.ResponseWriter, r *http.Request, _ Principal) {
	ts, err := a.Svc.Store.ListTenants(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tenants": ts})
}

func (a *API) eraseTenant(w http.ResponseWriter, r *http.Request, p Principal) {
	id, err := pathUUID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	reason := r.URL.Query().Get("reason")
	if reason == "" {
		reason = "tenant offboarding request"
	}
	e, err := a.Svc.EraseTenant(r.Context(), id, "platform:"+reqID(r), reason)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"evidence": e})
}

func (a *API) runRetention(w http.ResponseWriter, r *http.Request, _ Principal) {
	es, err := a.Svc.Store.PurgeRetention(r.Context(), "platform:"+reqID(r), time.Now())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"evidence": es})
}

func (a *API) platformEvidence(w http.ResponseWriter, r *http.Request, _ Principal) {
	es, err := a.Svc.Store.EvidenceList(r.Context(), nil, intParam(r, "limit", 100, 1, 1000))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"evidence": es})
}

// ---- enrollment ----

func (a *API) enroll(w http.ResponseWriter, r *http.Request) {
	tok, err := auth.Parse(auth.BearerToken(r.Header.Get("Authorization")), auth.KindEnrollment)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "enrollment token required")
		return
	}
	var req struct {
		Hostname     string `json:"hostname"`
		OS           string `json:"os"`
		AgentVersion string `json:"agent_version"`
	}
	if err := decode(r, &req); err != nil {
		a.fail(w, r, err)
		return
	}
	if !validName(req.Hostname, 255) || !validName(req.AgentVersion, 64) || len(req.OS) > 64 {
		writeErr(w, http.StatusBadRequest, "hostname and agent_version required")
		return
	}
	secret := auth.NewSecret()
	id, group, err := a.Svc.Store.Enroll(r.Context(), tok.Tenant, tok.ID, func(h []byte) bool { return auth.Verify(tok.Secret, h) },
		req.Hostname, req.OS, req.AgentVersion, auth.Hash(secret))
	if err != nil {
		if errors.Is(err, store.ErrForbidden) {
			writeErr(w, http.StatusUnauthorized, "enrollment token invalid, expired or used up")
			return
		}
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"agent_id": id, "agent_group": group,
		"agent_token": auth.Format(auth.KindAgent, tok.Tenant, id, secret)})
}

// ---- tenant ----

func (a *API) me(w http.ResponseWriter, r *http.Request, p Principal) {
	t, err := a.Svc.Tenant(r.Context(), p.Tenant)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tenant": t, "role": p.Role, "key_id": p.KeyID})
}

func (a *API) updateSettings(w http.ResponseWriter, r *http.Request, p Principal) {
	var req struct {
		RetentionDays  *int    `json:"retention_days"`
		GovernanceMode *string `json:"governance_mode"`
	}
	if err := decode(r, &req); err != nil {
		a.fail(w, r, err)
		return
	}
	if (req.RetentionDays != nil && (*req.RetentionDays < 1 || *req.RetentionDays > 365)) ||
		(req.GovernanceMode != nil && *req.GovernanceMode != governance.ModeEnforce && *req.GovernanceMode != governance.ModeMonitor) {
		writeErr(w, http.StatusBadRequest, "retention_days 1-365, governance_mode monitor|enforce")
		return
	}
	t, err := a.Svc.UpdateTenantSettings(r.Context(), p.Tenant, p.actor(r), req.RetentionDays, req.GovernanceMode)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tenant": t})
}

func (a *API) createKey(w http.ResponseWriter, r *http.Request, p Principal) {
	var req struct {
		Name string `json:"name"`
		Role string `json:"role"`
	}
	if err := decode(r, &req); err != nil {
		a.fail(w, r, err)
		return
	}
	if !validName(req.Name, 100) || !auth.ValidRole(req.Role) {
		writeErr(w, http.StatusBadRequest, "name and role (tenant_admin|operator|viewer|auditor) required")
		return
	}
	secret := auth.NewSecret()
	k, err := a.Svc.Store.CreateAPIKey(r.Context(), p.Tenant, p.actor(r), req.Name, req.Role, auth.Hash(secret))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"key": k, "api_key": auth.Format(auth.KindAPIKey, p.Tenant, k.ID, secret)})
}

func (a *API) createEnrollment(w http.ResponseWriter, r *http.Request, p Principal) {
	var req struct {
		Group      string `json:"agent_group"`
		MaxUses    int    `json:"max_uses"`
		TTLMinutes int    `json:"ttl_minutes"`
	}
	if err := decode(r, &req); err != nil {
		a.fail(w, r, err)
		return
	}
	if req.Group == "" {
		req.Group = "default"
	}
	if req.MaxUses <= 0 {
		req.MaxUses = 1
	}
	if req.TTLMinutes <= 0 {
		req.TTLMinutes = 60
	}
	if !validName(req.Group, 64) || req.Group == "*" || req.MaxUses > 100000 || req.TTLMinutes > 7*24*60 {
		writeErr(w, http.StatusBadRequest, "agent_group, max_uses <= 100000, ttl_minutes <= 10080")
		return
	}
	secret := auth.NewSecret()
	id, exp, err := a.Svc.Store.CreateEnrollmentToken(r.Context(), p.Tenant, p.actor(r), req.Group, req.MaxUses,
		time.Duration(req.TTLMinutes)*time.Minute, auth.Hash(secret))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "expires_at": exp, "agent_group": req.Group, "max_uses": req.MaxUses,
		"enrollment_token": auth.Format(auth.KindEnrollment, p.Tenant, id, secret)})
}

func (a *API) listAgents(w http.ResponseWriter, r *http.Request, p Principal) {
	status := r.URL.Query().Get("status")
	if status != "" && status != "online" && status != "offline" && status != "enrolled" {
		writeErr(w, http.StatusBadRequest, "status: online|offline|enrolled")
		return
	}
	as, err := a.Svc.Store.ListAgents(r.Context(), p.Tenant, status, intParam(r, "limit", 100, 1, 5000))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"agents": as})
}

func (a *API) getAgent(w http.ResponseWriter, r *http.Request, p Principal) {
	id, err := pathUUID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	ag, err := a.Svc.Store.GetAgent(r.Context(), p.Tenant, id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, ag)
}

func (a *API) agentTelemetry(w http.ResponseWriter, r *http.Request, p Principal) {
	id, err := pathUUID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	pts, err := a.Svc.Store.AgentTelemetry(r.Context(), p.Tenant, id, intParam(r, "hours", 24, 1, 24*30), intParam(r, "limit", 100, 1, 1000))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"agent_id": id, "points": pts})
}

func (a *API) fleetStatus(w http.ResponseWriter, r *http.Request, p Principal) {
	rows, err := a.Svc.Store.FleetStatus(r.Context(), p.Tenant)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"versions": rows})
}

// fleetOverview fans out independent queries with errgroup under the
// request deadline; the first failure cancels the rest.
func (a *API) fleetOverview(w http.ResponseWriter, r *http.Request, p Principal) {
	g, ctx := errgroup.WithContext(r.Context())
	var (
		status   []store.FleetStatusRow
		window   []store.WindowRow
		findings map[string]map[string]int64
		inv      []store.InventoryRow
		gws      map[string]int
	)
	g.Go(func() (err error) { status, err = a.Svc.Store.FleetStatus(ctx, p.Tenant); return })
	g.Go(func() (err error) { window, err = a.Svc.Store.TelemetryWindow(ctx, p.Tenant, 15); return })
	g.Go(func() (err error) { findings, err = a.Svc.Store.FindingCounts(ctx, p.Tenant); return })
	g.Go(func() (err error) { inv, err = a.Svc.Store.ToolInventory(ctx, p.Tenant); return })
	g.Go(func() (err error) { gws, err = a.Svc.Cache.GatewayPresence(ctx); return })
	if err := g.Wait(); err != nil {
		a.fail(w, r, err)
		return
	}
	agents, online := 0, 0
	for _, s := range status {
		agents += s.Agents
		online += s.Online
	}
	writeJSON(w, http.StatusOK, map[string]any{"agents": agents, "online": online, "versions": status,
		"telemetry_15m": window, "open_findings": findings, "tools_observed": len(inv), "gateways": gws})
}

func (a *API) telemetryWindow(w http.ResponseWriter, r *http.Request, p Principal) {
	rows, err := a.Svc.Store.TelemetryWindow(r.Context(), p.Tenant, intParam(r, "minutes", 15, 1, 24*60))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"minutes": rows})
}

func (a *API) listPolicies(w http.ResponseWriter, r *http.Request, p Principal) {
	ps, err := a.Svc.Store.ListPolicies(r.Context(), p.Tenant, intParam(r, "limit", 50, 1, 500))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"policies": ps})
}

func (a *API) pushPolicy(w http.ResponseWriter, r *http.Request, p Principal) {
	var req struct {
		Group string          `json:"agent_group"`
		Body  json.RawMessage `json:"body"`
	}
	if err := decode(r, &req); err != nil {
		a.fail(w, r, err)
		return
	}
	if req.Group == "" {
		req.Group = "*"
	}
	var body map[string]any
	if !validName(req.Group, 64) || json.Unmarshal(req.Body, &body) != nil || len(req.Body) > 64<<10 {
		writeErr(w, http.StatusBadRequest, "agent_group and a JSON object body (<= 64 KiB) required")
		return
	}
	pol, err := a.Svc.PushPolicy(r.Context(), p.Tenant, p.actor(r), req.Group, req.Body)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"policy": pol})
}

func (a *API) rollout(w http.ResponseWriter, r *http.Request, p Principal) {
	ro, err := a.Svc.Store.PolicyRollout(r.Context(), p.Tenant, intParam(r, "version", 1, 1, 1<<30))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, ro)
}

func (a *API) effective(w http.ResponseWriter, r *http.Request, p Principal) {
	group := r.URL.Query().Get("agent_group")
	if group == "" {
		group = "default"
	}
	doc, err := a.Svc.EffectivePolicy(r.Context(), p.Tenant, group)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, doc)
}

func (a *API) getAllowlist(w http.ResponseWriter, r *http.Request, p Principal) {
	al, err := a.Svc.Store.Allowlist(r.Context(), p.Tenant)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if al == nil {
		al = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"patterns": al})
}

func (a *API) putAllowlist(w http.ResponseWriter, r *http.Request, p Principal) {
	var req struct {
		Patterns []string `json:"patterns"`
	}
	if err := decode(r, &req); err != nil {
		a.fail(w, r, err)
		return
	}
	if len(req.Patterns) > 1000 {
		writeErr(w, http.StatusBadRequest, "at most 1000 patterns")
		return
	}
	for _, pat := range req.Patterns {
		if !governance.ValidPattern(pat) {
			writeErr(w, http.StatusBadRequest, "invalid pattern "+pat+` (want "server/tool", globs allowed)`)
			return
		}
	}
	if req.Patterns == nil {
		req.Patterns = []string{}
	}
	ps, err := a.Svc.SetAllowlist(r.Context(), p.Tenant, p.actor(r), req.Patterns)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"patterns": req.Patterns, "policies": ps})
}

func (a *API) inventory(w http.ResponseWriter, r *http.Request, p Principal) {
	g, ctx := errgroup.WithContext(r.Context())
	var inv []store.InventoryRow
	var al []string
	g.Go(func() (err error) { inv, err = a.Svc.Store.ToolInventory(ctx, p.Tenant); return })
	g.Go(func() (err error) { al, err = a.Svc.Store.Allowlist(ctx, p.Tenant); return })
	if err := g.Wait(); err != nil {
		a.fail(w, r, err)
		return
	}
	shadow := 0
	for i := range inv {
		inv[i].Allowlisted = governance.Allowlisted(al, inv[i].Server, inv[i].Tool)
		if !inv[i].Allowlisted {
			shadow++
		}
	}
	if inv == nil {
		inv = []store.InventoryRow{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"tools": inv, "shadow_tools": shadow})
}

func (a *API) findings(w http.ResponseWriter, r *http.Request, p Principal) {
	fs, err := a.Svc.Store.Findings(r.Context(), p.Tenant, r.URL.Query().Get("kind"), intParam(r, "limit", 100, 1, 1000))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if fs == nil {
		fs = []store.Finding{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"findings": fs})
}

func (a *API) redactions(w http.ResponseWriter, r *http.Request, p Principal) {
	rs, err := a.Svc.Store.Redactions(r.Context(), p.Tenant, intParam(r, "limit", 100, 1, 1000))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if rs == nil {
		rs = []store.RedactionEvent{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"redactions": rs})
}

func (a *API) toolCall(w http.ResponseWriter, r *http.Request, p Principal) {
	id, err := pathUUID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	tc, err := a.Svc.Store.ToolCall(r.Context(), p.Tenant, id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, tc)
}

func (a *API) auditList(w http.ResponseWriter, r *http.Request, p Principal) {
	es, err := a.Svc.Store.AuditPage(r.Context(), p.Tenant, int64(intParam(r, "after_id", 0, 0, 1<<62)), intParam(r, "limit", 100, 1, 1000))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if es == nil {
		es = []store.AuditEntry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": es})
}

// auditExport streams the tenant's whole audit log as NDJSON, verifying
// the hash chain while streaming; the last line is the verification
// summary. The export itself is audited first.
func (a *API) auditExport(w http.ResponseWriter, r *http.Request, p Principal) {
	if err := a.Svc.Store.Audit(r.Context(), p.Tenant, p.actor(r), "audit.export", "audit_log", p.Tenant.String(), nil); err != nil {
		a.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Content-Disposition", `attachment; filename="audit-`+p.Tenant.String()+`.ndjson"`)
	enc := json.NewEncoder(w)
	var v compliance.Verifier
	var after int64
	verr := ""
	for {
		page, err := a.Svc.Store.AuditPage(r.Context(), p.Tenant, after, 1000)
		if err != nil {
			verr = "export aborted: " + err.Error()
			break
		}
		for _, e := range page {
			if verr == "" {
				if err := v.Next(e); err != nil {
					verr = err.Error()
				}
			}
			_ = enc.Encode(e)
			after = e.ID
		}
		if len(page) < 1000 {
			break
		}
	}
	_ = enc.Encode(map[string]any{"summary": true, "tenant_id": p.Tenant, "entries": v.N, "chain_verified": verr == "",
		"error": verr, "head_sha256": hex.EncodeToString(v.Head()), "exported_at": time.Now().UTC()})
}

func (a *API) evidence(w http.ResponseWriter, r *http.Request, p Principal) {
	t := p.Tenant
	es, err := a.Svc.Store.EvidenceList(r.Context(), &t, intParam(r, "limit", 100, 1, 1000))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if es == nil {
		es = []store.Evidence{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"evidence": es})
}

var _ = uuid.Nil
