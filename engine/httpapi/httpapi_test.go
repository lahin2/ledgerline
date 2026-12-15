package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/lahin2/ledgerline/engine/ledger"
)

type stubScorer struct {
	decision RiskDecision
	err      error
}

func (s stubScorer) Score(context.Context, RiskTransaction) (RiskDecision, error) {
	return s.decision, s.err
}

func newTestServer(opts ...Option) *Server {
	return NewAPI(ledger.NewLedger(), opts...)
}

func doRequest(s *Server, method, path, idem string, body any) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			panic(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if idem != "" {
		req.Header.Set("Idempotency-Key", idem)
	}
	rr := httptest.NewRecorder()
	s.ServeHTTP(rr, req)
	return rr
}

func decodeJSON[T any](t *testing.T, rr *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rr.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode json: %v; body=%s", err, rr.Body.String())
	}
	return v
}

func createWallet(t *testing.T, s *Server, accountID, currency, idem string) Wallet {
	t.Helper()
	rr := doRequest(s, http.MethodPost, "/v1/wallets", idem, CreateWalletRequest{AccountID: accountID, Currency: currency})
	if rr.Code != http.StatusCreated {
		t.Fatalf("create wallet status=%d body=%s", rr.Code, rr.Body.String())
	}
	return decodeJSON[Wallet](t, rr)
}

func TestCreateWallet(t *testing.T) {
	t.Run("happy_path", func(t *testing.T) {
		s := newTestServer()
		rr := doRequest(s, http.MethodPost, "/v1/wallets", "idem-wallet-1", CreateWalletRequest{AccountID: "acct-1", Currency: "USD"})
		if rr.Code != http.StatusCreated {
			t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
		}
		w := decodeJSON[Wallet](t, rr)
		if w.ID == "" || w.AccountID != "acct-1" || w.Currency != "USD" {
			t.Fatalf("unexpected wallet: %+v", w)
		}
		if w.BalanceMinor != 0 || w.AvailableMinor != 0 {
			t.Fatalf("unexpected balances: %+v", w)
		}
	})

	t.Run("missing_idempotency_key", func(t *testing.T) {
		s := newTestServer()
		rr := doRequest(s, http.MethodPost, "/v1/wallets", "", CreateWalletRequest{AccountID: "acct-1", Currency: "USD"})
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
		}
		e := decodeJSON[Error](t, rr)
		if e.Code != "bad_request" {
			t.Fatalf("code=%s", e.Code)
		}
	})

	t.Run("invalid_request", func(t *testing.T) {
		s := newTestServer()
		tests := []struct {
			name string
			req  CreateWalletRequest
		}{
			{"missing_account", CreateWalletRequest{Currency: "USD"}},
			{"missing_currency", CreateWalletRequest{AccountID: "acct-1"}},
			{"bad_currency", CreateWalletRequest{AccountID: "acct-1", Currency: "US"}},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				rr := doRequest(s, http.MethodPost, "/v1/wallets", "idem-"+tc.name, tc.req)
				if rr.Code != http.StatusBadRequest {
					t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
				}
			})
		}
	})

	t.Run("method_not_allowed", func(t *testing.T) {
		s := newTestServer()
		rr := doRequest(s, http.MethodPut, "/v1/wallets", "idem", nil)
		if rr.Code != http.StatusMethodNotAllowed {
			t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
		}
	})
}

func TestGetAndListWallets(t *testing.T) {
	s := newTestServer()
	w := createWallet(t, s, "acct-1", "USD", "idem-w1")

	t.Run("get_happy_path", func(t *testing.T) {
		rr := doRequest(s, http.MethodGet, "/v1/wallets/"+w.ID, "", nil)
		if rr.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
		}
		got := decodeJSON[Wallet](t, rr)
		if got.ID != w.ID || got.AccountID != "acct-1" {
			t.Fatalf("unexpected wallet: %+v", got)
		}
	})

	t.Run("get_not_found", func(t *testing.T) {
		rr := doRequest(s, http.MethodGet, "/v1/wallets/does-not-exist", "", nil)
		if rr.Code != http.StatusNotFound {
			t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
		}
		e := decodeJSON[Error](t, rr)
		if e.Code != "not_found" {
			t.Fatalf("code=%s", e.Code)
		}
	})

	t.Run("balance_happy_path", func(t *testing.T) {
		rr := doRequest(s, http.MethodGet, "/v1/wallets/"+w.ID+"/balance", "", nil)
		if rr.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
		}
		b := decodeJSON[Balance](t, rr)
		if b.Balance.Currency != "USD" || b.Available.AmountMinor != 0 {
			t.Fatalf("unexpected balance: %+v", b)
		}
	})

	t.Run("balance_not_found", func(t *testing.T) {
		rr := doRequest(s, http.MethodGet, "/v1/wallets/nope/balance", "", nil)
		if rr.Code != http.StatusNotFound {
			t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
		}
	})

	t.Run("list_happy_path", func(t *testing.T) {
		createWallet(t, s, "acct-1", "EUR", "idem-w2")
		rr := doRequest(s, http.MethodGet, "/v1/wallets?account_id=acct-1", "", nil)
		if rr.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
		}
		list := decodeJSON[WalletList](t, rr)
		if len(list.Data) != 2 {
			t.Fatalf("expected 2 wallets, got %d", len(list.Data))
		}
	})

	t.Run("list_missing_account_id", func(t *testing.T) {
		rr := doRequest(s, http.MethodGet, "/v1/wallets", "", nil)
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
		}
	})
}

func TestCreateCharge(t *testing.T) {
	t.Run("happy_path", func(t *testing.T) {
		s := newTestServer()
		w := createWallet(t, s, "acct-1", "USD", "idem-w1")
		req := CreateChargeRequest{
			Amount:              &Money{AmountMinor: 1000, Currency: "USD"},
			DestinationWalletID: w.ID,
			SourceReference:     "card_123",
			Description:         "test charge",
		}
		rr := doRequest(s, http.MethodPost, "/v1/charges", "idem-charge-1", req)
		if rr.Code != http.StatusCreated {
			t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
		}
		c := decodeJSON[Charge](t, rr)
		if c.ID == "" || c.Status != "succeeded" || c.Amount.AmountMinor != 1000 {
			t.Fatalf("unexpected charge: %+v", c)
		}
		if c.DestinationWalletID != w.ID || c.JournalEntryID == "" {
			t.Fatalf("unexpected charge refs: %+v", c)
		}

		// idempotent replay returns existing charge
		rr2 := doRequest(s, http.MethodPost, "/v1/charges", "idem-charge-1", req)
		if rr2.Code != http.StatusOK {
			t.Fatalf("replay status=%d body=%s", rr2.Code, rr2.Body.String())
		}
		c2 := decodeJSON[Charge](t, rr2)
		if c2.ID != c.ID {
			t.Fatalf("expected same charge id on replay: %s vs %s", c2.ID, c.ID)
		}
	})

	t.Run("validation_errors", func(t *testing.T) {
		s := newTestServer()
		w := createWallet(t, s, "acct-1", "USD", "idem-w1")
		tests := []struct {
			name string
			idem string
			req  CreateChargeRequest
		}{
			{"missing_amount", "i1", CreateChargeRequest{DestinationWalletID: w.ID, SourceReference: "s"}},
			{"zero_amount", "i2", CreateChargeRequest{Amount: &Money{AmountMinor: 0, Currency: "USD"}, DestinationWalletID: w.ID, SourceReference: "s"}},
			{"bad_currency", "i3", CreateChargeRequest{Amount: &Money{AmountMinor: 10, Currency: "US"}, DestinationWalletID: w.ID, SourceReference: "s"}},
			{"missing_destination", "i4", CreateChargeRequest{Amount: &Money{AmountMinor: 10, Currency: "USD"}, SourceReference: "s"}},
			{"missing_source_ref", "i5", CreateChargeRequest{Amount: &Money{AmountMinor: 10, Currency: "USD"}, DestinationWalletID: w.ID}},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				rr := doRequest(s, http.MethodPost, "/v1/charges", tc.idem, tc.req)
				if rr.Code != http.StatusBadRequest {
					t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
				}
			})
		}
	})

	t.Run("missing_idempotency_key", func(t *testing.T) {
		s := newTestServer()
		w := createWallet(t, s, "acct-1", "USD", "idem-w1")
		rr := doRequest(s, http.MethodPost, "/v1/charges", "", CreateChargeRequest{
			Amount: &Money{AmountMinor: 100, Currency: "USD"}, DestinationWalletID: w.ID, SourceReference: "s",
		})
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
		}
	})

	t.Run("unknown_wallet", func(t *testing.T) {
		s := newTestServer()
		rr := doRequest(s, http.MethodPost, "/v1/charges", "idem-x", CreateChargeRequest{
			Amount: &Money{AmountMinor: 100, Currency: "USD"}, DestinationWalletID: "missing-wallet", SourceReference: "s",
		})
		if rr.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
		}
		e := decodeJSON[Error](t, rr)
		if e.Code != "unknown_wallet" {
			t.Fatalf("code=%s", e.Code)
		}
	})

	t.Run("risk_decline", func(t *testing.T) {
		s := newTestServer(WithRiskScorer(stubScorer{decision: RiskDecision{Decision: "decline", Reasons: []string{"fraud"}}}))
		w := createWallet(t, s, "acct-1", "USD", "idem-w1")
		rr := doRequest(s, http.MethodPost, "/v1/charges", "idem-c", CreateChargeRequest{
			Amount: &Money{AmountMinor: 100, Currency: "USD"}, DestinationWalletID: w.ID, SourceReference: "s",
		})
		if rr.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
		}
		e := decodeJSON[Error](t, rr)
		if e.Code != "risk_decision_denied" {
			t.Fatalf("code=%s", e.Code)
		}
	})

	t.Run("risk_review", func(t *testing.T) {
		s := newTestServer(WithRiskScorer(stubScorer{decision: RiskDecision{Decision: "review"}}))
		w := createWallet(t, s, "acct-1", "USD", "idem-w1")
		rr := doRequest(s, http.MethodPost, "/v1/charges", "idem-c", CreateChargeRequest{
			Amount: &Money{AmountMinor: 100, Currency: "USD"}, DestinationWalletID: w.ID, SourceReference: "s",
		})
		if rr.Code != http.StatusAccepted {
			t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
		}
		c := decodeJSON[Charge](t, rr)
		if c.Status != "review" {
			t.Fatalf("status=%s", c.Status)
		}
	})
}

func TestGetChargeAndRefund(t *testing.T) {
	s := newTestServer()
	w := createWallet(t, s, "acct-1", "USD", "idem-w1")
	create := doRequest(s, http.MethodPost, "/v1/charges", "idem-charge-1", CreateChargeRequest{
		Amount: &Money{AmountMinor: 500, Currency: "USD"}, DestinationWalletID: w.ID, SourceReference: "src",
	})
	if create.Code != http.StatusCreated {
		t.Fatalf("create status=%d body=%s", create.Code, create.Body.String())
	}
	charge := decodeJSON[Charge](t, create)

	t.Run("get_happy_path", func(t *testing.T) {
		rr := doRequest(s, http.MethodGet, "/v1/charges/"+charge.ID, "", nil)
		if rr.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
		}
		got := decodeJSON[Charge](t, rr)
		if got.ID != charge.ID {
			t.Fatalf("unexpected charge: %+v", got)
		}
	})

	t.Run("get_not_found", func(t *testing.T) {
		rr := doRequest(s, http.MethodGet, "/v1/charges/nope", "", nil)
		if rr.Code != http.StatusNotFound {
			t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
		}
	})

	t.Run("refund_happy_path", func(t *testing.T) {
		rr := doRequest(s, http.MethodPost, "/v1/charges/"+charge.ID+"/refunds", "idem-refund-1", RefundChargeRequest{})
		if rr.Code != http.StatusCreated {
			t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
		}
		ref := decodeJSON[Charge](t, rr)
		if ref.Status != "refunded" || ref.Amount.AmountMinor != 500 {
			t.Fatalf("unexpected refund: %+v", ref)
		}
	})

	t.Run("refund_not_found", func(t *testing.T) {
		rr := doRequest(s, http.MethodPost, "/v1/charges/nope/refunds", "idem-refund-x", RefundChargeRequest{})
		if rr.Code != http.StatusNotFound {
			t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
		}
	})

	t.Run("refund_missing_idempotency", func(t *testing.T) {
		rr := doRequest(s, http.MethodPost, "/v1/charges/"+charge.ID+"/refunds", "", RefundChargeRequest{})
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
		}
	})
}

func TestTransfers(t *testing.T) {
	t.Run("happy_path_and_get", func(t *testing.T) {
		s := newTestServer()
		src := createWallet(t, s, "acct-src", "USD", "idem-w-src")
		dst := createWallet(t, s, "acct-dst", "USD", "idem-w-dst")
		rr := doRequest(s, http.MethodPost, "/v1/transfers", "idem-tr-1", CreateTransferRequest{
			SourceWalletID:      src.ID,
			DestinationWalletID: dst.ID,
			Amount:              &Money{AmountMinor: 250, Currency: "USD"},
			Description:         "move",
		})
		if rr.Code != http.StatusCreated {
			t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
		}
		tr := decodeJSON[Transfer](t, rr)
		if tr.Status != "succeeded" || tr.SourceAmount.AmountMinor != 250 {
			t.Fatalf("unexpected transfer: %+v", tr)
		}

		get := doRequest(s, http.MethodGet, "/v1/transfers/"+tr.ID, "", nil)
		if get.Code != http.StatusOK {
			t.Fatalf("get status=%d body=%s", get.Code, get.Body.String())
		}
		got := decodeJSON[Transfer](t, get)
		if got.ID != tr.ID {
			t.Fatalf("unexpected transfer: %+v", got)
		}

		list := doRequest(s, http.MethodGet, "/v1/transfers?wallet_id="+src.ID, "", nil)
		if list.Code != http.StatusOK {
			t.Fatalf("list status=%d body=%s", list.Code, list.Body.String())
		}
		tl := decodeJSON[TransferList](t, list)
		if len(tl.Data) != 1 || tl.Data[0].ID != tr.ID {
			t.Fatalf("unexpected transfer list: %+v", tl)
		}
	})

	t.Run("validation_and_not_found", func(t *testing.T) {
		s := newTestServer()
		src := createWallet(t, s, "acct-src", "USD", "idem-w-src")
		dst := createWallet(t, s, "acct-dst", "USD", "idem-w-dst")

		tests := []struct {
			name string
			body CreateTransferRequest
			want int
		}{
			{"missing_source", CreateTransferRequest{DestinationWalletID: dst.ID, Amount: &Money{AmountMinor: 1, Currency: "USD"}}, http.StatusBadRequest},
			{"same_wallet", CreateTransferRequest{SourceWalletID: src.ID, DestinationWalletID: src.ID, Amount: &Money{AmountMinor: 1, Currency: "USD"}}, http.StatusBadRequest},
			{"bad_amount", CreateTransferRequest{SourceWalletID: src.ID, DestinationWalletID: dst.ID, Amount: &Money{AmountMinor: 0, Currency: "USD"}}, http.StatusBadRequest},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				rr := doRequest(s, http.MethodPost, "/v1/transfers", "idem-"+tc.name, tc.body)
				if rr.Code != tc.want {
					t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
				}
			})
		}

		rr := doRequest(s, http.MethodPost, "/v1/transfers", "idem-missing-wallet", CreateTransferRequest{
			SourceWalletID: src.ID, DestinationWalletID: "nope", Amount: &Money{AmountMinor: 1, Currency: "USD"},
		})
		if rr.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
		}

		rr = doRequest(s, http.MethodGet, "/v1/transfers/nope", "", nil)
		if rr.Code != http.StatusNotFound {
			t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
		}

		rr = doRequest(s, http.MethodGet, "/v1/transfers?wallet_id="+src.ID, "", nil)
		if rr.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
		}
	})

	t.Run("missing_idempotency_key", func(t *testing.T) {
		s := newTestServer()
		src := createWallet(t, s, "acct-src", "USD", "idem-w-src")
		dst := createWallet(t, s, "acct-dst", "USD", "idem-w-dst")
		rr := doRequest(s, http.MethodPost, "/v1/transfers", "", CreateTransferRequest{
			SourceWalletID: src.ID, DestinationWalletID: dst.ID, Amount: &Money{AmountMinor: 1, Currency: "USD"},
		})
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
		}
	})

	t.Run("risk_decline", func(t *testing.T) {
		s := newTestServer(WithRiskScorer(stubScorer{decision: RiskDecision{Decision: "decline", Reasons: []string{"limit"}}}))
		src := createWallet(t, s, "acct-src", "USD", "idem-w-src")
		dst := createWallet(t, s, "acct-dst", "USD", "idem-w-dst")
		rr := doRequest(s, http.MethodPost, "/v1/transfers", "idem-tr", CreateTransferRequest{
			SourceWalletID: src.ID, DestinationWalletID: dst.ID, Amount: &Money{AmountMinor: 1, Currency: "USD"},
		})
		if rr.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
		}
		e := decodeJSON[Error](t, rr)
		if e.Code != "risk_decision_denied" {
			t.Fatalf("code=%s", e.Code)
		}
	})
}

func TestRouteErrors(t *testing.T) {
	s := newTestServer()
	rr := doRequest(s, http.MethodGet, "/v1/unknown", "", nil)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
	}

	rr = doRequest(s, http.MethodGet, "/nope", "", nil)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
	}
}
