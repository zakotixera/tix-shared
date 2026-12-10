package money

import (
	"math"
	"testing"
)

func TestMoneyArithmeticAndFormatting(t *testing.T) {
	price := MustNew(68000, CNY) // CNY 680.00
	fee := MustNew(1250, CNY)    // CNY 12.50

	subTotal, err := price.MulQty(2)
	if err != nil {
		t.Fatalf("MulQty: %v", err)
	}
	total, err := subTotal.Add(fee)
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if total.String() != "CNY 1372.50" {
		t.Fatalf("got %q, want CNY 1372.50", total.String())
	}

	jpy := MustNew(8800, JPY)
	if jpy.String() != "JPY 8800" {
		t.Fatalf("got %q, want JPY 8800", jpy.String())
	}
	if _, err := total.Add(jpy); err == nil {
		t.Fatalf("expected currency mismatch error")
	}

	huge := MustNew(math.MaxInt64, USD)
	if _, err := huge.Add(MustNew(1, USD)); err == nil {
		t.Fatalf("expected overflow error")
	}
}
