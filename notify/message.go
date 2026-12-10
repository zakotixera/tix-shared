// Package notify provides multi-channel alerting, priority routing, storm
// deduplication, SSRF-guarded signed webhooks, STARTTLS/TLS SMTP email, IM push
// adapters (Bark, PushPlus, ServerChan, DingTalk, Feishu, WeCom, Telegram), and
// closed-audio-track desktop notification hooks for MyGo clients.
package notify

import (
	"fmt"
	"strings"
	"time"

	"github.com/zakotixera/tix-shared/domain/order"
	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/id"
	"github.com/zakotixera/tix-shared/spi/challenge"
)

// Category classifies the business event triggering a notification.
type Category string

const (
	CategoryOrderLocked       Category = "order.locked"
	CategoryChallengeRequired Category = "challenge.required"
	CategorySessionExpired    Category = "session.expired"
	CategoryStockAlert        Category = "stock.alert"
	CategoryTaskFailed        Category = "task.failed"
	CategoryNodeAlert         Category = "node.alert"
	CategorySystem            Category = "system.notice"
)

// Priority governs routing thresholds, mobile Focus/DND breakthrough, and desktop sound cues.
type Priority string

const (
	PriorityLow           Priority = "low"
	PriorityNormal        Priority = "normal"
	PriorityHigh          Priority = "high"
	PriorityTimeSensitive Priority = "time_sensitive"
	PriorityCritical      Priority = "critical"
)

func (p Priority) rank() int {
	switch p {
	case PriorityLow:
		return 1
	case PriorityNormal, "":
		return 2
	case PriorityHigh:
		return 3
	case PriorityTimeSensitive:
		return 4
	case PriorityCritical:
		return 5
	default:
		return 0
	}
}

// AtLeast reports whether p meets or exceeds threshold priority.
func (p Priority) AtLeast(threshold Priority) bool {
	return p.rank() >= threshold.rank()
}

// SoundID is a closed allow-list of built-in notification sound tracks.
// Callers select a registered SoundID and can never pass arbitrary file paths or URLs.
type SoundID string

const (
	SoundNone     SoundID = ""
	SoundZako     SoundID = "zako"
	SoundAlarm    SoundID = "alarm"
	SoundChime    SoundID = "chime"
	SoundCritical SoundID = "critical"
)

// Valid enforces the closed audio track policy, rejecting arbitrary paths or unknown IDs.
func (s SoundID) Valid() bool {
	switch s {
	case SoundNone, SoundZako, SoundAlarm, SoundChime, SoundCritical:
		return true
	default:
		return false
	}
}

// Message is the channel-neutral notification payload dispatched across user routes.
type Message struct {
	ID          id.ID             `json:"id"`
	TenantID    id.ID             `json:"tenant_id,omitempty"`
	UserID      id.ID             `json:"user_id,omitempty"`
	TaskID      id.ID             `json:"task_id,omitempty"`
	OrderID     id.ID             `json:"order_id,omitempty"`
	Category    Category          `json:"category"`
	Priority    Priority          `json:"priority"`
	Title       string            `json:"title"`
	Body        string            `json:"body"`
	ActionLabel string            `json:"action_label,omitempty"`
	ActionURL   string            `json:"action_url,omitempty"`
	DeepLink    string            `json:"deep_link,omitempty"`
	Sound       SoundID           `json:"sound,omitempty"`
	Group       string            `json:"group,omitempty"`
	DedupeKey   string            `json:"dedupe_key,omitempty"`
	Metadata    map[string]string `json:"metadata,omitempty"`
	CreatedAt   time.Time         `json:"created_at"`
}

// Validate checks message structural invariants and closed SoundID policy.
func (m Message) Validate() error {
	if strings.TrimSpace(m.Title) == "" && strings.TrimSpace(m.Body) == "" {
		return errx.New(errx.CodeInvalidArgument, "notify: message requires Title or Body")
	}
	if !m.Sound.Valid() {
		return errx.Errorf(errx.CodeInvalidArgument, "notify: disallowed SoundID %q (closed built-in track list)", m.Sound)
	}
	if m.Priority.rank() == 0 {
		return errx.Errorf(errx.CodeInvalidArgument, "notify: invalid Priority %q", m.Priority)
	}
	return nil
}

// BestLink returns DeepLink if set, falling back to ActionURL.
func (m Message) BestLink() string {
	if m.DeepLink != "" {
		return m.DeepLink
	}
	return m.ActionURL
}

// FormatMarkdown renders a clean Markdown representation including optional cashier action link.
func (m Message) FormatMarkdown() string {
	var b strings.Builder
	if m.Title != "" {
		b.WriteString("### ")
		b.WriteString(m.Title)
		b.WriteString("\n\n")
	}
	if m.Body != "" {
		b.WriteString(m.Body)
	}
	if link := m.BestLink(); link != "" {
		label := m.ActionLabel
		if label == "" {
			label = "Open Action Link"
		}
		b.WriteString("\n\n[")
		b.WriteString(label)
		b.WriteString("](")
		b.WriteString(link)
		b.WriteString(")")
	}
	return b.String()
}

// NewOrderLockedMessage builds a time-sensitive cashier payment alert for a locked order.
func NewOrderLockedMessage(ord order.Order) Message {
	now := time.Now().UTC()
	var actionURL, deepLink, deadlineLine string
	if ord.Payment != nil {
		actionURL = ord.Payment.CashierURL
		deepLink = ord.Payment.DeepLink
		if !ord.Payment.PayDeadline.IsZero() {
			deadlineLine = fmt.Sprintf("\nPay Before: %s", ord.Payment.PayDeadline.UTC().Format(time.RFC3339))
		}
	}
	dedupe := "order_locked:" + ord.Platform + ":" + ord.ExternalOrderNo
	if !ord.ID.IsZero() {
		dedupe = "order_locked:" + ord.ID.String()
	}
	return Message{
		ID:          id.MustNew(id.PrefixEvent),
		TenantID:    ord.TenantID,
		TaskID:      ord.TaskID,
		OrderID:     ord.ID,
		Category:    CategoryOrderLocked,
		Priority:    PriorityTimeSensitive,
		Title:       fmt.Sprintf("[%s] Order Locked — %s", strings.ToUpper(ord.Platform), ord.TotalAmount),
		Body:        fmt.Sprintf("Order No: %s\nTotal: %s%s", ord.ExternalOrderNo, ord.TotalAmount, deadlineLine),
		ActionLabel: "Proceed to Cashier",
		ActionURL:   actionURL,
		DeepLink:    deepLink,
		Sound:       SoundZako,
		Group:       "tix-orders",
		DedupeKey:   dedupe,
		CreatedAt:   now,
	}
}

// NewChallengeMessage builds an immediate alert when a task awaits interactive user verification.
func NewChallengeMessage(spec challenge.Spec) Message {
	return Message{
		ID:          id.MustNew(id.PrefixEvent),
		TaskID:      spec.TaskID,
		Category:    CategoryChallengeRequired,
		Priority:    PriorityTimeSensitive,
		Title:       fmt.Sprintf("[%s] Verification Required", strings.ToUpper(spec.Platform)),
		Body:        fmt.Sprintf("Task %s requires %s verification to continue.", spec.TaskID, spec.Kind),
		ActionLabel: "Complete Verification",
		ActionURL:   spec.VerifyURL,
		Sound:       SoundAlarm,
		Group:       "tix-challenges",
		DedupeKey:   "challenge:" + spec.ID.String(),
		CreatedAt:   time.Now().UTC(),
	}
}

// NewSessionExpiredMessage builds a deduplicated alert when a platform account session expires.
func NewSessionExpiredMessage(tenantID, accountID id.ID, platform, displayName string) Message {
	return Message{
		ID:        id.MustNew(id.PrefixEvent),
		TenantID:  tenantID,
		Category:  CategorySessionExpired,
		Priority:  PriorityHigh,
		Title:     fmt.Sprintf("[%s] Session Expired", strings.ToUpper(platform)),
		Body:      fmt.Sprintf("Account %s (%s) requires re-authentication.", displayName, accountID),
		Sound:     SoundChime,
		Group:     "tix-accounts",
		DedupeKey: "session_expired:" + accountID.String(),
		CreatedAt: time.Now().UTC(),
	}
}
