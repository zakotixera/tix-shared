// Package task defines the distributed execution task model, catalog policy
// validation, schedule specifications, attempt records, and deterministic
// task lifecycle state machine.
package task

import (
	"time"

	"github.com/zakotixera/tix-shared/domain/catalog"
	"github.com/zakotixera/tix-shared/domain/order"
	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/id"
	"github.com/zakotixera/tix-shared/money"
)

// Kind classifies the operational objective of a Task.
type Kind string

const (
	KindSnipe       Kind = "snipe"        // Timed high-precision release checkout.
	KindRestockGrab Kind = "restock_grab" // Continuous stock-watch + instant checkout on restock.
	KindStockWatch  Kind = "stock_watch"  // Read-only inventory monitoring and alerting.
	KindPrewarm     Kind = "prewarm"      // Session, DNS/TLS, clock, and prepare-context pre-validation.
)

// TriggerMode specifies how a task initiates execution attempts.
type TriggerMode string

const (
	TriggerTimedRelease TriggerMode = "timed_release"
	TriggerIntervalPoll TriggerMode = "interval_poll"
	TriggerManual       TriggerMode = "manual"
)

// State represents the validated lifecycle phase of a Task.
type State string

const (
	StateDraft       State = "draft"
	StateScheduled   State = "scheduled"
	StatePrewarming  State = "prewarming"
	StateArmed       State = "armed"
	StateRunning     State = "running"
	StateChallenged  State = "challenged"
	StateOrderLocked State = "order_locked"
	StateSucceeded   State = "succeeded"
	StateFailed      State = "failed"
	StateCanceled    State = "canceled"
)

// IsTerminal reports whether the task has reached a final state.
func (s State) IsTerminal() bool {
	switch s {
	case StateSucceeded, StateFailed, StateCanceled:
		return true
	default:
		return false
	}
}

var allowedTransitions = map[State][]State{
	StateDraft:       {StateScheduled, StateRunning, StateCanceled},
	StateScheduled:   {StatePrewarming, StateArmed, StateRunning, StateCanceled, StateFailed},
	StatePrewarming:  {StateArmed, StateRunning, StateChallenged, StateFailed, StateCanceled},
	StateArmed:       {StateRunning, StateCanceled, StateFailed},
	StateRunning:     {StateChallenged, StateOrderLocked, StateSucceeded, StateFailed, StateCanceled},
	StateChallenged:  {StateRunning, StateOrderLocked, StateFailed, StateCanceled},
	StateOrderLocked: {StateSucceeded, StateFailed, StateCanceled},
}

// CanTransition reports whether moving a task from -> to is permitted by the lifecycle DFA.
func CanTransition(from, to State) bool {
	if from == to {
		return true
	}
	for _, allowed := range allowedTransitions[from] {
		if allowed == to {
			return true
		}
	}
	return false
}

// TargetSpec describes what product/SKUs to acquire and with which accounts/buyers/address.
type TargetSpec struct {
	Platform          string       `json:"platform"`
	ProductExternalID string       `json:"product_external_id"`
	CandidateSKUs     []string     `json:"candidate_skus"` // Ordered by preference fallback.
	Quantity          int          `json:"quantity"`
	AccountIDs        []id.ID      `json:"account_ids"`
	BuyerExternalIDs  []string     `json:"buyer_external_ids,omitempty"`
	AddressExternalID string       `json:"address_external_id,omitempty"`
	MaxTotalPrice     *money.Money `json:"max_total_price,omitempty"`
	RequiredNodeTags  []string     `json:"required_node_tags,omitempty"`
}

// ValidateAgainstProduct checks TargetSpec invariants against a fetched catalog.Product
// before arming or executing a task, catching missing real-name buyers, shipping addresses,
// purchase limit violations, or price cap mismatches upfront.
func (ts TargetSpec) ValidateAgainstProduct(prod catalog.Product) error {
	if ts.Platform == "" || ts.Platform != prod.Platform {
		return errx.Errorf(errx.CodeInvalidArgument, "task: platform mismatch (%q vs %q)", ts.Platform, prod.Platform)
	}
	if ts.Quantity <= 0 {
		return errx.New(errx.CodeInvalidArgument, "task: quantity must be >= 1")
	}
	if len(ts.CandidateSKUs) == 0 {
		return errx.New(errx.CodeInvalidArgument, "task: at least one candidate SKU is required")
	}
	if len(ts.AccountIDs) == 0 {
		return errx.New(errx.CodeInvalidArgument, "task: at least one platform account is required")
	}
	if prod.MaxPerOrder > 0 && ts.Quantity > prod.MaxPerOrder {
		return errx.Errorf(errx.CodeOrderLimitReached, "task: quantity %d exceeds product max_per_order %d",
			ts.Quantity, prod.MaxPerOrder)
	}
	switch prod.RealNamePolicy {
	case catalog.RealNameOnePerTicket:
		if len(ts.BuyerExternalIDs) != ts.Quantity {
			return errx.Errorf(errx.CodeInvalidArgument,
				"task: product requires %d real-name buyers (one_per_ticket), got %d",
				ts.Quantity, len(ts.BuyerExternalIDs))
		}
	case catalog.RealNameOnePerOrder:
		if len(ts.BuyerExternalIDs) < 1 {
			return errx.New(errx.CodeInvalidArgument, "task: product requires at least 1 real-name buyer (one_per_order)")
		}
	}
	if prod.RequiresShipping && ts.AddressExternalID == "" {
		return errx.New(errx.CodeInvalidArgument, "task: product requires a shipping address")
	}

	foundAny := false
	for _, cand := range ts.CandidateSKUs {
		sku, ok := prod.FindSKU(cand)
		if !ok {
			continue
		}
		foundAny = true
		if sku.MaxPerOrder > 0 && ts.Quantity > sku.MaxPerOrder {
			return errx.Errorf(errx.CodeOrderLimitReached, "task: quantity %d exceeds SKU %s max_per_order %d",
				ts.Quantity, sku.ExternalID, sku.MaxPerOrder)
		}
		if ts.MaxTotalPrice != nil {
			estTotal, err := sku.EffectivePayableUnit().MulQty(int64(ts.Quantity))
			if err != nil {
				return errx.Wrap(err, errx.CodeInvalidArgument, "task: price calculation error")
			}
			cmp, err := estTotal.Cmp(*ts.MaxTotalPrice)
			if err != nil {
				return errx.Wrap(err, errx.CodeInvalidArgument, "task: currency mismatch on max_total_price")
			}
			if cmp > 0 {
				return errx.Errorf(errx.CodePriceChanged, "task: SKU %s total %s exceeds max_total_price %s",
					sku.ExternalID, estTotal, *ts.MaxTotalPrice)
			}
		}
	}
	if !foundAny {
		return errx.New(errx.CodeNotFound, "task: none of candidate_skus exist on target product")
	}
	return nil
}

// ScheduleSpec configures timing, prewarming, polling cadence, and concurrency limits.
type ScheduleSpec struct {
	Mode             TriggerMode   `json:"mode"`
	ReleaseAt        *time.Time    `json:"release_at,omitempty"`
	PrewarmLead      time.Duration `json:"prewarm_lead,omitempty"`     // e.g. 30s before ReleaseAt.
	FireLeadOffset   time.Duration `json:"fire_lead_offset,omitempty"` // Extra lead on top of RTT/2.
	PollInterval     time.Duration `json:"poll_interval,omitempty"`
	BurstConcurrency int           `json:"burst_concurrency"`
	MaxAttempts      int           `json:"max_attempts"`
}

// AttemptRecord captures telemetry for a single checkout/stock execution attempt.
type AttemptRecord struct {
	AttemptNo     int           `json:"attempt_no"`
	NodeID        id.ID         `json:"node_id"`
	FenceEpoch    uint64        `json:"fence_epoch"`
	SKUExternalID string        `json:"sku_external_id"`
	AccountID     id.ID         `json:"account_id"`
	StartedAt     time.Time     `json:"started_at"`
	RTT           time.Duration `json:"rtt"`
	ErrorCode     errx.Code     `json:"error_code,omitempty"`
	Message       string        `json:"message,omitempty"`
}

// Task is the aggregate root coordinating distributed ticket/shop execution.
type Task struct {
	ID             id.ID        `json:"id"`
	TenantID       id.ID        `json:"tenant_id"`
	WorkspaceID    id.ID        `json:"workspace_id,omitempty"`
	Name           string       `json:"name"`
	Kind           Kind         `json:"kind"`
	State          State        `json:"state"`
	Priority       int          `json:"priority"`
	AssignedNodeID id.ID        `json:"assigned_node_id,omitempty"`
	FenceEpoch     uint64       `json:"fence_epoch"`
	Target         TargetSpec   `json:"target"`
	Schedule       ScheduleSpec `json:"schedule"`
	LockedOrder    *order.Order `json:"locked_order,omitempty"`
	AttemptCount   int          `json:"attempt_count"`
	LastError      *errx.Error  `json:"last_error,omitempty"`
	Version        uint64       `json:"version"` // Optimistic concurrency control version.
	CreatedAt      time.Time    `json:"created_at"`
	UpdatedAt      time.Time    `json:"updated_at"`
}

// TransitionTo validates and applies a state transition, incrementing Version.
func (t *Task) TransitionTo(next State, now time.Time) error {
	if !CanTransition(t.State, next) {
		return errx.Errorf(errx.CodeConflict, "task: illegal state transition %s -> %s", t.State, next)
	}
	if t.State != next {
		t.State = next
		t.UpdatedAt = now
		t.Version++
	}
	return nil
}
