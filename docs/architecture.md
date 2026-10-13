# Ledgerline Architecture

This document is the design of record for the Day 1 interfaces and the persistent
schema. It is intentionally implementation-agnostic: the Go engine will realize
it, but the invariants defined here are the contract.

## 1. Design goals

- **Correctness over convenience.** The ledger is the system of record for
  money. It must be provably balanced and recoverable.
- **Exactly-once effects.** Network retries must never double-move money.
- **Fraud evaluation before commitment.** No journal entry is written until the
  risk service has returned a decision.
- **Multi-currency without loss.** Currency conversion is explicit, atomic, and
  auditable.
- **Append-only.** Nothing is updated in place except lifecycle status columns on
  records that are explicitly mutable (e.g. idempotency in-flight state).

## 2. Money representation

- Amounts are **minor units** (e.g. cents) stored as a 64-bit integer
  (`amount_minor`). There is no floating point anywhere in the money path.
- Each amount is paired with an ISO-4217 `currency` code (3 uppercase letters),
  or a registered crypto asset code where applicable.
- The smallest unit per currency is captured in the `currencies` table
  (`minor_unit`), enabling formatting and validation.
- Signs: **debit = negative**, **credit = positive** in postings. The engine
  defines which accounts are debit-normal vs credit-normal per account type.

## 3. Entity relationship overview

```
accounts 1───* wallets
accounts 1───* journal_entries (as owner/subject, optional)
wallets  1───* postings
journal_entries 1───* postings
journal_entries 1───0..1 idempotency_records (via request key)
fx_rates (reference data, rate lookups)
```

A **journal entry** is the transaction header. Its **postings** are the legs.
A **wallet** is the unit of balance (account × currency). Balance is derived
from postings, never stored as an independent source of truth (cached
materializations are allowed but must be reproducible).

## 4. Schema

### 4.1 `accounts`

The legal/ownership container for wallets. An account belongs to a customer,
merchant, or the platform's own internal accounts.

| Column          | Type          | Notes                                                        |
| --------------- | ------------- | ------------------------------------------------------------ |
| `id`            | UUID (PK)     | Stable account identifier.                                   |
| `type`          | enum          | `asset`, `liability`, `equity`, `revenue`, `expense`.        |
| `owner_type`    | enum          | `customer`, `merchant`, `platform`, `external`.              |
| `owner_id`      | text          | External owner reference.                                    |
| `normal_balance`| enum          | `debit` or `credit`; derived from `type` but stored for audit.|
| `status`        | enum          | `active`, `frozen`, `closed`.                                |
| `metadata`      | JSONB         | Free-form, non-authoritative.                                |
| `created_at`    | timestamptz   |                                                              |
| `updated_at`    | timestamptz   |                                                              |

Internal platform accounts (e.g. `platform:fx`, `platform:fees`,
`platform:settlement`) are seeded rows of `type=equity|revenue|expense` and are
addressable by a reserved `owner_type='platform'`.

### 4.2 `wallets`

The unit of balance: one row per `(account, currency)`.

| Column           | Type        | Notes                                            |
| ---------------- | ----------- | ------------------------------------------------ |
| `id`             | UUID (PK)   |                                                  |
| `account_id`     | UUID (FK)   | → `accounts.id`                                  |
| `currency`       | char(3)+    | ISO-4217 or registered asset code.               |
| `status`         | enum        | `active`, `frozen`, `closed`.                    |
| `balance_minor`  | bigint      | Materialized balance (must equal Σ postings).    |
| `hold_minor`     | bigint      | Funds reserved by pending authorizations.        |
| `version`        | bigint      | Optimistic concurrency / sequence guard.         |
| `created_at`     | timestamptz |                                                  |
| `updated_at`     | timestamptz |                                                  |

Constraints:
- `UNIQUE (account_id, currency)`.
- `balance_minor = Σ(posting.amount_minor)` for the wallet — enforced by
  reconciler and by the write path within a transaction.
- `available_minor = balance_minor - hold_minor`.

### 4.3 `journal_entries`

The immutable transaction header. One row per money movement event.

| Column            | Type        | Notes                                                       |
| ----------------- | ----------- | ----------------------------------------------------------- |
| `id`              | UUID (PK)   |                                                             |
| `kind`            | enum        | `charge`, `transfer`, `payout`, `refund`, `fx`, `adjustment`|
| `status`          | enum        | `pending`, `posted`, `reversed`, `failed`.                  |
| `currency_group`  | text        | Logical grouping for a multi-currency entry (see §5).       |
| `description`     | text        | Human-readable memo.                                        |
| `risk_decision_id`| UUID (FK)   | → risk decision record; required before `posted`.           |
| `idempotency_id`  | UUID (FK)   | → `idempotency_records.id` (optional until posted).         |
| `reversal_of`     | UUID (FK)   | Self-reference for reversing entries.                       |
| `occurred_at`     | timestamptz | Business time of the event.                                 |
| `created_at`      | timestamptz | System time.                                                |
| `posted_at`       | timestamptz | Set once and never changed.                                 |

Rules:
- A `journal_entry` may not become `posted` unless (a) its postings balance per
  currency and (b) `risk_decision_id` references an `allow` decision.
- Once `posted`, the row is immutable except for transition to `reversed`
  (which is accompanied by a new reversing entry).
- Deletion is forbidden at the storage layer (revoke `DELETE`).

### 4.4 `postings`

The debit/credit legs. Immutable.

| Column            | Type        | Notes                                                     |
| ----------------- | ----------- | --------------------------------------------------------- |
| `id`              | UUID (PK)   |                                                           |
| `journal_entry_id`| UUID (FK)   | → `journal_entries.id`                                    |
| `wallet_id`       | UUID (FK)   | → `wallets.id`                                            |
| `account_id`      | UUID (FK)   | Denormalized from wallet for fast account reporting.      |
| `currency`        | char(3)+    | Must equal the wallet's currency.                         |
| `amount_minor`    | bigint      | Signed; debit negative, credit positive.                  |
| `direction`       | enum        | `debit` / `credit` (redundant with sign, kept for clarity)|
| `fx_rate_id`      | UUID (FK)   | → `fx_rates.id` when this leg crosses currencies.         |
| `sequence`        | int         | Ordering within the entry (stable, engine-assigned).      |
| `created_at`      | timestamptz |                                                           |

Constraints:
- `UNIQUE (journal_entry_id, sequence)`.
- `CHECK (sign(amount_minor) = CASE direction WHEN 'credit' THEN 1 ELSE -1 END)`.
- Balance invariant (checked at commit): for each `(journal_entry_id,
  currency)`, `Σ amount_minor = 0`.

### 4.5 `idempotency_records`

Guards every mutating HTTP/gRPC call.

| Column            | Type        | Notes                                                       |
| ----------------- | ----------- | ----------------------------------------------------------- |
| `id`              | UUID (PK)   |                                                             |
| `key`             | text        | Client-supplied `Idempotency-Key`.                          |
| `request_hash`    | bytea       | Hash of method+path+canonical body; detects key reuse.      |
| `scope`           | text        | Namespace, e.g. `account:{id}` to bound key uniqueness.     |
| `state`           | enum        | `in_flight`, `succeeded`, `failed`.                         |
| `response_status` | int         | Stored HTTP status of the original response.                |
| `response_body`   | JSONB       | Stored original response for replay.                        |
| `journal_entry_id`| UUID (FK)   | Set when the call produced a journal entry.                 |
| `locked_until`    | timestamptz | Lease expiry for `in_flight` to allow crash recovery.       |
| `created_at`      | timestamptz |                                                             |
| `expires_at`      | timestamptz | Retention window (e.g. 24h–30d).                            |

Rules:
- `UNIQUE (scope, key)`.
- On replay: if `request_hash` matches and state is `succeeded`, return the
  stored response. If the hash differs, return `409 Conflict`
  (`idempotency_key_reuse`).
- If state is `in_flight` and `locked_until` is in the past, the call may be
  retried by the engine; otherwise return `409` with retry guidance.
- The idempotency record is written **in the same database transaction** as the
  journal entry and postings, so the guarantee survives crashes.

### 4.6 `fx_rates`

Reference data for currency conversion. Sourced from configured providers and
snapshotted per transaction.

| Column            | Type         | Notes                                                     |
| ----------------- | ------------ | --------------------------------------------------------- |
| `id`              | UUID (PK)    |                                                           |
| `base_currency`   | char(3)+     |                                                           |
| `quote_currency`  | char(3)+     |                                                           |
| `rate_num`        | bigint       | Numerator of the rational rate (exact, no floats).        |
| `rate_den`        | bigint       | Denominator; `rate = rate_num / rate_den`.                |
| `provider`        | text         | e.g. `ecb`, `openexchange`, `internal`.                   |
| `as_of`           | timestamptz  | Provider timestamp the rate is valid for.                 |
| `fetched_at`      | timestamptz  | When Ledgerline ingested it.                              |
| `expires_at`      | timestamptz  | Staleness bound; expired rates are rejected.              |

Rules:
- Rates are stored as exact rationals to avoid binary floating point.
- A posting that converts currency references the exact `fx_rate_id` used, so
  reconciliation is deterministic even after the rate table changes.
- Lookup picks the most recent non-expired rate for a pair; a missing or stale
  rate fails the transaction rather than guessing.

### 4.7 `risk_decisions` (referenced by journal entries)

Persisted output of the Python scorer, written before the ledger entry.

| Column          | Type        | Notes                                              |
| --------------- | ----------- | -------------------------------------------------- |
| `id`            | UUID (PK)   |                                                    |
| `subject_type`  | enum        | `charge`, `transfer`, `payout`.                    |
| `subject_ref`   | text        | Client idempotency key or request id.              |
| `score`         | numeric     | 0..1 probability of fraud.                         |
| `decision`      | enum        | `allow`, `review`, `deny`.                         |
| `model_version` | text        | Exact scorer version for reproducibility.          |
| `features`      | JSONB       | Feature snapshot fed to the model.                 |
| `latency_ms`    | int         | Scorer latency for SLO tracking.                   |
| `created_at`    | timestamptz |                                                    |

Only `decision = allow` permits a journal entry to post.

## 5. Multi-currency semantics

- Within a single currency, an entry's postings must sum to zero (§4.4).
- Across currencies, an entry is balanced **per currency**, with the conversion
  itself represented as explicit legs against platform FX accounts. Example:
  a USD→EUR transfer of 100 USD at rate `r` produces:
  - `-10000` USD debit on source wallet
  - `+10000` USD credit on `platform:fx` (USD)
  - `-(10000*r)` EUR debit on `platform:fx` (EUR)
  - `+...` EUR credit on destination wallet
- Every cross-currency entry stores the `fx_rate_id` on the conversion legs and
  groups its legs with a shared `currency_group`.

## 6. Request lifecycle (charge/transfer)

1. **Authenticate & validate** the request at the API edge.
2. **Idempotency check.** Look up `(scope, key)`. On hit, replay or reject per
   §4.5. Otherwise reserve an `in_flight` record.
3. **Risk scoring.** Call the Python scorer with a feature snapshot; persist a
   `risk_decisions` row. `deny`/`review` short-circuits with no ledger write.
4. **Ledger write (single DB transaction).** Insert `journal_entry`, its
   `postings`, update wallet materialized balances (guarded by `version`), and
   finalize the `idempotency_record` with the response. Commit atomically.
5. **Respond**, replaying the stored response for any future retry with the same
   key.

Crash between steps is safe: an `in_flight` idempotency record with an expired
`locked_until` may be retried; a committed transaction is always replayable.

## 7. Invariants (checked continuously)

- **Balance:** for every journal entry and currency, `Σ postings = 0`.
- **Wallet reconciliation:** `wallet.balance_minor = Σ` its postings.
- **Immutability:** posted entries and postings are never updated or deleted.
- **Exactly-once:** every mutating operation maps to at most one journal entry
  per `(scope, key)`.
- **Risk gate:** every `posted` journal entry references an `allow` decision.
- **No lost FX:** every cross-currency conversion references a non-expired,
  exact `fx_rate_id`.

## 8. Non-goals for Day 1

- Ledger write path, storage engine, and concurrency control (later).
- Scorer model and training pipeline (later).
- SDK business logic and codegen wiring (later).
