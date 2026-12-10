package challenge

import (
	"context"
	"testing"
	"time"

	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/id"
)

type stubHandler struct {
	name string
	kind Kind
	err  error
	tok  string
}

func (s stubHandler) Name() string          { return s.name }
func (s stubHandler) Supports(sp Spec) bool { return sp.Kind == s.kind }
func (s stubHandler) Handle(_ context.Context, sp Spec) (Answer, error) {
	if s.err != nil {
		return Answer{}, s.err
	}
	return Answer{ChallengeID: sp.ID, Token: s.tok, CompletedAt: time.Now().UTC()}, nil
}

func TestRouterFallbackToInteractiveHandler(t *testing.T) {
	router := NewRouter(
		stubHandler{name: "primary-offline", kind: KindSMSCode, err: errx.New(errx.CodeUnavailable, "offline")},
		stubHandler{name: "mygo-interactive", kind: KindSMSCode, tok: "sms_8848"},
	)

	spec := Spec{
		ID:       id.MustNew(id.PrefixChallenge),
		Platform: "bilishow",
		Kind:     KindSMSCode,
		IssuedAt: time.Now().UTC(),
	}
	ans, err := router.Dispatch(context.Background(), spec)
	if err != nil {
		t.Fatalf("Dispatch failed: %v", err)
	}
	if ans.HandlerName != "mygo-interactive" || ans.Token != "sms_8848" {
		t.Fatalf("unexpected answer: %+v", ans)
	}
}
