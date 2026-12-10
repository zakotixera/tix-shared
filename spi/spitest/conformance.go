// Package spitest provides a reusable conformance test suite that custom wrapped
// platform SDK repositories (tix-api-*) run in `go test` to verify descriptor
// invariants, capability-to-interface alignment, and context cancellation safety.
package spitest

import (
	"context"
	"testing"

	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/spi"
)

// VerifyProvider asserts that p satisfies all structural and interface contracts
// promised by its spi.Descriptor.
func VerifyProvider(tb testing.TB, p spi.Provider) {
	tb.Helper()
	if p == nil {
		tb.Fatalf("spitest: nil spi.Provider")
	}

	desc := p.Descriptor()
	if err := desc.Validate(); err != nil {
		tb.Fatalf("spitest: Descriptor.Validate() failed: %v", err)
	}

	caps := desc.Capabilities
	if caps.Has(spi.CapServerClock) {
		if _, ok := p.(spi.ClockProber); !ok {
			tb.Errorf("spitest: %s advertises CapServerClock without implementing spi.ClockProber", desc.ID)
		}
	}
	if caps&(spi.CapAuthSession|spi.CapAuthQRLogin|spi.CapAuthRefresh) != 0 {
		if _, ok := p.(spi.Authenticator); !ok {
			tb.Errorf("spitest: %s advertises auth capability without implementing spi.Authenticator", desc.ID)
		}
	}
	if caps&(spi.CapCatalog|spi.CapFastStock) != 0 {
		if _, ok := p.(spi.CatalogAdapter); !ok {
			tb.Errorf("spitest: %s advertises catalog/stock capability without implementing spi.CatalogAdapter", desc.ID)
		}
	}
	if caps&(spi.CapBuyers|spi.CapAddresses) != 0 {
		if _, ok := p.(spi.ProfileAdapter); !ok {
			tb.Errorf("spitest: %s advertises profile capability without implementing spi.ProfileAdapter", desc.ID)
		}
	}
	if caps&(spi.CapOrderPrepare|spi.CapOrderSubmit|spi.CapOrderQuery|spi.CapOrderCancel) != 0 {
		if _, ok := p.(spi.OrderAdapter); !ok {
			tb.Errorf("spitest: %s advertises order capability without implementing spi.OrderAdapter", desc.ID)
		}
	}
	if caps.Has(spi.CapChallengeVerify) {
		if _, ok := p.(spi.ChallengeAdapter); !ok {
			tb.Errorf("spitest: %s advertises CapChallengeVerify without implementing spi.ChallengeAdapter", desc.ID)
		}
	}

	// Verify pre-canceled context does not hang HealthCheck and classifies cleanly if it errors.
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := p.HealthCheck(canceledCtx); err != nil {
		code := errx.CodeOf(err)
		if code != errx.CodeCanceled && code != errx.CodeTimeout && code != errx.CodeUnavailable {
			tb.Errorf("spitest: HealthCheck on canceled ctx returned unexpected error code %s (%v)", code, err)
		}
	}
}
