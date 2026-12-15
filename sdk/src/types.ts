/**
 * Ledgerline TypeScript SDK types.
 *
 * These types mirror the schemas defined in `api/openapi.yaml` (OpenAPI 3.1)
 * plus the risk scoring request/response contract exposed by the Ledgerline
 * risk service (`POST /v1/risk/score`).
 */

export type Money = {
  /** Amount in the currency's minor unit (e.g. cents). */
  amount_minor: number;
  /** ISO-4217 code or registered asset code. */
  currency: string;
};

export type CreateChargeRequest = {
  amount: Money;
  destination_wallet_id: string;
  /** Opaque reference to an external payment source. */
  source_reference: string;
  description?: string;
  metadata?: Record<string, string>;
};

export type RefundChargeRequest = {
  amount?: Money;
};

export type CreateWalletRequest = {
  account_id: string;
  currency: string;
};

export type CreateTransferRequest = {
  source_wallet_id: string;
  destination_wallet_id: string;
  amount: Money;
  description?: string;
  /** Optional client-supplied rate; otherwise quoted at execution. */
  fx_rate_id?: string;
  metadata?: Record<string, string>;
};

export type Charge = {
  id: string;
  idempotency_key?: string;
  amount: Money;
  destination_wallet_id: string;
  source_reference?: string;
  status: "pending" | "succeeded" | "failed" | "review" | "refunded";
  journal_entry_id?: string;
  risk_decision_id?: string;
  created_at: string;
};

export type Wallet = {
  id: string;
  account_id: string;
  currency: string;
  status: "active" | "frozen" | "closed";
  balance_minor: number;
  hold_minor?: number;
  available_minor?: number;
  version?: number;
  created_at?: string;
  updated_at?: string;
};

export type Balance = {
  balance: Money;
  hold: Money;
  available: Money;
};

export type FxRate = {
  id?: string;
  base_currency: string;
  quote_currency: string;
  rate_num: number;
  rate_den: number;
  provider?: string;
  as_of?: string;
  expires_at?: string;
};

export type Transfer = {
  id: string;
  idempotency_key?: string;
  source_wallet_id: string;
  destination_wallet_id: string;
  source_amount: Money;
  destination_amount?: Money;
  fx_rate?: FxRate;
  status: "pending" | "succeeded" | "failed" | "review" | "reversed";
  journal_entry_id?: string;
  risk_decision_id?: string;
  description?: string;
  created_at: string;
};

export type WalletList = {
  data: Wallet[];
  next_page_token?: string;
};

export type TransferList = {
  data: Transfer[];
  next_page_token?: string;
};

export type ErrorBody = {
  /** Stable machine-readable error code. */
  code: string;
  message: string;
  trace_id?: string;
  details?: Record<string, unknown>;
};

/**
 * Risk scoring request mirroring the charge/transfer contract fields, as
 * accepted by the risk service `POST /v1/risk/score` endpoint.
 */
export type RiskScoreRequest = {
  amount?: Money;
  account_id?: string;
  source_wallet_id?: string;
  destination_wallet_id?: string;
  source_reference?: string;
  metadata?: Record<string, string>;
};

export type RiskScoreDecision = "allow" | "review" | "deny";

export type RiskScoreResponse = {
  /** Fraud score between 0 and 1. */
  score: number;
  decision: RiskScoreDecision;
  reasons: string[];
  model_version: string;
  latency_ms: number;
};
