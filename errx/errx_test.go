package errx

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestErrorWrappingAndImmutability(t *testing.T) {
	sentinel := New(CodeStockOut, "ticket tier sold out")
	derived := sentinel.
		WithOp("bilishow.PrepareOrder").
		WithPlatform("bilishow", "100009").
		WithRetryAfter(350*time.Millisecond).
		WithMeta("sku_id", "sku_99")

	if sentinel.Op != "" || len(sentinel.Meta) != 0 {
		t.Fatalf("sentinel was mutated: %+v", sentinel)
	}
	if !IsCode(derived, CodeStockOut) {
		t.Fatalf("expected CodeStockOut")
	}
	if !IsRetryable(derived) || RetryClassOf(derived) != RetryBackoff {
		t.Fatalf("expected RetryBackoff, got %s", RetryClassOf(derived))
	}
	if derived.HTTPStatus() != http.StatusUnprocessableEntity {
		t.Fatalf("unexpected HTTPStatus: %d", derived.HTTPStatus())
	}
}

func TestCauseNotLeakedInJSON(t *testing.T) {
	secretCause := errors.New("db password=supersecret connection refused")
	e := Wrap(secretCause, CodeUnavailable, "storage temporarily unavailable")

	if !errors.Is(e, secretCause) {
		t.Fatalf("expected errors.Is to match wrapped cause")
	}

	raw, err := json.Marshal(e)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	if strings.Contains(string(raw), "supersecret") {
		t.Fatalf("JSON serialized internal cause! payload=%s", string(raw))
	}
}

func TestContextErrorMapping(t *testing.T) {
	if CodeOf(context.DeadlineExceeded) != CodeTimeout {
		t.Fatalf("expected CodeTimeout for DeadlineExceeded")
	}
	if CodeOf(context.Canceled) != CodeCanceled {
		t.Fatalf("expected CodeCanceled for Canceled")
	}
	wrapped := FromContext(context.DeadlineExceeded)
	if !IsRetryable(wrapped) {
		t.Fatalf("expected timeout error to be retryable")
	}
}
