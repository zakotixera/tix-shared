package catalog

import (
	"testing"

	"github.com/zakotixera/tix-shared/money"
)

func TestCatalogProductAndSKUPurchasability(t *testing.T) {
	zero := 0
	five := 5
	deposit := money.MustNew(5000, money.CNY)

	prod := Product{
		Platform:         "biligoods",
		ExternalID:       "item_1001",
		Kind:             KindShop,
		Title:            "MyGO!!!!! Limited Acrylic Stand",
		SaleState:        SaleOnSale,
		RealNamePolicy:   RealNameNone,
		RequiresShipping: true,
		SKUs: []SKU{
			{
				ExternalID: "sku_soldout",
				Name:       "Tomori",
				Price:      money.MustNew(9800, money.CNY),
				Stock:      StockAvailable,
				Remaining:  &zero,
			},
			{
				ExternalID:   "sku_presale",
				Name:         "Anon",
				Price:        money.MustNew(25000, money.CNY),
				DepositPrice: &deposit,
				Stock:        StockLow,
				Remaining:    &five,
			},
		},
	}

	s1, ok := prod.FindSKU("sku_soldout")
	if !ok || s1.Purchasable() {
		t.Fatalf("expected sku_soldout to be non-purchasable")
	}

	s2, ok := prod.FindSKU("sku_presale")
	if !ok || !s2.Purchasable() {
		t.Fatalf("expected sku_presale to be purchasable")
	}
	if s2.EffectivePayableUnit().Amount != 5000 {
		t.Fatalf("expected deposit 5000, got %d", s2.EffectivePayableUnit().Amount)
	}
}
