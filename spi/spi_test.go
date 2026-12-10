package spi_test

import (
	"context"
	"testing"
	"time"

	"github.com/zakotixera/tix-shared/clock"
	"github.com/zakotixera/tix-shared/domain/catalog"
	"github.com/zakotixera/tix-shared/domain/order"
	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/money"
	"github.com/zakotixera/tix-shared/spi"
	"github.com/zakotixera/tix-shared/spi/challenge"
	"github.com/zakotixera/tix-shared/spi/spitest"
	"github.com/zakotixera/tix-shared/version"
)

type mockBiliShowAdapter struct {
	desc spi.Descriptor
}

func (m *mockBiliShowAdapter) Descriptor() spi.Descriptor { return m.desc }
func (m *mockBiliShowAdapter) Close() error               { return nil }
func (m *mockBiliShowAdapter) HealthCheck(ctx context.Context) error {
	return ctx.Err()
}

func (m *mockBiliShowAdapter) ProbeServerTime(_ context.Context) (clock.Sample, error) {
	now := time.Now().UTC()
	return clock.Sample{LocalSend: now, ServerTime: now, LocalRecv: now}, nil
}

func (m *mockBiliShowAdapter) GetProduct(_ context.Context, _ *spi.SessionContext, extID string) (catalog.Product, error) {
	return catalog.Product{
		Platform:   "bilishow",
		ExternalID: extID,
		Kind:       catalog.KindTicketing,
		Title:      "BiliShow Live",
		SKUs:       []catalog.SKU{{ExternalID: "sku_1", Name: "Standard", Price: money.MustNew(38000, money.CNY)}},
	}, nil
}

func (m *mockBiliShowAdapter) ProbeStock(_ context.Context, _ *spi.SessionContext, extID string, _ []string) (catalog.StockSnapshot, error) {
	return catalog.StockSnapshot{Platform: "bilishow", ProductExternalID: extID, ObservedAt: time.Now().UTC()}, nil
}

func (m *mockBiliShowAdapter) PrepareOrder(_ context.Context, sess spi.SessionContext, _ spi.PrepareOrderInput) (order.PrepareToken, *challenge.Spec, error) {
	return order.PrepareToken{
		Token:        "prep_ok",
		Platform:     "bilishow",
		AccountID:    sess.AccountID,
		TotalPayable: money.MustNew(38000, money.CNY),
		IssuedAt:     time.Now().UTC(),
		ExpiresAt:    time.Now().UTC().Add(time.Minute),
	}, nil, nil
}

func (m *mockBiliShowAdapter) SubmitOrder(_ context.Context, sess spi.SessionContext, _ spi.SubmitOrderInput) (order.Order, *challenge.Spec, error) {
	return order.Order{
		Platform:        "bilishow",
		ExternalOrderNo: "ord_ext_001",
		AccountID:       sess.AccountID,
		TotalAmount:     money.MustNew(38000, money.CNY),
		Status:          order.StatusPendingPayment,
	}, nil, nil
}

func (m *mockBiliShowAdapter) GetOrder(_ context.Context, _ spi.SessionContext, extNo string) (order.Order, error) {
	return order.Order{Platform: "bilishow", ExternalOrderNo: extNo, Status: order.StatusPendingPayment}, nil
}

func (m *mockBiliShowAdapter) CancelOrder(_ context.Context, _ spi.SessionContext, _ string) error {
	return nil
}

func TestRegistryAndConformanceSuite(t *testing.T) {
	reg := spi.NewRegistry()
	desc := spi.Descriptor{
		ID:             "bilishow",
		DisplayName:    "Bilibili Show",
		Kind:           catalog.KindTicketing,
		AdapterVersion: version.SemVer{Major: 0, Minor: 1, Patch: 0},
		SPIVersion:     version.SPIContractVersion,
		Capabilities:   spi.CapServerClock | spi.CapCatalog | spi.CapFastStock | spi.CapOrderPrepare | spi.CapOrderSubmit | spi.CapOrderQuery | spi.CapOrderCancel,
		Hosts:          []string{"show.bilibili.com", "api.bilibili.com"},
		DefaultQPS:     5,
	}

	if err := reg.Register(desc, func(_ spi.ProviderConfig) (spi.Provider, error) {
		return &mockBiliShowAdapter{desc: desc}, nil
	}); err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	// Duplicate registration must return CodeAlreadyExists.
	if err := reg.Register(desc, func(_ spi.ProviderConfig) (spi.Provider, error) {
		return &mockBiliShowAdapter{desc: desc}, nil
	}); !errx.IsCode(err, errx.CodeAlreadyExists) {
		t.Fatalf("expected CodeAlreadyExists, got %v", err)
	}

	p, err := reg.Open("bilishow", spi.ProviderConfig{})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer p.Close()

	// Run full SPI conformance suite!
	spitest.VerifyProvider(t, p)

	cat, err := spi.AsCatalog(p)
	if err != nil {
		t.Fatalf("AsCatalog: %v", err)
	}
	prod, err := cat.GetProduct(context.Background(), nil, "proj_1")
	if err != nil || prod.Title != "BiliShow Live" {
		t.Fatalf("GetProduct mismatch: %+v %v", prod, err)
	}
}
