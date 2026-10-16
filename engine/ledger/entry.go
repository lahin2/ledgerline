package ledger

import (
	"fmt"
	"sort"
	"time"
)

// EntryKind classifies the business event behind a journal entry.
type EntryKind string

const (
	KindCharge     EntryKind = "charge"
	KindTransfer   EntryKind = "transfer"
	KindPayout     EntryKind = "payout"
	KindRefund     EntryKind = "refund"
	KindFx         EntryKind = "fx"
	KindAdjustment EntryKind = "adjustment"
)

// Valid reports whether k is a known journal entry kind.
func (k EntryKind) Valid() bool {
	switch k {
	case KindCharge, KindTransfer, KindPayout, KindRefund, KindFx, KindAdjustment:
		return true
	default:
		return false
	}
}

// Direction labels a posting leg as a debit or a credit.
type Direction string

const (
	DirectionDebit  Direction = "debit"
	DirectionCredit Direction = "credit"
)

// directionFor derives the direction of a signed minor-unit amount:
// debits are negative, credits positive.
func directionFor(minor int64) Direction {
	if minor < 0 {
		return DirectionDebit
	}
	return DirectionCredit
}

// Posting is one immutable leg of a journal entry against a wallet. Amount is
// signed in minor units: negative for debit, positive for credit. Sequence is
// assigned by the ledger when the entry is posted. FxRateID optionally
// references the exact conversion rate used by a cross-currency leg.
type Posting struct {
	Wallet    WalletKey
	Amount    Amount
	Direction Direction
	FxRateID  string
	Sequence  int
}

// NewPosting builds a posting leg for an account in one currency. The
// direction is derived from the sign of the amount, which must be non-zero.
func NewPosting(accountID string, currency Currency, minor int64) (Posting, error) {
	p := Posting{
		Wallet:    WalletKey{AccountID: accountID, Currency: currency},
		Amount:    NewAmount(currency, minor),
		Direction: directionFor(minor),
	}
	if err := p.validate(0); err != nil {
		return Posting{}, err
	}
	return p, nil
}

// validate checks one posting in isolation. index is used to make error
// messages attributable to a specific leg.
func (p Posting) validate(index int) error {
	if p.Wallet.AccountID == "" {
		return fmt.Errorf("%w: posting %d names no account", ErrInvalidWallet, index)
	}
	if err := p.Amount.Validate(); err != nil {
		return fmt.Errorf("%w: posting %d", err, index)
	}
	if p.Amount.Minor == 0 {
		return fmt.Errorf("%w: posting %d", ErrZeroAmount, index)
	}
	if want := directionFor(p.Amount.Minor); p.Direction != want {
		return fmt.Errorf("%w: posting %d is %q for signed amount %d", ErrInvalidDirection, index, p.Direction, p.Amount.Minor)
	}
	return nil
}

// JournalEntry is the immutable header of a money movement, together with its
// posting legs. Once appended to a ledger it is never modified; corrections
// are posted as new reversing entries.
type JournalEntry struct {
	ID            string
	Kind          EntryKind
	CurrencyGroup string
	Description   string
	ReversalOf    string
	Postings      []Posting
	OccurredAt    time.Time
	CreatedAt     time.Time
	PostedAt      time.Time
}

func (e JournalEntry) clone() JournalEntry {
	out := e
	out.Postings = append([]Posting(nil), e.Postings...)
	return out
}

// PostingCount returns the number of legs in the entry.
func (e JournalEntry) PostingCount() int { return len(e.Postings) }

// BalanceByCurrency totals the entry's postings per currency. A valid entry
// sums to exactly zero for every currency present.
func (e JournalEntry) BalanceByCurrency() (map[Currency]int64, error) {
	totals := make(map[Currency]int64, len(e.Postings))
	for _, p := range e.Postings {
		sum, err := addMinor(totals[p.Wallet.Currency], p.Amount.Minor)
		if err != nil {
			return nil, err
		}
		totals[p.Wallet.Currency] = sum
	}
	return totals, nil
}

// ValidateEntry enforces the double-entry invariants for a candidate entry:
// a known kind, at least two well-formed legs, and every currency summing to
// exactly zero. Postings must already carry normalized direction and sequence
// values (see normalizePostings).
func ValidateEntry(kind EntryKind, postings []Posting) error {
	if !kind.Valid() {
		return fmt.Errorf("%w: %q", ErrInvalidEntryKind, kind)
	}
	if len(postings) < 2 {
		return fmt.Errorf("%w: got %d", ErrTooFewPostings, len(postings))
	}
	totals := make(map[Currency]int64, len(postings))
	for i, p := range postings {
		if err := p.validate(i); err != nil {
			return err
		}
		sum, err := addMinor(totals[p.Wallet.Currency], p.Amount.Minor)
		if err != nil {
			return err
		}
		totals[p.Wallet.Currency] = sum
	}
	currencies := make([]string, 0, len(totals))
	for c := range totals {
		currencies = append(currencies, string(c))
	}
	sort.Strings(currencies)
	for _, cs := range currencies {
		c := Currency(cs)
		if totals[c] != 0 {
			return fmt.Errorf("%w: currency %s sums to %d minor units", ErrUnbalancedEntry, c, totals[c])
		}
	}
	return nil
}

// normalizePostings returns a copy of in with engine-assigned sequences and
// derived directions, leaving validation to ValidateEntry.
func normalizePostings(in []Posting) []Posting {
	out := make([]Posting, len(in))
	for i, p := range in {
		p.Sequence = i
		if p.Direction == "" {
			p.Direction = directionFor(p.Amount.Minor)
		}
		out[i] = p
	}
	return out
}
