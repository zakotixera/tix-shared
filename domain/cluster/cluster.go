// Package cluster models distributed control-plane, shared/dedicated worker,
// and MyGo client-embedded edge nodes, placement affinity scoring, and
// epoch-fenced task execution leases.
package cluster

import (
	"slices"
	"time"

	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/id"
	"github.com/zakotixera/tix-shared/version"
)

// NodeMode describes the deployment role and tenancy isolation of a node.
type NodeMode string

const (
	ModeControl         NodeMode = "control"
	ModeSharedWorker    NodeMode = "shared_worker"
	ModeDedicatedWorker NodeMode = "dedicated_worker"
	ModeClientEdge      NodeMode = "client_edge" // Embedded local worker inside a MyGo client.
)

// NodeStatus reflects liveness and scheduling eligibility.
type NodeStatus string

const (
	NodeOnline   NodeStatus = "online"
	NodeDraining NodeStatus = "draining"
	NodeDegraded NodeStatus = "degraded"
	NodeOffline  NodeStatus = "offline"
)

// NodeCapabilities declares static execution traits advertised at node registration.
type NodeCapabilities struct {
	Platforms    []string `json:"platforms"`
	MaxSlots     int      `json:"max_slots"`
	HasProxyPool bool     `json:"has_proxy_pool"`
	Region       string   `json:"region"`
	GOOS         string   `json:"goos"`
	GOARCH       string   `json:"goarch"`
	SPIVersion   string   `json:"spi_version"`
}

// NodeMetrics captures dynamic telemetry reported on every node heartbeat.
type NodeMetrics struct {
	ActiveTasks   int              `json:"active_tasks"`
	CPUPercent    float64          `json:"cpu_percent"`
	MemPercent    float64          `json:"mem_percent"`
	ClockSynced   bool             `json:"clock_synced"`
	ClockOffsetMs int64            `json:"clock_offset_ms"`
	PlatformRTTMs map[string]int64 `json:"platform_rtt_ms,omitempty"`
}

// Node represents a registered execution or control node in the tix cluster.
type Node struct {
	ID            id.ID            `json:"id"`
	Name          string           `json:"name"`
	Mode          NodeMode         `json:"mode"`
	Status        NodeStatus       `json:"status"`
	OwnerTenantID id.ID            `json:"owner_tenant_id,omitempty"` // Required for DedicatedWorker & ClientEdge.
	Tags          []string         `json:"tags,omitempty"`
	Capabilities  NodeCapabilities `json:"capabilities"`
	Metrics       NodeMetrics      `json:"metrics"`
	LastHeartbeat time.Time        `json:"last_heartbeat"`
}

// CanAccept reports whether n is online, authorized for tenantID, supports platform,
// satisfies requiredTags, has spare task slots, and runs a compatible SPI contract.
func (n Node) CanAccept(tenantID id.ID, platform string, requiredTags []string) bool {
	if n.Status != NodeOnline || n.Mode == ModeControl {
		return false
	}
	if (n.Mode == ModeDedicatedWorker || n.Mode == ModeClientEdge) && n.OwnerTenantID != tenantID {
		return false
	}
	if n.Metrics.ActiveTasks >= n.Capabilities.MaxSlots || n.Capabilities.MaxSlots <= 0 {
		return false
	}
	if !slices.Contains(n.Capabilities.Platforms, platform) {
		return false
	}
	for _, tag := range requiredTags {
		if !slices.Contains(n.Tags, tag) {
			return false
		}
	}
	if n.Capabilities.SPIVersion != "" {
		sv, err := version.ParseSemVer(n.Capabilities.SPIVersion)
		if err != nil || !sv.CompatibleWith(version.SPIContractVersion) {
			return false
		}
	}
	return true
}

// PlacementScore computes an affinity score (>0 better) balancing free capacity,
// upstream platform RTT, and clock synchronization readiness.
func (n Node) PlacementScore(platform string) int {
	if n.Capabilities.MaxSlots <= 0 {
		return 0
	}
	freeRatio := float64(n.Capabilities.MaxSlots-n.Metrics.ActiveTasks) / float64(n.Capabilities.MaxSlots)
	if freeRatio < 0 {
		freeRatio = 0
	}
	score := int(freeRatio * 500)
	if n.Metrics.ClockSynced {
		score += 200
	}
	if rtt, ok := n.Metrics.PlatformRTTMs[platform]; ok && rtt > 0 {
		// Reward sub-300ms RTT up to +300 points.
		rttBonus := 300 - int(rtt)
		if rttBonus > 0 {
			score += rttBonus
		}
	}
	if n.Metrics.CPUPercent > 85 {
		score -= 250
	}
	return score
}

// Lease grants a single worker node exclusive right to execute a Task under a
// monotonically increasing fencing Epoch, preventing split-brain double execution.
type Lease struct {
	ID         id.ID     `json:"id"`
	TaskID     id.ID     `json:"task_id"`
	NodeID     id.ID     `json:"node_id"`
	Epoch      uint64    `json:"epoch"`
	AcquiredAt time.Time `json:"acquired_at"`
	ExpiresAt  time.Time `json:"expires_at"`
}

// ValidateFence rejects stale node writers or expired leases.
func (l Lease) ValidateFence(writerNode id.ID, writerEpoch uint64, now time.Time) error {
	if writerEpoch < l.Epoch || writerNode != l.NodeID {
		return errx.Errorf(errx.CodeFenceRejected,
			"stale worker fence (node=%s epoch=%d, current node=%s epoch=%d)",
			writerNode, writerEpoch, l.NodeID, l.Epoch)
	}
	if !now.Before(l.ExpiresAt) {
		return errx.Errorf(errx.CodeLeaseExpired, "lease %s expired at %s", l.ID, l.ExpiresAt.Format(time.RFC3339))
	}
	return nil
}
