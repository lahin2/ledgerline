# Ledgerline

A distributed, multi-currency ledger and micro-payment gateway.

Ledgerline provides a correct-by-construction money movement core: every balance
change is recorded as a balanced, append-only journal entry, every mutating API
call is guarded by an idempotency key, and every transaction is scored for fraud
risk **before** it is allowed to touch the ledger.

> **Status: Day 1 — architecture and scaffolding.** This repository currently
> contains the interface contracts (protobuf + OpenAPI), the documented data
> model, and empty project skeletons. Ledger logic is intentionally not
> implemented yet.

## Repository layout

| Path                     | Language          | Purpose                                                        |
| ------------------------ | ----------------- | -------------------------------------------------------------- |
| `engine/`                | Go                | Ledger + API engine: double-entry core, gRPC/REST surface       |
| `risk/`                  | Python (PyTorch)  | Fraud scoring service, called synchronously before ledger writes |
| `sdk/`                   | TypeScript        | Client SDK generated around the OpenAPI/gRPC contracts          |
| `proto/ledgerline/v1/`   | Protobuf          | Canonical service and message definitions (source of truth)     |
| `api/`                   | OpenAPI 3.1       | Public HTTP contract for `/v1/charges`, `/v1/wallets`, `/v1/transfers` |
| `docs/`                  | Markdown          | Architecture and schema design                                  |

## Architecture at a glance

```
                 ┌────────────┐        ┌──────────────┐
  client ──────▶ │  API edge  │ ─────▶ │  Risk (Py)   │  score BEFORE write
 (SDK / HTTP)    │  (Go)      │        │  scorer      │
                 └─────┬──────┘        └──────┬───────┘
                       │ allow / deny         │ score, reasons
                       ▼                      │
                 ┌─────────────────────────────────────┐
                 │           Ledger engine (Go)         │
                 │  double-entry journal, idempotency,  │
                 │  multi-currency postings, FX rates   │
                 └───────────────┬─────────────────────┘
                                 ▼
                      append-only ledger store
```

### Core principles

1. **Double-entry, always balanced.** Every transaction is a *journal entry*
   made of two or more *postings*. The sum of debits equals the sum of credits
   per currency. Money is never created or destroyed; accounts only move from
   one state to another.
2. **Idempotency before effects.** Every mutating request carries an
   `Idempotency-Key`. The engine records the key and the resulting response in
   an *idempotency record* inside the same transaction as the journal write, so
   retries return the original result instead of double-posting.
3. **Risk scoring before ledger writes.** A charge/transfer is submitted to the
   PyTorch scorer first. Only an `allow` decision may proceed to the ledger; the
   decision and feature snapshot are persisted for audit and replay.
4. **Multi-currency by construction.** Balances are tracked per
   `(account, currency)` wallet. Cross-currency transfers are atomic and record
   the exact FX rate, source of rate, and both legs of the conversion.
5. **Append-only history.** Journals and postings are immutable. Corrections are
   made with *reversing entries*, never by mutating history.

## Contracts as the source of truth

- `proto/ledgerline/v1/*.proto` defines the internal gRPC surface and the shared
  message types.
- `api/openapi.yaml` defines the public HTTP surface (`/v1/charges`,
  `/v1/wallets`, `/v1/transfers`).
- `docs/architecture.md` defines the persistent schema: accounts, wallets,
  journal entries, postings, idempotency records, and FX rates.

## Getting started

Prerequisites: Go 1.22+, Python 3.11+, Node 20+.

```bash
# Go engine
cd engine && go run ./cmd/ledgerd

# Python risk service
cd risk && pip install -e ".[dev]"

# TypeScript SDK
cd sdk && npm install && npm run build
```

See `docs/architecture.md` for the data model and `api/openapi.yaml` for the
HTTP contract.
