package ledger

import (
	"errors"
	"testing"
)

func TestAccountTypeNormalBalance(t *testing.T) {
	cases := []struct {
		typ   AccountType
		want  NormalBalance
		valid bool
	}{
		{AccountTypeAsset, NormalDebit, true},
		{AccountTypeExpense, NormalDebit, true},
		{AccountTypeLiability, NormalCredit, true},
		{AccountTypeEquity, NormalCredit, true},
		{AccountTypeRevenue, NormalCredit, true},
		{"cash", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		got, err := tc.typ.NormalBalance()
		if tc.valid {
			if err != nil {
				t.Errorf("NormalBalance(%q): %v", tc.typ, err)
				continue
			}
			if got != tc.want {
				t.Errorf("NormalBalance(%q) = %q, want %q", tc.typ, got, tc.want)
			}
			if !tc.typ.Valid() {
				t.Errorf("Valid(%q) = false, want true", tc.typ)
			}
		} else {
			if !errors.Is(err, ErrInvalidAccountType) {
				t.Errorf("NormalBalance(%q): got %v, want ErrInvalidAccountType", tc.typ, err)
			}
			if tc.typ.Valid() {
				t.Errorf("Valid(%q) = true, want false", tc.typ)
			}
		}
	}
}

func TestOwnerTypeValid(t *testing.T) {
	for _, o := range []OwnerType{OwnerCustomer, OwnerMerchant, OwnerPlatform, OwnerExternal} {
		if !o.Valid() {
			t.Errorf("OwnerType(%q).Valid() = false, want true", o)
		}
	}
	for _, o := range []OwnerType{"", "bank", "Customer"} {
		if o.Valid() {
			t.Errorf("OwnerType(%q).Valid() = true, want false", o)
		}
	}
}

func TestStatusValid(t *testing.T) {
	for _, s := range []Status{StatusActive, StatusFrozen, StatusClosed} {
		if !s.Valid() {
			t.Errorf("Status(%q).Valid() = false, want true", s)
		}
	}
	for _, s := range []Status{"", "pending", "Active"} {
		if s.Valid() {
			t.Errorf("Status(%q).Valid() = true, want false", s)
		}
	}
}

func TestWalletKeyString(t *testing.T) {
	k := WalletKey{AccountID: "acct-1", Currency: "USD"}
	if got := k.String(); got != "acct-1/USD" {
		t.Errorf("WalletKey.String() = %q, want %q", got, "acct-1/USD")
	}
}

func TestAccountCloneCopiesMetadata(t *testing.T) {
	a := Account{ID: "acct-1", Metadata: map[string]string{"tier": "gold"}}
	b := a.clone()
	b.Metadata["tier"] = "platinum"
	b.Metadata["region"] = "eu"
	if a.Metadata["tier"] != "gold" {
		t.Errorf("original metadata mutated: %v", a.Metadata)
	}
	if _, ok := a.Metadata["region"]; ok {
		t.Errorf("original metadata gained key: %v", a.Metadata)
	}

	empty := Account{ID: "acct-2"}
	if got := empty.clone(); got.Metadata != nil {
		t.Errorf("clone of account without metadata = %v, want nil metadata", got.Metadata)
	}
}
