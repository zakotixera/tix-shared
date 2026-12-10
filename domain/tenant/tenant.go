// Package tenant models multi-tenant SaaS organizations, workspaces, RBAC roles,
// permission bitmasks, subscription plans, and quota entitlement checks.
package tenant

import (
	"slices"
	"time"

	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/id"
)

type PlanTier string

const (
	PlanFree       PlanTier = "free"
	PlanPro        PlanTier = "pro"
	PlanTeam       PlanTier = "team"
	PlanEnterprise PlanTier = "enterprise"
)

type Status string

const (
	StatusActive    Status = "active"
	StatusSuspended Status = "suspended"
	StatusArchived  Status = "archived"
)

type Role string

const (
	RoleOwner    Role = "owner"
	RoleAdmin    Role = "admin"
	RoleOperator Role = "operator"
	RoleViewer   Role = "viewer"
)

// Permission is a bitmask of workspace/tenant capabilities.
type Permission uint32

const (
	PermTaskRead Permission = 1 << iota
	PermTaskWrite
	PermTaskExecute
	PermAccountManage
	PermNodeManage
	PermMemberManage
	PermTenantBilling

	PermAll = PermTaskRead | PermTaskWrite | PermTaskExecute |
		PermAccountManage | PermNodeManage | PermMemberManage | PermTenantBilling
)

// Permissions returns the default permission grant for a Role.
func (r Role) Permissions() Permission {
	switch r {
	case RoleOwner:
		return PermAll
	case RoleAdmin:
		return PermAll &^ PermTenantBilling
	case RoleOperator:
		return PermTaskRead | PermTaskWrite | PermTaskExecute | PermAccountManage
	case RoleViewer:
		return PermTaskRead
	default:
		return 0
	}
}

// Entitlements defines plan limits enforced by SaaS control-plane admission.
type Entitlements struct {
	MaxConcurrentTasks  int      `json:"max_concurrent_tasks"`
	MaxWorkerNodes      int      `json:"max_worker_nodes"`
	MaxPlatformAccounts int      `json:"max_platform_accounts"`
	AllowDedicatedNodes bool     `json:"allow_dedicated_nodes"`
	AllowCustomProxies  bool     `json:"allow_custom_proxies"`
	AllowedPlatforms    []string `json:"allowed_platforms,omitempty"` // Empty = all registered platforms.
}

// DefaultEntitlements returns baseline quotas for tier.
func DefaultEntitlements(tier PlanTier) Entitlements {
	switch tier {
	case PlanEnterprise:
		return Entitlements{
			MaxConcurrentTasks:  500,
			MaxWorkerNodes:      128,
			MaxPlatformAccounts: 2000,
			AllowDedicatedNodes: true,
			AllowCustomProxies:  true,
		}
	case PlanTeam:
		return Entitlements{
			MaxConcurrentTasks:  64,
			MaxWorkerNodes:      16,
			MaxPlatformAccounts: 200,
			AllowDedicatedNodes: true,
			AllowCustomProxies:  true,
		}
	case PlanPro:
		return Entitlements{
			MaxConcurrentTasks:  16,
			MaxWorkerNodes:      4,
			MaxPlatformAccounts: 32,
			AllowDedicatedNodes: false,
			AllowCustomProxies:  true,
		}
	default:
		return Entitlements{
			MaxConcurrentTasks:  2,
			MaxWorkerNodes:      1,
			MaxPlatformAccounts: 4,
			AllowDedicatedNodes: false,
			AllowCustomProxies:  false,
		}
	}
}

// QuotaUsage summarizes a tenant's live resource consumption.
type QuotaUsage struct {
	ActiveTasks      int `json:"active_tasks"`
	RegisteredNodes  int `json:"registered_nodes"`
	PlatformAccounts int `json:"platform_accounts"`
}

// Tenant represents an isolated SaaS customer organization.
type Tenant struct {
	ID           id.ID        `json:"id"`
	Slug         string       `json:"slug"`
	Name         string       `json:"name"`
	Status       Status       `json:"status"`
	Plan         PlanTier     `json:"plan"`
	Entitlements Entitlements `json:"entitlements"`
	CreatedAt    time.Time    `json:"created_at"`
	UpdatedAt    time.Time    `json:"updated_at"`
}

// CheckTaskAdmission verifies tenant status, platform entitlement, and concurrent task quota.
func (t Tenant) CheckTaskAdmission(usage QuotaUsage, platform string) error {
	if t.Status != StatusActive {
		return errx.Errorf(errx.CodeTenantSuspended, "tenant %s is %s", t.ID, t.Status)
	}
	if len(t.Entitlements.AllowedPlatforms) > 0 && !slices.Contains(t.Entitlements.AllowedPlatforms, platform) {
		return errx.Errorf(errx.CodePlanRestricted, "platform %q is not enabled on plan %s", platform, t.Plan)
	}
	if usage.ActiveTasks >= t.Entitlements.MaxConcurrentTasks {
		return errx.Errorf(errx.CodeQuotaExceeded, "concurrent task quota reached (%d/%d)",
			usage.ActiveTasks, t.Entitlements.MaxConcurrentTasks)
	}
	return nil
}

// Workspace partitions tasks, accounts, and team members inside a Tenant.
type Workspace struct {
	ID        id.ID     `json:"id"`
	TenantID  id.ID     `json:"tenant_id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}

// Member binds a user to a Tenant/Workspace with role and optional custom permission overrides.
type Member struct {
	UserID      id.ID      `json:"user_id"`
	TenantID    id.ID      `json:"tenant_id"`
	WorkspaceID id.ID      `json:"workspace_id,omitempty"`
	Role        Role       `json:"role"`
	ExtraPerms  Permission `json:"extra_perms,omitempty"`
}

// Authorize returns nil if the member holds all bits in required, or CodePermissionDenied otherwise.
func (m Member) Authorize(required Permission) error {
	effective := m.Role.Permissions() | m.ExtraPerms
	if effective&required != required {
		return errx.Errorf(errx.CodePermissionDenied, "role %s lacks required permission mask 0x%x", m.Role, uint32(required))
	}
	return nil
}
