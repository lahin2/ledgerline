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
	// ErrInvalidIdempotencyKey is returned when a scope or key is empty.
	ErrInvalidIdempotencyKey = errors.New("ledger: invalid idempotency key")
	// ErrUnknownIdempotencyRecord is returned when finalizing a key that was
	// never reserved.
	ErrUnknownIdempotencyRecord = errors.New("ledger: unknown idempotency record")
	// ErrInvalidIdempotencyState is returned on an illegal record transition.
	ErrInvalidIdempotencyState = errors.New("ledger: invalid idempotency state")
	// ErrIdempotencyKeyReuse is returned when a key is reused with a
	// different request payload.
	ErrIdempotencyKeyReuse = errors.New("ledger: idempotency key reused with a different request")
	// ErrIdempotencyInFlight is returned when an identical request is still
	// executing under the same key.
	ErrIdempotencyInFlight = errors.New("ledger: request with this idempotency key is in flight")
	// ErrUnknownAccount is returned when a posting or request references an
	// account that was never registered.
	ErrUnknownAccount = errors.New("ledger: unknown account")
	// ErrDuplicateAccount is returned when creating an account whose ID is
	// already registered.
	ErrDuplicateAccount = errors.New("ledger: account already exists")
	// ErrAccountNotActive is returned when posting against a frozen or
	// closed account.
	ErrAccountNotActive = errors.New("ledger: account is not active")
	// ErrInsufficientFunds is returned when an entry would push a wallet of
	// a no-overdraft account below zero.
	ErrInsufficientFunds = errors.New("ledger: insufficient funds")
	// ErrUnknownEntry is returned when a journal entry ID is not in the
	// ledger.
	ErrUnknownEntry = errors.New("ledger: unknown journal entry")
	// ErrEntryAlreadyReversed is returned when reversing an entry that a
	// reversing entry already corrects.
	ErrEntryAlreadyReversed = errors.New("ledger: journal entry already reversed")
	// ErrCannotReverseReversal is returned when reversing a reversing entry.
	ErrCannotReverseReversal = errors.New("ledger: reversing entry cannot itself be reversed")
)
