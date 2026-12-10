// Package acl implements an Anti-Corruption Layer that insulates the tix
// domain model from inconsistent upstream ticket/shop platform wire formats
// (polymorphic JSON types, PHP empty-array-as-object quirks, double-encoded
// JSON strings, mixed timestamp/money formats, HTTP 200 business error codes,
// risk-voucher headers, and silent upstream schema drift).
package acl

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/money"
)

// DefaultUpstreamZone is UTC+8 (CST / Asia/Shanghai), defined via FixedZone so
// CGO_ENABLED=0 binaries in minimal containers or Windows hosts parse bare local
// upstream timestamps ("2026-10-01 20:00:00") without requiring OS tzdata files.
var DefaultUpstreamZone = time.FixedZone("UTC+8", 8*3600)

// FlexString unmarshals JSON strings, numbers, or booleans into a Go string.
type FlexString string

func (s FlexString) String() string { return string(s) }

func (s *FlexString) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*s = ""
		return nil
	}
	if trimmed[0] == '"' {
		var str string
		if err := json.Unmarshal(trimmed, &str); err != nil {
			return err
		}
		*s = FlexString(str)
		return nil
	}
	*s = FlexString(string(trimmed))
	return nil
}

// FlexInt64 unmarshals JSON integers, stringified integers ("1006027"), or null/"" into int64.
type FlexInt64 int64

func (n FlexInt64) Int64() int64 { return int64(n) }

func (n *FlexInt64) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*n = 0
		return nil
	}
	if trimmed[0] == '"' {
		var str string
		if err := json.Unmarshal(trimmed, &str); err != nil {
			return err
		}
		str = strings.TrimSpace(str)
		if str == "" {
			*n = 0
			return nil
		}
		v, err := strconv.ParseInt(str, 10, 64)
		if err != nil {
			return fmt.Errorf("acl: invalid FlexInt64 string %q: %w", str, err)
		}
		*n = FlexInt64(v)
		return nil
	}
	var v int64
	if err := json.Unmarshal(trimmed, &v); err != nil {
		return fmt.Errorf("acl: invalid FlexInt64 %s: %w", string(trimmed), err)
	}
	*n = FlexInt64(v)
	return nil
}

// FlexBool unmarshals JSON booleans, 0/1 numbers, or "true"/"false"/"1"/"0"/"" strings.
type FlexBool bool

func (b FlexBool) Bool() bool { return bool(b) }

func (b *FlexBool) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*b = false
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		return b.parseString(s)
	}
	switch string(trimmed) {
	case "true", "1":
		*b = true
		return nil
	case "false", "0":
		*b = false
		return nil
	default:
		return fmt.Errorf("acl: invalid FlexBool %s", string(trimmed))
	}
}

func (b *FlexBool) parseString(raw string) error {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "0", "false", "no", "off", "null":
		*b = false
		return nil
	case "1", "true", "yes", "on":
		*b = true
		return nil
	default:
		return fmt.Errorf("acl: invalid FlexBool string %q", raw)
	}
}

// FlexTime normalizes upstream timestamps encoded as Unix seconds, Unix milliseconds,
// Unix microseconds, stringified epochs, RFC3339, or bare "YYYY-MM-DD HH:MM:SS" strings.
type FlexTime struct {
	Time time.Time
}

func (ft FlexTime) IsZero() bool { return ft.Time.IsZero() }

func (ft FlexTime) MarshalJSON() ([]byte, error) {
	if ft.Time.IsZero() {
		return []byte("null"), nil
	}
	return json.Marshal(ft.Time.UTC())
}

func (ft *FlexTime) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		ft.Time = time.Time{}
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		parsed, err := ParseUpstreamTime(s, DefaultUpstreamZone)
		if err != nil {
			return err
		}
		ft.Time = parsed
		return nil
	}
	var num int64
	if err := json.Unmarshal(trimmed, &num); err != nil {
		return fmt.Errorf("acl: invalid FlexTime %s: %w", string(trimmed), err)
	}
	ft.Time = epochToUTC(num)
	return nil
}

var localTimeLayouts = []string{
	"2006-01-02 15:04:05",
	"2006/01/02 15:04:05",
	"2006-01-02 15:04",
	"2006/01/02 15:04",
	"2006-01-02",
}

// ParseUpstreamTime parses numeric epoch strings, RFC3339 strings, or bare local
// wall-clock strings (interpreted in fallbackZone, defaulting to UTC+8 if nil) into UTC.
func ParseUpstreamTime(raw string, fallbackZone *time.Location) (time.Time, error) {
	s := strings.TrimSpace(raw)
	if s == "" || s == "0" || strings.EqualFold(s, "null") {
		return time.Time{}, nil
	}
	if epoch, err := strconv.ParseInt(s, 10, 64); err == nil {
		return epochToUTC(epoch), nil
	}
	for _, rfc := range []string{time.RFC3339Nano, time.RFC3339, time.RFC1123, time.RFC1123Z} {
		if t, err := time.Parse(rfc, s); err == nil {
			return t.UTC(), nil
		}
	}
	loc := fallbackZone
	if loc == nil {
		loc = DefaultUpstreamZone
	}
	for _, layout := range localTimeLayouts {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, errx.Errorf(errx.CodeInvalidArgument, "acl: unrecognized upstream timestamp %q", raw)
}

func epochToUTC(v int64) time.Time {
	if v <= 0 {
		return time.Time{}
	}
	switch {
	case v >= 1_000_000_000_000_000: // Microseconds
		return time.UnixMicro(v).UTC()
	case v >= 1_000_000_000_000: // Milliseconds
		return time.UnixMilli(v).UTC()
	default: // Seconds
		return time.Unix(v, 0).UTC()
	}
}

// FlexObject absorbs upstream PHP/Lua quirks where an empty map/struct field is
// serialized as `[]` or `""` or `null` instead of `{}`.
type FlexObject[T any] struct {
	Val   T
	Valid bool
}

func (o *FlexObject[T]) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 ||
		bytes.Equal(trimmed, []byte("null")) ||
		bytes.Equal(trimmed, []byte("[]")) ||
		bytes.Equal(trimmed, []byte(`""`)) {
		var zero T
		o.Val = zero
		o.Valid = false
		return nil
	}
	if err := json.Unmarshal(trimmed, &o.Val); err != nil {
		return err
	}
	o.Valid = true
	return nil
}

// FlexSlice unmarshals JSON arrays `[...]`, single scalar objects `{...}`, or
// empty placeholders (`null`, `""`, `{}`) cleanly into a slice `[]T`.
type FlexSlice[T any] []T

func (fs *FlexSlice[T]) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 ||
		bytes.Equal(trimmed, []byte("null")) ||
		bytes.Equal(trimmed, []byte(`""`)) ||
		bytes.Equal(trimmed, []byte("{}")) {
		*fs = nil
		return nil
	}
	if trimmed[0] == '[' {
		var arr []T
		if err := json.Unmarshal(trimmed, &arr); err != nil {
			return err
		}
		*fs = arr
		return nil
	}
	var single T
	if err := json.Unmarshal(trimmed, &single); err != nil {
		return err
	}
	*fs = []T{single}
	return nil
}

// EmbeddedJSON unmarshals a field that upstream may send either as a nested JSON
// value (`{"id":1}`) OR as a double-encoded JSON string (`"{\"id\":1}"`).
type EmbeddedJSON[T any] struct {
	Val   T
	Valid bool
}

func (e *EmbeddedJSON[T]) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || bytes.Equal(trimmed, []byte(`""`)) {
		var zero T
		e.Val = zero
		e.Valid = false
		return nil
	}
	if trimmed[0] == '"' {
		var inner string
		if err := json.Unmarshal(trimmed, &inner); err != nil {
			return err
		}
		innerTrimmed := strings.TrimSpace(inner)
		if innerTrimmed == "" || innerTrimmed == "null" {
			var zero T
			e.Val = zero
			e.Valid = false
			return nil
		}
		if err := json.Unmarshal([]byte(innerTrimmed), &e.Val); err != nil {
			return err
		}
		e.Valid = true
		return nil
	}
	if err := json.Unmarshal(trimmed, &e.Val); err != nil {
		return err
	}
	e.Valid = true
	return nil
}

// ParseDecimalMoney converts a major-unit decimal string (e.g. "128.5", "128.50", "3500")
// into an exact minor-unit money.Money using pure integer arithmetic without float64 rounding.
func ParseDecimalMoney(raw string, currency money.Currency) (money.Money, error) {
	if !currency.Valid() {
		return money.Money{}, errx.Errorf(errx.CodeInvalidArgument, "acl: invalid currency %q", currency)
	}
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "¥")
	s = strings.TrimPrefix(s, "￥")
	s = strings.TrimPrefix(s, "$")
	s = strings.ReplaceAll(s, ",", "")
	s = strings.TrimSpace(s)
	if s == "" {
		return money.Money{}, errx.New(errx.CodeInvalidArgument, "acl: empty monetary string")
	}

	sign := int64(1)
	switch s[0] {
	case '-':
		sign = -1
		s = s[1:]
	case '+':
		s = s[1:]
	}
	if s == "" {
		return money.Money{}, errx.Errorf(errx.CodeInvalidArgument, "acl: invalid monetary string %q", raw)
	}

	decimals := currency.Decimals()
	parts := strings.Split(s, ".")
	if len(parts) > 2 {
		return money.Money{}, errx.Errorf(errx.CodeInvalidArgument, "acl: malformed monetary string %q", raw)
	}

	majorStr := parts[0]
	if majorStr == "" {
		majorStr = "0"
	}
	major, err := strconv.ParseInt(majorStr, 10, 64)
	if err != nil || major < 0 {
		return money.Money{}, errx.Errorf(errx.CodeInvalidArgument, "acl: invalid major units in %q", raw)
	}

	fracStr := ""
	if len(parts) == 2 {
		fracStr = parts[1]
	}
	if len(fracStr) > decimals {
		// Allow trailing zeros beyond currency decimals (e.g. "68.500"), reject non-zero truncation.
		extra := fracStr[decimals:]
		if strings.Trim(extra, "0") != "" {
			return money.Money{}, errx.Errorf(errx.CodeInvalidArgument,
				"acl: fractional precision in %q exceeds %d decimals for %s", raw, decimals, currency)
		}
		fracStr = fracStr[:decimals]
	}
	for len(fracStr) < decimals {
		fracStr += "0"
	}

	scale := int64(1)
	for i := 0; i < decimals; i++ {
		scale *= 10
	}
	minor := int64(0)
	if fracStr != "" {
		minor, err = strconv.ParseInt(fracStr, 10, 64)
		if err != nil || minor < 0 {
			return money.Money{}, errx.Errorf(errx.CodeInvalidArgument, "acl: invalid minor units in %q", raw)
		}
	}

	total := sign * (major*scale + minor)
	return money.New(total, currency)
}
