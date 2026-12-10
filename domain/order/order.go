// Package order models the two-phase preparation and submission checkout lifecycle,
// order line items, and cashier/QR payment handoff structures across ticket and shop platforms.
package order

import (
	"time"

	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/id"
	"github.com/zakotixera/tix-shared/money"
)

// Status represents the normalized lifecycle state of a platform order.
type Status string

const (
	StatusPreparing      Status = "preparing"
	StatusCreated        Status = "created"
	StatusPendingPayment Status = "pending_payment"
	StatusPaid           Status = "paid"
	StatusFulfilling     Status = "fulfilling"
	StatusCompleted      Status = "completed"
	StatusExpired        Status = "expired"
	StatusCanceled       Status = "canceled"
	StatusFailed         Status = "failed"
)

// IsTerminal reports whether no further state progression will occur on the order.
func (s Status) IsTerminal() bool {
	switch s {
	case StatusCompleted, StatusExpired, StatusCanceled, StatusFailed:
		return true
	default:
		return false
	}
}

// LineItem represents an ordered ticket tier or shop SKU quantity and unit price.
type LineItem struct {
	ProductExternalID string      `json:"product_external_id"`
	SessionExternalID string      `json:"session_external_id,omitempty"`
	SKUExternalID     string      `json:"sku_external_id"`
	Title             string      `json:"title"`
	SKUName           string      `json:"sku_name"`
	Quantity          int         `json:"quantity"`
	UnitPrice         money.Money `json:"unit_price"`
}

// Subtotal computes UnitPrice * Quantity with overflow checking.
func (li LineItem) Subtotal() (money.Money, error) {
	if li.Quantity <= 0 {
		return money.Money{}, errx.New(errx.CodeInvalidArgument, "order: line item quantity must be > 0")
	}
	return li.UnitPrice.MulQty(int64(li.Quantity))
}

// PrepareToken models the intermediate preparation token and risk context returned
// by two-phase checkout APIs (such as BiliShow order prepare) prior to actual order creation.
type PrepareToken struct {
	Token             string            `json:"token"`
	Platform          string            `json:"platform"`
	AccountID         id.ID             `json:"account_id"`
	Items             []LineItem        `json:"items"`
	ShippingFee       *money.Money      `json:"shipping_fee,omitempty"`
	TotalPayable      money.Money       `json:"total_payable"`
	RequiresChallenge bool              `json:"requires_challenge"`
	ChallengeContext  map[string]string `json:"challenge_context,omitempty"`
	PlatformContext   map[string]string `json:"platform_context,omitempty"`
	IssuedAt          time.Time         `json:"issued_at"`
	ExpiresAt         time.Time         `json:"expires_at"`
}

// ValidateUsable checks whether the preparation token is non-empty, unexpired at now,
// and within an optional user-configured price ceiling.
func (pt PrepareToken) ValidateUsable(now time.Time, maxAcceptableTotal *money.Money) error {
	if pt.Token == "" {
		return errx.New(errx.CodeInvalidArgument, "order: empty preparation token")
	}
	if !pt.ExpiresAt.IsZero() && !now.Before(pt.ExpiresAt) {
		return errx.New(errx.CodeTimeout, "order: preparation token has expired")
	}
	if maxAcceptableTotal != nil {
		cmp, err := pt.TotalPayable.Cmp(*maxAcceptableTotal)
		if err != nil {
			return errx.Wrap(err, errx.CodePriceChanged, "order: currency mismatch against price ceiling")
		}
		if cmp > 0 {
			return errx.Errorf(errx.CodePriceChanged,
				"order: total payable %s exceeds configured ceiling %s",
				pt.TotalPayable, *maxAcceptableTotal)
		}
	}
	return nil
}

// PaymentInfo provides zero-custody cashier handoff URLs/QR payloads so end users
// complete payment directly on the official platform via MyGo desktop or mobile apps.
type PaymentInfo struct {
	Channel       string    `json:"channel,omitempty"`
	CashierURL    string    `json:"cashier_url,omitempty"`
	DeepLink      string    `json:"deep_link,omitempty"`
	QRCodePayload string    `json:"qr_code_payload,omitempty"`
	PayDeadline   time.Time `json:"pay_deadline,omitempty"`
}

// Order represents a locked or completed order created on an upstream platform.
type Order struct {
	ID              id.ID        `json:"id"`
	TenantID        id.ID        `json:"tenant_id"`
	WorkspaceID     id.ID        `json:"workspace_id,omitempty"`
	TaskID          id.ID        `json:"task_id,omitempty"`
	NodeID          id.ID        `json:"node_id,omitempty"`
	Platform        string       `json:"platform"`
	ExternalOrderNo string       `json:"external_order_no"`
	AccountID       id.ID        `json:"account_id"`
	Items           []LineItem   `json:"items"`
	TotalAmount     money.Money  `json:"total_amount"`
	Status          Status       `json:"status"`
	Payment         *PaymentInfo `json:"payment,omitempty"`
	CreatedAt       time.Time    `json:"created_at"`
	UpdatedAt       time.Time    `json:"updated_at"`
}
