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
)
