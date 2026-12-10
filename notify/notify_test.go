package notify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zakotixera/tix-shared/clock"
	"github.com/zakotixera/tix-shared/domain/order"
	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/id"
	"github.com/zakotixera/tix-shared/money"
	"github.com/zakotixera/tix-shared/secret"
)

func TestSSRFWebhookProtection(t *testing.T) {
	for _, blocked := range []string{
		"http://example.com/hook", // non-https in SaaS mode
		"https://localhost:8080/hook",
		"https://127.0.0.1/hook",
		"https://169.254.169.254/latest/meta-data/",
		"https://10.0.0.8/internal",
		"https://[::1]/hook",
	} {
		if _, err := ValidateWebhookURL(blocked, false); err == nil {
			t.Errorf("expected SaaS SSRF block for %q", blocked)
		}
	}

	if _, err := ValidateWebhookURL("https://hooks.slack.com/services/T00/B00/XX", false); err != nil {
		t.Fatalf("expected public HTTPS webhook to pass: %v", err)
	}
}

func TestMultiChannelFanOutDingTalkSignatureDesktopSoundAndDedupe(t *testing.T) {
	var barkHits, dingHits, hookHits, toastHits, soundHits atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch {
		case strings.HasPrefix(r.URL.Path, "/bark/push"):
			barkHits.Add(1)
			var m map[string]any
			_ = json.Unmarshal(body, &m)
			if m["level"] != "timeSensitive" {
				t.Errorf("expected bark timeSensitive level, got %v", m["level"])
			}
			_, _ = w.Write([]byte(`{"code":200,"message":"success"}`))

		case strings.HasPrefix(r.URL.Path, "/dingtalk"):
			dingHits.Add(1)
			if r.URL.Query().Get("sign") == "" || r.URL.Query().Get("timestamp") == "" {
				t.Errorf("missing DingTalk HMAC sign/timestamp query params")
			}
			_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))

		case strings.HasPrefix(r.URL.Path, "/webhook"):
			hookHits.Add(1)
			if !strings.HasPrefix(r.Header.Get("X-Tix-Notify-Signature"), "sha256=") {
				t.Errorf("missing X-Tix-Notify-Signature header")
			}
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()

	bark, err := NewBarkSender(BarkConfig{
		Name:         "ios-bark",
		ServerURL:    srv.URL + "/bark",
		DeviceKey:    secret.NewString("bark_dev_key"),
		AllowPrivate: true,
	})
	if err != nil {
		t.Fatalf("NewBarkSender: %v", err)
	}

	ding, err := NewDingTalkSender(DingTalkConfig{
		Name:          "team-ding",
		Endpoint:      srv.URL + "/dingtalk",
		AccessToken:   secret.NewString("ding_tok"),
		SigningSecret: secret.NewString("SEC_ding_secret"),
	})
	if err != nil {
		t.Fatalf("NewDingTalkSender: %v", err)
	}

	hook, err := NewWebhookSender(WebhookConfig{
		Name:          "custom-hook",
		URL:           srv.URL + "/webhook",
		SigningSecret: secret.NewString("wh_secret"),
		AllowPrivate:  true,
	})
	if err != nil {
		t.Fatalf("NewWebhookSender: %v", err)
	}

	desktop, err := NewDesktopSender("mygo-local", DesktopFuncBackend{
		OnToast: func(_ context.Context, _, _, _ string, _ Priority) error {
			toastHits.Add(1)
			return nil
		},
		OnSound: func(_ context.Context, track SoundID) error {
			if track != SoundZako {
				t.Errorf("expected built-in SoundZako track, got %q", track)
			}
			soundHits.Add(1)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("NewDesktopSender: %v", err)
	}

	fc := clock.NewFake(time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC))
	disp := NewDispatcher(DispatcherOptions{
		Clock:          fc,
		DedupeWindow:   30 * time.Second,
		ChannelTimeout: 3 * time.Second,
	})
	for _, s := range []Sender{bark, ding, hook, desktop} {
		if regErr := disp.RegisterSender(s); regErr != nil {
			t.Fatalf("RegisterSender: %v", regErr)
		}
	}
	disp.SetRules([]RouteRule{
		{
			Name:        "urgent-orders",
			Categories:  []Category{CategoryOrderLocked},
			MinPriority: PriorityHigh,
			Senders:     []string{"ios-bark", "team-ding", "custom-hook", "mygo-local"},
		},
	})

	ordMsg := NewOrderLockedMessage(order.Order{
		ID:              id.MustNew(id.PrefixOrder),
		TenantID:        id.MustNew(id.PrefixTenant),
		Platform:        "bilishow",
		ExternalOrderNo: "BILI20261210",
		TotalAmount:     money.MustNew(98000, money.CNY),
		Payment:         &order.PaymentInfo{CashierURL: "https://pay.bilibili.com/99"},
	})

	receipts, suppressed, err := disp.Dispatch(context.Background(), ordMsg)
	if err != nil || suppressed || len(receipts) != 4 {
		t.Fatalf("Dispatch failed: receipts=%+v suppressed=%v err=%v", receipts, suppressed, err)
	}
	for _, r := range receipts {
		if !r.Delivered {
			t.Fatalf("channel %s failed delivery: %v", r.SenderName, r.Error)
		}
	}
	if barkHits.Load() != 1 || dingHits.Load() != 1 || hookHits.Load() != 1 || toastHits.Load() != 1 || soundHits.Load() != 1 {
		t.Fatalf("unexpected hit counts: bark=%d ding=%d hook=%d toast=%d sound=%d",
			barkHits.Load(), dingHits.Load(), hookHits.Load(), toastHits.Load(), soundHits.Load())
	}

	// Duplicate dispatch within 30s window must be suppressed.
	_, suppressed, err = disp.Dispatch(context.Background(), ordMsg)
	if err != nil || !suppressed {
		t.Fatalf("expected duplicate alert within DedupeWindow to be suppressed")
	}

	// Arbitrary file path in SoundID must be rejected by closed audio policy!
	badSound := ordMsg
	badSound.DedupeKey = "other"
	badSound.Sound = SoundID("/etc/passwd.wav")
	if _, _, err := disp.Dispatch(context.Background(), badSound); !errx.IsCode(err, errx.CodeInvalidArgument) {
		t.Fatalf("expected closed SoundID validation error, got %v", err)
	}
}

func TestSMTPHeaderSanitizationAndMutualExclusion(t *testing.T) {
	if _, err := NewSMTPSender(SMTPConfig{
		Host:        "smtp.example.com",
		Port:        465,
		From:        "noreply@tix.example",
		To:          []string{"user@example.com"},
		ImplicitTLS: true,
		UseSTARTTLS: true,
	}); !errx.IsCode(err, errx.CodeInvalidArgument) {
		t.Fatalf("expected mutual exclusion error for ImplicitTLS + UseSTARTTLS")
	}

	if _, err := NewSMTPSender(SMTPConfig{
		Host: "smtp.example.com",
		Port: 587,
		From: "evil@example.com\r\nBcc: victim@example.com",
		To:   []string{"user@example.com"},
	}); !errx.IsCode(err, errx.CodeInvalidArgument) {
		t.Fatalf("expected CRLF header injection error")
	}
}
