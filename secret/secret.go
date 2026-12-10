// Package secret prevents accidental credential leakage across logs, fmt output,
// and JSON payloads, and provides key-rotated AES-256-GCM envelope encryption
// for platform sessions, cookies, and identity tokens.
package secret

import (
	"crypto/subtle"
	"encoding/json"
	"log/slog"
)

// RedactedPlaceholder is emitted whenever a Secret is formatted, logged, or marshaled.
const RedactedPlaceholder = "***REDACTED***"

// String wraps a sensitive string (cookie, bearer token, password, API secret)
// so that standard formatting, slog logging, and JSON marshaling never expose it.
type String struct {
	raw string
}

// NewString wraps raw inside a redaction-safe String.
func NewString(raw string) String {
	return String{raw: raw}
}

// Expose intentionally returns the underlying sensitive value for authorized consumers
// (e.g. outbound HTTP Authorization/Cookie header writers or encryption routines).
func (s String) Expose() string {
	return s.raw
}

// IsEmpty reports whether the secret holds zero bytes.
func (s String) IsEmpty() bool {
	return s.raw == ""
}

// Len returns the byte length of the secret without revealing its contents.
func (s String) Len() int {
	return len(s.raw)
}

// Equal compares two secrets in constant time.
func (s String) Equal(other String) bool {
	return subtle.ConstantTimeCompare([]byte(s.raw), []byte(other.raw)) == 1
}

// String implements fmt.Stringer with automatic redaction.
func (s String) String() string {
	if s.raw == "" {
		return ""
	}
	return RedactedPlaceholder
}

// GoString implements fmt.GoStringer so %#v never leaks raw credentials.
func (s String) GoString() string {
	if s.raw == "" {
		return `secret.String{}`
	}
	return `secret.String{"` + RedactedPlaceholder + `"}`
}

// LogValue implements slog.LogValuer so structured logs always mask the value.
func (s String) LogValue() slog.Value {
	if s.raw == "" {
		return slog.StringValue("")
	}
	return slog.StringValue(RedactedPlaceholder)
}

// MarshalJSON always writes the redacted placeholder (or empty string if unset)
// to prevent accidental leakage over public REST or MyGo frontend snapshots.
func (s String) MarshalJSON() ([]byte, error) {
	if s.raw == "" {
		return json.Marshal("")
	}
	return json.Marshal(RedactedPlaceholder)
}

// UnmarshalJSON accepts incoming secret values from configuration or write-only requests,
// ignoring RedactedPlaceholder so round-tripped UI forms do not overwrite real secrets.
func (s *String) UnmarshalJSON(data []byte) error {
	var v string
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	if v == RedactedPlaceholder {
		return nil
	}
	s.raw = v
	return nil
}
