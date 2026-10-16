package ledger

import (
	"fmt"
	"time"
)

// AccountType classifies an account within the double-entry book.
type AccountType string

const (
	AccountTypeAsset     AccountType = "asset"
	AccountTypeLiability AccountType = "liability"
	AccountTypeEquity    AccountType = "equity"
	AccountTypeRevenue   AccountType = "revenue"
	AccountTypeExpense   AccountType = "expense"
)

// NormalBalance returns the sign that increases an account of this type:
// asset and expense accounts are debit-normal, all others credit-normal.
func (t AccountType) NormalBalance() (NormalBalance, error) {
	switch t {
	case AccountTypeAsset, AccountTypeExpense:
		return NormalDebit, nil
	case AccountTypeLiability, AccountTypeEquity, AccountTypeRevenue:
		return NormalCredit, nil
	default:
		return "", fmt.Errorf("%w: %q", ErrInvalidAccountType, t)
	}
}

// Valid reports whether t is one of the five book account types.
func (t AccountType) Valid() bool {
	_, err := t.NormalBalance()
	return err == nil
}

// NormalBalance is the sign that increases an account: debit or credit.
type NormalBalance string

const (
	NormalDebit  NormalBalance = "debit"
	NormalCredit NormalBalance = "credit"
)

// OwnerType is the kind of party that owns an account.
type OwnerType string

const (
	OwnerCustomer OwnerType = "customer"
	OwnerMerchant OwnerType = "merchant"
	OwnerPlatform OwnerType = "platform"
	OwnerExternal OwnerType = "external"
)

// Valid reports whether o is a known owner type.
func (o OwnerType) Valid() bool {
	switch o {
	case OwnerCustomer, OwnerMerchant, OwnerPlatform, OwnerExternal:
		return true
	default:
		return false
	}
}

// Status is the lifecycle state of an account or wallet.
type Status string

const (
	StatusActive Status = "active"
	StatusFrozen Status = "frozen"
	StatusClosed Status = "closed"
)

// Valid reports whether s is a known lifecycle status.
func (s Status) Valid() bool {
	switch s {
	case StatusActive, StatusFrozen, StatusClosed:
		return true
	default:
		return false
	}
}

// Account is the ownership container for wallets. Accounts are created up
// front and are never deleted; only their status may change.
type Account struct {
	ID            string
	Type          AccountType
	OwnerType     OwnerType
	OwnerID       string
	NormalBalance NormalBalance
	Status        Status
	// AllowNegative permits the account's wallet balances to fall below
	// zero. Platform and external accounts default to true, customer and
	// merchant accounts to false.
	AllowNegative bool
	Metadata      map[string]string
	CreatedAt     time.Time
}

func (a Account) clone() Account {
	out := a
	out.Metadata = cloneMetadata(a.Metadata)
	return out
}

func cloneMetadata(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// WalletKey identifies the unit of balance: one account in one currency.
type WalletKey struct {
	AccountID string
	Currency  Currency
}

func (k WalletKey) String() string { return k.AccountID + "/" + string(k.Currency) }

// Wallet is a read-only view of an (account, currency) balance. Balances are
// always materialized from postings, never set directly.
type Wallet struct {
	Key          WalletKey
	BalanceMinor int64
	Version      int64
	CreatedAt    time.Time
	UpdatedAt    time.Time
}
