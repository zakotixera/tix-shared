package feature

import (
	"fmt"
	"testing"

	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/id"
)

func TestKillSwitchAndDeterministicCanaryRollout(t *testing.T) {
	vipTenant := id.MustNew(id.PrefixTenant)
	blockedTenant := id.MustNew(id.PrefixTenant)

	gate := NewGate(Snapshot{
		KillSwitches: map[string]KillSwitch{
			"bilishow": {
				Platform:   "bilishow",
				Active:     true,
				BlockedOps: []string{"order.submit"},
				Reason:     "upstream gaia risk signature update in progress",
			},
		},
		Flags: map[string]Flag{
			"fast_prepare_v2": {
				Key:          "fast_prepare_v2",
				Enabled:      true,
				RolloutBps:   5000, // 50%
				AllowTenants: []id.ID{vipTenant},
				DenyTenants:  []id.ID{blockedTenant},
			},
		},
	})

	// Catalog read still allowed while order.submit is emergency-halted!
	if err := gate.CheckPlatformOp("bilishow", "catalog.get"); err != nil {
		t.Fatalf("expected catalog.get allowed, got %v", err)
	}
	if err := gate.CheckPlatformOp("bilishow", "order.submit"); !errx.IsCode(err, errx.CodePlatformMaintenance) {
		t.Fatalf("expected CodePlatformMaintenance on killed op, got %v", err)
	}

	if !gate.Enabled("fast_prepare_v2", EvalContext{TenantID: vipTenant}) {
		t.Fatalf("expected VIP allow-listed tenant enabled")
	}
	if gate.Enabled("fast_prepare_v2", EvalContext{TenantID: blockedTenant}) {
		t.Fatalf("expected deny-listed tenant disabled")
	}

	// Verify 50% rollout distributes deterministically across 200 synthetic tenants.
	enabledCount := 0
	for i := 0; i < 200; i++ {
		ec := EvalContext{StickyID: fmt.Sprintf("tenant_%d", i)}
		first := gate.Enabled("fast_prepare_v2", ec)
		second := gate.Enabled("fast_prepare_v2", ec)
		if first != second {
			t.Fatalf("non-deterministic rollout evaluation!")
		}
		if first {
			enabledCount++
		}
	}
	if enabledCount < 70 || enabledCount > 130 {
		t.Fatalf("expected ~50%% (70..130 of 200) enabled, got %d", enabledCount)
	}
}
