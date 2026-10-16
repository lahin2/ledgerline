package ledger

import (
	"fmt"
	"math"
)

// Currency is an ISO-4217 alphabetic currency code such as "USD".
type Currency string

// Valid reports whether c is exactly three uppercase ASCII letters.
func (c Currency) Valid() bool {
	if len(c) != 3 {
		return false
	}
	for i := 0; i < len(c); i++ {
		if c[i] < 'A' || c[i] > 'Z' {
			return false
		}
	}
	return true
}

func (c Currency) String() string { return string(c) }

// Amount is a signed quantity of money expressed in integer minor units (for
// example 10000 for USD 100.00). Debits are negative, credits are positive.
type Amount struct {
	Currency Currency
	Minor    int64
}

// NewAmount builds an Amount in minor units.
func NewAmount(currency Currency, minor int64) Amount {
	return Amount{Currency: currency, Minor: minor}
}

// Validate reports whether the amount carries a well-formed currency code.
func (a Amount) Validate() error {
	if !a.Currency.Valid() {
		return fmt.Errorf("%w: %q", ErrInvalidCurrency, a.Currency)
	}
	return nil
}

// Add returns a+b, rejecting currency mismatches and 64-bit overflow.
func (a Amount) Add(b Amount) (Amount, error) {
	if a.Currency != b.Currency {
		return Amount{}, fmt.Errorf("%w: %s + %s", ErrCurrencyMismatch, a.Currency, b.Currency)
	}
	sum, err := addMinor(a.Minor, b.Minor)
	if err != nil {
		return Amount{}, err
	}
	return Amount{Currency: a.Currency, Minor: sum}, nil
}

// Negate returns a with its sign flipped. The most negative int64 minor value
// has no positive counterpart and yields ErrAmountOverflow.
func (a Amount) Negate() (Amount, error) {
	if a.Minor == math.MinInt64 {
		return Amount{}, ErrAmountOverflow
	}
	return Amount{Currency: a.Currency, Minor: -a.Minor}, nil
}

// Sign returns -1, 0, or +1 according to the sign of the minor units.
func (a Amount) Sign() int {
	switch {
	case a.Minor < 0:
		return -1
	case a.Minor > 0:
		return 1
	default:
		return 0
	}
}

// IsZero reports whether the amount holds no value.
func (a Amount) IsZero() bool { return a.Minor == 0 }

// String renders the amount as "<minor> <currency>", e.g. "10000 USD".
func (a Amount) String() string { return fmt.Sprintf("%d %s", a.Minor, a.Currency) }

// addMinor adds two minor-unit values and reports 64-bit overflow.
func addMinor(a, b int64) (int64, error) {
	sum := a + b
	if (b > 0 && sum < a) || (b < 0 && sum > a) {
		return 0, fmt.Errorf("%w: %d + %d", ErrAmountOverflow, a, b)
	}
	return sum, nil
}
