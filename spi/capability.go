// Package spi defines the Service Provider Interface and thread-safe plugin
// registry implemented by custom wrapped ticket and shop platform SDK adapters
// (e.g. tix-api-bilishow, tix-api-biligoods, tix-api-bilivip, tix-api-comicup).
package spi

import (
	"fmt"
	"strings"

	"github.com/zakotixera/tix-shared/domain/catalog"
	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/version"
)

// Capability is a bitmask of optional SPI sub-interfaces supported by a platform adapter.
type Capability uint32

const (
	CapServerClock Capability = 1 << iota
	CapAuthSession
	CapAuthQRLogin
	CapAuthRefresh
	CapCatalog
	CapFastStock
	CapBuyers
	CapAddresses
	CapOrderPrepare
	CapOrderSubmit
	CapOrderQuery
	CapOrderCancel
	CapChallengeVerify
)

var capabilityLabels = []struct {
	bit  Capability
	name string
}{
	{CapServerClock, "server_clock"},
	{CapAuthSession, "auth_session"},
	{CapAuthQRLogin, "auth_qr_login"},
	{CapAuthRefresh, "auth_refresh"},
	{CapCatalog, "catalog"},
	{CapFastStock, "fast_stock"},
	{CapBuyers, "buyers"},
	{CapAddresses, "addresses"},
	{CapOrderPrepare, "order_prepare"},
	{CapOrderSubmit, "order_submit"},
	{CapOrderQuery, "order_query"},
	{CapOrderCancel, "order_cancel"},
	{CapChallengeVerify, "challenge_verify"},
}

// Has reports whether c contains all bits in mask.
func (c Capability) Has(mask Capability) bool {
	return c&mask == mask
}

// Names returns human-readable capability identifiers enabled in c.
func (c Capability) Names() []string {
	out := make([]string, 0, len(capabilityLabels))
	for _, entry := range capabilityLabels {
		if c.Has(entry.bit) {
			out = append(out, entry.name)
		}
	}
	return out
}

// Descriptor advertises static metadata and capabilities of a platform SPI adapter.
type Descriptor struct {
	ID             string               `json:"id"` // Lowercase slug, e.g. "bilishow", "comicup".
	DisplayName    string               `json:"display_name"`
	Kind           catalog.PlatformKind `json:"kind"`
	AdapterVersion version.SemVer       `json:"adapter_version"`
	SPIVersion     version.SemVer       `json:"spi_version"`
	Capabilities   Capability           `json:"capabilities"`
	Hosts          []string             `json:"hosts"`
	DefaultQPS     float64              `json:"default_qps"`
}

// Validate checks structural invariants and SPI contract version compatibility.
func (d Descriptor) Validate() error {
	if !isValidSlug(d.ID) {
		return errx.Errorf(errx.CodeInvalidArgument, "spi: invalid platform ID %q (expected lowercase slug)", d.ID)
	}
	if strings.TrimSpace(d.DisplayName) == "" {
		return errx.New(errx.CodeInvalidArgument, "spi: DisplayName is required")
	}
	switch d.Kind {
	case catalog.KindTicketing, catalog.KindShop, catalog.KindHybrid:
	default:
		return errx.Errorf(errx.CodeInvalidArgument, "spi: invalid PlatformKind %q", d.Kind)
	}
	if !d.SPIVersion.CompatibleWith(version.SPIContractVersion) {
		return errx.Errorf(errx.CodeUnsupported,
			"spi: adapter %s targets SPI %s, incompatible with runtime %s",
			d.ID, d.SPIVersion, version.SPIContractVersion)
	}
	if d.Capabilities == 0 {
		return errx.New(errx.CodeInvalidArgument, "spi: adapter must declare at least one Capability")
	}
	if len(d.Hosts) == 0 {
		return errx.New(errx.CodeInvalidArgument, "spi: adapter must list at least one upstream host")
	}
	return nil
}

func (d Descriptor) String() string {
	return fmt.Sprintf("%s (%s v%s, spi=%s)", d.ID, d.Kind, d.AdapterVersion, d.SPIVersion)
}

func isValidSlug(s string) bool {
	if len(s) < 2 || len(s) > 32 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		valid := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9' && i > 0) || (c == '-' && i > 0 && i < len(s)-1)
		if !valid {
			return false
		}
	}
	return true
}
