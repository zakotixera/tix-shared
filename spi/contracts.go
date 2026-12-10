package spi

import (
	"context"
	"time"

	"github.com/zakotixera/tix-shared/clock"
	"github.com/zakotixera/tix-shared/domain/account"
	"github.com/zakotixera/tix-shared/domain/catalog"
	"github.com/zakotixera/tix-shared/domain/order"
	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/httpx"
	"github.com/zakotixera/tix-shared/id"
	"github.com/zakotixera/tix-shared/spi/challenge"
	"github.com/zakotixera/tix-shared/telemetry"
)

// ProviderConfig supplies shared runtime services when instantiating a Provider.
type ProviderConfig struct {
	Clock          clock.Clock
	ProxyPool      *httpx.ProxyPool
	DefaultProfile httpx.DeviceProfile
	Telemetry      telemetry.Provider
	Options        map[string]string
}

// SessionContext carries per-account session cookies/tokens, device headers,
// and proxy routing hints into authenticated SPI adapter calls.
type SessionContext struct {
	AccountID id.ID
	Jar       *httpx.SessionJar
	Profile   *httpx.DeviceProfile
	ProxyURL  string
	Extras    map[string]string
}

// Provider is the base lifecycle contract required of every platform adapter.
type Provider interface {
	Descriptor() Descriptor
	HealthCheck(ctx context.Context) error
	Close() error
}

// ClockProber is implemented by providers advertising CapServerClock.
type ClockProber interface {
	ProbeServerTime(ctx context.Context) (clock.Sample, error)
}

// QRLoginTicket represents an active QR-code authentication challenge session.
type QRLoginTicket struct {
	Key       string    `json:"key"`
	QRContent string    `json:"qr_content"`
	ImageURL  string    `json:"image_url,omitempty"`
	ExpiresAt time.Time `json:"expires_at"`
}

// QRLoginState represents the polling status of a QR-code authentication session.
type QRLoginState string

const (
	QRWaitingScan    QRLoginState = "waiting_scan"
	QRWaitingConfirm QRLoginState = "waiting_confirm"
	QRSucceeded      QRLoginState = "succeeded"
	QRExpired        QRLoginState = "expired"
)

// QRLoginPollResult returns the latest QR status and populated SessionSnapshot on QRSucceeded.
type QRLoginPollResult struct {
	State       QRLoginState          `json:"state"`
	ExternalUID string                `json:"external_uid,omitempty"`
	DisplayName string                `json:"display_name,omitempty"`
	Session     httpx.SessionSnapshot `json:"session,omitempty"`
}

// SessionIdentity describes the authenticated user profile verified on the platform.
type SessionIdentity struct {
	ExternalUID string            `json:"external_uid"`
	DisplayName string            `json:"display_name"`
	State       account.AuthState `json:"state"`
	Metadata    map[string]string `json:"metadata,omitempty"`
}

// Authenticator is implemented by providers supporting CapAuthSession, CapAuthQRLogin, or CapAuthRefresh.
type Authenticator interface {
	ValidateSession(ctx context.Context, sess SessionContext) (SessionIdentity, error)
	RefreshSession(ctx context.Context, sess SessionContext) (httpx.SessionSnapshot, error)
	StartQRLogin(ctx context.Context, profile *httpx.DeviceProfile) (QRLoginTicket, error)
	PollQRLogin(ctx context.Context, key string, profile *httpx.DeviceProfile) (QRLoginPollResult, error)
}

// CatalogAdapter is implemented by providers supporting CapCatalog and/or CapFastStock.
type CatalogAdapter interface {
	GetProduct(ctx context.Context, sess *SessionContext, productExternalID string) (catalog.Product, error)
	ProbeStock(ctx context.Context, sess *SessionContext, productExternalID string, skuIDs []string) (catalog.StockSnapshot, error)
}

// ProfileAdapter is implemented by providers supporting CapBuyers and/or CapAddresses.
type ProfileAdapter interface {
	ListBuyers(ctx context.Context, sess SessionContext) ([]account.BuyerIdentity, error)
	ListAddresses(ctx context.Context, sess SessionContext) ([]account.ShippingAddress, error)
}

// PrepareOrderInput carries normalized selection parameters into Phase-1 order preparation.
type PrepareOrderInput struct {
	ProductExternalID string
	SessionExternalID string
	SKUExternalID     string
	Quantity          int
	BuyerExternalIDs  []string
	AddressExternalID string
	Extras            map[string]string
}

// SubmitOrderInput carries either a Phase-1 PrepareToken or direct item parameters
// together with an optional solved verification Answer and idempotency key.
type SubmitOrderInput struct {
	IdempotencyKey  string
	Prepare         *order.PrepareToken
	Direct          *PrepareOrderInput
	ChallengeAnswer *challenge.Answer
	Extras          map[string]string
}

// OrderAdapter is implemented by providers supporting CapOrderPrepare, CapOrderSubmit, CapOrderQuery, or CapOrderCancel.
type OrderAdapter interface {
	PrepareOrder(ctx context.Context, sess SessionContext, in PrepareOrderInput) (order.PrepareToken, *challenge.Spec, error)
	SubmitOrder(ctx context.Context, sess SessionContext, in SubmitOrderInput) (order.Order, *challenge.Spec, error)
	GetOrder(ctx context.Context, sess SessionContext, externalOrderNo string) (order.Order, error)
	CancelOrder(ctx context.Context, sess SessionContext, externalOrderNo string) error
}

// ChallengeAdapter is implemented by providers supporting CapChallengeVerify when
// upstream risk verification occurs as an explicit standalone endpoint call.
type ChallengeAdapter interface {
	VerifyChallenge(ctx context.Context, sess SessionContext, spec challenge.Spec, ans challenge.Answer) error
}

// Typed capability resolution helpers that verify both capability bit declaration
// and concrete Go interface implementation.

func AsClockProber(p Provider) (ClockProber, error) {
	if !p.Descriptor().Capabilities.Has(CapServerClock) {
		return nil, errx.Errorf(errx.CodeUnsupported, "spi: %s does not advertise CapServerClock", p.Descriptor().ID)
	}
	impl, ok := p.(ClockProber)
	if !ok {
		return nil, errx.Errorf(errx.CodeInternal, "spi: %s advertises CapServerClock without implementing ClockProber", p.Descriptor().ID)
	}
	return impl, nil
}

func AsCatalog(p Provider) (CatalogAdapter, error) {
	if !p.Descriptor().Capabilities.Has(CapCatalog) && !p.Descriptor().Capabilities.Has(CapFastStock) {
		return nil, errx.Errorf(errx.CodeUnsupported, "spi: %s does not advertise catalog capabilities", p.Descriptor().ID)
	}
	impl, ok := p.(CatalogAdapter)
	if !ok {
		return nil, errx.Errorf(errx.CodeInternal, "spi: %s advertises catalog capability without implementing CatalogAdapter", p.Descriptor().ID)
	}
	return impl, nil
}

func AsOrder(p Provider) (OrderAdapter, error) {
	caps := p.Descriptor().Capabilities
	if caps&(CapOrderPrepare|CapOrderSubmit|CapOrderQuery|CapOrderCancel) == 0 {
		return nil, errx.Errorf(errx.CodeUnsupported, "spi: %s does not advertise order capabilities", p.Descriptor().ID)
	}
	impl, ok := p.(OrderAdapter)
	if !ok {
		return nil, errx.Errorf(errx.CodeInternal, "spi: %s advertises order capability without implementing OrderAdapter", p.Descriptor().ID)
	}
	return impl, nil
}
