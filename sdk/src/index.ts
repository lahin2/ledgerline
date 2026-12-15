/**
 * Ledgerline TypeScript SDK.
 *
 * Typed client for the Ledgerline multi-currency ledger and payment gateway,
 * matching the public HTTP contract in `api/openapi.yaml`.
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

export * from "./errors.js";
export * from "./types.js";
export * from "./client.js";

export const VERSION = "0.1.0-dev.0";
