// Package protocol defines the canonical REST/IPC envelopes, pagination
// contracts, real-time duplex stream frames, and HMAC node request authentication
// shared between the tix SaaS control plane, worker nodes, and MyGo clients.
package protocol

import (
	"context"
	"time"

	"github.com/zakotixera/tix-shared/ctxmeta"
	"github.com/zakotixera/tix-shared/errx"
)

// Envelope is the uniform JSON response wrapper across SaaS REST APIs and MyGo IPC bindings.
type Envelope[T any] struct {
	OK         bool        `json:"ok"`
	Data       T           `json:"data,omitempty"`
	Error      *errx.Error `json:"error,omitempty"`
	RequestID  string      `json:"request_id,omitempty"`
	TraceID    string      `json:"trace_id,omitempty"`
	ServerTime time.Time   `json:"server_time"`
}

// Success builds a positive Envelope stamped with context correlation and UTC server time.
func Success[T any](ctx context.Context, data T) Envelope[T] {
	m := ctxmeta.From(ctx)
	return Envelope[T]{
		OK:         true,
		Data:       data,
		RequestID:  m.RequestID,
		TraceID:    m.TraceID,
		ServerTime: time.Now().UTC(),
	}
}

// Failure builds an error Envelope translating err into a redacted *errx.Error.
func Failure[T any](ctx context.Context, err error) Envelope[T] {
	m := ctxmeta.From(ctx)
	e := errx.FromContext(err)
	if e == nil {
		e = errx.New(errx.CodeInternal, "unknown error")
	}
	return Envelope[T]{
		OK:         false,
		Error:      e,
		RequestID:  m.RequestID,
		TraceID:    m.TraceID,
		ServerTime: time.Now().UTC(),
	}
}

// Unwrap extracts Data or reconstructs the typed *errx.Error on the client side.
func (e Envelope[T]) Unwrap() (T, error) {
	if e.OK {
		return e.Data, nil
	}
	if e.Error != nil {
		return e.Data, e.Error
	}
	return e.Data, errx.New(errx.CodeInternal, "envelope failed without error payload")
}

// PageRequest standardizes offset/limit pagination parameters.
type PageRequest struct {
	Page     int    `json:"page"`
	PageSize int    `json:"page_size"`
	SortBy   string `json:"sort_by,omitempty"`
	Desc     bool   `json:"desc,omitempty"`
}

// Normalize clamps Page and PageSize into safe bounds (defaultSize, maxSize).
func (p PageRequest) Normalize(defaultSize, maxSize int) PageRequest {
	if defaultSize <= 0 {
		defaultSize = 20
	}
	if maxSize <= 0 {
		maxSize = 200
	}
	if p.Page <= 0 {
		p.Page = 1
	}
	if p.PageSize <= 0 {
		p.PageSize = defaultSize
	}
	if p.PageSize > maxSize {
		p.PageSize = maxSize
	}
	return p
}

// Offset returns the zero-based SQL/slice offset for normalized PageRequest.
func (p PageRequest) Offset() int {
	if p.Page <= 1 {
		return 0
	}
	return (p.Page - 1) * p.PageSize
}

// Page wraps a page of items alongside total counts.
type Page[T any] struct {
	Items      []T   `json:"items"`
	Total      int64 `json:"total"`
	Page       int   `json:"page"`
	PageSize   int   `json:"page_size"`
	TotalPages int   `json:"total_pages"`
}

// NewPage builds a Page[T] computing TotalPages cleanly.
func NewPage[T any](items []T, total int64, req PageRequest) Page[T] {
	if items == nil {
		items = []T{}
	}
	totalPages := 0
	if req.PageSize > 0 && total > 0 {
		totalPages = int((total + int64(req.PageSize) - 1) / int64(req.PageSize))
	}
	return Page[T]{
		Items:      items,
		Total:      total,
		Page:       req.Page,
		PageSize:   req.PageSize,
		TotalPages: totalPages,
	}
}

// CursorPage supports k-sortable ID cursor pagination for high-volume task/order streams.
type CursorPage[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"next_cursor,omitempty"`
	HasMore    bool   `json:"has_more"`
}
