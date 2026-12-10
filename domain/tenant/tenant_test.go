package tenant

import (
	"testing"

	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/id"
)

func TestTenantQuotaAndMemberRBAC(t *testing.T) {
	ent := DefaultEntitlements(PlanPro)
	ent.AllowedPlatforms = []string{"bilishow", "comicup"}

	ten := Tenant{
		ID:           id.MustNew(id.PrefixTenant),
		Slug:         "zako-studio",
		Status:       StatusActive,
		Plan:         PlanPro,
		Entitlements: ent,
	}

	if err := ten.CheckTaskAdmission(QuotaUsage{ActiveTasks: 3}, "bilishow"); err != nil {
		t.Fatalf("expected admission success, got %v", err)
	}
	if err := ten.CheckTaskAdmission(QuotaUsage{ActiveTasks: 3}, "damai"); !errx.IsCode(err, errx.CodePlanRestricted) {
		t.Fatalf("expected CodePlanRestricted, got %v", err)
	}
	if err := ten.CheckTaskAdmission(QuotaUsage{ActiveTasks: 16}, "bilishow"); !errx.IsCode(err, errx.CodeQuotaExceeded) {
		t.Fatalf("expected CodeQuotaExceeded, got %v", err)
	}

	op := Member{UserID: id.MustNew(id.PrefixUser), TenantID: ten.ID, Role: RoleOperator}
	if err := op.Authorize(PermTaskExecute); err != nil {
		t.Fatalf("operator should execute tasks: %v", err)
	}
	if err := op.Authorize(PermTenantBilling); !errx.IsCode(err, errx.CodePermissionDenied) {
		t.Fatalf("operator must not access billing: %v", err)
	}
}
