package eventbus

import (
	"context"
	"testing"
)

func TestTopicDropOldestBackpressure(t *testing.T) {
	topic := NewTopic[int]()
	defer topic.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ch, unsub := topic.Subscribe(ctx, 2, OverflowDropOldest)
	defer unsub()

	var inlineSum int
	off := topic.On(func(v int) { inlineSum += v })
	defer off()

	for i := 1; i <= 5; i++ {
		if err := topic.Publish(i); err != nil {
			t.Fatalf("Publish(%d): %v", i, err)
		}
	}

	if inlineSum != 15 {
		t.Fatalf("inlineSum = %d, want 15", inlineSum)
	}

	// Buffer size 2 with DropOldest must retain the 2 freshest values: 4 and 5.
	got1 := <-ch
	got2 := <-ch
	if got1 != 4 || got2 != 5 {
		t.Fatalf("got (%d, %d), want (4, 5)", got1, got2)
	}
}
