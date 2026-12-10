package cluster

import (
	"testing"
	"time"

	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/id"
	"github.com/zakotixera/tix-shared/version"
)

func TestNodeEligibilityPlacementScoreAndLeaseFence(t *testing.T) {
	tenA := id.MustNew(id.PrefixTenant)
	tenB := id.MustNew(id.PrefixTenant)

	fastNode := Node{
		ID:            id.MustNew(id.PrefixNode),
		Mode:          ModeDedicatedWorker,
		Status:        NodeOnline,
		OwnerTenantID: tenA,
		Tags:          []string{"cn-east"},
		Capabilities: NodeCapabilities{
			Platforms:  []string{"bilishow", "biligoods"},
			MaxSlots:   32,
			SPIVersion: version.SPIContractVersion.String(),
		},
		Metrics: NodeMetrics{
			ActiveTasks:   4,
			ClockSynced:   true,
			PlatformRTTMs: map[string]int64{"bilishow": 18},
		},
	}

	slowNode := fastNode
	slowNode.ID = id.MustNew(id.PrefixNode)
	slowNode.Mode = ModeSharedWorker
	slowNode.OwnerTenantID = ""
	slowNode.Metrics = NodeMetrics{
		ActiveTasks:   28,
		ClockSynced:   false,
		PlatformRTTMs: map[string]int64{"bilishow": 220},
	}

	if !fastNode.CanAccept(tenA, "bilishow", []string{"cn-east"}) {
		t.Fatalf("expected dedicated node to accept owner tenant")
	}
	if fastNode.CanAccept(tenB, "bilishow", nil) {
		t.Fatalf("dedicated node must reject foreign tenant")
	}
	if fastNode.PlacementScore("bilishow") <= slowNode.PlacementScore("bilishow") {
		t.Fatalf("expected fastNode score > slowNode score")
	}

	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	lease := Lease{
		ID:         id.MustNew(id.PrefixLease),
		TaskID:     id.MustNew(id.PrefixTask),
		NodeID:     fastNode.ID,
		Epoch:      7,
		AcquiredAt: now,
		ExpiresAt:  now.Add(15 * time.Second),
	}

	if err := lease.ValidateFence(fastNode.ID, 7, now.Add(5*time.Second)); err != nil {
		t.Fatalf("valid fence rejected: %v", err)
	}
	if err := lease.ValidateFence(slowNode.ID, 6, now.Add(5*time.Second)); !errx.IsCode(err, errx.CodeFenceRejected) {
		t.Fatalf("expected CodeFenceRejected for stale epoch, got %v", err)
	}
	if err := lease.ValidateFence(fastNode.ID, 7, now.Add(20*time.Second)); !errx.IsCode(err, errx.CodeLeaseExpired) {
		t.Fatalf("expected CodeLeaseExpired, got %v", err)
	}
}
