package itest

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/yansigit/platform-labs/agent-control-plane/internal/auth"
	"github.com/yansigit/platform-labs/agent-control-plane/internal/gateway"
)

func call(t *testing.T, method, url, key, body string) (int, []byte) {
	t.Helper()
	req, _ := http.NewRequest(method, url, bytes.NewBufferString(body))
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

// TestRBACOverHTTP: each role against each route class, through the
// real middleware (authentication + permission check + handler).
func TestRBACOverHTTP(t *testing.T) {
	s := newStack(t, "rbac", gateway.Config{})
	tn, admin := newTenant(t, 30, "enforce")
	keys := map[auth.Role]string{auth.RoleTenantAdmin: admin, auth.RoleOperator: apiKey(t, tn.ID, auth.RoleOperator),
		auth.RoleViewer: apiKey(t, tn.ID, auth.RoleViewer), auth.RoleAuditor: apiKey(t, tn.ID, auth.RoleAuditor)}
	type rc struct {
		method, path, body string
		ok                 map[auth.Role]int // expected status per role
	}
	A, O, V, U := auth.RoleTenantAdmin, auth.RoleOperator, auth.RoleViewer, auth.RoleAuditor
	exp := func(code int, roles ...auth.Role) map[auth.Role]int {
		m := map[auth.Role]int{A: 403, O: 403, V: 403, U: 403}
		for _, r := range roles {
			m[r] = code
		}
		return m
	}
	cases := []rc{
		{"GET", "/v1/agents", "", exp(200, A, O, V, U)},
		{"GET", "/v1/fleet/overview", "", exp(200, A, O, V, U)},
		{"GET", "/v1/telemetry/window", "", exp(200, A, O, V)},
		{"POST", "/v1/policies", `{"agent_group":"*","body":{"heartbeat_interval_s":10}}`, exp(201, A, O)},
		{"POST", "/v1/enrollment-tokens", `{"max_uses":1}`, exp(201, A, O)},
		{"PUT", "/v1/governance/allowlist", `{"patterns":["github/*"]}`, exp(200, A)},
		{"GET", "/v1/governance/inventory", "", exp(200, A, O, V, U)},
		{"GET", "/v1/governance/findings", "", exp(200, A, O, V, U)},
		{"GET", "/v1/audit", "", exp(200, A, U)},
		{"GET", "/v1/audit/export", "", exp(200, A, U)},
		{"GET", "/v1/evidence", "", exp(200, A, U)},
		{"POST", "/v1/api-keys", `{"name":"x","role":"viewer"}`, exp(201, A)},
		{"PATCH", "/v1/tenant/settings", `{"retention_days":14}`, exp(200, A)},
	}
	for _, c := range cases {
		for role, want := range c.ok {
			t.Run(string(role)+" "+c.method+" "+c.path, func(t *testing.T) {
				code, body := call(t, c.method, s.Srv.URL+c.path, keys[role], c.body)
				if code != want {
					t.Fatalf("status %d, want %d: %s", code, want, body)
				}
			})
		}
	}
	// Unauthenticated / malformed / platform-only.
	if code, _ := call(t, "GET", s.Srv.URL+"/v1/agents", "", ""); code != 401 {
		t.Fatalf("no key: %d", code)
	}
	if code, _ := call(t, "GET", s.Srv.URL+"/v1/agents", "acpk.garbage", ""); code != 401 {
		t.Fatalf("garbage key: %d", code)
	}
	if code, _ := call(t, "GET", s.Srv.URL+"/v1/platform/tenants", admin, ""); code != 401 {
		t.Fatalf("tenant admin on platform API: %d", code)
	}
	if code, _ := call(t, "GET", s.Srv.URL+"/v1/platform/tenants", platformToken, ""); code != 200 {
		t.Fatalf("platform token: %d", code)
	}
}

// TestCrossTenantAccessDenied_HTTP: tenant A's admin key naming tenant
// B's resources gets 404 (no existence oracle), and a tampered key that
// claims tenant B is rejected.
func TestCrossTenantAccessDenied_HTTP(t *testing.T) {
	s := newStack(t, "xt", gateway.Config{})
	a, b, _, agentB := twoTenants(t)
	keyA := apiKey(t, a.ID, auth.RoleTenantAdmin)
	for _, p := range []string{"/v1/agents/" + agentB.String(), "/v1/agents/" + agentB.String() + "/telemetry"} {
		code, body := call(t, "GET", s.Srv.URL+p, keyA, "")
		if p == "/v1/agents/"+agentB.String() && code != 404 {
			t.Fatalf("%s: %d %s", p, code, body)
		}
		if code == 200 {
			var out struct {
				Points []any `json:"points"`
			}
			_ = json.Unmarshal(body, &out)
			if len(out.Points) != 0 {
				t.Fatalf("%s leaked %d points", p, len(out.Points))
			}
		}
	}
	// Forge: tenant B's id with tenant A's key id + secret.
	tok, _ := auth.Parse(keyA, auth.KindAPIKey)
	forged := auth.Format(auth.KindAPIKey, b.ID, tok.ID, tok.Secret)
	if code, _ := call(t, "GET", s.Srv.URL+"/v1/agents", forged, ""); code != 401 {
		t.Fatalf("forged tenant in key: %d", code)
	}
}
