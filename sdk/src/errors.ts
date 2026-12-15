/**
 * Typed errors returned by the Ledgerline client.
 *
 * Every error carries the HTTP status, the stable machine-readable error
 * `code` from the response body, and the raw body for inspection.
 */

import type { ErrorBody } from "./types.js";

export class LedgerlineError extends Error {
  readonly status: number;
  readonly code: string;
  readonly traceId: string | undefined;
  readonly details: Record<string, unknown> | undefined;
  readonly body: ErrorBody;

  constructor(message: string, status: number, body: ErrorBody) {
    super(message);
    this.name = "LedgerlineError";
    this.status = status;
    this.body = body;
    this.code = body.code;
    this.traceId = body.trace_id;
    this.details = body.details;
  }
}

export class BadRequestError extends LedgerlineError {
  constructor(message: string, status: number, body: ErrorBody) {
    super(message, status, body);
    this.name = "BadRequestError";
  }
}

export class UnauthorizedError extends LedgerlineError {
  constructor(message: string, status: number, body: ErrorBody) {
    super(message, status, body);
    this.name = "UnauthorizedError";
  }
}

export class NotFoundError extends LedgerlineError {
  constructor(message: string, status: number, body: ErrorBody) {
    super(message, status, body);
    this.name = "NotFoundError";
  }
}

export class ConflictError extends LedgerlineError {
  constructor(message: string, status: number, body: ErrorBody) {
    super(message, status, body);
    this.name = "ConflictError";
  }
}

export class UnprocessableEntityError extends LedgerlineError {
  constructor(message: string, status: number, body: ErrorBody) {
    super(message, status, body);
    this.name = "UnprocessableEntityError";
  }
}

export class LedgerlineApiError extends LedgerlineError {
  constructor(message: string, status: number, body: ErrorBody) {
    super(message, status, body);
    this.name = "LedgerlineApiError";
  }
}

/**
 * Map an HTTP response to the matching typed error class.
 *
 * Client errors (4xx) are not retried; server errors (5xx) are.
 */
export function createLedgerlineError(status: number, body: ErrorBody): LedgerlineError {
  const message = body.message || `HTTP ${status}`;
  switch (status) {
    case 400:
      return new BadRequestError(message, status, body);
    case 401:
      return new UnauthorizedError(message, status, body);
    case 404:
      return new NotFoundError(message, status, body);
    case 409:
      return new ConflictError(message, status, body);
    case 422:
      return new UnprocessableEntityError(message, status, body);
    default:
      return new LedgerlineApiError(message, status, body);
  }
}
