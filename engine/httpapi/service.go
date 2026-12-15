package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/lahin2/ledgerline/engine/ledger"
)

func (s *Server) score(ctx context.Context, tx RiskTransaction) (RiskDecision, error) {
	if s.scorer == nil {
		return RiskDecision{Decision: "allow"}, nil
	}
	return s.scorer.Score(ctx, tx)
}

func (s *Server) ensureAccount(accountID string) (ledger.Account, error) {
	if acct, ok := s.ledger.Account(accountID); ok {
		return acct, nil
	}
	return s.ledger.CreateAccount(ledger.CreateAccountRequest{ID: accountID, Type: ledger.AccountTypeAsset, OwnerType: ledger.OwnerExternal})
}

func (s *Server) lookupWalletKey(id string) (WalletKey, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key, ok := s.idToKey[id]
	return key, ok
}

func (s *Server) ensureWalletID(key WalletKey) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id, ok := s.keyToID[key]; ok {
		return id
	}
	id := newUUID()
	s.idToKey[id] = key
	s.keyToID[key] = id
	return id
}

func (s *Server) allWalletKeys() []WalletKey {
	s.mu.Lock()
	defer s.mu.Unlock()
	keys := make([]WalletKey, 0, len(s.keyToID))
	for k := range s.keyToID {
		keys = append(keys, k)
	}
	return keys
}

func (s *Server) walletView(key WalletKey) Wallet {
	var w ledger.Wallet
	if lw, ok := s.ledger.Wallet(key); ok {
		w = lw
	}
	id := s.ensureWalletID(key)
	return Wallet{
		ID:             id,
		AccountID:      key.AccountID,
		Currency:       string(key.Currency),
		Status:         "active",
		BalanceMinor:   w.BalanceMinor,
		HoldMinor:      0,
		AvailableMinor: w.BalanceMinor,
		Version:        w.Version,
		CreatedAt:      w.CreatedAt,
		UpdatedAt:      w.UpdatedAt,
	}
}

func (s *Server) recordCharge(c Charge) {
	s.mu.Lock()
	s.charges[c.ID] = c
	s.chargesByKey[c.IdempotencyKey] = c
	s.mu.Unlock()
}

func (s *Server) chargeByID(id string) (Charge, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.charges[id]
	return c, ok
}

func (s *Server) chargeByKey(key string) (Charge, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.chargesByKey[key]
	return c, ok
}

func (s *Server) recordTransfer(t Transfer) {
	s.mu.Lock()
	s.transfers[t.ID] = t
	s.mu.Unlock()
}

func (s *Server) transferByID(id string) (Transfer, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.transfers[id]
	return t, ok
}

func (s *Server) transferByKey(key string) (Transfer, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.transfers[key]
	return t, ok
}

func (s *Server) buildChargeFromRequest(req CreateChargeRequest, key string, entry *ledger.JournalEntry, status string) Charge {
	return Charge{
		ID:                  entry.ID,
		IdempotencyKey:      key,
		Amount:              *req.Amount,
		DestinationWalletID: req.DestinationWalletID,
		SourceReference:     req.SourceReference,
		Status:              status,
		JournalEntryID:      entry.ID,
		CreatedAt:           entry.CreatedAt,
	}
}

func (s *Server) writeLedgerError(w http.ResponseWriter, err error) {
	status, code := ledgerErrorStatus(err)
	s.writeError(w, status, code, err.Error())
}

func ledgerErrorStatus(err error) (int, string) {
	switch {
	case errors.Is(err, ledger.ErrIdempotencyKeyReuse):
		return http.StatusConflict, "idempotency_key_reuse"
	case errors.Is(err, ledger.ErrIdempotencyInFlight):
		return http.StatusConflict, "idempotency_in_flight"
	case errors.Is(err, ledger.ErrUnknownAccount):
		return http.StatusUnprocessableEntity, "unknown_account"
	case errors.Is(err, ledger.ErrAccountNotActive):
		return http.StatusUnprocessableEntity, "account_not_active"
	case errors.Is(err, ledger.ErrInsufficientFunds):
		return http.StatusUnprocessableEntity, "insufficient_funds"
	case errors.Is(err, ledger.ErrUnknownEntry):
		return http.StatusNotFound, "not_found"
	case errors.Is(err, ledger.ErrUnbalancedEntry),
		errors.Is(err, ledger.ErrInvalidWallet),
		errors.Is(err, ledger.ErrZeroAmount),
		errors.Is(err, ledger.ErrInvalidDirection),
		errors.Is(err, ledger.ErrInvalidEntryKind),
		errors.Is(err, ledger.ErrInvalidCurrency),
		errors.Is(err, ledger.ErrTooFewPostings),
		errors.Is(err, ledger.ErrCurrencyMismatch):
		return http.StatusUnprocessableEntity, "invalid_request"
	default:
		return http.StatusInternalServerError, "internal_error"
	}
}

func (s *Server) createWallet(w http.ResponseWriter, r *http.Request) {
	key, ok := idempotencyKey(r)
	if !ok {
		s.writeError(w, http.StatusBadRequest, "bad_request", "Idempotency-Key header is required")
		return
	}
	var req CreateWalletRequest
	if !s.decodeBody(w, r, &req) {
		return
	}
	if req.AccountID == "" || req.Currency == "" || !validCurrency(req.Currency) {
		s.writeError(w, http.StatusBadRequest, "bad_request", "account_id and a valid currency are required")
		return
	}
	scope := ledger.DefaultIdempotencyScope
	hash := requestFingerprint("wallet", req.AccountID, req.Currency)
	res, _, err := s.ledger.IdempotencyStore().Begin(scope, key, hash, 0)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	switch res {
	case ledger.ReservationReplayed:
		if _, err := s.ensureAccount(req.AccountID); err != nil {
			s.writeError(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		s.ensureWalletID(WalletKey{AccountID: req.AccountID, Currency: ledger.Currency(req.Currency)})
		s.writeJSON(w, http.StatusCreated, s.walletView(WalletKey{AccountID: req.AccountID, Currency: ledger.Currency(req.Currency)}))
		return
	case ledger.ReservationConflict:
		s.writeError(w, http.StatusConflict, "idempotency_key_reuse", "Idempotency-Key was reused with a different request")
		return
	case ledger.ReservationInFlight:
		s.writeError(w, http.StatusConflict, "idempotency_in_flight", "request with this idempotency key is in flight")
		return
	}
	if _, err := s.ensureAccount(req.AccountID); err != nil {
		s.writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	s.ensureWalletID(WalletKey{AccountID: req.AccountID, Currency: ledger.Currency(req.Currency)})
	s.writeJSON(w, http.StatusCreated, s.walletView(WalletKey{AccountID: req.AccountID, Currency: ledger.Currency(req.Currency)}))
}

func (s *Server) listWallets(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	accountID := q.Get("account_id")
	if accountID == "" {
		s.writeError(w, http.StatusBadRequest, "bad_request", "account_id query parameter is required")
		return
	}
	offset, size, err := parsePagination(q)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	keys := make(map[WalletKey]bool)
	for _, k := range s.allWalletKeys() {
		if k.AccountID == accountID {
			keys[k] = true
		}
	}
	for _, wv := range s.ledger.Wallets() {
		if wv.Key.AccountID == accountID {
			keys[wv.Key] = true
		}
	}
	items := make([]Wallet, 0, len(keys))
	for k := range keys {
		items = append(items, s.walletView(k))
	}
	sortWallets(items)
	page, next := paginate(items, offset, size)
	s.writeJSON(w, http.StatusOK, WalletList{Data: page, NextPageToken: next})
}

func (s *Server) getWallet(w http.ResponseWriter, r *http.Request, id string) {
	key, ok := s.lookupWalletKey(id)
	if !ok {
		s.writeError(w, http.StatusNotFound, "not_found", "wallet not found")
		return
	}
	s.writeJSON(w, http.StatusOK, s.walletView(key))
}

func (s *Server) getWalletBalance(w http.ResponseWriter, r *http.Request, id string) {
	key, ok := s.lookupWalletKey(id)
	if !ok {
		s.writeError(w, http.StatusNotFound, "not_found", "wallet not found")
		return
	}
	view := s.walletView(key)
	cur := view.Currency
	bal := Money{AmountMinor: view.BalanceMinor, Currency: cur}
	hold := Money{AmountMinor: 0, Currency: cur}
	avail := Money{AmountMinor: view.AvailableMinor, Currency: cur}
	s.writeJSON(w, http.StatusOK, Balance{Balance: bal, Hold: hold, Available: avail})
}

func (s *Server) createCharge(w http.ResponseWriter, r *http.Request) {
	key, ok := idempotencyKey(r)
	if !ok {
		s.writeError(w, http.StatusBadRequest, "bad_request", "Idempotency-Key header is required")
		return
	}
	var req CreateChargeRequest
	if !s.decodeBody(w, r, &req) {
		return
	}
	if req.Amount == nil || req.Amount.AmountMinor <= 0 || !validCurrency(req.Amount.Currency) || req.DestinationWalletID == "" || req.SourceReference == "" {
		s.writeError(w, http.StatusBadRequest, "bad_request", "invalid CreateChargeRequest")
		return
	}
	destKey, ok := s.lookupWalletKey(req.DestinationWalletID)
	if !ok {
		s.writeError(w, http.StatusUnprocessableEntity, "unknown_wallet", "unknown destination wallet "+req.DestinationWalletID)
		return
	}
	status := "succeeded"
	code := http.StatusCreated
	dec, err := s.score(r.Context(), RiskTransaction{
		Kind:                "charge",
		AmountMinor:         req.Amount.AmountMinor,
		Currency:            req.Amount.Currency,
		DestinationWalletID: req.DestinationWalletID,
		SourceReference:     req.SourceReference,
	})
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	switch dec.Decision {
	case "decline":
		msg := "risk decision declined"
		if len(dec.Reasons) > 0 {
			msg = strings.Join(dec.Reasons, "; ")
		}
		s.writeError(w, http.StatusUnprocessableEntity, "risk_decision_denied", msg)
		return
	case "review":
		status = "review"
		code = http.StatusAccepted
	}
	cur := ledger.Currency(req.Amount.Currency)
	src := ledger.Posting{Wallet: destKey, Amount: ledger.NewAmount(cur, -req.Amount.AmountMinor), Direction: ledger.DirectionDebit}
	dst := ledger.Posting{Wallet: destKey, Amount: ledger.NewAmount(cur, req.Amount.AmountMinor), Direction: ledger.DirectionCredit}
	post, err := s.ledger.Post(ledger.PostRequest{
		Kind:             ledger.KindCharge,
		Description:      req.Description,
		CurrencyGroup:    string(cur),
		Postings:         []ledger.Posting{src, dst},
		IdempotencyKey:   key,
		IdempotencyScope: ledger.DefaultIdempotencyScope,
	})
	if err != nil {
		s.writeLedgerError(w, err)
		return
	}
	if post.Replayed {
		c, ok := s.chargeByKey(key)
		if !ok {
			s.writeError(w, http.StatusInternalServerError, "internal_error", "missing stored charge")
			return
		}
		s.writeJSON(w, http.StatusOK, c)
		return
	}
	charge := s.buildChargeFromRequest(req, key, post.Entry, status)
	s.recordCharge(charge)
	s.writeJSON(w, code, charge)
}

func (s *Server) getCharge(w http.ResponseWriter, r *http.Request, id string) {
	c, ok := s.chargeByID(id)
	if !ok {
		s.writeError(w, http.StatusNotFound, "not_found", "charge not found")
		return
	}
	s.writeJSON(w, http.StatusOK, c)
}

func (s *Server) refundCharge(w http.ResponseWriter, r *http.Request, id string) {
	key, ok := idempotencyKey(r)
	if !ok {
		s.writeError(w, http.StatusBadRequest, "bad_request", "Idempotency-Key header is required")
		return
	}
	c, ok := s.chargeByID(id)
	if !ok {
		s.writeError(w, http.StatusNotFound, "not_found", "charge not found")
		return
	}
	var req RefundChargeRequest
	if !s.decodeBody(w, r, &req) {
		return
	}
	remaining := c.Amount.AmountMinor
	if req.Amount != nil {
		if req.Amount.Currency != c.Amount.Currency || req.Amount.AmountMinor <= 0 || req.Amount.AmountMinor > c.Amount.AmountMinor {
			s.writeError(w, http.StatusUnprocessableEntity, "invalid_refund", "refund amount must be between 1 and the charge amount")
			return
		}
		remaining = c.Amount.AmountMinor - req.Amount.AmountMinor
	}
	if remaining == c.Amount.AmountMinor {
		res, err := s.ledger.Reverse(ledger.ReverseRequest{
			EntryID:          c.JournalEntryID,
			IdempotencyKey:   key,
			IdempotencyScope: ledger.DefaultIdempotencyScope,
		})
		if err != nil {
			s.writeLedgerError(w, err)
			return
		}
		refund := Charge{
			ID:                  res.Entry.ID,
			IdempotencyKey:      key,
			Amount:              c.Amount,
			DestinationWalletID: c.DestinationWalletID,
			SourceReference:     c.SourceReference,
			Status:              "refunded",
			JournalEntryID:      res.Entry.ID,
			CreatedAt:           res.Entry.CreatedAt,
		}
		s.writeJSON(w, http.StatusCreated, refund)
		return
	}
	destKey, ok := s.lookupWalletKey(c.DestinationWalletID)
	if !ok {
		s.writeError(w, http.StatusNotFound, "not_found", "destination wallet not found")
		return
	}
	cur := ledger.Currency(c.Amount.Currency)
	src := ledger.Posting{Wallet: destKey, Amount: ledger.NewAmount(cur, -remaining), Direction: ledger.DirectionDebit}
	dst := ledger.Posting{Wallet: destKey, Amount: ledger.NewAmount(cur, remaining), Direction: ledger.DirectionCredit}
	post, err := s.ledger.Post(ledger.PostRequest{
		Kind:             ledger.KindRefund,
		Description:      "refund of " + c.ID,
		CurrencyGroup:    string(cur),
		Postings:         []ledger.Posting{src, dst},
		IdempotencyKey:   key,
		IdempotencyScope: ledger.DefaultIdempotencyScope,
	})
	if err != nil {
		s.writeLedgerError(w, err)
		return
	}
	refund := Charge{
		ID:                  post.Entry.ID,
		IdempotencyKey:      key,
		Amount:              c.Amount,
		DestinationWalletID: c.DestinationWalletID,
		SourceReference:     c.SourceReference,
		Status:              "refunded",
		JournalEntryID:      post.Entry.ID,
		CreatedAt:           post.Entry.CreatedAt,
	}
	s.writeJSON(w, http.StatusCreated, refund)
}

func (s *Server) createTransfer(w http.ResponseWriter, r *http.Request) {
	key, ok := idempotencyKey(r)
	if !ok {
		s.writeError(w, http.StatusBadRequest, "bad_request", "Idempotency-Key header is required")
		return
	}
	var req CreateTransferRequest
	if !s.decodeBody(w, r, &req) {
		return
	}
	if req.SourceWalletID == "" || req.DestinationWalletID == "" || req.SourceWalletID == req.DestinationWalletID ||
		req.Amount == nil || req.Amount.AmountMinor <= 0 || !validCurrency(req.Amount.Currency) {
		s.writeError(w, http.StatusBadRequest, "bad_request", "invalid CreateTransferRequest")
		return
	}
	srcKey, ok1 := s.lookupWalletKey(req.SourceWalletID)
	dstKey, ok2 := s.lookupWalletKey(req.DestinationWalletID)
	if !ok1 || !ok2 {
		s.writeError(w, http.StatusUnprocessableEntity, "unknown_wallet", "unknown source or destination wallet")
		return
	}
	if srcKey.Currency != dstKey.Currency {
		s.writeError(w, http.StatusUnprocessableEntity, "unsupported_currency_conversion", "cross-currency transfers require an fx_rate_id")
		return
	}
	status := "succeeded"
	code := http.StatusCreated
	dec, err := s.score(r.Context(), RiskTransaction{
		Kind:                "transfer",
		AmountMinor:         req.Amount.AmountMinor,
		Currency:            req.Amount.Currency,
		SourceWalletID:      req.SourceWalletID,
		DestinationWalletID: req.DestinationWalletID,
	})
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	switch dec.Decision {
	case "decline":
		msg := "risk decision declined"
		if len(dec.Reasons) > 0 {
			msg = strings.Join(dec.Reasons, "; ")
		}
		s.writeError(w, http.StatusUnprocessableEntity, "risk_decision_denied", msg)
		return
	case "review":
		status = "review"
		code = http.StatusAccepted
	}
	cur := ledger.Currency(req.Amount.Currency)
	src := ledger.Posting{Wallet: srcKey, Amount: ledger.NewAmount(cur, -req.Amount.AmountMinor), Direction: ledger.DirectionDebit}
	dst := ledger.Posting{Wallet: dstKey, Amount: ledger.NewAmount(cur, req.Amount.AmountMinor), Direction: ledger.DirectionCredit}
	post, err := s.ledger.Post(ledger.PostRequest{
		Kind:             ledger.KindTransfer,
		Description:      req.Description,
		CurrencyGroup:    string(cur),
		Postings:         []ledger.Posting{src, dst},
		IdempotencyKey:   key,
		IdempotencyScope: ledger.DefaultIdempotencyScope,
	})
	if err != nil {
		s.writeLedgerError(w, err)
		return
	}
	if post.Replayed {
		t, ok := s.transferByKey(key)
		if !ok {
			s.writeError(w, http.StatusInternalServerError, "internal_error", "missing stored transfer")
			return
		}
		s.writeJSON(w, http.StatusOK, t)
		return
	}
	t := Transfer{
		ID:                  post.Entry.ID,
		IdempotencyKey:      key,
		SourceWalletID:      req.SourceWalletID,
		DestinationWalletID: req.DestinationWalletID,
		SourceAmount:        Money{AmountMinor: req.Amount.AmountMinor, Currency: req.Amount.Currency},
		DestinationAmount:   Money{AmountMinor: req.Amount.AmountMinor, Currency: req.Amount.Currency},
		Status:              status,
		JournalEntryID:      post.Entry.ID,
		Description:         req.Description,
		CreatedAt:           post.Entry.CreatedAt,
	}
	s.recordTransfer(t)
	s.writeJSON(w, code, t)
}

func (s *Server) listTransfers(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	walletID := q.Get("wallet_id")
	if walletID == "" {
		s.writeError(w, http.StatusBadRequest, "bad_request", "wallet_id query parameter is required")
		return
	}
	key, ok := s.lookupWalletKey(walletID)
	if !ok {
		s.writeError(w, http.StatusUnprocessableEntity, "unknown_wallet", "unknown wallet "+walletID)
		return
	}
	offset, size, err := parsePagination(q)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	items := make([]Transfer, 0)
	for _, e := range s.ledger.Entries() {
		if e.Kind != ledger.KindTransfer {
			continue
		}
		match := false
		for _, p := range e.Postings {
			if p.Wallet == key {
				match = true
				break
			}
		}
		if !match {
			continue
		}
		if t, ok := s.transferByID(e.ID); ok {
			items = append(items, t)
		}
	}
	page, next := paginate(items, offset, size)
	s.writeJSON(w, http.StatusOK, TransferList{Data: page, NextPageToken: next})
}

func (s *Server) getTransfer(w http.ResponseWriter, r *http.Request, id string) {
	t, ok := s.transferByID(id)
	if !ok {
		s.writeError(w, http.StatusNotFound, "not_found", "transfer not found")
		return
	}
	s.writeJSON(w, http.StatusOK, t)
}
