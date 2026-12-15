/**
 * Ledgerline HTTP client.
 *
 * A typed fetch-based client for the Ledgerline public HTTP contract defined
 * in `api/openapi.yaml`. It covers charges, wallets, transfers and risk
 * scoring, with automatic retries (exponential backoff) on 5xx responses and
 * network errors, and `Idempotency-Key` headers on every mutating request.
 */

import type {
  Balance,
  Charge,
  CreateChargeRequest,
  CreateTransferRequest,
  CreateWalletRequest,
  ErrorBody,
  RefundChargeRequest,
  RiskScoreRequest,
  RiskScoreResponse,
  Transfer,
  TransferList,
  Wallet,
  WalletList,
} from "./types.js";
import {
  ConflictError,
  createLedgerlineError,
  LedgerlineApiError,
  LedgerlineError,
  NotFoundError,
  UnprocessableEntityError,
} from "./errors.js";

const DEFAULT_BASE_URL = "https://api.ledgerline.dev";
const DEFAULT_MAX_RETRIES = 3;
const INITIAL_BACKOFF_MS = 200;
const MAX_BACKOFF_MS = 10_000;

export type LedgerlineClientOptions = {
  /** Base URL of the Ledgerline API. Defaults to the production server. */
  baseUrl?: string;
  /** Bearer token used for the `Authorization` header. */
  token?: string;
  /** Fetch implementation to use (useful for testing). Defaults to global fetch. */
  fetch?: typeof fetch;
  /** Maximum number of retry attempts after the first try. Defaults to 3. */
  maxRetries?: number;
};

export type RequestOptions = {
  /**
   * Idempotency key for mutating requests. When omitted, a random key is
   * generated automatically so every POST carries an `Idempotency-Key` header.
   */
  idempotencyKey?: string;
};

/** A single page of results returned by a list endpoint. */
type PageMeta = {
  page_size?: number;
  page_token?: string;
};

function isRetryable(status: number): boolean {
  return status >= 500;
}

function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

/**
 * Exponential backoff delay in milliseconds for the given attempt index.
 * Capped at MAX_BACKOFF_MS.
 */
function backoffMs(attempt: number): number {
  return Math.min(INITIAL_BACKOFF_MS * 2 ** attempt, MAX_BACKOFF_MS);
}

/** Generate a random idempotency key (UUID v4 style) without external deps. */
function generateIdempotencyKey(): string {
  const hex = (): string =>
    Math.floor(Math.random() * 0xffff)
      .toString(16)
      .padStart(4, "0");
  return `${hex()}${hex()}-${hex()}-4${hex().slice(1)}-${
    (8 + Math.floor(Math.random() * 4)).toString(16)
  }${hex().slice(1)}-${hex()}${hex()}${hex()}`;
}

function buildUrl(baseUrl: string, path: string): string {
  return `${baseUrl.replace(/\/$/, "")}${path}`;
}

function queryString(params: Record<string, string | number | boolean | undefined | null>): string {
  const search = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === null) continue;
    search.append(key, String(value));
  }
  const serialized = search.toString();
  return serialized ? `?${serialized}` : "";
}

/**
 * Core request logic with retries.
 *
 * Retries on network errors (fetch rejection) and 5xx responses using
 * exponential backoff. 4xx responses are surfaced as typed errors immediately.
 */
async function request<T>(
  client: LedgerlineClient,
  path: string,
  init: RequestInit,
): Promise<T> {
  const url = buildUrl(client.baseUrl, path);
  const headers: Record<string, string> = {};
  if (init.headers) {
    for (const [key, value] of Object.entries(
      init.headers as Record<string, string>,
    )) {
      headers[key] = value;
    }
  }
  headers["Content-Type"] = "application/json";
  if (client.token) headers["Authorization"] = `Bearer ${client.token}`;

  let lastError: unknown;
  for (let attempt = 0; attempt <= client.maxRetries; attempt++) {
    try {
      const res = await client.fetch(url, { ...init, headers });
      if (!res.ok) {
        let body: ErrorBody = { code: "http_error", message: res.statusText };
        try {
          body = (await res.json()) as ErrorBody;
        } catch {
          // Non-JSON error body; fall back to the status text.
        }
        throw createLedgerlineError(res.status, body);
      }
      const contentType = res.headers.get("content-type") ?? "";
      if (!contentType.includes("application/json")) {
        return undefined as unknown as T;
      }
      return (await res.json()) as T;
    } catch (err) {
      if (err instanceof LedgerlineError && !isRetryable(err.status)) {
        throw err;
      }
      lastError = err;
      if (attempt < client.maxRetries) {
        await sleep(backoffMs(attempt));
      }
    }
  }
  throw lastError;
}

/** POST with an `Idempotency-Key` header (generated unless supplied). */
async function post<T>(
  client: LedgerlineClient,
  path: string,
  body: unknown,
  opts?: RequestOptions,
): Promise<T> {
  const idempotencyKey = opts?.idempotencyKey ?? generateIdempotencyKey();
  return request<T>(client, path, {
    method: "POST",
    headers: { "Idempotency-Key": idempotencyKey },
    body: JSON.stringify(body),
  });
}

async function get<T>(client: LedgerlineClient, path: string): Promise<T> {
  return request<T>(client, path, { method: "GET" });
}

/** ------------------------------------------------------------------ */
/** Charges                                                            */
/** ------------------------------------------------------------------ */

/** Typed access to the `/v1/charges` endpoints. */
export class ChargeApi {
  constructor(private readonly client: LedgerlineClient) {}

  /**
   * Create a charge.
   *
   * Evaluates risk and, on an `allow` decision, posts a balanced journal entry
   * crediting the destination wallet. Idempotent on `Idempotency-Key`.
   */
  async create(req: CreateChargeRequest, opts?: RequestOptions): Promise<Charge> {
    const body: Record<string, unknown> = {
      amount: req.amount,
      destination_wallet_id: req.destination_wallet_id,
      source_reference: req.source_reference,
    };
    if (req.description !== undefined) body.description = req.description;
    if (req.metadata !== undefined) body.metadata = req.metadata;
    return post<Charge>(this.client, "/v1/charges", body, opts);
  }

  /** Retrieve a charge by ID. */
  async get(chargeId: string): Promise<Charge> {
    return get<Charge>(
      this.client,
      `/v1/charges/${encodeURIComponent(chargeId)}`,
    );
  }

  /**
   * Refund a charge (full or partial).
   *
   * Omit `amount` in `req` for a full refund.
   */
  async refund(
    chargeId: string,
    req?: RefundChargeRequest,
    opts?: RequestOptions,
  ): Promise<Charge> {
    const body: Record<string, unknown> = {};
    if (req?.amount !== undefined) body.amount = req.amount;
    return post<Charge>(
      this.client,
      `/v1/charges/${encodeURIComponent(chargeId)}/refunds`,
      body,
      opts,
    );
  }
}

/** ------------------------------------------------------------------ */
/** Wallets                                                            */
/** ------------------------------------------------------------------ */

/** Typed access to the `/v1/wallets` endpoints. */
export class WalletApi {
  constructor(private readonly client: LedgerlineClient) {}

  /** Create a wallet for an account and currency. */
  async create(req: CreateWalletRequest, opts?: RequestOptions): Promise<Wallet> {
    return post<Wallet>(this.client, "/v1/wallets", req, opts);
  }

  /**
   * List wallets for an account.
   *
   * @param account_id - Account UUID (required).
   * @param params - Optional pagination: `page_size` (1-200, default 50) and
   * `page_token`.
   */
  async list(
    accountId: string,
    params?: PageMeta,
  ): Promise<WalletList> {
    return get<WalletList>(
      this.client,
      `/v1/wallets${queryString({ account_id: accountId, ...params })}`,
    );
  }

  /** Retrieve a wallet by ID. */
  async get(walletId: string): Promise<Wallet> {
    return get<Wallet>(
      this.client,
      `/v1/wallets/${encodeURIComponent(walletId)}`,
    );
  }

  /** Retrieve the balance of a wallet. */
  async getBalance(walletId: string): Promise<Balance> {
    return get<Balance>(
      this.client,
      `/v1/wallets/${encodeURIComponent(walletId)}/balance`,
    );
  }
}

/** ------------------------------------------------------------------ */
/** Transfers                                                          */
/** ------------------------------------------------------------------ */

/** Typed access to the `/v1/transfers` endpoints. */
export class TransferApi {
  constructor(private readonly client: LedgerlineClient) {}

  /**
   * Create a transfer between wallets.
   *
   * When currencies differ, the transfer is atomic, records the exact FX rate,
   * and balances per currency.
   */
  async create(req: CreateTransferRequest, opts?: RequestOptions): Promise<Transfer> {
    const body: Record<string, unknown> = {
      source_wallet_id: req.source_wallet_id,
      destination_wallet_id: req.destination_wallet_id,
      amount: req.amount,
    };
    if (req.description !== undefined) body.description = req.description;
    if (req.fx_rate_id !== undefined) body.fx_rate_id = req.fx_rate_id;
    if (req.metadata !== undefined) body.metadata = req.metadata;
    return post<Transfer>(this.client, "/v1/transfers", body, opts);
  }

  /**
   * List transfers for a wallet.
   *
   * @param wallet_id - Wallet UUID (required).
   * @param params - Optional pagination: `page_size` (1-200, default 50) and
   * `page_token`.
   */
  async list(walletId: string, params?: PageMeta): Promise<TransferList> {
    return get<TransferList>(
      this.client,
      `/v1/transfers${queryString({ wallet_id: walletId, ...params })}`,
    );
  }

  /** Retrieve a transfer by ID. */
  async get(transferId: string): Promise<Transfer> {
    return get<Transfer>(
      this.client,
      `/v1/transfers/${encodeURIComponent(transferId)}`,
    );
  }
}

/** ------------------------------------------------------------------ */
/** Risk score                                                         */
/** ------------------------------------------------------------------ */

/**
 * Typed access to the risk scoring endpoint (`POST /v1/risk/score`).
 *
 * Note: this endpoint is served by the Ledgerline risk service (separate from
 * the API surface in `api/openapi.yaml`). Point the client `baseUrl` at the
 * risk service host when using this method.
 */
export class RiskApi {
  constructor(private readonly client: LedgerlineClient) {}

  /**
   * Score a transaction for fraud risk before a ledger write.
   *
   * Returns a score between 0 and 1, a decision (`allow` / `review` / `deny`),
   * and reason codes.
   */
  async score(req: RiskScoreRequest): Promise<RiskScoreResponse> {
    return post<RiskScoreResponse>(this.client, "/v1/risk/score", req);
  }
}

/** ------------------------------------------------------------------ */
/** LedgerlineClient                                                   */
/** ------------------------------------------------------------------ */

/**
 * Typed Ledgerline client wrapping the public HTTP contract.
 *
 * @example
 * ```ts
 * import { LedgerlineClient } from "@ledgerline/sdk";
 *
 * const client = new LedgerlineClient({
 *   baseUrl: "http://localhost:8080",
 *   token: "<JWT>",
 * });
 *
 * const charge = await client.charges.create({
 *   amount: { amount_minor: 10000, currency: "USD" },
 *   destination_wallet_id: "<wallet-id>",
 *   source_reference: "src_123",
 * });
 * ```
 */
export class LedgerlineClient {
  public readonly charges: ChargeApi;
  public readonly wallets: WalletApi;
  public readonly transfers: TransferApi;
  public readonly risk: RiskApi;

  public readonly baseUrl: string;
  public readonly token: string | undefined;
  public readonly fetch: typeof fetch;
  public readonly maxRetries: number;

  constructor(options: LedgerlineClientOptions = {}) {
    this.baseUrl = (options.baseUrl ?? DEFAULT_BASE_URL).replace(/\/$/, "");
    this.token = options.token;
    this.fetch = options.fetch ?? fetch;
    this.maxRetries = options.maxRetries ?? DEFAULT_MAX_RETRIES;

    this.charges = new ChargeApi(this);
    this.wallets = new WalletApi(this);
    this.transfers = new TransferApi(this);
    this.risk = new RiskApi(this);
  }
}
