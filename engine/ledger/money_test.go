package ledger

import (
	"errors"
	"math"
	"testing"
)

func TestCurrencyValid(t *testing.T) {
	valid := []Currency{"USD", "EUR", "GBP", "JPY", "XBT", "AAA", "ZZZ"}
	for _, c := range valid {
		if !c.Valid() {
			t.Errorf("Currency(%q).Valid() = false, want true", c)
		}
	}

	invalid := []Currency{"", "US", "USDD", "usd", "Usd", "US1", "US D", "U$D", "US Dollar"}
	for _, c := range invalid {
		if c.Valid() {
			t.Errorf("Currency(%q).Valid() = true, want false", c)
		}
	}
}

func TestAmountNewAndString(t *testing.T) {
	a := NewAmount("USD", 10000)
	if a.Currency != "USD" || a.Minor != 10000 {
		t.Fatalf("NewAmount = %+v, want USD 10000", a)
	}
	if got := a.String(); got != "10000 USD" {
		t.Errorf("String() = %q, want %q", got, "10000 USD")
	}
	neg := NewAmount("EUR", -250)
	if got := neg.String(); got != "-250 EUR" {
		t.Errorf("String() = %q, want %q", got, "-250 EUR")
	}
}

func TestAmountValidate(t *testing.T) {
	if err := NewAmount("USD", 1).Validate(); err != nil {
		t.Fatalf("Validate USD: %v", err)
	}
	err := NewAmount("usd", 1).Validate()
	if !errors.Is(err, ErrInvalidCurrency) {
		t.Fatalf("Validate usd: got %v, want ErrInvalidCurrency", err)
	}
}

func TestAmountAdd(t *testing.T) {
	got, err := NewAmount("USD", 10000).Add(NewAmount("USD", -2500))
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if got.Minor != 7500 {
		t.Errorf("Add = %d, want 7500", got.Minor)
	}

	_, err = NewAmount("USD", 1).Add(NewAmount("EUR", 1))
	if !errors.Is(err, ErrCurrencyMismatch) {
		t.Fatalf("Add mixed currencies: got %v, want ErrCurrencyMismatch", err)
	}

	_, err = NewAmount("USD", math.MaxInt64).Add(NewAmount("USD", 1))
	if !errors.Is(err, ErrAmountOverflow) {
		t.Fatalf("Add overflow: got %v, want ErrAmountOverflow", err)
	}

	_, err = NewAmount("USD", math.MinInt64).Add(NewAmount("USD", -1))
	if !errors.Is(err, ErrAmountOverflow) {
		t.Fatalf("Add underflow: got %v, want ErrAmountOverflow", err)
	}
}

func TestAmountNegate(t *testing.T) {
	got, err := NewAmount("USD", 500).Negate()
	if err != nil {
		t.Fatalf("Negate: %v", err)
	}
	if got.Minor != -500 {
		t.Errorf("Negate = %d, want -500", got.Minor)
	}

	back, err := got.Negate()
	if err != nil {
		t.Fatalf("double Negate: %v", err)
	}
	if back.Minor != 500 {
		t.Errorf("double Negate = %d, want 500", back.Minor)
	}

	_, err = NewAmount("USD", math.MinInt64).Negate()
	if !errors.Is(err, ErrAmountOverflow) {
		t.Fatalf("Negate MinInt64: got %v, want ErrAmountOverflow", err)
	}
}

func TestAmountSign(t *testing.T) {
	cases := []struct {
		minor int64
		want  int
	}{
		{-9223372036854775808, -1},
		{-1, -1},
		{0, 0},
		{1, 1},
		{9223372036854775807, 1},
	}
	for _, tc := range cases {
		a := NewAmount("USD", tc.minor)
		if got := a.Sign(); got != tc.want {
			t.Errorf("Sign(%d) = %d, want %d", tc.minor, got, tc.want)
		}
		if zero := a.IsZero(); zero != (tc.minor == 0) {
			t.Errorf("IsZero(%d) = %v", tc.minor, zero)
		}
	}
}

func TestAddMinor(t *testing.T) {
	got, err := addMinor(-40, 90)
	if err != nil || got != 50 {
		t.Fatalf("addMinor(-40, 90) = %d, %v; want 50, nil", got, err)
	}
	if _, err := addMinor(math.MaxInt64, 1); !errors.Is(err, ErrAmountOverflow) {
		t.Fatalf("addMinor overflow: got %v, want ErrAmountOverflow", err)
	}
	if _, err := addMinor(math.MinInt64, -1); !errors.Is(err, ErrAmountOverflow) {
		t.Fatalf("addMinor underflow: got %v, want ErrAmountOverflow", err)
	}
}
