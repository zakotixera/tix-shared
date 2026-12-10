package logx

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/zakotixera/tix-shared/ctxmeta"
	"github.com/zakotixera/tix-shared/id"
)

func TestContextExtractionRedactionAndRingStream(t *testing.T) {
	var buf bytes.Buffer
	ring := NewRingBuffer(3)
	logger := New(Options{
		JSON:   true,
		Writer: &buf,
		Ring:   ring,
	})

	var streamed []Entry
	unsub := ring.Subscribe(func(e Entry) {
		streamed = append(streamed, e)
	})
	defer unsub()

	tskID := id.MustNew(id.PrefixTask)
	ctx := ctxmeta.With(context.Background(), ctxmeta.Meta{TaskID: tskID})

	logger.InfoContext(ctx, "order prepare sent",
		"sessdata", "plaintext_cookie_value",
		"authorization", "Bearer super_secret_jwt",
		"sku", "vip_day1",
	)

	out := buf.String()
	if strings.Contains(out, "plaintext_cookie_value") || strings.Contains(out, "super_secret_jwt") {
		t.Fatalf("sensitive keys leaked into output: %s", out)
	}
	if !strings.Contains(out, tskID.String()) {
		t.Fatalf("expected task_id in log output: %s", out)
	}

	if len(streamed) != 1 || streamed[0].TaskID != tskID {
		t.Fatalf("unexpected streamed ring entries: %+v", streamed)
	}
	if streamed[0].Attrs["sessdata"] != "***REDACTED***" {
		t.Fatalf("ring buffer failed to redact sessdata: %+v", streamed[0].Attrs)
	}

	// Test ring eviction (capacity 3).
	logger.Info("msg2")
	logger.Info("msg3")
	logger.Info("msg4")
	all := ring.Snapshot("", 0)
	if len(all) != 3 || all[0].Message != "msg2" || all[2].Message != "msg4" {
		t.Fatalf("unexpected ring eviction snapshot: %+v", all)
	}
}
