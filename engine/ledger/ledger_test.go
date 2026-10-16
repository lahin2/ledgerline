package ledger

import (
	"errors"
	"testing"
	"time"
)

func newTestLedger(t *testing.T) (*Ledger, *manualClock) {
	t.Helper()
	clock := newManualClock()
	return NewLedger(WithClock(clock.Now)), clock
}

func mustAccount(t *testing.T, l *Ledger, id string, typ AccountType, owner OwnerType) Account {
	t.Helper()
	acct, err := l.CreateAccount(CreateAccountRequest{ID: id, Type: typ, OwnerType: owner})
	if err != nil {
		t.Fatalf("CreateAccount(%s): %v", id, err)
	}
	return acct
}

func mustPost(t *testing.T, l *Ledger, req PostRequest) *PostResult {
	t.Helper()
	res, err := l.Post(req)
	if err != nil {
		t.Fatalf("Post(%s): %v", req.Kind, err)
	}
	return res
}

// setupLedger registers a platform reserve plus one customer per requested ID.
func setupLedger(t *testing.T, customerIDs ...string) *Ledger {
	t.Helper()
	l, _ := newTestLedger(t)
	mustAccount(t, l, "reserve", AccountTypeEquity, OwnerPlatform)
	for _, id := range customerIDs {
		mustAccount(t, l, id, AccountTypeLiability, OwnerCustomer)
	}
	return l
}

// fund credits a customer wallet from the platform reserve.
func fund(t *testing.T, l *Ledger, customer string, currency Currency, amount int64) {
	t.Helper()
	mustPost(t, l, PostRequest{
		Kind:        KindCharge,
		Description: "funding",
		Postings: []Posting{
			mustPosting("reserve", currency, -amount),
			mustPosting(customer, currency, amount),
		},
	})
}

// assertInvariants re-derives every wallet balance from the append-only
// posting history and re-validates every entry.
func assertInvariants(t *testing.T, l *Ledger) {
	t.Helper()

	recomputed := make(map[WalletKey]int64)
	for _, e := range l.Entries() {
		if err := ValidateEntry(e.Kind, e.Postings); err != nil {
			t.Fatalf("entry %s failed validation: %v", e.ID, err)
		}
		totals, err := e.BalanceByCurrency()
		if err != nil {
			t.Fatalf("entry %s totals: %v", e.ID, err)
		}
		for cur, total := range totals {
			if total != 0 {
				t.Fatalf("entry %s does not balance in %s: %d", e.ID, cur, total)
			}
		}
		for _, p := range e.Postings {
			recomputed[p.Wallet] += p.Amount.Minor
		}
	}

	wallets := l.Wallets()
	if len(wallets) != len(recomputed) {
		t.Fatalf("wallet rows %d != wallets derived from postings %d", len(wallets), len(recomputed))
	}
	for _, w := range wallets {
		if got := recomputed[w.Key]; got != w.BalanceMinor {
			t.Fatalf("wallet %s materialized balance %d != sum of postings %d", w.Key, w.BalanceMinor, got)
		}
		if w.Version < 1 {
			t.Fatalf("wallet %s has version %d after postings", w.Key, w.Version)
		}
	}
}

func TestNewLedgerIsEmpty(t *testing.T) {
	l, _ := newTestLedger(t)
	if l.EntryCount() != 0 || len(l.Accounts()) != 0 || len(l.Wallets()) != 0 {
		t.Fatalf("new ledger not empty: entries=%d accounts=%d wallets=%d", l.EntryCount(), len(l.Accounts()), len(l.Wallets()))
	}
	if l.IdempotencyStore() == nil {
		t.Fatal("new ledger has no idempotency store")
	}
}

func TestCreateAccount(t *testing.T) {
	l, clock := newTestLedger(t)

	alice, err := l.CreateAccount(CreateAccountRequest{
		ID:        "alice",
		Type:      AccountTypeLiability,
		OwnerType: OwnerCustomer,
		OwnerID:   "cust-1",
		Metadata:  map[string]string{"tier": "gold"},
	})
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	if alice.NormalBalance != NormalCredit || alice.Status != StatusActive {
		t.Errorf("account = %+v, want credit-normal active", alice)
	}
	if alice.AllowNegative {
		t.Error("customer account allows negative balance by default")
	}
	if !alice.CreatedAt.Equal(clock.Now()) {
		t.Errorf("CreatedAt = %v, want %v", alice.CreatedAt, clock.Now())
	}

	reserve := mustAccount(t, l, "reserve", AccountTypeEquity, OwnerPlatform)
	if !reserve.AllowNegative {
		t.Error("platform account denies negative balance by default")
	}

	yes := true
	explicit, err := l.CreateAccount(CreateAccountRequest{
		ID:            "alice-credit-line",
		Type:          AccountTypeLiability,
		OwnerType:     OwnerCustomer,
		AllowNegative: &yes,
	})
	if err != nil {
		t.Fatalf("CreateAccount with override: %v", err)
	}
	if !explicit.AllowNegative {
		t.Error("AllowNegative override not applied")
	}

	auto, err := l.CreateAccount(CreateAccountRequest{Type: AccountTypeAsset, OwnerType: OwnerExternal})
	if err != nil {
		t.Fatalf("CreateAccount with generated ID: %v", err)
	}
	if auto.ID == "" {
		t.Error("generated account ID is empty")
	}
	if len(l.Accounts()) != 4 {
		t.Errorf("Accounts() = %d, want 4", len(l.Accounts()))
	}
}

func TestCreateAccountRejectsDuplicatesAndInvalidInput(t *testing.T) {
	l, _ := newTestLedger(t)
	mustAccount(t, l, "alice", AccountTypeLiability, OwnerCustomer)

	if _, err := l.CreateAccount(CreateAccountRequest{ID: "alice", Type: AccountTypeLiability, OwnerType: OwnerCustomer}); !errors.Is(err, ErrDuplicateAccount) {
		t.Errorf("duplicate ID: got %v, want ErrDuplicateAccount", err)
	}
	if _, err := l.CreateAccount(CreateAccountRequest{ID: "x", Type: "cash", OwnerType: OwnerCustomer}); !errors.Is(err, ErrInvalidAccountType) {
		t.Errorf("invalid type: got %v, want ErrInvalidAccountType", err)
	}
	if _, err := l.CreateAccount(CreateAccountRequest{ID: "x", Type: AccountTypeAsset, OwnerType: "alien"}); !errors.Is(err, ErrInvalidOwnerType) {
		t.Errorf("invalid owner: got %v, want ErrInvalidOwnerType", err)
	}
}

func TestAccountMetadataIsCopiedOnWriteAndRead(t *testing.T) {
	l, _ := newTestLedger(t)
	meta := map[string]string{"tier": "gold"}
	acct, err := l.CreateAccount(CreateAccountRequest{ID: "alice", Type: AccountTypeLiability, OwnerType: OwnerCustomer, Metadata: meta})
	if err != nil {
		t.Fatal(err)
	}
	meta["tier"] = "platinum"
	stored, _ := l.Account("alice")
	if stored.Metadata["tier"] != "gold" {
		t.Fatalf("caller mutated stored metadata: %v", stored.Metadata)
	}
	stored.Metadata["tier"] = "silver"
	again, _ := l.Account("alice")
	if again.Metadata["tier"] != "gold" {
		t.Fatalf("caller mutated ledger metadata via copy: %v", again.Metadata)
	}
	if acct.Metadata["tier"] != "gold" {
		t.Fatalf("create result metadata mutated: %v", acct.Metadata)
	}
}

func TestSetAccountStatus(t *testing.T) {
	l := setupLedger(t, "alice")

	if _, err := l.SetAccountStatus("ghost", StatusFrozen); !errors.Is(err, ErrUnknownAccount) {
		t.Errorf("unknown account: got %v, want ErrUnknownAccount", err)
	}
	if _, err := l.SetAccountStatus("alice", "paused"); !errors.Is(err, ErrInvalidStatus) {
		t.Errorf("invalid status: got %v, want ErrInvalidStatus", err)
	}
	frozen, err := l.SetAccountStatus("alice", StatusFrozen)
	if err != nil {
		t.Fatal(err)
	}
	if frozen.Status != StatusFrozen {
		t.Errorf("status = %q, want frozen", frozen.Status)
	}

	err = func() error {
		_, postErr := l.Post(PostRequest{
			Kind:     KindCharge,
			Postings: []Posting{mustPosting("reserve", "USD", -1), mustPosting("alice", "USD", 1)},
		})
		return postErr
	}()
	if !errors.Is(err, ErrAccountNotActive) {
		t.Errorf("posting to frozen account: got %v, want ErrAccountNotActive", err)
	}

	if _, err := l.SetAccountStatus("alice", StatusActive); err != nil {
		t.Fatalf("reactivate: %v", err)
	}
	fund(t, l, "alice", "USD", 100)
	if got := l.Balance(WalletKey{AccountID: "alice", Currency: "USD"}); got != 100 {
		t.Errorf("balance after reactivation = %d, want 100", got)
	}
}

func TestPostSimpleTransfer(t *testing.T) {
	l, clock := newTestLedger(t)
	mustAccount(t, l, "reserve", AccountTypeEquity, OwnerPlatform)
	mustAccount(t, l, "alice", AccountTypeLiability, OwnerCustomer)
	mustAccount(t, l, "bob", AccountTypeLiability, OwnerCustomer)

	fund(t, l, "alice", "USD", 10000)
	if got := l.Balance(WalletKey{AccountID: "reserve", Currency: "USD"}); got != -10000 {
		t.Errorf("reserve balance = %d, want -10000", got)
	}
	if got := l.Balance(WalletKey{AccountID: "alice", Currency: "USD"}); got != 10000 {
		t.Errorf("alice balance = %d, want 10000", got)
	}

	res := mustPost(t, l, PostRequest{
		Kind:        KindTransfer,
		Description: "alice pays bob",
		Postings: []Posting{
			mustPosting("alice", "USD", -3000),
			mustPosting("bob", "USD", 3000),
		},
		OccurredAt: time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC),
	})

	entry := res.Entry
	if res.Replayed {
		t.Error("first post reported as replay")
	}
	if entry.Kind != KindTransfer || entry.Description != "alice pays bob" {
		t.Errorf("entry = %+v", entry)
	}
	if entry.PostingCount() != 2 {
		t.Fatalf("postings = %d, want 2", entry.PostingCount())
	}
	if entry.Postings[0].Sequence != 0 || entry.Postings[1].Sequence != 1 {
		t.Errorf("sequences = %d,%d, want 0,1", entry.Postings[0].Sequence, entry.Postings[1].Sequence)
	}
	if entry.Postings[0].Direction != DirectionDebit || entry.Postings[1].Direction != DirectionCredit {
		t.Errorf("directions = %s,%s, want debit,credit", entry.Postings[0].Direction, entry.Postings[1].Direction)
	}
	if !entry.OccurredAt.Equal(time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)) {
		t.Errorf("OccurredAt = %v, want business time", entry.OccurredAt)
	}
	if !entry.PostedAt.Equal(clock.Now()) || !entry.CreatedAt.Equal(clock.Now()) {
		t.Errorf("timestamps = %v/%v, want ledger clock %v", entry.CreatedAt, entry.PostedAt, clock.Now())
	}
	if entry.ID == "" {
		t.Error("entry has no ID")
	}

	if got := l.Balance(WalletKey{AccountID: "alice", Currency: "USD"}); got != 7000 {
		t.Errorf("alice balance = %d, want 7000", got)
	}
	if got := l.Balance(WalletKey{AccountID: "bob", Currency: "USD"}); got != 3000 {
		t.Errorf("bob balance = %d, want 3000", got)
	}
	alice, _ := l.Wallet(WalletKey{AccountID: "alice", Currency: "USD"})
	if alice.Version != 2 {
		t.Errorf("alice wallet version = %d, want 2 (funding + transfer)", alice.Version)
	}
	assertInvariants(t, l)
}

func TestPostNetsLegsPerWallet(t *testing.T) {
	l := setupLedger(t, "alice", "bob")
	fund(t, l, "alice", "USD", 1000)

	mustPost(t, l, PostRequest{
		Kind: KindTransfer,
		Postings: []Posting{
			mustPosting("alice", "USD", -150),
			mustPosting("alice", "USD", 100),
			mustPosting("bob", "USD", 50),
		},
	})
	if got := l.Balance(WalletKey{AccountID: "alice", Currency: "USD"}); got != 950 {
		t.Errorf("alice balance = %d, want 950", got)
	}
	if got := l.Balance(WalletKey{AccountID: "bob", Currency: "USD"}); got != 50 {
		t.Errorf("bob balance = %d, want 50", got)
	}
	assertInvariants(t, l)
}

func TestPostRejectsUnbalancedEntryWithoutSideEffects(t *testing.T) {
	l := setupLedger(t, "alice", "bob")
	fund(t, l, "alice", "USD", 1000)

	_, err := l.Post(PostRequest{
		Kind: KindTransfer,
		Postings: []Posting{
			mustPosting("alice", "USD", -1000),
			mustPosting("bob", "USD", 999),
		},
	})
	if !errors.Is(err, ErrUnbalancedEntry) {
		t.Fatalf("got %v, want ErrUnbalancedEntry", err)
	}
	if l.EntryCount() != 1 {
		t.Errorf("entry count = %d, want 1 (only the funding)", l.EntryCount())
	}
	if got := l.Balance(WalletKey{AccountID: "alice", Currency: "USD"}); got != 1000 {
		t.Errorf("alice balance changed to %d, want 1000", got)
	}
	if _, ok := l.Wallet(WalletKey{AccountID: "bob", Currency: "USD"}); ok {
		t.Error("rejected entry created a wallet for bob")
	}
	assertInvariants(t, l)
}

func TestPostRejectsStructurallyInvalidEntries(t *testing.T) {
	l := setupLedger(t, "alice")

	cases := []struct {
		name string
		req  PostRequest
		want error
	}{
		{
			name: "single posting",
			req:  PostRequest{Kind: KindTransfer, Postings: []Posting{mustPosting("alice", "USD", -1)}},
			want: ErrTooFewPostings,
		},
		{
			name: "unknown account",
			req: PostRequest{Kind: KindTransfer, Postings: []Posting{
				mustPosting("alice", "USD", -1),
				mustPosting("ghost", "USD", 1),
			}},
			want: ErrUnknownAccount,
		},
		{
			name: "invalid kind",
			req: PostRequest{Kind: "teleport", Postings: []Posting{
				mustPosting("reserve", "USD", -1),
				mustPosting("alice", "USD", 1),
			}},
			want: ErrInvalidEntryKind,
		},
		{
			name: "no postings at all",
			req:  PostRequest{Kind: KindTransfer},
			want: ErrTooFewPostings,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := l.EntryCount()
			if _, err := l.Post(tc.req); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			if l.EntryCount() != before {
				t.Fatalf("entry count = %d, want %d", l.EntryCount(), before)
			}
		})
	}
	assertInvariants(t, l)
}

func TestPostRejectsOverdraft(t *testing.T) {
	l := setupLedger(t, "alice")
	fund(t, l, "alice", "USD", 5000)

	spend := func(amount int64) error {
		_, err := l.Post(PostRequest{
			Kind: KindPayout,
			Postings: []Posting{
				mustPosting("alice", "USD", -amount),
				mustPosting("reserve", "USD", amount),
			},
		})
		return err
	}

	if err := spend(5001); !errors.Is(err, ErrInsufficientFunds) {
		t.Fatalf("overspend: got %v, want ErrInsufficientFunds", err)
	}
	if err := spend(5000); err != nil {
		t.Fatalf("exact spend: %v", err)
	}
	if got := l.Balance(WalletKey{AccountID: "alice", Currency: "USD"}); got != 0 {
		t.Fatalf("alice balance = %d, want 0", got)
	}
	if err := spend(1); !errors.Is(err, ErrInsufficientFunds) {
		t.Fatalf("spend below zero: got %v, want ErrInsufficientFunds", err)
	}
	if l.EntryCount() != 2 {
		t.Errorf("entry count = %d, want 2", l.EntryCount())
	}
	assertInvariants(t, l)
}

func TestPlatformAccountsMayGoNegative(t *testing.T) {
	l := setupLedger(t, "alice")
	fund(t, l, "alice", "USD", 1000)
	if got := l.Balance(WalletKey{AccountID: "reserve", Currency: "USD"}); got >= 0 {
		t.Fatalf("reserve balance = %d, want negative (contra side of funding)", got)
	}
	assertInvariants(t, l)
}

func TestPostIdempotentReplay(t *testing.T) {
	l := setupLedger(t, "alice", "bob")
	fund(t, l, "alice", "USD", 10000)

	req := PostRequest{
		Kind:             KindTransfer,
		Description:      "rent",
		Postings:         []Posting{mustPosting("alice", "USD", -2500), mustPosting("bob", "USD", 2500)},
		IdempotencyKey:   "pay-rent-2026-02",
		IdempotencyScope: "account:alice",
	}
	first := mustPost(t, l, req)
	second := mustPost(t, l, req)

	if first.Replayed || !second.Replayed {
		t.Fatalf("replay flags = %v then %v, want false then true", first.Replayed, second.Replayed)
	}
	if first.Entry.ID != second.Entry.ID {
		t.Fatalf("replay returned different entries: %s vs %s", first.Entry.ID, second.Entry.ID)
	}
	if l.EntryCount() != 2 {
		t.Errorf("entry count = %d, want 2 (funding + one transfer)", l.EntryCount())
	}
	if got := l.Balance(WalletKey{AccountID: "alice", Currency: "USD"}); got != 7500 {
		t.Errorf("alice balance = %d, want 7500 (posted once)", got)
	}
	if got := l.Balance(WalletKey{AccountID: "bob", Currency: "USD"}); got != 2500 {
		t.Errorf("bob balance = %d, want 2500 (posted once)", got)
	}

	rec, ok := l.IdempotencyStore().Get("account:alice", "pay-rent-2026-02")
	if !ok || rec.State != StateSucceeded || rec.JournalEntryID != first.Entry.ID {
		t.Fatalf("idempotency record = %+v, want succeeded with entry %s", rec, first.Entry.ID)
	}
	assertInvariants(t, l)
}

func TestPostIdempotencyKeyReuseWithDifferentPayload(t *testing.T) {
	l := setupLedger(t, "alice", "bob")
	fund(t, l, "alice", "USD", 10000)

	base := PostRequest{
		Kind:           KindTransfer,
		Postings:       []Posting{mustPosting("alice", "USD", -1000), mustPosting("bob", "USD", 1000)},
		IdempotencyKey: "k-1",
	}
	mustPost(t, l, base)

	tampered := base
	tampered.Postings = []Posting{mustPosting("alice", "USD", -2000), mustPosting("bob", "USD", 2000)}
	if _, err := l.Post(tampered); !errors.Is(err, ErrIdempotencyKeyReuse) {
		t.Fatalf("got %v, want ErrIdempotencyKeyReuse", err)
	}
	if got := l.Balance(WalletKey{AccountID: "bob", Currency: "USD"}); got != 1000 {
		t.Errorf("bob balance = %d, want 1000 (tampered request rejected)", got)
	}
	assertInvariants(t, l)
}

func TestPostIdempotencyScopesAreIndependent(t *testing.T) {
	l := setupLedger(t, "alice", "bob")
	fund(t, l, "alice", "USD", 10000)

	req := PostRequest{
		Kind:             KindTransfer,
		Postings:         []Posting{mustPosting("alice", "USD", -100), mustPosting("bob", "USD", 100)},
		IdempotencyKey:   "shared-key-text",
		IdempotencyScope: "account:alice",
	}
	mustPost(t, l, req)
	other := req
	other.IdempotencyScope = "account:bob"
	mustPost(t, l, other)

	if l.EntryCount() != 3 {
		t.Errorf("entry count = %d, want 3 (funding + two scoped transfers)", l.EntryCount())
	}
	if got := l.Balance(WalletKey{AccountID: "bob", Currency: "USD"}); got != 200 {
		t.Errorf("bob balance = %d, want 200", got)
	}
}

func TestPostFailedRequestIsRetriableWithSameKey(t *testing.T) {
	l := setupLedger(t, "alice", "bob")
	fund(t, l, "alice", "USD", 100)

	req := PostRequest{
		Kind:           KindTransfer,
		Postings:       []Posting{mustPosting("alice", "USD", -500), mustPosting("bob", "USD", 500)},
		IdempotencyKey: "retry-me",
	}
	if _, err := l.Post(req); !errors.Is(err, ErrInsufficientFunds) {
		t.Fatalf("first attempt: got %v, want ErrInsufficientFunds", err)
	}
	rec, _ := l.IdempotencyStore().Get(DefaultIdempotencyScope, "retry-me")
	if rec.State != StateFailed {
		t.Fatalf("record after failure = %+v, want failed", rec)
	}

	fund(t, l, "alice", "USD", 1000)
	res := mustPost(t, l, req)
	if res.Replayed {
		t.Error("retry of failed request was replayed instead of executed")
	}
	if got := l.Balance(WalletKey{AccountID: "bob", Currency: "USD"}); got != 500 {
		t.Errorf("bob balance = %d, want 500", got)
	}
	assertInvariants(t, l)
}

func TestPostWithoutIdempotencyKeyIsNotDeduplicated(t *testing.T) {
	l := setupLedger(t, "alice", "bob")
	fund(t, l, "alice", "USD", 10000)

	req := PostRequest{
		Kind:     KindTransfer,
		Postings: []Posting{mustPosting("alice", "USD", -1000), mustPosting("bob", "USD", 1000)},
	}
	first := mustPost(t, l, req)
	second := mustPost(t, l, req)
	if first.Entry.ID == second.Entry.ID {
		t.Fatal("two unguarded posts produced the same entry ID")
	}
	if got := l.Balance(WalletKey{AccountID: "bob", Currency: "USD"}); got != 2000 {
		t.Errorf("bob balance = %d, want 2000 (both posts applied)", got)
	}
}

func TestPostMultiCurrencyTransferBalancesPerCurrency(t *testing.T) {
	l := setupLedger(t, "alice", "bob")
	mustAccount(t, l, "fx-usd", AccountTypeAsset, OwnerPlatform)
	mustAccount(t, l, "fx-eur", AccountTypeAsset, OwnerPlatform)
	fund(t, l, "alice", "USD", 10000)

	// USD->EUR conversion from docs/architecture.md section 5.
	res := mustPost(t, l, PostRequest{
		Kind:          KindFx,
		Description:   "alice converts USD to EUR",
		CurrencyGroup: "usd-eur",
		Postings: []Posting{
			{Wallet: WalletKey{AccountID: "alice", Currency: "USD"}, Amount: NewAmount("USD", -10000), FxRateID: "fx-1"},
			{Wallet: WalletKey{AccountID: "fx-usd", Currency: "USD"}, Amount: NewAmount("USD", 10000), FxRateID: "fx-1"},
			{Wallet: WalletKey{AccountID: "fx-eur", Currency: "EUR"}, Amount: NewAmount("EUR", -9200), FxRateID: "fx-1"},
			{Wallet: WalletKey{AccountID: "bob", Currency: "EUR"}, Amount: NewAmount("EUR", 9200), FxRateID: "fx-1"},
		},
	})

	if res.Entry.CurrencyGroup != "usd-eur" {
		t.Errorf("currency group = %q", res.Entry.CurrencyGroup)
	}
	for _, p := range res.Entry.Postings {
		if p.FxRateID != "fx-1" {
			t.Errorf("posting %d lost its fx rate reference", p.Sequence)
		}
	}
	want := map[WalletKey]int64{
		{AccountID: "alice", Currency: "USD"}:   0,
		{AccountID: "fx-usd", Currency: "USD"}:  10000,
		{AccountID: "fx-eur", Currency: "EUR"}:  -9200,
		{AccountID: "bob", Currency: "EUR"}:     9200,
		{AccountID: "reserve", Currency: "USD"}: -10000,
	}
	for key, balance := range want {
		if got := l.Balance(key); got != balance {
			t.Errorf("balance %s = %d, want %d", key, got, balance)
		}
	}
	assertInvariants(t, l)
}

func TestWalletsAppearLazilyAndListSorted(t *testing.T) {
	l := setupLedger(t, "bob", "alice")
	aliceUSD := WalletKey{AccountID: "alice", Currency: "USD"}

	if _, ok := l.Wallet(aliceUSD); ok {
		t.Fatal("wallet exists before any posting")
	}
	if got := l.Balance(aliceUSD); got != 0 {
		t.Errorf("Balance of missing wallet = %d, want 0", got)
	}

	fund(t, l, "alice", "USD", 500)
	w, ok := l.Wallet(aliceUSD)
	if !ok || w.BalanceMinor != 500 || w.Key != aliceUSD {
		t.Fatalf("wallet = %+v ok=%v, want 500", w, ok)
	}

	wallets := l.Wallets()
	if len(wallets) != 2 {
		t.Fatalf("wallets = %d, want 2", len(wallets))
	}
	if wallets[0].Key.AccountID != "alice" || wallets[1].Key.AccountID != "reserve" {
		t.Errorf("wallets not sorted by account ID: %+v", wallets)
	}
}

func TestLedgerViewsAreImmutable(t *testing.T) {
	l := setupLedger(t, "alice", "bob")
	fund(t, l, "alice", "USD", 10000)

	req := PostRequest{
		Kind:     KindTransfer,
		Postings: []Posting{mustPosting("alice", "USD", -1000), mustPosting("bob", "USD", 1000)},
	}
	res := mustPost(t, l, req)
	entryID := res.Entry.ID

	// Tampering with the returned copy must not reach the ledger.
	res.Entry.Description = "tampered"
	res.Entry.Postings[0].Amount.Minor = -999999
	req.Postings[0].Amount.Minor = -999999

	stored, ok := l.Entry(entryID)
	if !ok {
		t.Fatal("posted entry not found")
	}
	if stored.Description == "tampered" {
		t.Error("description tampering leaked into the ledger")
	}
	if stored.Postings[0].Amount.Minor != -1000 {
		t.Errorf("posting tampering leaked into the ledger: %d", stored.Postings[0].Amount.Minor)
	}

	// Tampering with a fetched copy must not affect later reads.
	stored.Postings[1].Amount.Minor = 0
	again, _ := l.Entry(entryID)
	if again.Postings[1].Amount.Minor != 1000 {
		t.Errorf("second read shows tampered posting: %d", again.Postings[1].Amount.Minor)
	}
	for _, e := range l.Entries() {
		if err := ValidateEntry(e.Kind, e.Postings); err != nil {
			t.Fatalf("ledger history corrupted: %v", err)
		}
	}
	assertInvariants(t, l)
}

func TestPostAppliesLongHistoryConsistently(t *testing.T) {
	l := setupLedger(t, "alice", "bob", "carol")
	fund(t, l, "alice", "USD", 100000)
	fund(t, l, "bob", "EUR", 80000)

	for i := 0; i < 25; i++ {
		mustPost(t, l, PostRequest{
			Kind:     KindTransfer,
			Postings: []Posting{mustPosting("alice", "USD", -100), mustPosting("bob", "USD", 100)},
		})
		mustPost(t, l, PostRequest{
			Kind:     KindTransfer,
			Postings: []Posting{mustPosting("bob", "EUR", -40), mustPosting("carol", "EUR", 40)},
		})
	}

	if got := l.Balance(WalletKey{AccountID: "alice", Currency: "USD"}); got != 97500 {
		t.Errorf("alice USD = %d, want 97500", got)
	}
	if got := l.Balance(WalletKey{AccountID: "bob", Currency: "USD"}); got != 2500 {
		t.Errorf("bob USD = %d, want 2500", got)
	}
	if got := l.Balance(WalletKey{AccountID: "bob", Currency: "EUR"}); got != 79000 {
		t.Errorf("bob EUR = %d, want 79000", got)
	}
	if got := l.Balance(WalletKey{AccountID: "carol", Currency: "EUR"}); got != 1000 {
		t.Errorf("carol EUR = %d, want 1000", got)
	}
	if l.EntryCount() != 52 {
		t.Errorf("entry count = %d, want 52", l.EntryCount())
	}
	assertInvariants(t, l)
}
