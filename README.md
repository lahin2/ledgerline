# Ledgerline

A distributed, multi-currency ledger and micro-payment gateway.

Ledgerline provides a correct-by-construction money movement core: every balance
change is recorded as a balanced, append-only journal entry, every mutating API
call is guarded by an idempotency key, and every transaction is scored for fraud
risk **before** it is allowed to touch the ledger.

**Status:** Days 1–4 complete (architecture/contracts, ledger engine + HTTP API, risk scorer, TypeScript SDK, and integration/CI coverage).

## Architecture

```
                 +------------------+        +-------------------+
  client -------->  API edge (Go)  +------->  Risk (Python)    |  score BEFORE write
 (SDK / HTTP)    |  ledgerd        |        |  FastAPI scorer   |
                 +---------+--------+        +---------+---------+
                           | allow / deny              | score, reasons
                           v                           v
                 +----------------------------------------------+
                 |            Ledger engine (Go)                |
                 |  double-entry journal, idempotency,          |
                 |  multi-currency wallets, FX-aware model      |
                 +----------------------+-----------------------+
                                        |
                            append-only in-memory ledger
```

### Core principles

1. **Double-entry, always balanced.** Every transaction is a journal entry made of postings whose debits and credits balance per currency. Corrections are made with reversing entries, not mutation.
2. **Idempotency before effects.** Mutating requests carry an `Idempotency-Key`. The engine records/replays results so retries do not double-post.
3. **Risk scoring before ledger writes.** Charges/transfers are scored first; only an allow decision proceeds to posting (the Go API supports a risk scorer via `LEDGERLINE_RISK_URL`).
4. **Multi-currency by construction.** Balances are tracked per `(account, currency)` wallet. The model includes FX-aware transfer fields.
5. **Append-only history.** Journal entries/postings are immutable.

## Repository layout

| Path | Language | Purpose |
| --- | --- | --- |
| `engine/` | Go | Ledger core (`ledger/`) and HTTP API server (`httpapi/`, `cmd/ledgerd`) |
| `risk/` | Python | Fraud scoring service (FastAPI) with rule/model scoring and training scripts |
| `sdk/` | TypeScript | Typed fetch-based client for the public HTTP contract |
| `proto/ledgerline/v1/` | Protobuf | Canonical service/message definitions (source of truth) |
| `api/openapi.yaml` | OpenAPI 3.1 | Public HTTP contract |
| `docs/` | Markdown | Architecture and schema design |
| `tests/integration/` | Node | End-to-end test that builds/starts `ledgerd` and exercises it via the SDK |

## Running services

Prerequisites: Go 1.22+, Python 3.11+, Node 20+.

### Go engine (`ledgerd`)

```powershell
cd engine
go run ./cmd/ledgerd
```

Environment:
- `LEDGERLINE_HTTP_ADDR` (default `:8080`)
- `LEDGERLINE_RISK_URL` (optional; when set, ledgerd calls `POST {url}/v1/risk/score` before writes)

### Python risk service

```powershell
cd risk
python -m venv .venv
. .venv/Scripts/activate
pip install -e ".[server,dev]"
python -m ledgerline_risk
# or: uvicorn ledgerline_risk.server:app --host 127.0.0.1 --port 8090
```

Optional: `LEDGERLINE_RISK_MODEL` points to a trained `.pt` model (falls back to rules when absent).

### TypeScript SDK

```powershell
cd sdk
npm install
npm run build
```

Use against a running engine:

```ts
import { LedgerlineClient } from "@ledgerline/sdk";
const client = new LedgerlineClient({ baseUrl: "http://localhost:8080" });
```

## Tests

```powershell
# Go engine
cd engine
go test ./...

# Python risk
cd risk
pytest -q

# TypeScript SDK
cd sdk
npm test

# End-to-end integration (builds/starts ledgerd, uses SDK; skips gracefully if Go is unavailable)
node --test tests/integration/ledgerd_sdk.test.mjs
```

## CI

GitHub Actions workflow: `.github/workflows/ci.yml` runs Go tests, Python tests, and Node (SDK build/tests + integration test).
