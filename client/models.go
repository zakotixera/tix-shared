package client

import (
	"slices"
	"time"

	"github.com/zakotixera/tix-shared/domain/cluster"
	"github.com/zakotixera/tix-shared/domain/order"
	"github.com/zakotixera/tix-shared/domain/task"
	"github.com/zakotixera/tix-shared/domain/tenant"
	"github.com/zakotixera/tix-shared/id"
	"github.com/zakotixera/tix-shared/notify"
	"github.com/zakotixera/tix-shared/spi"
	"github.com/zakotixera/tix-shared/spi/challenge"
	"github.com/zakotixera/tix-shared/version"
)

// RuntimeMode describes how the MyGo desktop client executes and coordinates tasks.
type RuntimeMode string

const (
	ModeCloudSaaS       RuntimeMode = "cloud_saas"       // Remote control-plane + cloud worker nodes only.
	ModeHybridEdge      RuntimeMode = "hybrid_edge"      // Cloud SaaS connected + local MyGo client registered as ClientEdge node.
	ModeStandaloneLocal RuntimeMode = "standalone_local" // Pure local execution using embedded SPI adapters.
)

// ConnectionState tracks control-plane stream connectivity in the MyGo status bar.
type ConnectionState string

const (
	ConnDisconnected ConnectionState = "disconnected"
	ConnConnecting   ConnectionState = "connecting"
	ConnConnected    ConnectionState = "connected"
	ConnReconnecting ConnectionState = "reconnecting"
)

// OrderCashierAlert surfaces an instant high-priority payment handoff notification
// in MyGo the millisecond any distributed node or local adapter locks an order.
type OrderCashierAlert struct {
	OrderID         id.ID              `json:"order_id"`
	TaskID          id.ID              `json:"task_id"`
	Platform        string             `json:"platform"`
	ExternalOrderNo string             `json:"external_order_no"`
	TotalDisplay    string             `json:"total_display"`
	Payment         *order.PaymentInfo `json:"payment,omitempty"`
	LockedAt        time.Time          `json:"locked_at"`
	Acknowledged    bool               `json:"acknowledged"`
}

// ToastView represents an in-app desktop notification & closed built-in sound cue
// surfaced in the MyGo client via notify.DesktopBackend.
type ToastView struct {
	Title     string          `json:"title"`
	Body      string          `json:"body"`
	ActionURL string          `json:"action_url,omitempty"`
	Priority  notify.Priority `json:"priority"`
	Sound     notify.SoundID  `json:"sound,omitempty"`
	CreatedAt time.Time       `json:"created_at"`
}

// AppSnapshot is the complete, pure-JSON-serializable UI state tree designed for
// zero-lock MyGo Native UI frame rendering and mygo.Bind() TypeScript queries.
type AppSnapshot struct {
	Revision         uint64              `json:"revision"`
	Build            version.Info        `json:"build"`
	Mode             RuntimeMode         `json:"mode"`
	Connection       ConnectionState     `json:"connection"`
	Tenant           *tenant.Tenant      `json:"tenant,omitempty"`
	LocalEdgeNodeID  id.ID               `json:"local_edge_node_id,omitempty"`
	ClockSynced      bool                `json:"clock_synced"`
	ClockOffsetMs    int64               `json:"clock_offset_ms"`
	BestRTTMs        int64               `json:"best_rtt_ms"`
	Platforms        []spi.Descriptor    `json:"platforms"`
	Nodes            []cluster.Node      `json:"nodes"`
	Tasks            []task.Task         `json:"tasks"`
	ActiveChallenges []challenge.Spec    `json:"active_challenges"`
	OrderAlerts      []OrderCashierAlert `json:"order_alerts"`
	RecentToasts     []ToastView         `json:"recent_toasts"`
	LastUpdatedAt    time.Time           `json:"last_updated_at"`
}

func cloneAppSnapshot(in AppSnapshot) AppSnapshot {
	out := in
	out.Platforms = slices.Clone(in.Platforms)
	out.Nodes = slices.Clone(in.Nodes)
	out.Tasks = slices.Clone(in.Tasks)
	out.ActiveChallenges = slices.Clone(in.ActiveChallenges)
	out.OrderAlerts = slices.Clone(in.OrderAlerts)
	out.RecentToasts = slices.Clone(in.RecentToasts)
	return out
}

// EventKind identifies real-time UI delta events emitted over Bridge.Events().
type EventKind string

const (
	EventStateChanged     EventKind = "state.changed"
	EventTaskUpdated      EventKind = "task.updated"
	EventOrderLocked      EventKind = "order.locked"
	EventChallengePrompt  EventKind = "challenge.prompt"
	EventChallengeCleared EventKind = "challenge.cleared"
	EventDesktopToast     EventKind = "notify.toast"
)

// Event is a lightweight notification pushed to MyGo WebView or Native UI listeners.
type Event struct {
	Kind      EventKind          `json:"kind"`
	TaskID    id.ID              `json:"task_id,omitempty"`
	OrderID   id.ID              `json:"order_id,omitempty"`
	Challenge *challenge.Spec    `json:"challenge,omitempty"`
	Alert     *OrderCashierAlert `json:"alert,omitempty"`
	Toast     *ToastView         `json:"toast,omitempty"`
	Timestamp time.Time          `json:"timestamp"`
}
