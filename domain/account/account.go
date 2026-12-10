// Package account models upstream ticket/shop platform accounts, masked real-name
// attendee identities, and fulfillment shipping addresses with encrypted PII storage.
package account

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/id"
	"github.com/zakotixera/tix-shared/secret"
)

// AuthState tracks session health for a linked platform account.
type AuthState string

const (
	AuthValid        AuthState = "valid"
	AuthExpiringSoon AuthState = "expiring_soon"
	AuthExpired      AuthState = "expired"
	AuthRiskLocked   AuthState = "risk_locked"
)

// PlatformAccount represents a user's authenticated session on a ticket/shop platform.
type PlatformAccount struct {
	ID                id.ID           `json:"id"`
	TenantID          id.ID           `json:"tenant_id"`
	WorkspaceID       id.ID           `json:"workspace_id,omitempty"`
	Platform          string          `json:"platform"`
	ExternalUID       string          `json:"external_uid"`
	DisplayName       string          `json:"display_name"`
	State             AuthState       `json:"state"`
	EncryptedSession  secret.Envelope `json:"encrypted_session"`
	ProxyAffinityKey  string          `json:"proxy_affinity_key,omitempty"`
	DeviceProfileName string          `json:"device_profile_name,omitempty"`
	RiskLevel         int             `json:"risk_level"` // 0 = clean, higher = elevated platform risk.
	LastVerifiedAt    time.Time       `json:"last_verified_at"`
}

// CheckUsable verifies that the account holds a valid session ready for task execution.
func (a PlatformAccount) CheckUsable() error {
	switch a.State {
	case AuthValid, AuthExpiringSoon:
		if a.EncryptedSession.IsZero() {
			return errx.New(errx.CodeSessionExpired, "account has no stored session envelope")
		}
		return nil
	case AuthExpired:
		return errx.Errorf(errx.CodeSessionExpired, "account %s (%s) session expired", a.DisplayName, a.Platform)
	case AuthRiskLocked:
		return errx.Errorf(errx.CodeChallengeRequired, "account %s (%s) is risk-locked", a.DisplayName, a.Platform)
	default:
		return errx.Errorf(errx.CodeUnauthenticated, "account %s has unknown auth state %q", a.ID, a.State)
	}
}

// DocumentType identifies real-name ticketing identity document classes.
type DocumentType string

const (
	DocCNIDCard    DocumentType = "cn_id_card"
	DocPassport    DocumentType = "passport"
	DocHKMacauPass DocumentType = "hk_macau_pass" //nolint:gosec // G101 false positive: travel document type enum, not a credential
	DocTaiwanPass  DocumentType = "taiwan_pass"
	DocOther       DocumentType = "other"
)

// BuyerIdentity represents a real-name ticket attendee synced from or bound to a platform.
// Raw PII is kept encrypted inside EncryptedPII; only masked display fields appear in JSON/UI.
type BuyerIdentity struct {
	ID              id.ID           `json:"id"`
	TenantID        id.ID           `json:"tenant_id"`
	AccountID       id.ID           `json:"account_id,omitempty"`
	Platform        string          `json:"platform"`
	ExternalBuyerID string          `json:"external_buyer_id"`
	MaskedName      string          `json:"masked_name"`
	DocType         DocumentType    `json:"doc_type"`
	MaskedDocNo     string          `json:"masked_doc_no"`
	MaskedPhone     string          `json:"masked_phone,omitempty"`
	EncryptedPII    secret.Envelope `json:"encrypted_pii,omitempty"`
}

// ShippingAddress represents a physical ticket or shop merchandise delivery destination.
type ShippingAddress struct {
	ID                id.ID           `json:"id"`
	TenantID          id.ID           `json:"tenant_id"`
	AccountID         id.ID           `json:"account_id,omitempty"`
	Platform          string          `json:"platform"`
	ExternalAddressID string          `json:"external_address_id"`
	MaskedRecipient   string          `json:"masked_recipient"`
	MaskedPhone       string          `json:"masked_phone"`
	Province          string          `json:"province"`
	City              string          `json:"city"`
	District          string          `json:"district,omitempty"`
	MaskedSummary     string          `json:"masked_summary"`
	EncryptedDetail   secret.Envelope `json:"encrypted_detail,omitempty"`
	IsDefault         bool            `json:"is_default"`
}

// MaskIdentifier masks middle characters of sensitive PII (names, phone numbers, ID numbers)
// for safe display in SaaS logs and MyGo views.
func MaskIdentifier(raw string, keepPrefix, keepSuffix int) string {
	runes := []rune(strings.TrimSpace(raw))
	n := len(runes)
	if n == 0 {
		return ""
	}
	if n <= keepPrefix+keepSuffix {
		if n == 1 {
			return "*"
		}
		return string(runes[0]) + strings.Repeat("*", n-1)
	}
	mid := n - keepPrefix - keepSuffix
	if mid < 2 {
		mid = 2
	}
	return fmt.Sprintf("%s%s%s",
		string(runes[:keepPrefix]),
		strings.Repeat("*", mid),
		string(runes[n-keepSuffix:]))
}

// MaskName masks a personal name (UTF-8 aware, e.g. "高松灯" -> "高*灯", "张三" -> "张*").
func MaskName(name string) string {
	trimmed := strings.TrimSpace(name)
	cnt := utf8.RuneCountInString(trimmed)
	if cnt <= 2 {
		return MaskIdentifier(trimmed, 1, 0)
	}
	return MaskIdentifier(trimmed, 1, 1)
}
