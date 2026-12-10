// Package ctxmeta propagates multi-tenant SaaS identity, distributed node/task
// correlation, and W3C trace metadata across context.Context and HTTP boundaries.
package ctxmeta

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"

	"github.com/zakotixera/tix-shared/id"
)

// ClientKind identifies the class of peer initiating a request or stream.
type ClientKind string

const (
	ClientMyGoDesktop  ClientKind = "mygo-desktop"
	ClientWorkerNode   ClientKind = "worker-node"
	ClientControlPlane ClientKind = "control-plane"
	ClientCLI          ClientKind = "cli"
	ClientWeb          ClientKind = "web"
)

// Canonical HTTP header names for cross-node and SaaS gateway propagation.
const (
	HeaderTenantID    = "X-Tix-Tenant-Id"
	HeaderWorkspaceID = "X-Tix-Workspace-Id"
	HeaderUserID      = "X-Tix-User-Id"
	HeaderNodeID      = "X-Tix-Node-Id"
	HeaderTaskID      = "X-Tix-Task-Id"
	HeaderRequestID   = "X-Tix-Request-Id"
	HeaderClientKind  = "X-Tix-Client-Kind"
	HeaderLocale      = "X-Tix-Locale"
	HeaderTraceparent = "traceparent"
)

// Meta holds immutable correlation and tenancy attributes bound to a context.
type Meta struct {
	TenantID    id.ID      `json:"tenant_id,omitempty"`
	WorkspaceID id.ID      `json:"workspace_id,omitempty"`
	UserID      id.ID      `json:"user_id,omitempty"`
	NodeID      id.ID      `json:"node_id,omitempty"`
	TaskID      id.ID      `json:"task_id,omitempty"`
	RequestID   string     `json:"request_id,omitempty"`
	TraceID     string     `json:"trace_id,omitempty"`
	SpanID      string     `json:"span_id,omitempty"`
	Locale      string     `json:"locale,omitempty"`
	Client      ClientKind `json:"client,omitempty"`
}

type ctxKey struct{}

// With stores meta in ctx, merging non-empty fields over any existing Meta in ctx.
func With(ctx context.Context, meta Meta) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	cur := From(ctx)
	if !meta.TenantID.IsZero() {
		cur.TenantID = meta.TenantID
	}
	if !meta.WorkspaceID.IsZero() {
		cur.WorkspaceID = meta.WorkspaceID
	}
	if !meta.UserID.IsZero() {
		cur.UserID = meta.UserID
	}
	if !meta.NodeID.IsZero() {
		cur.NodeID = meta.NodeID
	}
	if !meta.TaskID.IsZero() {
		cur.TaskID = meta.TaskID
	}
	if meta.RequestID != "" {
		cur.RequestID = meta.RequestID
	}
	if meta.TraceID != "" {
		cur.TraceID = meta.TraceID
	}
	if meta.SpanID != "" {
		cur.SpanID = meta.SpanID
	}
	if meta.Locale != "" {
		cur.Locale = meta.Locale
	}
	if meta.Client != "" {
		cur.Client = meta.Client
	}
	return context.WithValue(ctx, ctxKey{}, cur)
}

// From extracts Meta from ctx, returning a zero Meta if none is attached.
func From(ctx context.Context) Meta {
	if ctx == nil {
		return Meta{}
	}
	if m, ok := ctx.Value(ctxKey{}).(Meta); ok {
		return m
	}
	return Meta{}
}

// EnsureTrace guarantees ctx carries valid 16-byte TraceID and 8-byte SpanID hex strings.
func EnsureTrace(ctx context.Context) (context.Context, Meta) {
	m := From(ctx)
	changed := false
	if len(m.TraceID) != 32 {
		m.TraceID = randomHex(16)
		changed = true
	}
	if len(m.SpanID) != 16 {
		m.SpanID = randomHex(8)
		changed = true
	}
	if changed {
		ctx = With(ctx, m)
	}
	return ctx, m
}

// NewChildSpan derives a context with a fresh 8-byte SpanID under the existing TraceID.
func NewChildSpan(ctx context.Context) (context.Context, Meta) {
	ctx, m := EnsureTrace(ctx)
	m.SpanID = randomHex(8)
	return With(ctx, m), m
}

// InjectHeaders writes non-empty Meta fields and W3C traceparent onto h.
func InjectHeaders(m Meta, h http.Header) {
	if h == nil {
		return
	}
	setIf := func(key, val string) {
		if val != "" {
			h.Set(key, val)
		}
	}
	setIf(HeaderTenantID, m.TenantID.String())
	setIf(HeaderWorkspaceID, m.WorkspaceID.String())
	setIf(HeaderUserID, m.UserID.String())
	setIf(HeaderNodeID, m.NodeID.String())
	setIf(HeaderTaskID, m.TaskID.String())
	setIf(HeaderRequestID, m.RequestID)
	setIf(HeaderClientKind, string(m.Client))
	setIf(HeaderLocale, m.Locale)

	if len(m.TraceID) == 32 && len(m.SpanID) == 16 {
		h.Set(HeaderTraceparent, fmt.Sprintf("00-%s-%s-01", m.TraceID, m.SpanID))
	}
}

// ExtractHeaders parses Meta fields and W3C traceparent from h.
func ExtractHeaders(h http.Header) Meta {
	if h == nil {
		return Meta{}
	}
	m := Meta{
		TenantID:    id.ID(strings.TrimSpace(h.Get(HeaderTenantID))),
		WorkspaceID: id.ID(strings.TrimSpace(h.Get(HeaderWorkspaceID))),
		UserID:      id.ID(strings.TrimSpace(h.Get(HeaderUserID))),
		NodeID:      id.ID(strings.TrimSpace(h.Get(HeaderNodeID))),
		TaskID:      id.ID(strings.TrimSpace(h.Get(HeaderTaskID))),
		RequestID:   strings.TrimSpace(h.Get(HeaderRequestID)),
		Client:      ClientKind(strings.TrimSpace(h.Get(HeaderClientKind))),
		Locale:      strings.TrimSpace(h.Get(HeaderLocale)),
	}
	if tp := strings.TrimSpace(h.Get(HeaderTraceparent)); tp != "" {
		parts := strings.Split(tp, "-")
		if len(parts) == 4 && len(parts[1]) == 32 && len(parts[2]) == 16 &&
			isLowerHex(parts[1]) && isLowerHex(parts[2]) {
			m.TraceID = parts[1]
			m.SpanID = parts[2]
		}
	}
	return m
}

func randomHex(nBytes int) string {
	buf := make([]byte, nBytes)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}

func isLowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
