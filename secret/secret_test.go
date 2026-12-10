package secret

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

func TestSecretStringRedactionEverywhere(t *testing.T) {
	raw := "SESSDATA=ultra_sensitive_cookie_12345"
	s := NewString(raw)

	if s.Expose() != raw {
		t.Fatalf("Expose mismatch")
	}
	if !s.Equal(NewString(raw)) || s.Equal(NewString("other")) {
		t.Fatalf("Equal failed")
	}

	formatted := fmt.Sprintf("%s | %v | %#v", s, s, s)
	if strings.Contains(formatted, "ultra_sensitive") {
		t.Fatalf("fmt leaked secret: %s", formatted)
	}

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	logger.Info("session loaded", "cookie", s)
	if strings.Contains(logBuf.String(), "ultra_sensitive") {
		t.Fatalf("slog leaked secret: %s", logBuf.String())
	}

	payload, err := json.Marshal(struct {
		Cookie String `json:"cookie"`
	}{Cookie: s})
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	if strings.Contains(string(payload), "ultra_sensitive") {
		t.Fatalf("json leaked secret: %s", string(payload))
	}
}

func TestKeyRingEnvelopeRotationAndAAD(t *testing.T) {
	k1 := bytes.Repeat([]byte{0x11}, 32)
	k2 := bytes.Repeat([]byte{0x22}, 32)

	kr, err := NewKeyRing("k1", k1)
	if err != nil {
		t.Fatalf("NewKeyRing: %v", err)
	}

	aad := []byte("ten_01:acc_99")
	env1, err := kr.Seal([]byte("cookie=v1"), aad)
	if err != nil {
		t.Fatalf("Seal k1: %v", err)
	}

	if addErr := kr.AddKey("k2", k2, true); addErr != nil {
		t.Fatalf("AddKey k2: %v", addErr)
	}
	env2, err := kr.Seal([]byte("cookie=v2"), aad)
	if err != nil {
		t.Fatalf("Seal k2: %v", err)
	}
	if env2.KeyID != "k2" {
		t.Fatalf("expected primary key k2, got %s", env2.KeyID)
	}

	// Both old and new envelopes open cleanly.
	pt1, err := kr.Open(env1, aad)
	if err != nil || string(pt1) != "cookie=v1" {
		t.Fatalf("Open env1 failed: %v %q", err, pt1)
	}
	pt2, err := kr.Open(env2, aad)
	if err != nil || string(pt2) != "cookie=v2" {
		t.Fatalf("Open env2 failed: %v %q", err, pt2)
	}

	// Wrong tenant/account AAD must fail authentication!
	if _, err := kr.Open(env2, []byte("ten_evil:acc_99")); err == nil {
		t.Fatalf("expected AAD mismatch to fail authentication")
	}
}
