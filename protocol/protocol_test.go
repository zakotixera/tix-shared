package protocol

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/zakotixera/tix-shared/clock"
	"github.com/zakotixera/tix-shared/ctxmeta"
	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/id"
	"github.com/zakotixera/tix-shared/secret"
	"github.com/zakotixera/tix-shared/version"
)

func TestEnvelopeAndFrameRoundTrip(t *testing.T) {
	okEnv := Success(context.Background(), "created")
	v, err := okEnv.Unwrap()
	if err != nil || v != "created" {
		t.Fatalf("expected unwrapped 'created', got %q %v", v, err)
	}

	failEnv := Failure[string](context.Background(), errx.New(errx.CodeStockOut, "sold out"))
	if _, unwrapErr := failEnv.Unwrap(); !errx.IsCode(unwrapErr, errx.CodeStockOut) {
		t.Fatalf("expected CodeStockOut, got %v", unwrapErr)
	}

	hello := HelloPayload{
		PeerID:          id.MustNew(id.PrefixNode),
		ClientKind:      ctxmeta.ClientWorkerNode,
		ProtocolVersion: version.NodeProtocolVersion.String(),
		BuildInfo:       version.Current(),
	}
	if compatErr := hello.VerifyCompatibility(); compatErr != nil {
		t.Fatalf("VerifyCompatibility: %v", compatErr)
	}

	frame, err := NewFrame(FrameHello, "", 1, hello)
	if err != nil {
		t.Fatalf("NewFrame: %v", err)
	}
	decoded, err := DecodePayload[HelloPayload](frame)
	if err != nil || decoded.PeerID != hello.PeerID {
		t.Fatalf("DecodePayload mismatch: %+v err=%v", decoded, err)
	}
}

func TestNodeRequestHMACAuthAndReplayWindow(t *testing.T) {
	fc := clock.NewFake(time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC))
	nodeID := id.MustNew(id.PrefixNode)
	key := secret.NewString("node-hmac-shared-secret-key")
	body := []byte(`{"status":"online"}`)

	req, _ := http.NewRequest(http.MethodPost, "https://control.tix.internal/v1/heartbeat?region=cn", http.NoBody)
	if err := SignNodeRequest(req, body, nodeID, key, fc); err != nil {
		t.Fatalf("SignNodeRequest: %v", err)
	}

	lookup := func(got id.ID) (secret.String, error) {
		if got == nodeID {
			return key, nil
		}
		return secret.String{}, errx.New(errx.CodeNotFound, "unknown")
	}

	verifiedID, err := VerifyNodeRequest(req, body, 60*time.Second, fc, lookup)
	if err != nil || verifiedID != nodeID {
		t.Fatalf("VerifyNodeRequest failed: id=%s err=%v", verifiedID, err)
	}

	// Tampered body must fail verification.
	if _, err := VerifyNodeRequest(req, []byte(`{"status":"tampered"}`), 60*time.Second, fc, lookup); err == nil {
		t.Fatalf("expected tampered body to fail verification")
	}

	// Replayed outside skew window must fail verification.
	fc.Advance(2 * time.Minute)
	if _, err := VerifyNodeRequest(req, body, 60*time.Second, fc, lookup); !errx.IsCode(err, errx.CodeUnauthenticated) {
		t.Fatalf("expected replay window rejection, got %v", err)
	}
}
