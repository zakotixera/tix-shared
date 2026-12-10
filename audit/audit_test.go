package audit

import (
	"context"
	"testing"

	"github.com/zakotixera/tix-shared/ctxmeta"
	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/id"
	"github.com/zakotixera/tix-shared/secret"
)

func TestAuditRedactionAndTamperEvidentChain(t *testing.T) {
	sink := NewMemorySink()
	rec := NewRecorder(sink, nil)

	ctx := ctxmeta.With(context.Background(), ctxmeta.Meta{
		TenantID: id.MustNew(id.PrefixTenant),
		UserID:   id.MustNew(id.PrefixUser),
		NodeID:   id.MustNew(id.PrefixNode),
	})

	ev1, err := rec.Record(ctx, Draft{
		Action:       "account.session.import",
		ResourceKind: "platform_account",
		ResourceID:   "acc_123",
		Metadata: map[string]string{
			"platform": "bilishow",
			"sessdata": "raw_cookie_must_not_persist",
		},
	})
	if err != nil {
		t.Fatalf("Record 1: %v", err)
	}
	if ev1.Metadata["sessdata"] != secret.RedactedPlaceholder {
		t.Fatalf("expected sessdata redaction in audit metadata, got %q", ev1.Metadata["sessdata"])
	}

	_, err = rec.Record(ctx, Draft{
		Action:       "order.submit",
		ResourceKind: "order",
		ResourceID:   "ord_456",
	})
	if err != nil {
		t.Fatalf("Record 2: %v", err)
	}

	chain := sink.Events()
	if err := VerifyChain(chain); err != nil {
		t.Fatalf("VerifyChain on valid events failed: %v", err)
	}

	// Mutating any field in event 1 must break cryptographic chain verification!
	chain[0].ResourceID = "acc_tampered"
	if err := VerifyChain(chain); !errx.IsCode(err, errx.CodeConflict) {
		t.Fatalf("expected VerifyChain to detect tampering with CodeConflict, got %v", err)
	}
}
