// Package money provides exact integer minor-unit monetary representation and
// overflow-checked arithmetic for ticket tiers, shop SKUs, and order totals.
package money

import (
	"fmt"
	"math"
	"strings"
)

// Currency represents an uppercase ISO-4217 3-letter currency code.
type Currency string

const (
	CNY Currency = "CNY"
	USD Currency = "USD"
	JPY Currency = "JPY"
	HKD Currency = "HKD"
	TWD Currency = "TWD"
	EUR Currency = "EUR"
)

// Decimals returns the number of minor-unit decimal places for ISO-4217 currencies
// (e.g. 2 for CNY/USD fen/cents, 0 for JPY yen).
func (c Currency) Decimals() int {
	switch c {
	case JPY:
		return 0
	default:
		return 2
	}
}

// Valid reports whether c is a 3-letter uppercase ASCII currency code.
func (c Currency) Valid() bool {
	if len(c) != 3 {
		return false
	}
	for i := 0; i < 3; i++ {
		if c[i] < 'A' || c[i] > 'Z' {
			return false
		}
	}
	return true
}

// Money stores an exact monetary value in minor units (e.g. 12800 CNY = ¥128.00).
type Money struct {
	Amount   int64    `json:"amount"`
	Currency Currency `json:"currency"`
}

// New constructs a Money value in minor units.
func New(amount int64, currency Currency) (Money, error) {
	cur := Currency(strings.ToUpper(strings.TrimSpace(string(currency))))
	if !cur.Valid() {
		return Money{}, fmt.Errorf("money: invalid ISO-4217 currency %q", currency)
	}
	return Money{Amount: amount, Currency: cur}, nil
}

// MustNew constructs a Money value and panics if currency is invalid.
func MustNew(amount int64, currency Currency) Money {
	m, err := New(amount, currency)
	if err != nil {
		panic(err)
	}
	return m
}

// Zero returns a zero-valued Money in currency.
func Zero(currency Currency) Money {
	return MustNew(0, currency)
}

func (m Money) IsZero() bool     { return m.Amount == 0 }
func (m Money) IsPositive() bool { return m.Amount > 0 }
func (m Money) IsNegative() bool { return m.Amount < 0 }

// Add returns m + other, failing on currency mismatch or int64 overflow.
func (m Money) Add(other Money) (Money, error) {
	if err := m.checkCompatible(other); err != nil {
		return Money{}, err
	}
	if (other.Amount > 0 && m.Amount > math.MaxInt64-other.Amount) ||
		(other.Amount < 0 && m.Amount < math.MinInt64-other.Amount) {
		return Money{}, fmt.Errorf("money: addition overflow (%d + %d)", m.Amount, other.Amount)
	}
	return Money{Amount: m.Amount + other.Amount, Currency: m.Currency}, nil
}

// Sub returns m - other, failing on currency mismatch or int64 overflow.
func (m Money) Sub(other Money) (Money, error) {
	if err := m.checkCompatible(other); err != nil {
		return Money{}, err
	}
	if (other.Amount < 0 && m.Amount > math.MaxInt64+other.Amount) ||
		(other.Amount > 0 && m.Amount < math.MinInt64+other.Amount) {
		return Money{}, fmt.Errorf("money: subtraction overflow (%d - %d)", m.Amount, other.Amount)
	}
	return Money{Amount: m.Amount - other.Amount, Currency: m.Currency}, nil
}

// MulQty multiplies m by an integer quantity with overflow checking.
func (m Money) MulQty(qty int64) (Money, error) {
	if !m.Currency.Valid() {
		return Money{}, fmt.Errorf("money: invalid currency %q", m.Currency)
	}
	if m.Amount == 0 || qty == 0 {
		return Money{Amount: 0, Currency: m.Currency}, nil
	}
	res := m.Amount * qty
	if res/qty != m.Amount {
		return Money{}, fmt.Errorf("money: multiplication overflow (%d * %d)", m.Amount, qty)
	}
	return Money{Amount: res, Currency: m.Currency}, nil
}

// Cmp compares m and other (-1, 0, +1) or returns an error on currency mismatch.
func (m Money) Cmp(other Money) (int, error) {
	if err := m.checkCompatible(other); err != nil {
		return 0, err
	}
	switch {
	case m.Amount < other.Amount:
		return -1, nil
	case m.Amount > other.Amount:
		return 1, nil
	default:
		return 0, nil
	}
}

// FormatDecimal formats the amount as a plain decimal string without floating point
// rounding (e.g. "128.00" for 12800 CNY, "3500" for 3500 JPY).
func (m Money) FormatDecimal() string {
	dec := m.Currency.Decimals()
	if dec == 0 {
		return fmt.Sprintf("%d", m.Amount)
	}
	sign := ""
	abs := m.Amount
	if abs < 0 {
		sign = "-"
		abs = -abs
	}
	scale := int64(1)
	for i := 0; i < dec; i++ {
		scale *= 10
	}
	major := abs / scale
	minor := abs % scale
	return fmt.Sprintf("%s%d.%0*d", sign, major, dec, minor)
}

// String returns "<CURRENCY> <DECIMAL>" (e.g. "CNY 128.00").
func (m Money) String() string {
	return string(m.Currency) + " " + m.FormatDecimal()
}

func (m Money) checkCompatible(other Money) error {
	if !m.Currency.Valid() || !other.Currency.Valid() {
		return fmt.Errorf("money: invalid currency (%q vs %q)", m.Currency, other.Currency)
	}
	if m.Currency != other.Currency {
		return fmt.Errorf("money: currency mismatch (%s vs %s)", m.Currency, other.Currency)
	}
	return nil
}
