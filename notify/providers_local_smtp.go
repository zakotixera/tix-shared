package notify

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/smtp"
	"strings"

	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/secret"
)

// --- 9. SMTP Email (Supports Implicit TLS Port 465 & STARTTLS Port 587) ---

type SMTPConfig struct {
	Name        string
	Host        string
	Port        int
	Username    string
	Password    secret.String
	From        string
	To          []string
	ImplicitTLS bool // True for port 465 SSL/TLS; false with UseSTARTTLS for port 587.
	UseSTARTTLS bool
}

type SMTPSender struct {
	cfg SMTPConfig
}

func NewSMTPSender(cfg SMTPConfig) (*SMTPSender, error) {
	if strings.TrimSpace(cfg.Host) == "" || cfg.Port <= 0 {
		return nil, errx.New(errx.CodeInvalidArgument, "notify(smtp): Host and Port are required")
	}
	if cfg.ImplicitTLS && cfg.UseSTARTTLS {
		return nil, errx.New(errx.CodeInvalidArgument, "notify(smtp): ImplicitTLS (465) and UseSTARTTLS (587) are mutually exclusive")
	}
	if strings.TrimSpace(cfg.From) == "" || len(cfg.To) == 0 {
		return nil, errx.New(errx.CodeInvalidArgument, "notify(smtp): From and at least one To recipient are required")
	}
	if hasCRLF(cfg.From) {
		return nil, errx.New(errx.CodeInvalidArgument, "notify(smtp): header injection characters in From")
	}
	for _, r := range cfg.To {
		if hasCRLF(r) {
			return nil, errx.New(errx.CodeInvalidArgument, "notify(smtp): header injection characters in To")
		}
	}
	if cfg.Name == "" {
		cfg.Name = "smtp"
	}
	return &SMTPSender{cfg: cfg}, nil
}

func (s *SMTPSender) Name() string      { return s.cfg.Name }
func (s *SMTPSender) Kind() ChannelKind { return ChannelSMTP }

func (s *SMTPSender) Send(ctx context.Context, msg Message) error {
	addr := net.JoinHostPort(s.cfg.Host, fmt.Sprintf("%d", s.cfg.Port))
	tlsCfg := &tls.Config{
		ServerName: s.cfg.Host,
		MinVersion: tls.VersionTLS12,
	}

	var dialer net.Dialer
	rawConn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return errx.Wrap(err, errx.CodeUnavailable, "notify(smtp): dial failed")
	}

	conn := rawConn
	if s.cfg.ImplicitTLS {
		tlsConn := tls.Client(rawConn, tlsCfg)
		if hsErr := tlsConn.HandshakeContext(ctx); hsErr != nil {
			_ = rawConn.Close()
			return errx.Wrap(hsErr, errx.CodeUnavailable, "notify(smtp): implicit TLS handshake failed")
		}
		conn = tlsConn
	}

	cli, err := smtp.NewClient(conn, s.cfg.Host)
	if err != nil {
		_ = conn.Close()
		return errx.Wrap(err, errx.CodeUnavailable, "notify(smtp): client init failed")
	}
	defer cli.Close()

	if s.cfg.UseSTARTTLS {
		if tlsErr := cli.StartTLS(tlsCfg); tlsErr != nil {
			return errx.Wrap(tlsErr, errx.CodeUnavailable, "notify(smtp): STARTTLS failed")
		}
	}

	if s.cfg.Username != "" {
		auth := smtp.PlainAuth("", s.cfg.Username, s.cfg.Password.Expose(), s.cfg.Host)
		if authErr := cli.Auth(auth); authErr != nil {
			return errx.Wrap(authErr, errx.CodeUnauthenticated, "notify(smtp): authentication failed")
		}
	}

	if mailErr := cli.Mail(s.cfg.From); mailErr != nil {
		return errx.Wrap(mailErr, errx.CodePlatformRejected, "notify(smtp): MAIL FROM rejected")
	}
	for _, rcpt := range s.cfg.To {
		if rcptErr := cli.Rcpt(rcpt); rcptErr != nil {
			return errx.Wrap(rcptErr, errx.CodePlatformRejected, "notify(smtp): RCPT TO rejected")
		}
	}

	wc, err := cli.Data()
	if err != nil {
		return errx.Wrap(err, errx.CodeUnavailable, "notify(smtp): DATA failed")
	}
	if _, writeErr := wc.Write([]byte(BuildMIMEMessage(s.cfg.From, s.cfg.To, msg))); writeErr != nil {
		_ = wc.Close()
		return errx.Wrap(writeErr, errx.CodeUnavailable, "notify(smtp): write body failed")
	}
	if closeErr := wc.Close(); closeErr != nil {
		return errx.Wrap(closeErr, errx.CodeUnavailable, "notify(smtp): close DATA failed")
	}
	return cli.Quit()
}

// BuildMIMEMessage formats a CRLF-sanitized UTF-8 RFC 5322 email message.
func BuildMIMEMessage(from string, to []string, msg Message) string {
	cleanSubject := sanitizeHeader(msg.Title)
	body := msg.Body
	if link := msg.BestLink(); link != "" {
		body += "\r\n\r\n" + link
	}
	var b strings.Builder
	b.WriteString("From: " + sanitizeHeader(from) + "\r\n")
	b.WriteString("To: " + sanitizeHeader(strings.Join(to, ", ")) + "\r\n")
	b.WriteString("Subject: " + cleanSubject + "\r\n")
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: text/plain; charset=UTF-8\r\n\r\n")
	b.WriteString(body)
	b.WriteString("\r\n")
	return b.String()
}

func hasCRLF(s string) bool {
	return strings.ContainsAny(s, "\r\n")
}

func sanitizeHeader(s string) string {
	r := strings.NewReplacer("\r", " ", "\n", " ")
	return strings.TrimSpace(r.Replace(s))
}

// --- 10. Cross-Platform MyGo Desktop Notification & Closed-Track Audio Sink ---

// DesktopBackend abstracts native OS desktop toasts and closed built-in sound playback
// (e.g. MyGo native notification APIs or notify-mcp style audio players) so core logic
// stays CGO-free and 100% unit-testable without hardware display/audio devices.
type DesktopBackend interface {
	ShowToast(ctx context.Context, title, body, actionURL string, priority Priority) error
	PlaySound(ctx context.Context, track SoundID) error
}

// DesktopFuncBackend is an adapter helper implementing DesktopBackend with closures.
type DesktopFuncBackend struct {
	OnToast func(ctx context.Context, title, body, actionURL string, priority Priority) error
	OnSound func(ctx context.Context, track SoundID) error
}

func (f DesktopFuncBackend) ShowToast(ctx context.Context, title, body, actionURL string, priority Priority) error {
	if f.OnToast == nil {
		return nil
	}
	return f.OnToast(ctx, title, body, actionURL, priority)
}

func (f DesktopFuncBackend) PlaySound(ctx context.Context, track SoundID) error {
	if f.OnSound == nil || track == SoundNone {
		return nil
	}
	return f.OnSound(ctx, track)
}

type DesktopSender struct {
	name    string
	backend DesktopBackend
}

func NewDesktopSender(name string, backend DesktopBackend) (*DesktopSender, error) {
	if backend == nil {
		return nil, errx.New(errx.CodeInvalidArgument, "notify(desktop): backend is required")
	}
	if name == "" {
		name = "mygo-desktop"
	}
	return &DesktopSender{name: name, backend: backend}, nil
}

func (s *DesktopSender) Name() string      { return s.name }
func (s *DesktopSender) Kind() ChannelKind { return ChannelDesktop }

func (s *DesktopSender) Send(ctx context.Context, msg Message) error {
	if !msg.Sound.Valid() {
		return errx.Errorf(errx.CodeInvalidArgument, "notify(desktop): invalid built-in SoundID %q", msg.Sound)
	}
	if err := s.backend.ShowToast(ctx, msg.Title, msg.Body, msg.BestLink(), msg.Priority); err != nil {
		return err
	}
	if msg.Sound != SoundNone {
		if err := s.backend.PlaySound(ctx, msg.Sound); err != nil {
			return err
		}
	}
	return nil
}
