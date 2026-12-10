package errx

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"time"
)

// Error is a rich structured error safe for wire serialization and programmatic inspection.
// Its underlying cause is intentionally unexported so internal causes or credentials
// are never accidentally serialized onto public JSON responses.
type Error struct {
	Code       Code              `json:"code"`
	Message    string            `json:"message"`
	Op         string            `json:"op,omitempty"`
	Platform   string            `json:"platform,omitempty"`
	Upstream   string            `json:"upstream_code,omitempty"`
	Retry      RetryClass        `json:"retry,omitempty"`
	RetryAfter time.Duration     `json:"retry_after_ns,omitempty"`
	Meta       map[string]string `json:"meta,omitempty"`

	cause error
}

// New constructs a new Error with the given code and message.
func New(code Code, message string) *Error {
	return &Error{
		Code:    code,
		Message: message,
		Retry:   DefaultRetryClass(code),
	}
}

// Errorf constructs a new Error with a formatted message.
func Errorf(code Code, format string, args ...any) *Error {
	return New(code, fmt.Sprintf(format, args...))
}

// Wrap wraps an existing error under code and message. If cause is nil, Wrap returns nil.
func Wrap(cause error, code Code, message string) *Error {
	if cause == nil {
		return nil
	}
	return &Error{
		Code:    code,
		Message: message,
		Retry:   DefaultRetryClass(code),
		cause:   cause,
	}
}

// FromContext translates context.Canceled or context.DeadlineExceeded into an *Error,
// or wraps any other non-nil error as CodeInternal if it is not already an *Error.
func FromContext(err error) *Error {
	if err == nil {
		return nil
	}
	if existing, ok := As(err); ok {
		return existing
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return Wrap(err, CodeTimeout, "operation timed out")
	case errors.Is(err, context.Canceled):
		return Wrap(err, CodeCanceled, "operation canceled")
	default:
		return Wrap(err, CodeInternal, "internal error")
	}
}

// Clone returns a shallow copy of e with an independent Meta map so fluent helpers
// never mutate shared sentinel errors.
func (e *Error) Clone() *Error {
	if e == nil {
		return nil
	}
	cp := *e
	if len(e.Meta) > 0 {
		cp.Meta = maps.Clone(e.Meta)
	}
	return &cp
}

// WithOp attaches a logical operation name (e.g. "bilishow.PrepareOrder").
func (e *Error) WithOp(op string) *Error {
	cp := e.Clone()
	cp.Op = op
	return cp
}

// WithPlatform attaches the target platform slug and optional raw upstream error code.
func (e *Error) WithPlatform(platform, upstreamCode string) *Error {
	cp := e.Clone()
	cp.Platform = platform
	cp.Upstream = upstreamCode
	return cp
}

// WithRetry overrides the RetryClass of the error.
func (e *Error) WithRetry(rc RetryClass) *Error {
	cp := e.Clone()
	cp.Retry = rc
	return cp
}

// WithRetryAfter suggests a minimum wait duration before the next attempt.
func (e *Error) WithRetryAfter(d time.Duration) *Error {
	cp := e.Clone()
	cp.RetryAfter = d
	if cp.Retry == "" || cp.Retry == RetryNever {
		cp.Retry = RetryBackoff
	}
	return cp
}

// WithMeta attaches a non-sensitive diagnostic key-value attribute.
func (e *Error) WithMeta(key, value string) *Error {
	cp := e.Clone()
	if cp.Meta == nil {
		cp.Meta = make(map[string]string, 2)
	}
	cp.Meta[key] = value
	return cp
}

// Error implements the standard error interface.
func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	prefix := string(e.Code)
	if e.Platform != "" {
		prefix += "[" + e.Platform
		if e.Upstream != "" {
			prefix += ":" + e.Upstream
		}
		prefix += "]"
	}
	if e.Op != "" {
		prefix = e.Op + ": " + prefix
	}
	if e.cause != nil {
		return fmt.Sprintf("%s: %s: %v", prefix, e.Message, e.cause)
	}
	return fmt.Sprintf("%s: %s", prefix, e.Message)
}

// Unwrap returns the underlying error cause for errors.Is and errors.As traversal.
func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.cause
}

// HTTPStatus returns the mapped HTTP status code.
func (e *Error) HTTPStatus() int {
	if e == nil {
		return DefaultHTTPStatus(CodeInternal)
	}
	return DefaultHTTPStatus(e.Code)
}

// Retryable reports whether the error allows an automated retry or recovery action.
func (e *Error) Retryable() bool {
	if e == nil {
		return false
	}
	rc := e.Retry
	if rc == "" {
		rc = DefaultRetryClass(e.Code)
	}
	return rc != RetryNever
}

// As extracts the first *Error in err's chain.
func As(err error) (*Error, bool) {
	if err == nil {
		return nil, false
	}
	var target *Error
	if errors.As(err, &target) && target != nil {
		return target, true
	}
	return nil, false
}

// CodeOf returns the Code of err, translating standard context errors and
// defaulting to CodeInternal for unclassified errors.
func CodeOf(err error) Code {
	if err == nil {
		return ""
	}
	if e, ok := As(err); ok {
		return e.Code
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return CodeTimeout
	}
	if errors.Is(err, context.Canceled) {
		return CodeCanceled
	}
	return CodeInternal
}

// IsCode reports whether err has the specified Code anywhere in its chain.
func IsCode(err error, code Code) bool {
	if err == nil {
		return false
	}
	var target *Error
	for cur := err; cur != nil; cur = errors.Unwrap(cur) {
		if errors.As(cur, &target) && target != nil && target.Code == code {
			return true
		}
	}
	return CodeOf(err) == code
}

// RetryClassOf extracts the effective RetryClass of err.
func RetryClassOf(err error) RetryClass {
	if err == nil {
		return RetryNever
	}
	if e, ok := As(err); ok {
		if e.Retry != "" {
			return e.Retry
		}
		return DefaultRetryClass(e.Code)
	}
	return DefaultRetryClass(CodeOf(err))
}

// IsRetryable reports whether err is eligible for retry or automated recovery.
func IsRetryable(err error) bool {
	return RetryClassOf(err) != RetryNever
}
