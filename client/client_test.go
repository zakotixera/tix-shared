package client

import (
	"context"
	"testing"
	"time"

	"github.com/zakotixera/tix-shared/domain/order"
	"github.com/zakotixera/tix-shared/domain/task"
	"github.com/zakotixera/tix-shared/eventbus"
	"github.com/zakotixera/tix-shared/id"
	"github.com/zakotixera/tix-shared/money"
	"github.com/zakotixera/tix-shared/notify"
	"github.com/zakotixera/tix-shared/spi/challenge"
)

func TestBridgeReactiveStoreOrderAlertAndChallengeHandoff(t *testing.T) {
	disp := notify.NewDispatcher(notify.DispatcherOptions{})
	var playedTrack notify.SoundID

	bridge := NewBridge(BridgeOptions{
		Mode:     ModeHybridEdge,
		Notifier: disp,
		OnPlaySound: func(track notify.SoundID) error {
			playedTrack = track
			return nil
		},
	})
	defer bridge.Close()

	deskSender, err := notify.NewDesktopSender("mygo", bridge)
	if err != nil {
		t.Fatalf("NewDesktopSender: %v", err)
	}
	_ = disp.RegisterSender(deskSender)
	disp.SetRules([]notify.RouteRule{{Name: "all", Senders: []string{"mygo"}}})

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	evCh, unsub := bridge.Events().Subscribe(ctx, 16, eventbus.OverflowDropOldest)
	defer unsub()

	tsk := task.Task{
		ID:    id.MustNew(id.PrefixTask),
		Name:  "BiliShow Live VIP",
		State: task.StateArmed,
	}
	bridge.UpsertTask(tsk)

	if snap := bridge.Store().Ptr(); len(snap.Tasks) != 1 || snap.Tasks[0].Name != "BiliShow Live VIP" {
		t.Fatalf("expected atomic snapshot to reflect upserted task: %+v", snap.Tasks)
	}

	// Test interactive challenge prompt -> user answer resolution via challenge.Router.
	router := challenge.NewRouter(bridge)
	chgID := id.MustNew(id.PrefixChallenge)

	doneCh := make(chan challenge.Answer, 1)
	errCh := make(chan error, 1)
	go func() {
		ans, err := router.Dispatch(ctx, challenge.Spec{
			ID:       chgID,
			TaskID:   tsk.ID,
			Platform: "bilishow",
			Kind:     challenge.KindSMSCode,
			IssuedAt: time.Now().UTC(),
		})
		if err != nil {
			errCh <- err
			return
		}
		doneCh <- ans
	}()

	// Wait until the challenge appears in the UI store.
	deadline := time.Now().Add(time.Second)
	for len(bridge.Store().Ptr().ActiveChallenges) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if len(bridge.Store().Ptr().ActiveChallenges) != 1 {
		t.Fatalf("expected challenge to be active in AppSnapshot")
	}

	env := bridge.SubmitChallengeAnswer(challenge.Answer{
		ChallengeID: chgID,
		Token:       "user_sms_654321",
	})
	if ok, err := env.Unwrap(); err != nil || !ok {
		t.Fatalf("SubmitChallengeAnswer failed: %v", err)
	}

	select {
	case err := <-errCh:
		t.Fatalf("router.Dispatch error: %v", err)
	case ans := <-doneCh:
		if ans.Token != "user_sms_654321" || ans.HandlerName != "mygo-client-interactive" {
			t.Fatalf("unexpected resolved answer: %+v", ans)
		}
	}

	// Challenge modal must auto-clear after resolution.
	if len(bridge.Store().Ptr().ActiveChallenges) != 0 {
		t.Fatalf("expected ActiveChallenges to clear after user answer")
	}

	// Test order locked cashier alert + acknowledgement.
	ordID := id.MustNew(id.PrefixOrder)
	bridge.NotifyOrderLocked(order.Order{
		ID:              ordID,
		TaskID:          tsk.ID,
		Platform:        "bilishow",
		ExternalOrderNo: "BILI998877",
		TotalAmount:     money.MustNew(68000, money.CNY),
		Status:          order.StatusPendingPayment,
		Payment:         &order.PaymentInfo{CashierURL: "https://pay.bilibili.com/cashier/998877"},
	})

	if alerts := bridge.Store().Ptr().OrderAlerts; len(alerts) != 1 || alerts[0].TotalDisplay != "CNY 680.00" {
		t.Fatalf("unexpected order alerts: %+v", alerts)
	}
	if toasts := bridge.Store().Ptr().RecentToasts; len(toasts) != 1 || playedTrack != notify.SoundZako {
		t.Fatalf("expected integrated notify desktop toast + SoundZako playback, got toasts=%+v sound=%q", toasts, playedTrack)
	}
	ackEnv := bridge.AcknowledgeOrderAlert(ordID)
	if acked, err := ackEnv.Unwrap(); err != nil || !acked || !bridge.Store().Ptr().OrderAlerts[0].Acknowledged {
		t.Fatalf("AcknowledgeOrderAlert failed")
	}

	if len(evCh) == 0 {
		t.Fatalf("expected UI events published on eventbus")
	}
}
