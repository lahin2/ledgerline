# `@ledgerline/sdk`

TypeScript client SDK for the [Ledgerline](https://github.com/lahin2/ledgerline)
multi-currency ledger and micro-payment gateway. It is a typed, fetch-based
HTTP client matching the public contract in `api/openapi.yaml` (charges,
wallets, transfers) plus the risk scoring endpoint exposed by the Ledgerline
risk service.

> **Status: implemented.** The SDK wraps the OpenAPI surface (`/v1/charges`,
> `/v1/wallets`, `/v1/transfers`) and the risk scorer (`POST /v1/risk/score`).

## Install

The SDK is a private workspace package (`@ledgerline/sdk`). From the repo root:

```bash
cd sdk && npm install
```

## Usage

```ts
import { LedgerlineClient, UnprocessableEntityError } from "@ledgerline/sdk";

const client = new LedgerlineClient({
  baseUrl: "http://localhost:8080", // or https://api.ledgerline.dev
  token: "<JWT>",
});

// Create a charge (risk-scored before the ledger write).
const charge = await client.charges.create({
  amount: { amount_minor: 10000, currency: "USD" },
  destination_wallet_id: "w_1",
  source_reference: "src_123",
});

// Idempotency: every mutating request carries an `Idempotency-Key`. Supply
// your own, or a random one is generated automatically.
const charge2 = await client.charges.create(
  { ... },
  { idempotencyKey: "my-unique-key" },
);

// Typed errors for 4xx responses.
try {
  await client.charges.create({ ... });
} catch (err) {
  if (err instanceof UnprocessableEntityError) {
    // 422: denied risk decision or insufficient funds.
    console.error(err.code, err.message, err.traceId);
  }
}
```

## API

### `new LedgerlineClient(options?)`

| Option        | Description                                                      |
| ------------- | ---------------------------------------------------------------- |
| `baseUrl`     | API base URL. Defaults to `https://api.ledgerline.dev`.          |
| `token`       | Bearer token sent as `Authorization: Bearer <token>`.            |
| `fetch`       | Custom fetch implementation (useful in tests). Defaults to fetch.|
| `maxRetries`  | Max retry attempts after the first try. Defaults to 3.           |

The client exposes four namespaces: `charges`, `wallets`, `transfers`, `risk`.

### `client.charges`

- `create(request, options?)` → `Promise<Charge>` — `POST /v1/charges`
- `get(chargeId)` → `Promise<Charge>` — `GET /v1/charges/{charge_id}`
- `refund(chargeId, request?, options?)` → `Promise<Charge>` — `POST /v1/charges/{charge_id}/refunds`

### `client.wallets`

- `create(request, options?)` → `Promise<Wallet>` — `POST /v1/wallets`
- `list(accountId, params?)` → `Promise<WalletList>` — `GET /v1/wallets`
- `get(walletId)` → `Promise<Wallet>` — `GET /v1/wallets/{wallet_id}`
- `getBalance(walletId)` → `Promise<Balance>` — `GET /v1/wallets/{wallet_id}/balance`

### `client.transfers`

- `create(request, options?)` → `Promise<Transfer>` — `POST /v1/transfers`
- `list(walletId, params?)` → `Promise<TransferList>` — `GET /v1/transfers`
- `get(transferId)` → `Promise<Transfer>` — `GET /v1/transfers/{transfer_id}`

### `client.risk`

- `score(request)` → `Promise<RiskScoreResponse>` — `POST /v1/risk/score`

> Note: `/v1/risk/score` is served by the Ledgerline risk service, which runs
> separately from the API engine. Point `baseUrl` at the risk service host
> (default `127.0.0.1:8090`) when using this method.

### `options?` (Idempotency-Key)

Every mutating request (`POST`) sends an `Idempotency-Key` header. Pass
`{ idempotencyKey: "..." }` to supply your own; otherwise a random key is
generated. Reusing a key with the same body replays the original response;
reusing it with a different body returns `409`.

## Retries

Network errors and `5xx` responses are retried with exponential backoff
(200 ms, 400 ms, 800 ms …, capped at 10 s). `4xx` responses are not retried
and surface as typed errors.

## Typed errors

All errors extend `LedgerlineError` and carry `status`, `code`,
`traceId`, `details`, and the raw `body`:

- `BadRequestError` (400)
- `UnauthorizedError` (401)
- `NotFoundError` (404)
- `ConflictError` (409)
- `UnprocessableEntityError` (422)
- `LedgerlineApiError` (everything else)

## Types

All request/response types from `api/openapi.yaml` are exported:
`Money`, `CreateChargeRequest`, `Charge`, `CreateWalletRequest`, `Wallet`,
`Balance`, `CreateTransferRequest`, `Transfer`, `WalletList`,
`TransferList`, `ErrorBody`, plus `RiskScoreRequest` and
`RiskScoreResponse` for the risk scorer.

## Develop

```bash
cd sdk
npm install        # install dependencies
npm run build      # compile TypeScript to dist/
npm run typecheck  # typecheck without emitting
npm test           # run vitest suite
```

Tests live in `src/__tests__/` and mock `fetch` to exercise success, error
mapping, retry/backoff, and idempotency behavior without a live server.

## Repository

This SDK is part of the Ledgerline monorepo:

| Path | Purpose |
| ---- | ------- |
| `engine/` | Go ledger + API engine |
| `risk/` | Python (PyTorch) fraud scoring service |
| `sdk/` | This TypeScript SDK |
| `api/openapi.yaml` | Public HTTP contract (source of truth for this SDK) |
| `proto/` | Canonical protobuf service definitions |
