package ledger

import "errors"

var (
	// ErrInvalidCurrency is returned when a currency code is not a
	// well-formed ISO-4217 alphabetic code.
	ErrInvalidCurrency = errors.New("ledger: invalid currency code")
	// ErrCurrencyMismatch is returned when an operation mixes currencies.
	ErrCurrencyMismatch = errors.New("ledger: currency mismatch")
	// ErrAmountOverflow is returned when a minor-unit computation would
	// exceed the 64-bit representable range.
	ErrAmountOverflow = errors.New("ledger: amount overflow")
	// ErrInvalidAccountType is returned for an unknown account type.
	ErrInvalidAccountType = errors.New("ledger: invalid account type")
	// ErrInvalidOwnerType is returned for an unknown account owner type.
	ErrInvalidOwnerType = errors.New("ledger: invalid owner type")
	// ErrInvalidStatus is returned for an unknown lifecycle status.
	ErrInvalidStatus = errors.New("ledger: invalid status")
	// ErrInvalidEntryKind is returned for an unknown journal entry kind.
	ErrInvalidEntryKind = errors.New("ledger: invalid journal entry kind")
	// ErrTooFewPostings is returned when an entry has fewer than two legs.
	ErrTooFewPostings = errors.New("ledger: journal entry needs at least two postings")
	// ErrZeroAmount is returned when a posting carries no value.
	ErrZeroAmount = errors.New("ledger: posting amount must be non-zero")
	// ErrInvalidDirection is returned when a posting's direction label
	// disagrees with the sign of its amount.
	ErrInvalidDirection = errors.New("ledger: posting direction does not match amount sign")
	// ErrInvalidWallet is returned when a posting names no account.
	ErrInvalidWallet = errors.New("ledger: posting names no account")
	// ErrUnbalancedEntry is returned when an entry's postings do not sum to
	// zero for every currency.
	ErrUnbalancedEntry = errors.New("ledger: postings do not balance per currency")
)
