package auth

import "testing"

// TestRBACMatrix pins every (role, permission) cell. Changing the
// access model means changing this table, on purpose, in review.
func TestRBACMatrix(t *testing.T) {
	A, O, V, U := RoleTenantAdmin, RoleOperator, RoleViewer, RoleAuditor
	want := map[Permission][]Role{
		PermAgentsRead:        {A, O, V, U},
		PermAgentsWrite:       {A, O},
		PermEnrollmentCreate:  {A, O},
		PermPolicyRead:        {A, O, V, U},
		PermPolicyPush:        {A, O},
		PermTelemetryRead:     {A, O, V},
		PermGovernanceRead:    {A, O, V, U},
		PermAllowlistWrite:    {A},
		PermAuditRead:         {A, U},
		PermAuditExport:       {A, U},
		PermEvidenceRead:      {A, U},
		PermKeysManage:        {A},
		PermTenantSettings:    {A},
		PermTenantSettingRead: {A, O, V, U},
	}
	if len(want) != len(AllPermissions()) {
		t.Fatalf("table covers %d of %d permissions", len(want), len(AllPermissions()))
	}
	for _, p := range AllPermissions() {
		allowed := map[Role]bool{}
		for _, r := range want[p] {
			allowed[r] = true
		}
		for _, r := range Roles {
			t.Run(string(r)+"/"+string(p), func(t *testing.T) {
				if got := Allowed(r, p); got != allowed[r] {
					t.Fatalf("Allowed(%s, %s) = %v, want %v", r, p, got, allowed[r])
				}
			})
		}
	}
}

func TestUnknownRoleDenied(t *testing.T) {
	for _, p := range AllPermissions() {
		if Allowed(Role("platform_admin"), p) || Allowed(Role(""), p) {
			t.Fatalf("unknown role allowed %s", p)
		}
	}
}

// Separation of duties: nobody who can push policy can also manage
// keys except the tenant admin; auditors cannot mutate anything.
func TestSeparationOfDuties(t *testing.T) {
	for _, p := range []Permission{PermAgentsWrite, PermEnrollmentCreate, PermPolicyPush, PermAllowlistWrite, PermKeysManage, PermTenantSettings} {
		if Allowed(RoleAuditor, p) || Allowed(RoleViewer, p) {
			t.Fatalf("read-only role holds mutating permission %s", p)
		}
	}
	if Allowed(RoleOperator, PermAuditExport) || Allowed(RoleOperator, PermKeysManage) {
		t.Fatal("operator must not export audit or manage keys")
	}
	if Allowed(RoleAuditor, PermTelemetryRead) {
		t.Fatal("auditor must not read raw telemetry")
	}
}

func TestValidRole(t *testing.T) {
	for _, r := range Roles {
		if !ValidRole(string(r)) {
			t.Fatal(r)
		}
	}
	if ValidRole("root") {
		t.Fatal("root")
	}
}
