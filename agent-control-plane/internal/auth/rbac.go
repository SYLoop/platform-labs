package auth

// Role is a tenant-scoped RBAC role.
type Role string

const (
	RoleTenantAdmin Role = "tenant_admin"
	RoleOperator    Role = "operator"
	RoleViewer      Role = "viewer"
	RoleAuditor     Role = "auditor"
)

// Roles lists the valid tenant roles.
var Roles = []Role{RoleTenantAdmin, RoleOperator, RoleViewer, RoleAuditor}

// ValidRole reports whether r is a known role.
func ValidRole(r string) bool {
	for _, x := range Roles {
		if string(x) == r {
			return true
		}
	}
	return false
}

// Permission is one action on the API surface.
type Permission string

const (
	PermAgentsRead        Permission = "agents:read"
	PermAgentsWrite       Permission = "agents:write"
	PermEnrollmentCreate  Permission = "enrollment:create"
	PermPolicyRead        Permission = "policy:read"
	PermPolicyPush        Permission = "policy:push"
	PermTelemetryRead     Permission = "telemetry:read"
	PermGovernanceRead    Permission = "governance:read"
	PermAllowlistWrite    Permission = "allowlist:write"
	PermAuditRead         Permission = "audit:read"
	PermAuditExport       Permission = "audit:export"
	PermEvidenceRead      Permission = "evidence:read"
	PermKeysManage        Permission = "keys:manage"
	PermTenantSettings    Permission = "tenant:settings"
	PermTenantSettingRead Permission = "tenant:read"
)

// matrix is the whole RBAC model in one table (docs/controls-mapping.md
// CC6.3 points here; internal/auth/rbac_test.go pins every cell).
//
// Separation of duties: operators change fleet state but cannot read
// or export the audit trail or manage credentials; auditors read the
// audit trail, governance findings and evidence but cannot change
// anything and cannot read raw telemetry.
var matrix = map[Role]map[Permission]bool{
	RoleTenantAdmin: set(PermAgentsRead, PermAgentsWrite, PermEnrollmentCreate, PermPolicyRead, PermPolicyPush,
		PermTelemetryRead, PermGovernanceRead, PermAllowlistWrite, PermAuditRead, PermAuditExport,
		PermEvidenceRead, PermKeysManage, PermTenantSettings, PermTenantSettingRead),
	RoleOperator: set(PermAgentsRead, PermAgentsWrite, PermEnrollmentCreate, PermPolicyRead, PermPolicyPush,
		PermTelemetryRead, PermGovernanceRead, PermTenantSettingRead),
	RoleViewer: set(PermAgentsRead, PermPolicyRead, PermTelemetryRead, PermGovernanceRead, PermTenantSettingRead),
	RoleAuditor: set(PermAgentsRead, PermPolicyRead, PermGovernanceRead, PermAuditRead, PermAuditExport,
		PermEvidenceRead, PermTenantSettingRead),
}

func set(ps ...Permission) map[Permission]bool {
	m := make(map[Permission]bool, len(ps))
	for _, p := range ps {
		m[p] = true
	}
	return m
}

// Allowed reports whether role r holds permission p. Unknown roles hold
// nothing (deny by default).
func Allowed(r Role, p Permission) bool {
	return matrix[r][p]
}

// AllPermissions lists every permission (for tests and docs).
func AllPermissions() []Permission {
	return []Permission{PermAgentsRead, PermAgentsWrite, PermEnrollmentCreate, PermPolicyRead, PermPolicyPush,
		PermTelemetryRead, PermGovernanceRead, PermAllowlistWrite, PermAuditRead, PermAuditExport,
		PermEvidenceRead, PermKeysManage, PermTenantSettings, PermTenantSettingRead}
}
