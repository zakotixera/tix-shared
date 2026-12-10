// Package logx builds on Go's standard log/slog to provide context-aware
// structured logging, automatic sensitive attribute redaction, and an observable
// in-memory ring buffer for streaming live task logs to MyGo frontend clients.
package logx

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/zakotixera/tix-shared/ctxmeta"
	"github.com/zakotixera/tix-shared/secret"
)

// Options configures a structured slog.Logger.
type Options struct {
	Level     slog.Leveler
	JSON      bool
	Writer    io.Writer
	AddSource bool
	Ring      *RingBuffer
}

var sensitiveTokens = []string{
	"password",
	"passwd",
	"secret",
	"token",
	"cookie",
	"sessdata",
	"bili_jct",
	"authorization",
	"api_key",
	"apikey",
	"private_key",
}

// IsSensitiveKey reports whether key matches known credential/session patterns.
func IsSensitiveKey(key string) bool {
	k := strings.ToLower(strings.TrimSpace(key))
	for _, tok := range sensitiveTokens {
		if strings.Contains(k, tok) {
			return true
		}
	}
	return false
}

// RedactReplaceAttr masks sensitive keys regardless of value type so accidental
// plain-string credential attributes are scrubbed before leaving the process.
func RedactReplaceAttr(_ []string, a slog.Attr) slog.Attr {
	if IsSensitiveKey(a.Key) {
		return slog.String(a.Key, secret.RedactedPlaceholder)
	}
	return a
}

// New constructs a context-aware, redacting *slog.Logger.
func New(opts Options) *slog.Logger {
	w := opts.Writer
	if w == nil {
		w = os.Stderr
	}
	lvl := opts.Level
	if lvl == nil {
		lvl = slog.LevelInfo
	}
	hOpts := &slog.HandlerOptions{
		Level:       lvl,
		AddSource:   opts.AddSource,
		ReplaceAttr: RedactReplaceAttr,
	}

	var base slog.Handler
	if opts.JSON {
		base = slog.NewJSONHandler(w, hOpts)
	} else {
		base = slog.NewTextHandler(w, hOpts)
	}

	if opts.Ring != nil {
		base = &teeHandler{primary: base, ring: opts.Ring}
	}
	return slog.New(&contextHandler{next: base})
}

type contextHandler struct {
	next slog.Handler
}

func (h *contextHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return h.next.Enabled(ctx, l)
}

func (h *contextHandler) Handle(ctx context.Context, r slog.Record) error {
	m := ctxmeta.From(ctx)
	if !m.TenantID.IsZero() {
		r.AddAttrs(slog.String("tenant_id", m.TenantID.String()))
	}
	if !m.NodeID.IsZero() {
		r.AddAttrs(slog.String("node_id", m.NodeID.String()))
	}
	if !m.TaskID.IsZero() {
		r.AddAttrs(slog.String("task_id", m.TaskID.String()))
	}
	if m.TraceID != "" {
		r.AddAttrs(slog.String("trace_id", m.TraceID))
	}
	if m.RequestID != "" {
		r.AddAttrs(slog.String("request_id", m.RequestID))
	}
	return h.next.Handle(ctx, r)
}

func (h *contextHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &contextHandler{next: h.next.WithAttrs(attrs)}
}

func (h *contextHandler) WithGroup(name string) slog.Handler {
	return &contextHandler{next: h.next.WithGroup(name)}
}
