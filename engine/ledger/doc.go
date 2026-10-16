// Package ledger implements Ledgerline's double-entry micro-ledger engine.
//
// Money is represented as signed 64-bit integer minor units paired with an
// ISO-4217 currency code; no floating point value ever enters the money path.
// A journal entry is the immutable header of a money movement and its postings
// are the debit (negative) and credit (positive) legs. Every entry must balance
// to zero per currency before it is accepted, and accepted entries are appended
// to a history that is never rewritten; corrections are made by posting
// reversing entries.
//
// Ledger is safe for concurrent use: validation, overdraft checks, balance
// updates, and idempotency bookkeeping all happen atomically under the ledger's
// write lock, so concurrent spenders can neither observe nor create an
// inconsistent balance.
package ledger
