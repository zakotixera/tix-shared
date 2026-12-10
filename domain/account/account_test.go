package account

import (
	"testing"

	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/id"
	"github.com/zakotixera/tix-shared/secret"
)

func TestAccountUsabilityAndPIIMasking(t *testing.T) {
	acc := PlatformAccount{
		ID:               id.MustNew(id.PrefixAccount),
		Platform:         "bilishow",
		DisplayName:      "Tomori",
		State:            AuthValid,
		EncryptedSession: secret.Envelope{KeyID: "k1", Ciphertext: "abc"},
	}
	if err := acc.CheckUsable(); err != nil {
		t.Fatalf("expected usable account, got %v", err)
	}

	acc.State = AuthExpired
	if err := acc.CheckUsable(); !errx.IsCode(err, errx.CodeSessionExpired) {
		t.Fatalf("expected CodeSessionExpired, got %v", err)
	}

	if got := MaskName("高松灯"); got != "高**灯" && got != "高*灯" {
		t.Fatalf("unexpected MaskName('高松灯') = %q", got)
	}
	if got := MaskIdentifier("13812345678", 3, 4); got != "138****5678" {
		t.Fatalf("MaskIdentifier phone = %q, want 138****5678", got)
	}
}
