import { describe, expect, it, vi, beforeEach, afterEach } from "vitest";
import type {
  Charge,
  CreateChargeRequest,
  CreateTransferRequest,
  CreateWalletRequest,
  RefundChargeRequest,
  RiskScoreRequest,
  Wallet,
} from "../types.js";
import type { LedgerlineClientOptions } from "../client.js";
import {
  BadRequestError,
  ConflictError,
  LedgerlineApiError,
  LedgerlineClient,
  NotFoundError,
  UnprocessableEntityError,
} from "../index.js";

const BASE_URL = "http://localhost:8080";

const chargeBody: Charge = {
  id: "c_1",
  amount: { amount_minor: 10000, currency: "USD" },
  destination_wallet_id: "w_dest",
  source_reference: "src_123",
  status: "succeeded",
  created_at: "2026-12-15T00:00:00Z",
};

const walletBody: Wallet = {
  id: "w_1",
  account_id: "a_1",
  currency: "USD",
  status: "active",
  balance_minor: 5000,
  created_at: "2026-12-15T00:00:00Z",
};

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
}

let mockFetch: ReturnType<typeof vi.fn>;

function createClient(opts: Partial<LedgerlineClientOptions> = {}): LedgerlineClient {
  return new LedgerlineClient({
    baseUrl: BASE_URL,
    token: "test-token",
    fetch: mockFetch as unknown as typeof fetch,
    maxRetries: 2,
    ...opts,
  });
}

function lastRequest(): {
  url: string;
  init: RequestInit & { headers: Record<string, string> };
} {
  const calls = mockFetch.mock.calls;
  const [url, init] = calls[calls.length - 1]!;
  return {
    url: url as string,
    init: init as RequestInit & { headers: Record<string, string> },
  };
}

beforeEach(() => {
  mockFetch = vi.fn();
});

afterEach(() => {
  vi.restoreAllMocks();
});

describe("LedgerlineClient", () => {
  describe("charges.create", () => {
    const req: CreateChargeRequest = {
      amount: { amount_minor: 10000, currency: "USD" },
      destination_wallet_id: "w_dest",
      source_reference: "src_123",
      description: "Monthly subscription",
      metadata: { campaign: "summer" },
    };

    it("POSTs to /v1/charges with auth, idempotency key and body", async () => {
      mockFetch.mockImplementation(() => jsonResponse(chargeBody, 201));
      const client = createClient();

      const result = await client.charges.create(req);

      expect(result).toEqual(chargeBody);
      const { url, init } = lastRequest();
      expect(url).toBe(`${BASE_URL}/v1/charges`);
      expect(init.method).toBe("POST");
      expect(init.headers).toMatchObject({
        Authorization: "Bearer test-token",
        "Content-Type": "application/json",
      });
      expect(typeof init.headers["Idempotency-Key"]).toBe("string");
      expect(init.headers["Idempotency-Key"]).toHaveLength(36);
      expect(JSON.parse(init.body as string)).toEqual(req);
    });

    it("generates a random Idempotency-Key when none is supplied", async () => {
      mockFetch.mockImplementation(() => jsonResponse(chargeBody, 201));
      const client = createClient();

      await client.charges.create(req);
      const key1 = lastRequest().init.headers["Idempotency-Key"];

      await client.charges.create(req);
      const key2 = lastRequest().init.headers["Idempotency-Key"];

      expect(key1).not.toBe(key2);
      expect(key1).toHaveLength(36);
    });

    it("honours a caller-supplied Idempotency-Key", async () => {
      mockFetch.mockImplementation(() => jsonResponse(chargeBody, 201));
      const client = createClient();

      await client.charges.create(req, { idempotencyKey: "fixed-key-1" });
      expect(lastRequest().init.headers["Idempotency-Key"]).toBe("fixed-key-1");
    });

    it("throws UnprocessableEntityError on 422 without retrying", async () => {
      mockFetch.mockImplementation(() =>
        jsonResponse(
          { code: "risk_decision_denied", message: "risk denied", trace_id: "t1" },
          422,
        ),
      );
      const client = createClient();

      const err = await client.charges.create(req).catch((e) => e);
      expect(err).toBeInstanceOf(UnprocessableEntityError);
      expect(err).toMatchObject({
        status: 422,
        code: "risk_decision_denied",
        message: "risk denied",
        traceId: "t1",
      });
      expect(mockFetch).toHaveBeenCalledTimes(1);
    });

    it("throws ConflictError on 409 without retrying", async () => {
      mockFetch.mockImplementation(() =>
        jsonResponse({ code: "idempotency_key_reuse", message: "key reused" }, 409),
      );
      const client = createClient();

      const err = await client.charges.create(req).catch((e) => e);
      expect(err).toBeInstanceOf(ConflictError);
      expect(mockFetch).toHaveBeenCalledTimes(1);
    });

    it("retries on 5xx with exponential backoff then succeeds", async () => {
      const setTimeoutSpy = vi.spyOn(globalThis, "setTimeout");
      const serverError = jsonResponse(
        { code: "internal_error", message: "boom" },
        503,
      );
      const success = jsonResponse(chargeBody, 201);
      let callCount = 0;
      mockFetch.mockImplementation(() => {
        callCount++;
        return Promise.resolve(callCount === 3 ? success : serverError);
      });
      const client = createClient();

      const result = await client.charges.create(req);

      expect(result).toEqual(chargeBody);
      expect(mockFetch).toHaveBeenCalledTimes(3);
      expect(setTimeoutSpy.mock.calls.map((c) => c[1])).toEqual([200, 400]);
    });

    it("retries on network errors then succeeds", async () => {
      const setTimeoutSpy = vi.spyOn(globalThis, "setTimeout");
      const success = jsonResponse(chargeBody, 201);
      let callCount = 0;
      mockFetch.mockImplementation(() => {
        callCount++;
        if (callCount < 3) return Promise.reject(new TypeError("connect ECONNREFUSED"));
        return Promise.resolve(success);
      });
      const client = createClient();

      const result = await client.charges.create(req);

      expect(result).toEqual(chargeBody);
      expect(mockFetch).toHaveBeenCalledTimes(3);
      expect(setTimeoutSpy.mock.calls.map((c) => c[1])).toEqual([200, 400]);
    });

    it("throws LedgerlineApiError after exhausting retries on 5xx", async () => {
      vi.spyOn(globalThis, "setTimeout");
      mockFetch.mockImplementation(() =>
        jsonResponse({ code: "internal_error", message: "boom" }, 503),
      );
      const client = createClient();

      const err = await client.charges.create(req).catch((e) => e);
      expect(err).toBeInstanceOf(LedgerlineApiError);
      expect(err).toMatchObject({ status: 503, code: "internal_error" });
      expect(mockFetch).toHaveBeenCalledTimes(3);
    });
  });

  describe("charges.get", () => {
    it("GETs /v1/charges/{id} with auth and no idempotency key", async () => {
      mockFetch.mockImplementation(() => jsonResponse(chargeBody, 200));
      const client = createClient();

      const result = await client.charges.get("c_1");

      expect(result).toEqual(chargeBody);
      const { url, init } = lastRequest();
      expect(url).toBe(`${BASE_URL}/v1/charges/c_1`);
      expect(init.method).toBe("GET");
      expect(init.headers["Idempotency-Key"]).toBeUndefined();
    });

    it("throws NotFoundError on 404", async () => {
      mockFetch.mockImplementation(() =>
        jsonResponse({ code: "not_found", message: "charge not found" }, 404),
      );
      const client = createClient();

      const err = await client.charges.get("missing").catch((e) => e);
      expect(err).toBeInstanceOf(NotFoundError);
    });
  });

  describe("charges.refund", () => {
    it("POSTs to /v1/charges/{id}/refunds with idempotency key", async () => {
      mockFetch.mockImplementation(() => jsonResponse(chargeBody, 201));
      const client = createClient();
      const refundReq: RefundChargeRequest = {
        amount: { amount_minor: 4000, currency: "USD" },
      };

      await client.charges.refund("c_1", refundReq, { idempotencyKey: "ref-key" });

      const { url, init } = lastRequest();
      expect(url).toBe(`${BASE_URL}/v1/charges/c_1/refunds`);
      expect(init.method).toBe("POST");
      expect(init.headers["Idempotency-Key"]).toBe("ref-key");
      expect(JSON.parse(init.body as string)).toEqual(refundReq);
    });

    it("sends an empty body for a full refund", async () => {
      mockFetch.mockImplementation(() => jsonResponse(chargeBody, 201));
      const client = createClient();

      await client.charges.refund("c_1");

      expect(JSON.parse(lastRequest().init.body as string)).toEqual({});
    });
  });

  describe("wallets", () => {
    const createReq: CreateWalletRequest = {
      account_id: "a_1",
      currency: "USD",
    };

    it("createWallet POSTs to /v1/wallets", async () => {
      mockFetch.mockImplementation(() => jsonResponse(walletBody, 201));
      const client = createClient();

      const result = await client.wallets.create(createReq);

      expect(result).toEqual(walletBody);
      const { url, init } = lastRequest();
      expect(url).toBe(`${BASE_URL}/v1/wallets`);
      expect(init.method).toBe("POST");
      expect(init.headers["Idempotency-Key"]).toHaveLength(36);
      expect(JSON.parse(init.body as string)).toEqual(createReq);
    });

    it("listWallets appends query params", async () => {
      const listBody = { data: [walletBody], next_page_token: "page_2" };
      mockFetch.mockImplementation(() => jsonResponse(listBody, 200));
      const client = createClient();

      const result = await client.wallets.list("a_1", {
        page_size: 10,
        page_token: "page_1",
      });

      expect(result).toEqual(listBody);
      const { url } = lastRequest();
      expect(url).toBe(
        `${BASE_URL}/v1/wallets?account_id=a_1&page_size=10&page_token=page_1`,
      );
    });

    it("getWallet GETs /v1/wallets/{id}", async () => {
      mockFetch.mockImplementation(() => jsonResponse(walletBody, 200));
      const client = createClient();

      const result = await client.wallets.get("w_1");

      expect(result).toEqual(walletBody);
      expect(lastRequest().url).toBe(`${BASE_URL}/v1/wallets/w_1`);
      expect(lastRequest().init.method).toBe("GET");
    });

    it("getWalletBalance GETs /v1/wallets/{id}/balance", async () => {
      const balance = {
        balance: { amount_minor: 5000, currency: "USD" },
        hold: { amount_minor: 500, currency: "USD" },
        available: { amount_minor: 4500, currency: "USD" },
      };
      mockFetch.mockImplementation(() => jsonResponse(balance, 200));
      const client = createClient();

      const result = await client.wallets.getBalance("w_1");

      expect(result).toEqual(balance);
      expect(lastRequest().url).toBe(`${BASE_URL}/v1/wallets/w_1/balance`);
    });
  });

  describe("transfers", () => {
    const req: CreateTransferRequest = {
      source_wallet_id: "w_src",
      destination_wallet_id: "w_dst",
      amount: { amount_minor: 10000, currency: "USD" },
      description: "Invoice payment",
      fx_rate_id: "fx_1",
      metadata: { invoice: "inv_1" },
    };

    it("createTransfer POSTs to /v1/transfers", async () => {
      const transfer = {
        id: "t_1",
        source_wallet_id: "w_src",
        destination_wallet_id: "w_dst",
        source_amount: { amount_minor: 10000, currency: "USD" },
        status: "succeeded",
        created_at: "2026-12-15T00:00:00Z",
      };
      mockFetch.mockImplementation(() => jsonResponse(transfer, 201));
      const client = createClient();

      const result = await client.transfers.create(req);

      expect(result).toEqual(transfer);
      const { url, init } = lastRequest();
      expect(url).toBe(`${BASE_URL}/v1/transfers`);
      expect(init.method).toBe("POST");
      expect(JSON.parse(init.body as string)).toEqual(req);
    });

    it("listTransfers appends query params", async () => {
      const listBody = { data: [], next_page_token: undefined };
      mockFetch.mockImplementation(() => jsonResponse(listBody, 200));
      const client = createClient();

      await client.transfers.list("w_1", { page_size: 50 });

      const { url } = lastRequest();
      expect(url).toBe(`${BASE_URL}/v1/transfers?wallet_id=w_1&page_size=50`);
    });

    it("getTransfer GETs /v1/transfers/{id}", async () => {
      const transfer = {
        id: "t_1",
        source_wallet_id: "w_src",
        destination_wallet_id: "w_dst",
        source_amount: { amount_minor: 10000, currency: "USD" },
        status: "succeeded",
        created_at: "2026-12-15T00:00:00Z",
      };
      mockFetch.mockImplementation(() => jsonResponse(transfer, 200));
      const client = createClient();

      const result = await client.transfers.get("t_1");

      expect(result).toEqual(transfer);
      expect(lastRequest().url).toBe(`${BASE_URL}/v1/transfers/t_1`);
    });
  });

  describe("risk.score", () => {
    it("POSTs to /v1/risk/score and returns the decision", async () => {
      const scoreBody: RiskScoreRequest = {
        amount: { amount_minor: 10000, currency: "USD" },
        source_wallet_id: "w_src",
        destination_wallet_id: "w_dst",
      };
      const scoreResp = {
        score: 0.13,
        decision: "allow",
        reasons: [],
        model_version: "mlp-1",
        latency_ms: 5,
      };
      mockFetch.mockImplementation(() => jsonResponse(scoreResp, 200));
      const client = createClient();

      const result = await client.risk.score(scoreBody);

      expect(result).toEqual(scoreResp);
      const { url, init } = lastRequest();
      expect(url).toBe(`${BASE_URL}/v1/risk/score`);
      expect(init.method).toBe("POST");
      expect(JSON.parse(init.body as string)).toEqual(scoreBody);
    });
  });
});

describe("LedgerlineError mapping", () => {
  it("maps unknown statuses to LedgerlineApiError", async () => {
    mockFetch.mockImplementation(() =>
      jsonResponse({ code: "unexpected", message: "nope" }, 500),
    );
    const client = createClient();

    const err = await client.charges.get("c_1").catch((e) => e);
    expect(err).toBeInstanceOf(LedgerlineApiError);
    expect(err).toMatchObject({
      status: 500,
      code: "unexpected",
      message: "nope",
    });
  });

  it("maps 400 to BadRequestError", async () => {
    mockFetch.mockImplementation(() =>
      jsonResponse({ code: "bad_request", message: "bad" }, 400),
    );
    const client = createClient();

    const err = await client.charges.get("c_1").catch((e) => e);
    expect(err).toBeInstanceOf(BadRequestError);
  });
});
