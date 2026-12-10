// Package challenge defines normalized risk/verification challenge descriptors,
// verification answer payloads, and pluggable handler routing contracts between
// platform SPI adapters and interactive UI or external verification handlers.
package challenge

import (
	"context"
	"time"

	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/id"
)

// Kind categorizes the verification prompt surfaced by an upstream platform.
type Kind string

const (
	KindInteractiveWebView Kind = "interactive_webview"
	KindSMSCode            Kind = "sms_code"
	KindSlider             Kind = "slider"
	KindImageSelect        Kind = "image_select"
	KindTextPrompt         Kind = "text_prompt"
	KindPlatformRiskToken  Kind = "platform_risk_token"
)

// Spec describes an upstream verification requirement in normalized platform-neutral form.
type Spec struct {
	ID             id.ID             `json:"id"`
	TaskID         id.ID             `json:"task_id,omitempty"`
	AccountID      id.ID             `json:"account_id,omitempty"`
	Platform       string            `json:"platform"`
	Kind           Kind              `json:"kind"`
	SiteKey        string            `json:"site_key,omitempty"`
	ChallengeToken string            `json:"challenge_token,omitempty"`
	VerifyURL      string            `json:"verify_url,omitempty"`
	Referer        string            `json:"referer,omitempty"`
	Params         map[string]string `json:"params,omitempty"`
	IssuedAt       time.Time         `json:"issued_at"`
	ExpiresAt      time.Time         `json:"expires_at,omitempty"`
}

// Expired reports whether Spec has passed its ExpiresAt deadline at now.
func (s Spec) Expired(now time.Time) bool {
	return !s.ExpiresAt.IsZero() && !now.Before(s.ExpiresAt)
}

// Answer carries the completed verification tokens back to the requesting task or SPI adapter.
type Answer struct {
	ChallengeID id.ID             `json:"challenge_id"`
	HandlerName string            `json:"handler_name"`
	Token       string            `json:"token,omitempty"`
	Validate    string            `json:"validate,omitempty"`
	Seccode     string            `json:"seccode,omitempty"`
	Fields      map[string]string `json:"fields,omitempty"`
	CompletedAt time.Time         `json:"completed_at"`
	Duration    time.Duration     `json:"duration"`
}

// Handler processes a normalized verification Spec (for example, surfacing an
// interactive user dialog in the MyGo desktop client).
type Handler interface {
	Name() string
	Supports(spec Spec) bool
	Handle(ctx context.Context, spec Spec) (Answer, error)
}

// Router dispatches incoming verification Specs across an ordered list of Handlers.
type Router struct {
	handlers []Handler
}

// NewRouter creates a priority-ordered verification Router.
func NewRouter(handlers ...Handler) *Router {
	return &Router{handlers: handlers}
}

// Dispatch invokes the first supporting Handler, falling back to subsequent
// supporting Handlers only if an earlier Handler returns CodeUnsupported or CodeUnavailable.
func (r *Router) Dispatch(ctx context.Context, spec Spec) (Answer, error) {
	if spec.ID.IsZero() {
		return Answer{}, errx.New(errx.CodeInvalidArgument, "challenge: spec ID is required")
	}
	if spec.Expired(time.Now()) {
		return Answer{}, errx.New(errx.CodeTimeout, "challenge: verification spec already expired")
	}
	var lastErr error
	for _, h := range r.handlers {
		if h == nil || !h.Supports(spec) {
			continue
		}
		ans, err := h.Handle(ctx, spec)
		if err == nil {
			if ans.HandlerName == "" {
				ans.HandlerName = h.Name()
			}
			return ans, nil
		}
		lastErr = err
		code := errx.CodeOf(err)
		if code != errx.CodeUnsupported && code != errx.CodeUnavailable {
			return Answer{}, err
		}
	}
	if lastErr != nil {
		return Answer{}, lastErr
	}
	return Answer{}, errx.Errorf(errx.CodeUnsupported,
		"challenge: no registered handler supports %s/%s", spec.Platform, spec.Kind)
}
