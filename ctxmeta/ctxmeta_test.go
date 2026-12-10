package ctxmeta

import (
	"context"
	"net/http"
	"testing"

	"github.com/zakotixera/tix-shared/id"
)

func TestContextMergeAndHeaderRoundTrip(t *testing.T) {
	tenID := id.MustNew(id.PrefixTenant)
	tskID := id.MustNew(id.PrefixTask)
	nodID := id.MustNew(id.PrefixNode)

	ctx := With(context.Background(), Meta{
		TenantID: tenID,
		Client:   ClientMyGoDesktop,
	})
	ctx = With(ctx, Meta{
		TaskID: tskID,
		NodeID: nodID,
	})
	ctx, m := EnsureTrace(ctx)

	if m.TenantID != tenID || m.TaskID != tskID || m.NodeID != nodID {
		t.Fatalf("unexpected merged meta: %+v", m)
	}

	hdr := make(http.Header)
	InjectHeaders(m, hdr)
	parsed := ExtractHeaders(hdr)

	if parsed.TenantID != tenID || parsed.TaskID != tskID || parsed.TraceID != m.TraceID || parsed.SpanID != m.SpanID {
		t.Fatalf("header round-trip mismatch: got %+v, want %+v", parsed, m)
	}

	_, child := NewChildSpan(ctx)
	if child.TraceID != m.TraceID || child.SpanID == m.SpanID {
		t.Fatalf("expected child span to keep trace_id and rotate span_id")
	}
}
