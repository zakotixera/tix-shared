// Package feature provides lock-free dynamic SaaS feature flags, deterministic
// percentage canary rollouts, and emergency per-platform / per-operation
// kill-switches so operators can halt unsafe upstream adapter traffic instantly
// when a platform silently changes anti-bot/signature rules.
package feature

import (
	"hash/fnv"
	"maps"
	"slices"
	"sync/atomic"

	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/id"
)

// KillSwitch halts all or selected SPI operations for a target platform across
// worker nodes and MyGo clients without binary redeployment.
type KillSwitch struct {
	Platform   string   `json:"platform"`
	Active     bool     `json:"active"`
	BlockedOps []string `json:"blocked_ops,omitempty"` // Empty blocks every operation on Platform.
	Reason     string   `json:"reason,omitempty"`
}

// Flag defines a dynamic boolean feature gate with tenant overrides, plan filters,
// and deterministic basis-point percentage rollout (`0..10000` == `0%..100%`).
type Flag struct {
	Key          string   `json:"key"`
	Enabled      bool     `json:"enabled"`
	RolloutBps   int      `json:"rollout_bps"` // 10000 = 100%, 500 = 5%, 0 = 0% (unless in AllowTenants).
	AllowTenants []id.ID  `json:"allow_tenants,omitempty"`
	DenyTenants  []id.ID  `json:"deny_tenants,omitempty"`
	AllowPlans   []string `json:"allow_plans,omitempty"`
}

// EvalContext supplies tenancy and subscription traits for deterministic flag evaluation.
type EvalContext struct {
	TenantID id.ID
	Plan     string
	StickyID string // Optional fallback bucketing key when TenantID is empty.
}

// Snapshot holds an immutable point-in-time configuration of kill-switches and flags.
type Snapshot struct {
	KillSwitches map[string]KillSwitch `json:"kill_switches,omitempty"`
	Flags        map[string]Flag       `json:"flags,omitempty"`
}

// Gate evaluates kill-switches and feature flags using lock-free atomic reads.
type Gate struct {
	ptr atomic.Pointer[Snapshot]
}

// NewGate initializes a lock-free feature Gate from initial.
func NewGate(initial Snapshot) *Gate {
	g := &Gate{}
	g.Update(initial)
	return g
}

// Update atomically swaps the active kill-switch and feature flag Snapshot.
func (g *Gate) Update(next Snapshot) {
	cp := Snapshot{
		KillSwitches: maps.Clone(next.KillSwitches),
		Flags:        maps.Clone(next.Flags),
	}
	g.ptr.Store(&cp)
}

// CheckPlatformOp returns nil if (platform, op) is permitted, or CodePlatformMaintenance
// if an active emergency KillSwitch blocks the platform/operation.
func (g *Gate) CheckPlatformOp(platform, op string) error {
	snap := g.ptr.Load()
	if snap == nil {
		return nil
	}
	ks, ok := snap.KillSwitches[platform]
	if !ok || !ks.Active {
		return nil
	}
	if len(ks.BlockedOps) == 0 || slices.Contains(ks.BlockedOps, op) {
		reason := ks.Reason
		if reason == "" {
			reason = "emergency platform kill-switch engaged"
		}
		return errx.New(errx.CodePlatformMaintenance, reason).
			WithPlatform(platform, "KILL_SWITCH").
			WithOp(op)
	}
	return nil
}

// Enabled evaluates flagKey deterministically for ec.
func (g *Gate) Enabled(flagKey string, ec EvalContext) bool {
	snap := g.ptr.Load()
	if snap == nil {
		return false
	}
	f, ok := snap.Flags[flagKey]
	if !ok || !f.Enabled {
		return false
	}
	if !ec.TenantID.IsZero() && slices.Contains(f.DenyTenants, ec.TenantID) {
		return false
	}
	if !ec.TenantID.IsZero() && slices.Contains(f.AllowTenants, ec.TenantID) {
		return true
	}
	if len(f.AllowPlans) > 0 && !slices.Contains(f.AllowPlans, ec.Plan) {
		return false
	}
	if f.RolloutBps >= 10000 {
		return true
	}
	if f.RolloutBps <= 0 {
		return false
	}
	bucketKey := ec.TenantID.String()
	if bucketKey == "" {
		bucketKey = ec.StickyID
	}
	if bucketKey == "" {
		return false
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(flagKey + ":" + bucketKey))
	bucket := int(h.Sum32() % 10000)
	return bucket < f.RolloutBps
}
