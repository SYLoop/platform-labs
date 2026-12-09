// Package api is the tenant management API and the platform API.
//
// Every request gets a request id, a deadline (propagated through the
// service and store layers into the PostgreSQL query), authentication
// (tenant API key or platform token) and an RBAC check against the
// route's permission before the handler runs.
package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"go.opentelemetry.io/otel/trace"

	"github.com/SYProds/platform-labs/agent-control-plane/internal/auth"
	"github.com/SYProds/platform-labs/agent-control-plane/internal/metrics"
	"github.com/SYProds/platform-labs/agent-control-plane/internal/service"
	"github.com/SYProds/platform-labs/agent-control-plane/internal/store"
)

type API struct {
	Svc           *service.Service
	Log           *slog.Logger
	PlatformToken string        // raw; compared by hash in constant time
	Timeout       time.Duration // per request; default 10s
	Gateway       http.Handler  // agent WebSocket endpoint
	Ready         func() bool
}

// Principal is the authenticated caller.
type Principal struct {
	Tenant   uuid.UUID
	Role     auth.Role
	KeyID    uuid.UUID
	Name     string
	Platform bool
}

func (p Principal) actor(r *http.Request) store.Actor {
	if p.Platform {
		return store.Actor{Name: "platform", Role: "platform_admin", RequestID: reqID(r)}
	}
	return store.Actor{Name: "apikey:" + p.KeyID.String() + ":" + p.Name, Role: string(p.Role), RequestID: reqID(r)}
}

type ctxKey int

const reqIDKey ctxKey = 1

func reqID(r *http.Request) string { s, _ := r.Context().Value(reqIDKey).(string); return s }

type statusWriter struct {
	http.ResponseWriter
	code int
}

func (w *statusWriter) WriteHeader(c int)           { w.code = c; w.ResponseWriter.WriteHeader(c) }
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Handler builds the public mux.
func (a *API) Handler() http.Handler {
	if a.Timeout <= 0 {
		a.Timeout = 10 * time.Second
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if a.Ready != nil && !a.Ready() {
			http.Error(w, "draining", http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte("ready"))
	})
	if a.Gateway != nil {
		mux.Handle("GET /v1/agent/connect", a.Gateway)
	}
	mux.HandleFunc("POST /v1/enroll", a.wrap("enroll", a.enroll))

	// Platform API.
	mux.HandleFunc("POST /v1/platform/tenants", a.platform("platform_tenant_create", a.createTenant))
	mux.HandleFunc("GET /v1/platform/tenants", a.platform("platform_tenant_list", a.listTenants))
	mux.HandleFunc("DELETE /v1/platform/tenants/{id}", a.platform("platform_tenant_erase", a.eraseTenant))
	mux.HandleFunc("POST /v1/platform/retention/run", a.platform("platform_retention", a.runRetention))
	mux.HandleFunc("GET /v1/platform/evidence", a.platform("platform_evidence", a.platformEvidence))

	// Tenant API.
	t := func(pattern, route string, p auth.Permission, h func(http.ResponseWriter, *http.Request, Principal)) {
		mux.HandleFunc(pattern, a.tenant(route, p, h))
	}
	t("GET /v1/me", "me", auth.PermTenantSettingRead, a.me)
	t("PATCH /v1/tenant/settings", "tenant_settings", auth.PermTenantSettings, a.updateSettings)
	t("POST /v1/api-keys", "apikey_create", auth.PermKeysManage, a.createKey)
	t("POST /v1/enrollment-tokens", "enrollment_create", auth.PermEnrollmentCreate, a.createEnrollment)
	t("GET /v1/agents", "agents_list", auth.PermAgentsRead, a.listAgents)
	t("GET /v1/agents/{id}", "agent_get", auth.PermAgentsRead, a.getAgent)
	t("GET /v1/agents/{id}/telemetry", "agent_telemetry", auth.PermTelemetryRead, a.agentTelemetry)
	t("GET /v1/fleet/status", "fleet_status", auth.PermAgentsRead, a.fleetStatus)
	t("GET /v1/fleet/overview", "fleet_overview", auth.PermAgentsRead, a.fleetOverview)
	t("GET /v1/telemetry/window", "telemetry_window", auth.PermTelemetryRead, a.telemetryWindow)
	t("GET /v1/policies", "policy_list", auth.PermPolicyRead, a.listPolicies)
	t("POST /v1/policies", "policy_push", auth.PermPolicyPush, a.pushPolicy)
	t("GET /v1/policies/rollout", "policy_rollout", auth.PermPolicyRead, a.rollout)
	t("GET /v1/policies/effective", "policy_effective", auth.PermPolicyRead, a.effective)
	t("GET /v1/governance/allowlist", "allowlist_get", auth.PermGovernanceRead, a.getAllowlist)
	t("PUT /v1/governance/allowlist", "allowlist_put", auth.PermAllowlistWrite, a.putAllowlist)
	t("GET /v1/governance/inventory", "inventory", auth.PermGovernanceRead, a.inventory)
	t("GET /v1/governance/findings", "findings", auth.PermGovernanceRead, a.findings)
	t("GET /v1/governance/redactions", "redactions", auth.PermGovernanceRead, a.redactions)
	t("GET /v1/governance/tool-calls/{id}", "toolcall_get", auth.PermGovernanceRead, a.toolCall)
	t("GET /v1/audit", "audit_list", auth.PermAuditRead, a.auditList)
	t("GET /v1/audit/export", "audit_export", auth.PermAuditExport, a.auditExport)
	t("GET /v1/evidence", "evidence", auth.PermEvidenceRead, a.evidence)
	return mux
}

// wrap adds request id, deadline and metrics.
func (a *API) wrap(route string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		id := r.Header.Get("X-Request-ID")
		if id == "" || len(id) > 64 {
			id = uuid.NewString()
		}
		ctx, cancel := context.WithTimeout(context.WithValue(r.Context(), reqIDKey, id), a.Timeout)
		defer cancel()
		sw := &statusWriter{ResponseWriter: w, code: 200}
		sw.Header().Set("X-Request-ID", id)
		trace.SpanFromContext(ctx).SetName(r.Method + " " + route)
		h(sw, r.WithContext(ctx))
		metrics.HTTPRequests.WithLabelValues(route, strconv.Itoa(sw.code)).Observe(time.Since(start).Seconds())
	}
}

func (a *API) platform(route string, h func(http.ResponseWriter, *http.Request, Principal)) http.HandlerFunc {
	return a.wrap(route, func(w http.ResponseWriter, r *http.Request) {
		tok := auth.BearerToken(r.Header.Get("Authorization"))
		if a.PlatformToken == "" || tok == "" {
			writeErr(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		x, y := sha256.Sum256([]byte(tok)), sha256.Sum256([]byte(a.PlatformToken))
		if subtle.ConstantTimeCompare(x[:], y[:]) != 1 {
			writeErr(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		h(w, r, Principal{Platform: true})
	})
}

// Authenticate resolves a tenant API key into a principal.
func (a *API) Authenticate(ctx context.Context, header string) (Principal, error) {
	tok, err := auth.Parse(auth.BearerToken(header), auth.KindAPIKey)
	if err != nil {
		return Principal{}, store.ErrForbidden
	}
	k, err := a.Svc.Store.LookupAPIKey(ctx, tok.Tenant, tok.ID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return Principal{}, store.ErrForbidden
		}
		return Principal{}, err
	}
	if k.RevokedAt != nil || !auth.Verify(tok.Secret, k.SecretHash) {
		return Principal{}, store.ErrForbidden
	}
	return Principal{Tenant: tok.Tenant, Role: auth.Role(k.Role), KeyID: k.ID, Name: k.Name}, nil
}

func (a *API) tenant(route string, perm auth.Permission, h func(http.ResponseWriter, *http.Request, Principal)) http.HandlerFunc {
	return a.wrap(route, func(w http.ResponseWriter, r *http.Request) {
		p, err := a.Authenticate(r.Context(), r.Header.Get("Authorization"))
		if err != nil {
			if errors.Is(err, store.ErrForbidden) {
				writeErr(w, http.StatusUnauthorized, "unauthorized")
				return
			}
			a.fail(w, r, err)
			return
		}
		if !auth.Allowed(p.Role, perm) {
			writeErr(w, http.StatusForbidden, "role "+string(p.Role)+" lacks "+string(perm))
			return
		}
		h(w, r, p)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func (a *API) fail(w http.ResponseWriter, r *http.Request, err error) {
	var pe *pgconn.PgError
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusNotFound, "not found")
	case errors.Is(err, store.ErrForbidden):
		writeErr(w, http.StatusForbidden, "forbidden")
	case errors.Is(err, store.ErrConflict):
		writeErr(w, http.StatusConflict, "conflict")
	case errors.Is(err, store.ErrValidation):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, context.DeadlineExceeded):
		writeErr(w, http.StatusGatewayTimeout, "deadline exceeded")
	case errors.As(err, &pe) && pe.Code == "42501":
		// insufficient_privilege, e.g. a row-level security violation
		writeErr(w, http.StatusForbidden, "forbidden")
	default:
		a.Log.ErrorContext(r.Context(), "request failed", "path", r.URL.Path, "request_id", reqID(r), "err", err)
		writeErr(w, http.StatusInternalServerError, "internal error")
	}
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return errors.Join(store.ErrValidation, err)
	}
	return nil
}

func intParam(r *http.Request, name string, def, min, max int) int {
	v, err := strconv.Atoi(r.URL.Query().Get(name))
	if err != nil {
		return def
	}
	if v < min {
		return min
	}
	if v > max {
		return max
	}
	return v
}

func pathUUID(r *http.Request, name string) (uuid.UUID, error) {
	id, err := uuid.Parse(r.PathValue(name))
	if err != nil {
		return id, errors.Join(store.ErrValidation, errors.New("invalid "+name))
	}
	return id, nil
}

func validName(s string, max int) bool {
	s = strings.TrimSpace(s)
	return s != "" && len(s) <= max
}
