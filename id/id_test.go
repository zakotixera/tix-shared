package id

import (
	"sync"
	"testing"
	"time"
)

func TestPrefixedIDRoundTripAndLexicographicalOrder(t *testing.T) {
	t1 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	t2 := t1.Add(15 * time.Millisecond)

	id1, err := NewAt(PrefixTask, t1)
	if err != nil {
		t.Fatalf("NewAt t1: %v", err)
	}
	id2, err := NewAt(PrefixTask, t2)
	if err != nil {
		t.Fatalf("NewAt t2: %v", err)
	}

	if id1 >= id2 {
		t.Fatalf("expected k-sortable order %q < %q", id1, id2)
	}
	if vErr := ValidatePrefix(id1, PrefixTask); vErr != nil {
		t.Fatalf("ValidatePrefix failed: %v", vErr)
	}
	if vErr := ValidatePrefix(id1, PrefixOrder); vErr == nil {
		t.Fatalf("expected prefix mismatch error")
	}

	parsed, pfx, ts, err := Parse(id1.String())
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if parsed != id1 || pfx != PrefixTask || !ts.Equal(t1) {
		t.Fatalf("round-trip mismatch: id=%s pfx=%s ts=%v", parsed, pfx, ts)
	}
}

func TestInvalidPrefixesAndPayloads(t *testing.T) {
	for _, badPfx := range []string{"", "a", "UPPER", "bad_pfx", "toolongprefixxx"} {
		if _, err := New(badPfx); err == nil {
			t.Errorf("expected error for invalid prefix %q", badPfx)
		}
	}
	for _, badID := range []string{"noprefix", "tsk_short", "tsk_zzzzzzzzzzzzzzzzzzzzzzzzzz", "tsk_0123456789abcdefghjkmnpqr!"} {
		if _, _, _, err := Parse(badID); err == nil {
			t.Errorf("expected Parse error for %q", badID)
		}
	}
}

func TestSnowflakeConcurrencyUniqueness(t *testing.T) {
	sf, err := NewSnowflake(42)
	if err != nil {
		t.Fatalf("NewSnowflake: %v", err)
	}
	if _, err := NewSnowflake(2048); err == nil {
		t.Fatalf("expected error for out-of-range nodeID")
	}

	const workers = 16
	const perWorker = 500
	results := make(chan int64, workers*perWorker)

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				results <- sf.Next()
			}
		}()
	}
	wg.Wait()
	close(results)

	seen := make(map[int64]struct{}, workers*perWorker)
	for v := range results {
		if v <= 0 {
			t.Fatalf("expected positive snowflake id, got %d", v)
		}
		if _, dup := seen[v]; dup {
			t.Fatalf("duplicate snowflake id %d", v)
		}
		seen[v] = struct{}{}
	}
}
