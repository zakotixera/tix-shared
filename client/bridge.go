package client

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/zakotixera/tix-shared/clock"
	"github.com/zakotixera/tix-shared/domain/cluster"
	"github.com/zakotixera/tix-shared/domain/order"
	"github.com/zakotixera/tix-shared/domain/task"
	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/eventbus"
	"github.com/zakotixera/tix-shared/id"
	"github.com/zakotixera/tix-shared/logx"
	"github.com/zakotixera/tix-shared/notify"
	"github.com/zakotixera/tix-shared/protocol"
	"github.com/zakotixera/tix-shared/spi"
	"github.com/zakotixera/tix-shared/spi/challenge"
	"github.com/zakotixera/tix-shared/version"
)

// BridgeOptions configures a MyGo client Bridge instance.
type BridgeOptions struct {
	Mode        RuntimeMode
	Clock       *clock.SyncedClock
	Logs        *logx.RingBuffer
	SPIRegistry *spi.Registry
	Notifier    *notify.Dispatcher
	OnPlaySound func(track notify.SoundID) error
}

// Bridge is the central MyGo frontend-backend coordinator.
// Its exported methods use JSON-clean signatures suitable for direct registration
// via `mygo.Bind(bridge)`, while Store() provides lock-free atomic snapshots for
// Native Go UI per-frame rendering, Handle() implements challenge.Handler, and
// ShowToast/PlaySound implement notify.DesktopBackend.
type Bridge struct {
	store       *StateStore[AppSnapshot]
	events      *eventbus.Topic[Event]
	clk         *clock.SyncedClock
	logs        *logx.RingBuffer
	reg         *spi.Registry
	notifier    *notify.Dispatcher
	onPlaySound func(track notify.SoundID) error

	chalMu  sync.Mutex
	pending map[id.ID]chan challenge.Answer
}

// NewBridge constructs a ready-to-bind MyGo Bridge.
func NewBridge(opts BridgeOptions) *Bridge {
	mode := opts.Mode
	if mode == "" {
		mode = ModeHybridEdge
	}
	sc := opts.Clock
	if sc == nil {
		sc = clock.NewSynced(clock.Real(), 8, 5*time.Minute)
	}
	logs := opts.Logs
	if logs == nil {
		logs = logx.NewRingBuffer(1024)
	}
	reg := opts.SPIRegistry
	if reg == nil {
		reg = spi.DefaultRegistry
	}

	initial := AppSnapshot{
		Revision:         1,
		Build:            version.Current(),
		Mode:             mode,
		Connection:       ConnDisconnected,
		Platforms:        reg.Descriptors(),
		Nodes:            []cluster.Node{},
		Tasks:            []task.Task{},
		ActiveChallenges: []challenge.Spec{},
		OrderAlerts:      []OrderCashierAlert{},
		RecentToasts:     []ToastView{},
		LastUpdatedAt:    time.Now().UTC(),
	}

	return &Bridge{
		store:       NewStateStore(initial, cloneAppSnapshot),
		events:      eventbus.NewTopic[Event](),
		clk:         sc,
		logs:        logs,
		reg:         reg,
		notifier:    opts.Notifier,
		onPlaySound: opts.OnPlaySound,
		pending:     make(map[id.ID]chan challenge.Answer),
	}
}

// Store exposes the lock-free StateStore for Native Go UI `ui.View` frame loops.
func (b *Bridge) Store() *StateStore[AppSnapshot] { return b.store }

// Events exposes the non-blocking UI event stream.
func (b *Bridge) Events() *eventbus.Topic[Event] { return b.events }

// Clock returns the client's server-synchronized clock.
func (b *Bridge) Clock() *clock.SyncedClock { return b.clk }

// GetSnapshot is a mygo.Bind-friendly IPC query returning the full AppSnapshot envelope.
func (b *Bridge) GetSnapshot() protocol.Envelope[AppSnapshot] {
	b.RefreshClockTelemetry()
	return protocol.Success(context.Background(), b.store.Snapshot())
}

// GetTaskLogs is a mygo.Bind-friendly IPC query returning buffered redacted logs.
func (b *Bridge) GetTaskLogs(taskID id.ID, afterSeq uint64) protocol.Envelope[[]logx.Entry] {
	return protocol.Success(context.Background(), b.logs.Snapshot(taskID, afterSeq))
}

// RefreshClockTelemetry syncs the latest SyncedClock offset and RTT into AppSnapshot.
func (b *Bridge) RefreshClockTelemetry() {
	synced := b.clk.Synced()
	offsetMs := b.clk.Offset().Milliseconds()
	rttMs := b.clk.BestRTT().Milliseconds()
	b.store.Update(func(s *AppSnapshot) {
		s.Revision++
		s.ClockSynced = synced
		s.ClockOffsetMs = offsetMs
		s.BestRTTMs = rttMs
		s.Platforms = b.reg.Descriptors()
		s.LastUpdatedAt = time.Now().UTC()
	})
}

// SetConnectionState updates control-plane connectivity status and notifies UI views.
func (b *Bridge) SetConnectionState(state ConnectionState) {
	b.store.Update(func(s *AppSnapshot) {
		s.Revision++
		s.Connection = state
		s.LastUpdatedAt = time.Now().UTC()
	})
	_ = b.events.Publish(Event{Kind: EventStateChanged, Timestamp: time.Now().UTC()})
}

// UpsertTask inserts or updates a Task in the reactive store and emits EventTaskUpdated.
func (b *Bridge) UpsertTask(t task.Task) {
	b.store.Update(func(s *AppSnapshot) {
		s.Revision++
		replaced := false
		for i := range s.Tasks {
			if s.Tasks[i].ID == t.ID {
				s.Tasks[i] = t
				replaced = true
				break
			}
		}
		if !replaced {
			s.Tasks = append(s.Tasks, t)
		}
		s.LastUpdatedAt = time.Now().UTC()
	})
	_ = b.events.Publish(Event{
		Kind:      EventTaskUpdated,
		TaskID:    t.ID,
		Timestamp: time.Now().UTC(),
	})
}

// NotifyOrderLocked registers a high-priority cashier payment alert for immediate user payment.
func (b *Bridge) NotifyOrderLocked(ord order.Order) OrderCashierAlert {
	alert := OrderCashierAlert{
		OrderID:         ord.ID,
		TaskID:          ord.TaskID,
		Platform:        ord.Platform,
		ExternalOrderNo: ord.ExternalOrderNo,
		TotalDisplay:    ord.TotalAmount.String(),
		Payment:         ord.Payment,
		LockedAt:        time.Now().UTC(),
	}
	b.store.Update(func(s *AppSnapshot) {
		s.Revision++
		s.OrderAlerts = append([]OrderCashierAlert{alert}, s.OrderAlerts...)
		s.LastUpdatedAt = time.Now().UTC()
	})
	_ = b.events.Publish(Event{
		Kind:      EventOrderLocked,
		TaskID:    ord.TaskID,
		OrderID:   ord.ID,
		Alert:     &alert,
		Timestamp: time.Now().UTC(),
	})
	if b.notifier != nil {
		_, _, _ = b.notifier.Dispatch(context.Background(), notify.NewOrderLockedMessage(ord))
	}
	return alert
}

// ShowToast implements notify.DesktopBackend, pushing a capped toast history into
// AppSnapshot and publishing EventDesktopToast to MyGo UI views.
func (b *Bridge) ShowToast(_ context.Context, title, body, actionURL string, priority notify.Priority) error {
	tv := ToastView{
		Title:     title,
		Body:      body,
		ActionURL: actionURL,
		Priority:  priority,
		CreatedAt: time.Now().UTC(),
	}
	b.store.Update(func(s *AppSnapshot) {
		s.Revision++
		s.RecentToasts = append([]ToastView{tv}, s.RecentToasts...)
		if len(s.RecentToasts) > 32 {
			s.RecentToasts = s.RecentToasts[:32]
		}
		s.LastUpdatedAt = time.Now().UTC()
	})
	_ = b.events.Publish(Event{
		Kind:      EventDesktopToast,
		Toast:     &tv,
		Timestamp: tv.CreatedAt,
	})
	return nil
}

// PlaySound implements notify.DesktopBackend using the closed built-in notify.SoundID allow-list.
func (b *Bridge) PlaySound(_ context.Context, track notify.SoundID) error {
	if !track.Valid() {
		return errx.Errorf(errx.CodeInvalidArgument, "client: disallowed SoundID %q", track)
	}
	if track == notify.SoundNone || b.onPlaySound == nil {
		return nil
	}
	return b.onPlaySound(track)
}

// AcknowledgeOrderAlert marks an order alert as seen from the MyGo UI.
func (b *Bridge) AcknowledgeOrderAlert(orderID id.ID) protocol.Envelope[bool] {
	found := false
	b.store.Update(func(s *AppSnapshot) {
		for i := range s.OrderAlerts {
			if s.OrderAlerts[i].OrderID == orderID {
				s.OrderAlerts[i].Acknowledged = true
				found = true
			}
		}
		if found {
			s.Revision++
			s.LastUpdatedAt = time.Now().UTC()
		}
	})
	return protocol.Success(context.Background(), found)
}

// Name implements challenge.Handler so Bridge can be wired directly into a challenge.Router.
func (b *Bridge) Name() string { return "mygo-client-interactive" }

// Supports implements challenge.Handler (interactive UI can display any challenge Spec to the user).
func (b *Bridge) Supports(_ challenge.Spec) bool { return true }

// Handle implements challenge.Handler by surfacing spec in ActiveChallenges and blocking
// until the user submits the completed verification via SubmitChallengeAnswer or ctx expires.
func (b *Bridge) Handle(ctx context.Context, spec challenge.Spec) (challenge.Answer, error) {
	if spec.ID.IsZero() {
		return challenge.Answer{}, errx.New(errx.CodeInvalidArgument, "client: challenge spec missing ID")
	}

	waitCh := make(chan challenge.Answer, 1)
	b.chalMu.Lock()
	b.pending[spec.ID] = waitCh
	b.chalMu.Unlock()

	started := time.Now()
	b.store.Update(func(s *AppSnapshot) {
		s.Revision++
		s.ActiveChallenges = append(s.ActiveChallenges, spec)
		s.LastUpdatedAt = time.Now().UTC()
	})
	_ = b.events.Publish(Event{
		Kind:      EventChallengePrompt,
		TaskID:    spec.TaskID,
		Challenge: &spec,
		Timestamp: time.Now().UTC(),
	})

	defer func() {
		b.chalMu.Lock()
		delete(b.pending, spec.ID)
		b.chalMu.Unlock()

		b.store.Update(func(s *AppSnapshot) {
			s.Revision++
			s.ActiveChallenges = slices.DeleteFunc(s.ActiveChallenges, func(c challenge.Spec) bool {
				return c.ID == spec.ID
			})
			s.LastUpdatedAt = time.Now().UTC()
		})
		_ = b.events.Publish(Event{
			Kind:      EventChallengeCleared,
			TaskID:    spec.TaskID,
			Timestamp: time.Now().UTC(),
		})
	}()

	select {
	case <-ctx.Done():
		return challenge.Answer{}, errx.FromContext(ctx.Err())
	case ans := <-waitCh:
		ans.ChallengeID = spec.ID
		ans.HandlerName = b.Name()
		if ans.CompletedAt.IsZero() {
			ans.CompletedAt = time.Now().UTC()
		}
		ans.Duration = time.Since(started)
		return ans, nil
	}
}

// SubmitChallengeAnswer is called by the MyGo UI (via mygo.Bind or Native UI callback)
// once the user completes an interactive verification prompt.
func (b *Bridge) SubmitChallengeAnswer(ans challenge.Answer) protocol.Envelope[bool] {
	b.chalMu.Lock()
	ch, ok := b.pending[ans.ChallengeID]
	b.chalMu.Unlock()
	if !ok {
		return protocol.Failure[bool](context.Background(),
			errx.Errorf(errx.CodeNotFound, "client: challenge %s is no longer pending", ans.ChallengeID))
	}
	select {
	case ch <- ans:
		return protocol.Success(context.Background(), true)
	default:
		return protocol.Failure[bool](context.Background(),
			errx.New(errx.CodeConflict, "client: challenge answer already submitted"))
	}
}

// Close releases event subscriptions on application shutdown.
func (b *Bridge) Close() {
	b.events.Close()
}
