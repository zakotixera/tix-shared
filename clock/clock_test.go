package clock

import (
	"context"
	"testing"
	"time"
)

func TestFakeClockSleepAndAdvance(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	fc := NewFake(t0)

	done := make(chan error, 1)
	go func() {
		done <- fc.Sleep(context.Background(), 200*time.Millisecond)
	}()

	// Let goroutine register waiter.
	time.Sleep(10 * time.Millisecond)
	fc.Advance(100 * time.Millisecond)
	select {
	case <-done:
		t.Fatalf("sleep returned too early")
	default:
	}

	fc.Advance(100 * time.Millisecond)
	if err := <-done; err != nil {
		t.Fatalf("unexpected sleep error: %v", err)
	}
}

func TestSyncedClockMinRTTAndLocalFireTime(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 19, 59, 50, 0, time.UTC)
	fc := NewFake(t0)
	sc := NewSynced(fc, 4, time.Minute)

	// Noisy high-RTT sample with asymmetric jitter.
	sc.RecordSample(t0, t0.Add(900*time.Millisecond), t0.Add(300*time.Millisecond))

	// Clean low-RTT sample: RTT = 40ms, midpoint = t0 + 1s + 20ms.
	// Server reports t0 + 1s + 520ms -> true server offset = +500ms ahead of local.
	s1 := t0.Add(time.Second)
	sc.RecordSample(s1, s1.Add(520*time.Millisecond), s1.Add(40*time.Millisecond))

	if !sc.Synced() {
		t.Fatalf("expected Synced() == true")
	}
	if sc.Offset() != 500*time.Millisecond {
		t.Fatalf("expected +500ms offset from min-RTT sample, got %v", sc.Offset())
	}
	if sc.BestRTT() != 40*time.Millisecond {
		t.Fatalf("expected 40ms BestRTT, got %v", sc.BestRTT())
	}

	// Target release is 20:00:00.000 server time.
	// With server +500ms ahead, 20:00:00 server == 19:59:59.500 local.
	// Subtracting 20ms one-way flight + 5ms extraLead => fire at 19:59:59.475 local.
	releaseServer := time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC)
	fireLocal := sc.LocalFireTime(releaseServer, 5*time.Millisecond)
	want := time.Date(2026, 12, 10, 19, 59, 59, int(475*time.Millisecond), time.UTC)
	if !fireLocal.Equal(want) {
		t.Fatalf("LocalFireTime = %v, want %v", fireLocal, want)
	}
}
