package notify

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/zakotixera/tix-shared/codec"
	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/httpx"
	"github.com/zakotixera/tix-shared/secret"
)

// ChannelKind enumerates supported notification delivery transports.
type ChannelKind string

const (
	ChannelBark       ChannelKind = "bark"
	ChannelPushPlus   ChannelKind = "pushplus"
	ChannelServerChan ChannelKind = "serverchan"
	ChannelDingTalk   ChannelKind = "dingtalk"
	ChannelFeishu     ChannelKind = "feishu"
	ChannelWeCom      ChannelKind = "wecom"
	ChannelTelegram   ChannelKind = "telegram"
	ChannelWebhook    ChannelKind = "webhook"
	ChannelSMTP       ChannelKind = "smtp"
	ChannelDesktop    ChannelKind = "desktop"
)

// Receipt summarizes a single channel delivery attempt.
type Receipt struct {
	SenderName string        `json:"sender_name"`
	Channel    ChannelKind   `json:"channel"`
	Delivered  bool          `json:"delivered"`
	Duration   time.Duration `json:"duration"`
	Error      *errx.Error   `json:"error,omitempty"`
}

// Sender delivers a normalized Message over one concrete notification channel.
type Sender interface {
	Name() string
	Kind() ChannelKind
	Send(ctx context.Context, msg Message) error
}

func defaultHTTPClient(cli *httpx.Client, platform string) *httpx.Client {
	if cli != nil {
		return cli
	}
	return httpx.NewClient(httpx.ClientOptions{
		Platform: "notify-" + platform,
	})
}

func checkJSONUpstreamCode(channel string, body []byte, okCodes ...string) error {
	if strings.TrimSpace(string(body)) == "" || !json.Valid(body) {
		return nil
	}
	var env codec.RawEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return errx.Wrap(err, errx.CodeInternal, "notify: parse upstream JSON envelope")
	}
	code := env.EffectiveCode()
	if code == "" {
		return nil
	}
	for _, ok := range okCodes {
		if code == ok {
			return nil
		}
	}
	return errx.Errorf(errx.CodePlatformRejected, "notify(%s): upstream rejected with code=%s msg=%s",
		channel, code, env.EffectiveMessage())
}

// --- 1. Bark (iOS / macOS Push) ---

type BarkConfig struct {
	Name         string
	ServerURL    string // Defaults to "https://api.day.app"
	DeviceKey    secret.String
	AllowPrivate bool
	Client       *httpx.Client
}

type BarkSender struct {
	name     string
	endpoint string
	key      secret.String
	cli      *httpx.Client
}

func NewBarkSender(cfg BarkConfig) (*BarkSender, error) {
	if cfg.DeviceKey.IsEmpty() {
		return nil, errx.New(errx.CodeInvalidArgument, "notify(bark): DeviceKey is required")
	}
	base := strings.TrimRight(cfg.ServerURL, "/")
	if base == "" {
		base = "https://api.day.app"
	}
	if _, err := ValidateWebhookURL(base, cfg.AllowPrivate); err != nil {
		return nil, err
	}
	name := cfg.Name
	if name == "" {
		name = "bark"
	}
	return &BarkSender{
		name:     name,
		endpoint: base + "/push",
		key:      cfg.DeviceKey,
		cli:      defaultHTTPClient(cfg.Client, "bark"),
	}, nil
}

func (s *BarkSender) Name() string      { return s.name }
func (s *BarkSender) Kind() ChannelKind { return ChannelBark }

func (s *BarkSender) Send(ctx context.Context, msg Message) error {
	level := "active"
	switch msg.Priority {
	case PriorityLow:
		level = "passive"
	case PriorityTimeSensitive:
		level = "timeSensitive"
	case PriorityCritical:
		level = "critical"
	}
	payload := map[string]any{
		"device_key": s.key.Expose(),
		"title":      msg.Title,
		"body":       msg.Body,
		"level":      level,
		"isArchive":  1,
	}
	if msg.Group != "" {
		payload["group"] = msg.Group
	}
	if link := msg.BestLink(); link != "" {
		payload["url"] = link
	}
	resp, err := s.cli.Do(ctx, httpx.Request{
		Method:   http.MethodPost,
		URL:      s.endpoint,
		JSONBody: payload,
	})
	if err != nil {
		return err
	}
	return checkJSONUpstreamCode("bark", resp.Body, "200", "0")
}

// --- 2. PushPlus (WeChat / Aggregate Push) ---

type PushPlusConfig struct {
	Name     string
	Endpoint string // Defaults to "https://www.pushplus.plus/send"
	Token    secret.String
	Channel  string // Defaults to "wechat"
	Topic    string
	Client   *httpx.Client
}

type PushPlusSender struct {
	cfg      PushPlusConfig
	endpoint string
	cli      *httpx.Client
}

func NewPushPlusSender(cfg PushPlusConfig) (*PushPlusSender, error) {
	if cfg.Token.IsEmpty() {
		return nil, errx.New(errx.CodeInvalidArgument, "notify(pushplus): Token is required")
	}
	ep := cfg.Endpoint
	if ep == "" {
		ep = "https://www.pushplus.plus/send"
	}
	if cfg.Channel == "" {
		cfg.Channel = "wechat"
	}
	if cfg.Name == "" {
		cfg.Name = "pushplus"
	}
	return &PushPlusSender{
		cfg:      cfg,
		endpoint: ep,
		cli:      defaultHTTPClient(cfg.Client, "pushplus"),
	}, nil
}

func (s *PushPlusSender) Name() string      { return s.cfg.Name }
func (s *PushPlusSender) Kind() ChannelKind { return ChannelPushPlus }

func (s *PushPlusSender) Send(ctx context.Context, msg Message) error {
	payload := map[string]any{
		"token":    s.cfg.Token.Expose(),
		"title":    msg.Title,
		"content":  msg.FormatMarkdown(),
		"template": "markdown",
		"channel":  s.cfg.Channel,
	}
	if s.cfg.Topic != "" {
		payload["topic"] = s.cfg.Topic
	}
	resp, err := s.cli.Do(ctx, httpx.Request{
		Method:   http.MethodPost,
		URL:      s.endpoint,
		JSONBody: payload,
	})
	if err != nil {
		return err
	}
	return checkJSONUpstreamCode("pushplus", resp.Body, "200", "0")
}

// --- 3. ServerChan / FTQQ ---

type ServerChanConfig struct {
	Name    string
	BaseURL string // Defaults to "https://sctapi.ftqq.com"
	SendKey secret.String
	Client  *httpx.Client
}

type ServerChanSender struct {
	name    string
	baseURL string
	sendKey secret.String
	cli     *httpx.Client
}

func NewServerChanSender(cfg ServerChanConfig) (*ServerChanSender, error) {
	if cfg.SendKey.IsEmpty() {
		return nil, errx.New(errx.CodeInvalidArgument, "notify(serverchan): SendKey is required")
	}
	base := strings.TrimRight(cfg.BaseURL, "/")
	if base == "" {
		base = "https://sctapi.ftqq.com"
	}
	name := cfg.Name
	if name == "" {
		name = "serverchan"
	}
	return &ServerChanSender{
		name:    name,
		baseURL: base,
		sendKey: cfg.SendKey,
		cli:     defaultHTTPClient(cfg.Client, "serverchan"),
	}, nil
}

func (s *ServerChanSender) Name() string      { return s.name }
func (s *ServerChanSender) Kind() ChannelKind { return ChannelServerChan }

func (s *ServerChanSender) Send(ctx context.Context, msg Message) error {
	endpoint := fmt.Sprintf("%s/%s.send", s.baseURL, url.PathEscape(s.sendKey.Expose()))
	resp, err := s.cli.Do(ctx, httpx.Request{
		Method: http.MethodPost,
		URL:    endpoint,
		JSONBody: map[string]any{
			"title": msg.Title,
			"desp":  msg.FormatMarkdown(),
			"noip":  1,
		},
	})
	if err != nil {
		return err
	}
	return checkJSONUpstreamCode("serverchan", resp.Body, "0")
}

// --- 4. DingTalk Custom Robot (with HMAC-SHA256 Timestamp+Sign) ---

type DingTalkConfig struct {
	Name          string
	Endpoint      string // Defaults to "https://oapi.dingtalk.com/robot/send"
	AccessToken   secret.String
	SigningSecret secret.String
	Client        *httpx.Client
}

type DingTalkSender struct {
	cfg      DingTalkConfig
	endpoint string
	cli      *httpx.Client
}

func NewDingTalkSender(cfg DingTalkConfig) (*DingTalkSender, error) {
	if cfg.AccessToken.IsEmpty() {
		return nil, errx.New(errx.CodeInvalidArgument, "notify(dingtalk): AccessToken is required")
	}
	ep := cfg.Endpoint
	if ep == "" {
		ep = "https://oapi.dingtalk.com/robot/send"
	}
	if cfg.Name == "" {
		cfg.Name = "dingtalk"
	}
	return &DingTalkSender{
		cfg:      cfg,
		endpoint: ep,
		cli:      defaultHTTPClient(cfg.Client, "dingtalk"),
	}, nil
}

func (s *DingTalkSender) Name() string      { return s.cfg.Name }
func (s *DingTalkSender) Kind() ChannelKind { return ChannelDingTalk }

func (s *DingTalkSender) Send(ctx context.Context, msg Message) error {
	q := url.Values{}
	q.Set("access_token", s.cfg.AccessToken.Expose())
	if !s.cfg.SigningSecret.IsEmpty() {
		ts := strconv.FormatInt(time.Now().UnixMilli(), 10)
		mac := hmac.New(sha256.New, []byte(s.cfg.SigningSecret.Expose()))
		_, _ = mac.Write([]byte(ts + "\n" + s.cfg.SigningSecret.Expose()))
		q.Set("timestamp", ts)
		q.Set("sign", base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	}

	var payload map[string]any
	if link := msg.BestLink(); link != "" {
		btnTitle := msg.ActionLabel
		if btnTitle == "" {
			btnTitle = "Open"
		}
		payload = map[string]any{
			"msgtype": "actionCard",
			"actionCard": map[string]any{
				"title":       msg.Title,
				"text":        msg.FormatMarkdown(),
				"singleTitle": btnTitle,
				"singleURL":   link,
			},
		}
	} else {
		payload = map[string]any{
			"msgtype": "markdown",
			"markdown": map[string]any{
				"title": msg.Title,
				"text":  msg.FormatMarkdown(),
			},
		}
	}

	resp, err := s.cli.Do(ctx, httpx.Request{
		Method:   http.MethodPost,
		URL:      s.endpoint,
		Query:    q,
		JSONBody: payload,
	})
	if err != nil {
		return err
	}
	return checkJSONUpstreamCode("dingtalk", resp.Body, "0")
}

// --- 5. Feishu / Lark Custom Bot (with HMAC-SHA256 Signing) ---

type FeishuConfig struct {
	Name          string
	WebhookURL    string // e.g. "https://open.feishu.cn/open-apis/bot/v2/hook/<token>"
	SigningSecret secret.String
	AllowPrivate  bool
	Client        *httpx.Client
}

type FeishuSender struct {
	cfg FeishuConfig
	cli *httpx.Client
}

func NewFeishuSender(cfg FeishuConfig) (*FeishuSender, error) {
	if _, err := ValidateWebhookURL(cfg.WebhookURL, cfg.AllowPrivate); err != nil {
		return nil, err
	}
	if cfg.Name == "" {
		cfg.Name = "feishu"
	}
	return &FeishuSender{
		cfg: cfg,
		cli: defaultHTTPClient(cfg.Client, "feishu"),
	}, nil
}

func (s *FeishuSender) Name() string      { return s.cfg.Name }
func (s *FeishuSender) Kind() ChannelKind { return ChannelFeishu }

func (s *FeishuSender) Send(ctx context.Context, msg Message) error {
	text := msg.Title
	if msg.Body != "" {
		text += "\n" + msg.Body
	}
	if link := msg.BestLink(); link != "" {
		text += "\n" + link
	}
	payload := map[string]any{
		"msg_type": "text",
		"content": map[string]any{
			"text": text,
		},
	}
	if !s.cfg.SigningSecret.IsEmpty() {
		ts := strconv.FormatInt(time.Now().Unix(), 10)
		stringToSign := ts + "\n" + s.cfg.SigningSecret.Expose()
		mac := hmac.New(sha256.New, []byte(stringToSign))
		payload["timestamp"] = ts
		payload["sign"] = base64.StdEncoding.EncodeToString(mac.Sum(nil))
	}
	resp, err := s.cli.Do(ctx, httpx.Request{
		Method:   http.MethodPost,
		URL:      s.cfg.WebhookURL,
		JSONBody: payload,
	})
	if err != nil {
		return err
	}
	return checkJSONUpstreamCode("feishu", resp.Body, "0")
}

// --- 6. WeCom (Enterprise WeChat) Bot ---

type WeComConfig struct {
	Name     string
	Endpoint string // Defaults to "https://qyapi.weixin.qq.com/cgi-bin/webhook/send"
	Key      secret.String
	Client   *httpx.Client
}

type WeComSender struct {
	cfg      WeComConfig
	endpoint string
	cli      *httpx.Client
}

func NewWeComSender(cfg WeComConfig) (*WeComSender, error) {
	if cfg.Key.IsEmpty() {
		return nil, errx.New(errx.CodeInvalidArgument, "notify(wecom): Key is required")
	}
	ep := cfg.Endpoint
	if ep == "" {
		ep = "https://qyapi.weixin.qq.com/cgi-bin/webhook/send"
	}
	if cfg.Name == "" {
		cfg.Name = "wecom"
	}
	return &WeComSender{
		cfg:      cfg,
		endpoint: ep,
		cli:      defaultHTTPClient(cfg.Client, "wecom"),
	}, nil
}

func (s *WeComSender) Name() string      { return s.cfg.Name }
func (s *WeComSender) Kind() ChannelKind { return ChannelWeCom }

func (s *WeComSender) Send(ctx context.Context, msg Message) error {
	q := url.Values{"key": []string{s.cfg.Key.Expose()}}
	resp, err := s.cli.Do(ctx, httpx.Request{
		Method: http.MethodPost,
		URL:    s.endpoint,
		Query:  q,
		JSONBody: map[string]any{
			"msgtype": "markdown",
			"markdown": map[string]any{
				"content": msg.FormatMarkdown(),
			},
		},
	})
	if err != nil {
		return err
	}
	return checkJSONUpstreamCode("wecom", resp.Body, "0")
}

// --- 7. Telegram Bot API ---

type TelegramConfig struct {
	Name     string
	BaseURL  string // Defaults to "https://api.telegram.org"
	BotToken secret.String
	ChatID   string
	Client   *httpx.Client
}

type TelegramSender struct {
	cfg     TelegramConfig
	baseURL string
	cli     *httpx.Client
}

func NewTelegramSender(cfg TelegramConfig) (*TelegramSender, error) {
	if cfg.BotToken.IsEmpty() || strings.TrimSpace(cfg.ChatID) == "" {
		return nil, errx.New(errx.CodeInvalidArgument, "notify(telegram): BotToken and ChatID are required")
	}
	base := strings.TrimRight(cfg.BaseURL, "/")
	if base == "" {
		base = "https://api.telegram.org"
	}
	if cfg.Name == "" {
		cfg.Name = "telegram"
	}
	return &TelegramSender{
		cfg:     cfg,
		baseURL: base,
		cli:     defaultHTTPClient(cfg.Client, "telegram"),
	}, nil
}

func (s *TelegramSender) Name() string      { return s.cfg.Name }
func (s *TelegramSender) Kind() ChannelKind { return ChannelTelegram }

func (s *TelegramSender) Send(ctx context.Context, msg Message) error {
	endpoint := fmt.Sprintf("%s/bot%s/sendMessage", s.baseURL, s.cfg.BotToken.Expose())
	text := msg.Title
	if msg.Body != "" {
		text += "\n\n" + msg.Body
	}
	payload := map[string]any{
		"chat_id": s.cfg.ChatID,
		"text":    text,
	}
	if link := msg.BestLink(); link != "" {
		label := msg.ActionLabel
		if label == "" {
			label = "Open"
		}
		payload["reply_markup"] = map[string]any{
			"inline_keyboard": [][]map[string]string{
				{{"text": label, "url": link}},
			},
		}
	}
	_, err := s.cli.Do(ctx, httpx.Request{
		Method:   http.MethodPost,
		URL:      endpoint,
		JSONBody: payload,
	})
	return err
}

// --- 8. Generic SSRF-Guarded HMAC-Signed Webhook ---

type WebhookConfig struct {
	Name          string
	URL           string
	SigningSecret secret.String
	AllowPrivate  bool
	ExtraHeaders  map[string]string
	Client        *httpx.Client
}

type WebhookSender struct {
	cfg WebhookConfig
	cli *httpx.Client
}

func NewWebhookSender(cfg WebhookConfig) (*WebhookSender, error) {
	if _, err := ValidateWebhookURL(cfg.URL, cfg.AllowPrivate); err != nil {
		return nil, err
	}
	if cfg.Name == "" {
		cfg.Name = "webhook"
	}
	return &WebhookSender{
		cfg: cfg,
		cli: defaultHTTPClient(cfg.Client, "webhook"),
	}, nil
}

func (s *WebhookSender) Name() string      { return s.cfg.Name }
func (s *WebhookSender) Kind() ChannelKind { return ChannelWebhook }

func (s *WebhookSender) Send(ctx context.Context, msg Message) error {
	body, err := json.Marshal(msg)
	if err != nil {
		return errx.Wrap(err, errx.CodeInternal, "notify(webhook): marshal message")
	}
	headers := map[string]string{
		"Content-Type":          "application/json",
		"X-Tix-Notify-Id":       msg.ID.String(),
		"X-Tix-Notify-Category": string(msg.Category),
	}
	for k, v := range s.cfg.ExtraHeaders {
		headers[k] = v
	}
	if !s.cfg.SigningSecret.IsEmpty() {
		ts := strconv.FormatInt(time.Now().UTC().Unix(), 10)
		mac := hmac.New(sha256.New, []byte(s.cfg.SigningSecret.Expose()))
		_, _ = mac.Write([]byte(ts + "."))
		_, _ = mac.Write(body)
		headers["X-Tix-Notify-Timestamp"] = ts
		headers["X-Tix-Notify-Signature"] = "sha256=" + hex.EncodeToString(mac.Sum(nil))
	}
	resp, err := s.cli.Do(ctx, httpx.Request{
		Method:  http.MethodPost,
		URL:     s.cfg.URL,
		Headers: headers,
		Body:    body,
	})
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return errx.Errorf(errx.CodePlatformRejected, "notify(webhook): receiver returned HTTP %d", resp.StatusCode)
	}
	return nil
}
