// Package catalog provides a unified product, event session, SKU tier/variant,
// and high-frequency stock snapshot model spanning both live-event ticketing
// platforms (e.g. BiliShow, Comicup) and e-commerce/merchandise shop platforms
// (e.g. BiliGoods, BiliVIP).
package catalog

import (
	"time"

	"github.com/zakotixera/tix-shared/id"
	"github.com/zakotixera/tix-shared/money"
)

// PlatformKind classifies whether an upstream platform or item is ticketing, shop, or hybrid.
type PlatformKind string

const (
	KindTicketing PlatformKind = "ticketing"
	KindShop      PlatformKind = "shop"
	KindHybrid    PlatformKind = "hybrid"
)

// SaleState normalizes upstream product/event sale lifecycle states.
type SaleState string

const (
	SaleUpcoming SaleState = "upcoming"
	SaleOnSale   SaleState = "on_sale"
	SalePaused   SaleState = "paused"
	SaleSoldOut  SaleState = "sold_out"
	SaleEnded    SaleState = "ended"
)

// RealNamePolicy specifies attendee identity binding rules for regulated ticketing.
type RealNamePolicy string

const (
	RealNameNone         RealNamePolicy = "none"
	RealNameOnePerOrder  RealNamePolicy = "one_per_order"
	RealNameOnePerTicket RealNamePolicy = "one_per_ticket"
)

// StockState describes normalized inventory availability.
type StockState string

const (
	StockUnknown   StockState = "unknown"
	StockAvailable StockState = "available"
	StockLow       StockState = "low"
	StockOut       StockState = "out"
)

// Session represents an event performance/date screen (ticketing) or a release wave (shop).
type Session struct {
	ExternalID  string     `json:"external_id"`
	Name        string     `json:"name"`
	EventTime   *time.Time `json:"event_time,omitempty"`
	SaleStartAt *time.Time `json:"sale_start_at,omitempty"`
	SaleEndAt   *time.Time `json:"sale_end_at,omitempty"`
}

// SKU represents the atomic purchasable unit: a ticket tier or a shop merchandise variant.
type SKU struct {
	ExternalID   string            `json:"external_id"`
	SessionID    string            `json:"session_id,omitempty"`
	Name         string            `json:"name"`
	Price        money.Money       `json:"price"`
	DepositPrice *money.Money      `json:"deposit_price,omitempty"` // For presale deposit shop items.
	Stock        StockState        `json:"stock"`
	Remaining    *int              `json:"remaining,omitempty"`
	MaxPerOrder  int               `json:"max_per_order,omitempty"`
	SaleStartAt  *time.Time        `json:"sale_start_at,omitempty"`
	Attributes   map[string]string `json:"attributes,omitempty"`
}

// Purchasable reports whether the SKU is not explicitly known to be out of stock.
func (s SKU) Purchasable() bool {
	if s.Stock == StockOut {
		return false
	}
	if s.Remaining != nil && *s.Remaining <= 0 {
		return false
	}
	return true
}

// EffectivePayableUnit returns DepositPrice if present (presale deposit), else full Price.
func (s SKU) EffectivePayableUnit() money.Money {
	if s.DepositPrice != nil {
		return *s.DepositPrice
	}
	return s.Price
}

// Product represents an upstream event project or shop merchandise listing.
type Product struct {
	ID               id.ID             `json:"id,omitempty"`
	Platform         string            `json:"platform"`
	ExternalID       string            `json:"external_id"`
	Kind             PlatformKind      `json:"kind"`
	Title            string            `json:"title"`
	VenueOrShopName  string            `json:"venue_or_shop_name,omitempty"`
	CoverURL         string            `json:"cover_url,omitempty"`
	SaleState        SaleState         `json:"sale_state"`
	SaleStartAt      *time.Time        `json:"sale_start_at,omitempty"`
	SaleEndAt        *time.Time        `json:"sale_end_at,omitempty"`
	RealNamePolicy   RealNamePolicy    `json:"real_name_policy"`
	RequiresShipping bool              `json:"requires_shipping"`
	MaxPerOrder      int               `json:"max_per_order,omitempty"`
	Sessions         []Session         `json:"sessions,omitempty"`
	SKUs             []SKU             `json:"skus"`
	Metadata         map[string]string `json:"metadata,omitempty"`
	FetchedAt        time.Time         `json:"fetched_at"`
}

// FindSKU locates an SKU by its ExternalID.
func (p Product) FindSKU(skuExternalID string) (SKU, bool) {
	for _, s := range p.SKUs {
		if s.ExternalID == skuExternalID {
			return s, true
		}
	}
	return SKU{}, false
}

// SKUStock is a compact inventory reading for high-frequency stock polling.
type SKUStock struct {
	SKUExternalID string     `json:"sku_external_id"`
	State         StockState `json:"state"`
	Remaining     *int       `json:"remaining,omitempty"`
}

// StockSnapshot captures a lightweight inventory probe result with upstream timing.
type StockSnapshot struct {
	Platform          string              `json:"platform"`
	ProductExternalID string              `json:"product_external_id"`
	Items             map[string]SKUStock `json:"items"`
	ServerTime        *time.Time          `json:"server_time,omitempty"`
	ObservedAt        time.Time           `json:"observed_at"`
	RTT               time.Duration       `json:"rtt"`
}
