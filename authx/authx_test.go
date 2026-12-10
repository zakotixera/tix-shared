package authx

import (
	"testing"
	"time"

	"github.com/zakotixera/tix-shared/clock"
	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/id"
)

func TestEd25519TokenSignVerifyAndExpiry(t *testing.T) {
	fc := clock.NewFake(time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC))
	pub, priv, err := GenerateEd25519KeyPair()
	if err != nil {
		t.Fatalf("GenerateEd25519KeyPair: %v", err)
	}

	signer, err := NewSigner("k2026", "zako-tix", priv, fc)
	if err != nil {
		t.Fatalf("NewSigner: %v", err)
	}
	verifier := NewVerifier("zako-tix", 5*time.Second, fc)
	if addErr := verifier.AddPublicKey("k2026", pub); addErr != nil {
		t.Fatalf("AddPublicKey: %v", addErr)
	}

	usrID := id.MustNew(id.PrefixUser)
	tenID := id.MustNew(id.PrefixTenant)
	tok, err := signer.Sign(Claims{
		Subject:  usrID,
		TenantID: tenID,
		Audience: "mygo-client",
		Scopes:   []string{"task:read", "task:execute"},
	}, 15*time.Minute)
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}

	claims, err := verifier.Verify(tok, "mygo-client")
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if claims.Subject != usrID || claims.TenantID != tenID || !claims.HasScope("task:execute") {
		t.Fatalf("unexpected verified claims: %+v", claims)
	}

	// Wrong audience must fail.
	if _, err := verifier.Verify(tok, "wrong-aud"); !errx.IsCode(err, errx.CodeUnauthenticated) {
		t.Fatalf("expected audience rejection, got %v", err)
	}

	// Advance past expiry -> CodeSessionExpired.
	fc.Advance(20 * time.Minute)
	if _, err := verifier.Verify(tok, "mygo-client"); !errx.IsCode(err, errx.CodeSessionExpired) {
		t.Fatalf("expected CodeSessionExpired, got %v", err)
	}
}

func TestPrefixedAPIKeyMintParseAndVerify(t *testing.T) {
	tenID := id.MustNew(id.PrefixTenant)
	usrID := id.MustNew(id.PrefixUser)

	rawKey, rec, err := GenerateAPIKey(EnvLive, tenID, usrID, []string{"node:dispatch"})
	if err != nil {
		t.Fatalf("GenerateAPIKey: %v", err)
	}

	env, kid, secPart, err := ParseAPIKey(rawKey.Expose())
	if err != nil {
		t.Fatalf("ParseAPIKey: %v", err)
	}
	if env != EnvLive || kid != rec.KeyID {
		t.Fatalf("parsed mismatch: env=%s kid=%s want=%s", env, kid, rec.KeyID)
	}
	if err := rec.Verify(secPart, time.Now().UTC()); err != nil {
		t.Fatalf("Verify valid key failed: %v", err)
	}
	if err := rec.Verify("wrong_secret", time.Now().UTC()); !errx.IsCode(err, errx.CodeUnauthenticated) {
		t.Fatalf("expected invalid secret rejection, got %v", err)
	}
}
