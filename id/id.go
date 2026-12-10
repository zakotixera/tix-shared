// Package id provides prefixed, lexicographically time-sortable 128-bit resource
// identifiers (TypeID/ULID-inspired) alongside a lock-minimal 64-bit Snowflake
// sequence generator for high-throughput cluster streams.
package id

import (
	"crypto/rand"
	"fmt"
	"strings"
	"time"
)

// Canonical resource prefixes used across the tix ecosystem.
const (
	PrefixTenant    = "ten"
	PrefixWorkspace = "wks"
	PrefixUser      = "usr"
	PrefixNode      = "nod"
	PrefixLease     = "lse"
	PrefixTask      = "tsk"
	PrefixAccount   = "acc"
	PrefixBuyer     = "byr"
	PrefixAddress   = "adr"
	PrefixProduct   = "prd"
	PrefixOrder     = "ord"
	PrefixChallenge = "chg"
	PrefixEvent     = "evt"
	PrefixSession   = "ses"
)

// Lowercase Crockford Base32 alphabet (excludes i, l, o, u to avoid visual ambiguity
// while preserving strict ASCII lexicographical sort order: '0'-'9' < 'a'-'z').
const alphabet = "0123456789abcdefghjkmnpqrstvwxyz"

var decodeMap = func() [256]int8 {
	var m [256]int8
	for i := range m {
		m[i] = -1
	}
	for i := 0; i < len(alphabet); i++ {
		m[alphabet[i]] = int8(i)
	}
	return m
}()

// ID is a string-backed prefixed k-sortable identifier (e.g. "tsk_01j8z5k4r8m9x2q4v6w8y0z2ab").
type ID string

// String returns the canonical string representation.
func (i ID) String() string { return string(i) }

// IsZero reports whether the identifier is empty.
func (i ID) IsZero() bool { return i == "" }

// Prefix extracts the prefix before '_', or "" if unprefixed/invalid.
func (i ID) Prefix() string {
	idx := strings.IndexByte(string(i), '_')
	if idx <= 0 {
		return ""
	}
	return string(i[:idx])
}

// New generates a new k-sortable 128-bit ID with the given lowercase ASCII prefix
// using the current UTC millisecond timestamp and cryptographic randomness.
func New(prefix string) (ID, error) {
	return NewAt(prefix, time.Now().UTC())
}

// MustNew generates a new prefixed ID and panics only if prefix is invalid or OS CSPRNG fails.
func MustNew(prefix string) ID {
	v, err := New(prefix)
	if err != nil {
		panic(err)
	}
	return v
}

// NewAt generates a new prefixed ID stamped at the given time t.
func NewAt(prefix string, t time.Time) (ID, error) {
	if err := validatePrefix(prefix); err != nil {
		return "", err
	}
	ms := t.UTC().UnixMilli()
	if ms < 0 || ms > (1<<48)-1 {
		return "", fmt.Errorf("id: timestamp %v out of 48-bit millisecond range", t)
	}

	var raw [16]byte
	raw[0] = byte(ms >> 40)
	raw[1] = byte(ms >> 32)
	raw[2] = byte(ms >> 24)
	raw[3] = byte(ms >> 16)
	raw[4] = byte(ms >> 8)
	raw[5] = byte(ms)

	if _, err := rand.Read(raw[6:]); err != nil {
		return "", fmt.Errorf("id: entropy read failed: %w", err)
	}

	var body [26]byte
	encode128(&body, raw)
	return ID(prefix + "_" + string(body[:])), nil
}

// Parse validates raw as a well-formed prefixed ID and returns its Prefix and creation Time.
func Parse(raw string) (id ID, prefix string, createdAt time.Time, err error) {
	idx := strings.IndexByte(raw, '_')
	if idx <= 0 {
		return "", "", time.Time{}, fmt.Errorf("id: missing prefix separator in %q", raw)
	}
	prefix = raw[:idx]
	if pErr := validatePrefix(prefix); pErr != nil {
		return "", "", time.Time{}, pErr
	}
	body := raw[idx+1:]
	if len(body) != 26 {
		return "", "", time.Time{}, fmt.Errorf("id: invalid body length %d in %q (expected 26)", len(body), raw)
	}
	// First Base32 char encodes top 2 bits of 128-bit value (with 3 leading zero pad bits), so max '7'.
	if body[0] > '7' {
		return "", "", time.Time{}, fmt.Errorf("id: 128-bit overflow in %q", raw)
	}
	bytes, err := decode128(body)
	if err != nil {
		return "", "", time.Time{}, err
	}
	ms := int64(bytes[0])<<40 |
		int64(bytes[1])<<32 |
		int64(bytes[2])<<24 |
		int64(bytes[3])<<16 |
		int64(bytes[4])<<8 |
		int64(bytes[5])
	return ID(raw), prefix, time.UnixMilli(ms).UTC(), nil
}

// ValidatePrefix verifies that raw is a valid ID carrying the exact expectedPrefix.
func ValidatePrefix(raw ID, expectedPrefix string) error {
	_, p, _, err := Parse(string(raw))
	if err != nil {
		return err
	}
	if p != expectedPrefix {
		return fmt.Errorf("id: expected prefix %q, got %q", expectedPrefix, p)
	}
	return nil
}

func validatePrefix(p string) error {
	if len(p) < 2 || len(p) > 12 {
		return fmt.Errorf("id: prefix %q length must be between 2 and 12 characters", p)
	}
	for i := 0; i < len(p); i++ {
		c := p[i]
		if c < 'a' || c > 'z' {
			return fmt.Errorf("id: prefix %q must contain only lowercase ASCII letters a-z", p)
		}
	}
	return nil
}

// encode128 encodes 16 bytes (128 bits) as 26 Base32 chars (130 bits, 2 leading zero bits).
func encode128(dst *[26]byte, src [16]byte) {
	dst[0] = alphabet[(src[0]&224)>>5]
	dst[1] = alphabet[src[0]&31]
	dst[2] = alphabet[(src[1]&248)>>3]
	dst[3] = alphabet[((src[1]&7)<<2)|((src[2]&192)>>6)]
	dst[4] = alphabet[(src[2]&62)>>1]
	dst[5] = alphabet[((src[2]&1)<<4)|((src[3]&240)>>4)]
	dst[6] = alphabet[((src[3]&15)<<1)|((src[4]&128)>>7)]
	dst[7] = alphabet[(src[4]&124)>>2]
	dst[8] = alphabet[((src[4]&3)<<3)|((src[5]&224)>>5)]
	dst[9] = alphabet[src[5]&31]

	dst[10] = alphabet[(src[6]&248)>>3]
	dst[11] = alphabet[((src[6]&7)<<2)|((src[7]&192)>>6)]
	dst[12] = alphabet[(src[7]&62)>>1]
	dst[13] = alphabet[((src[7]&1)<<4)|((src[8]&240)>>4)]
	dst[14] = alphabet[((src[8]&15)<<1)|((src[9]&128)>>7)]
	dst[15] = alphabet[(src[9]&124)>>2]
	dst[16] = alphabet[((src[9]&3)<<3)|((src[10]&224)>>5)]
	dst[17] = alphabet[src[10]&31]
	dst[18] = alphabet[(src[11]&248)>>3]
	dst[19] = alphabet[((src[11]&7)<<2)|((src[12]&192)>>6)]
	dst[20] = alphabet[(src[12]&62)>>1]
	dst[21] = alphabet[((src[12]&1)<<4)|((src[13]&240)>>4)]
	dst[22] = alphabet[((src[13]&15)<<1)|((src[14]&128)>>7)]
	dst[23] = alphabet[(src[14]&124)>>2]
	dst[24] = alphabet[((src[14]&3)<<3)|((src[15]&224)>>5)]
	dst[25] = alphabet[src[15]&31]
}

func decode128(s string) ([16]byte, error) {
	var v [26]byte
	for i := 0; i < 26; i++ {
		d := decodeMap[s[i]]
		if d < 0 {
			return [16]byte{}, fmt.Errorf("id: invalid base32 character %q", s[i])
		}
		v[i] = byte(d)
	}
	var out [16]byte
	out[0] = (v[0] << 5) | v[1]
	out[1] = (v[2] << 3) | (v[3] >> 2)
	out[2] = (v[3] << 6) | (v[4] << 1) | (v[5] >> 4)
	out[3] = (v[5] << 4) | (v[6] >> 1)
	out[4] = (v[6] << 7) | (v[7] << 2) | (v[8] >> 3)
	out[5] = (v[8] << 5) | v[9]

	out[6] = (v[10] << 3) | (v[11] >> 2)
	out[7] = (v[11] << 6) | (v[12] << 1) | (v[13] >> 4)
	out[8] = (v[13] << 4) | (v[14] >> 1)
	out[9] = (v[14] << 7) | (v[15] << 2) | (v[16] >> 3)
	out[10] = (v[16] << 5) | v[17]
	out[11] = (v[18] << 3) | (v[19] >> 2)
	out[12] = (v[19] << 6) | (v[20] << 1) | (v[21] >> 4)
	out[13] = (v[21] << 4) | (v[22] >> 1)
	out[14] = (v[22] << 7) | (v[23] << 2) | (v[24] >> 3)
	out[15] = (v[24] << 5) | v[25]
	return out, nil
}
