package ledger

import (
	"errors"
	"testing"
)

func mustReverse(t *testing.T, l *Ledger, req ReverseRequest) *PostResult {
	t.Helper()
	res, err := l.Reverse(req)
	if err != nil {
		t.Fatalf("Reverse(%s): %v", req.EntryID, err)
	}
	return res
}

func transferAndCapture(t *testing.T, l *Ledger, from, to string, currency Currency, amount int64) *JournalEntry {
	t.Helper()
	fund(t, l, "alice", currency, 10000)
	res := mustPost(t, l, PostRequest{
		Kind:        KindTransfer,
		Description: "payment",
		Postings: []Posting{
			mustPosting(from, currency, -amount),
			mustPosting(to, currency, amount),
		},
	})
	return res.Entry
}

func TestReverseRestoresBalances(t *testing.T) {
	l := setupLedger(t, "alice", "bob")
	original := transferAndCapture(t, l, "alice", "bob", "USD", 2500)

	res := mustReverse(t, l, ReverseRequest{EntryID: original.ID})
	reversal := res.Entry

	if reversal.Kind != KindAdjustment {
		t.Errorf("reversal kind = %q, want adjustment", reversal.Kind)
	}
	if reversal.ReversalOf != original.ID {
		t.Errorf("ReversalOf = %q, want %q", reversal.ReversalOf, original.ID)
	}
	if reversal.Description != "reversal of "+original.ID {
		t.Errorf("description = %q", reversal.Description)
	}
	if !reversal.OccurredAt.Equal(original.OccurredAt) {
		t.Errorf("OccurredAt = %v, want original business time %v", reversal.OccurredAt, original.OccurredAt)
	}
	if reversal.PostingCount() != original.PostingCount() {
		t.Fatalf("reversal has %d postings, want %d", reversal.PostingCount(), original.PostingCount())
	}
	for i, p := range reversal.Postings {
		orig := original.Postings[i]
		if p.Wallet != orig.Wallet || p.Amount.Minor != -orig.Amount.Minor {
			t.Errorf("posting %d = %+v, want negation of %+v", i, p, orig)
		}
		if p.Direction != directionFor(p.Amount.Minor) {
			t.Errorf("posting %d direction = %q", i, p.Direction)
		}
	}

	if got := l.Balance(WalletKey{AccountID: "alice", Currency: "USD"}); got != 10000 {
		t.Errorf("alice balance = %d, want 10000 (restored)", got)
	}
	if got := l.Balance(WalletKey{AccountID: "bob", Currency: "USD"}); got != 0 {
		t.Errorf("bob balance = %d, want 0 (restored)", got)
	}
	if !l.IsReversed(original.ID) {
		t.Error("original entry not marked reversed")
	}
	revID, ok := l.ReversingEntry(original.ID)
	if !ok || revID != reversal.ID {
		t.Errorf("ReversingEntry = %q ok=%v, want %q", revID, ok, reversal.ID)
	}

	// The original entry itself is untouched history.
	stored, ok := l.Entry(original.ID)
	if !ok {
		t.Fatal("original entry missing from history")
	}
	if stored.ReversalOf != "" {
		t.Errorf("original entry mutated: ReversalOf = %q", stored.ReversalOf)
	}
	if stored.Postings[0].Amount.Minor != -2500 || stored.Postings[1].Amount.Minor != 2500 {
		t.Errorf("original postings mutated: %+v", stored.Postings)
	}
	assertInvariants(t, l)
}

func TestReverseIsIdempotentWithKey(t *testing.T) {
	l := setupLedger(t, "alice", "bob")
	original := transferAndCapture(t, l, "alice", "bob", "USD", 2500)

	req := ReverseRequest{EntryID: original.ID, IdempotencyKey: "rev-1", IdempotencyScope: "account:alice"}
	first := mustReverse(t, l, req)
	second := mustReverse(t, l, req)

	if first.Replayed || !second.Replayed {
		t.Fatalf("replay flags = %v then %v, want false then true", first.Replayed, second.Replayed)
	}
	if first.Entry.ID != second.Entry.ID {
		t.Fatalf("replay returned different entries: %s vs %s", first.Entry.ID, second.Entry.ID)
	}
	if l.EntryCount() != 3 {
		t.Errorf("entry count = %d, want 3 (funding, transfer, one reversal)", l.EntryCount())
	}
	if got := l.Balance(WalletKey{AccountID: "bob", Currency: "USD"}); got != 0 {
		t.Errorf("bob balance = %d, want 0 (reversed once)", got)
	}
	assertInvariants(t, l)
}

func TestReverseRejectsUnknownEntry(t *testing.T) {
	l := setupLedger(t, "alice")
	if _, err := l.Reverse(ReverseRequest{EntryID: "no-such-entry"}); !errors.Is(err, ErrUnknownEntry) {
		t.Fatalf("got %v, want ErrUnknownEntry", err)
	}
}

func TestReverseRejectsDoubleReversal(t *testing.T) {
	l := setupLedger(t, "alice", "bob")
	original := transferAndCapture(t, l, "alice", "bob", "USD", 2500)
	first := mustReverse(t, l, ReverseRequest{EntryID: original.ID})

	if _, err := l.Reverse(ReverseRequest{EntryID: original.ID}); !errors.Is(err, ErrEntryAlreadyReversed) {
		t.Fatalf("second reversal: got %v, want ErrEntryAlreadyReversed", err)
	}
	if _, err := l.Reverse(ReverseRequest{EntryID: first.Entry.ID}); !errors.Is(err, ErrCannotReverseReversal) {
		t.Fatalf("reversing a reversal: got %v, want ErrCannotReverseReversal", err)
	}
	if l.EntryCount() != 3 {
		t.Errorf("entry count = %d, want 3", l.EntryCount())
	}
	if got := l.Balance(WalletKey{AccountID: "bob", Currency: "USD"}); got != 0 {
		t.Errorf("bob balance = %d, want 0", got)
	}
	assertInvariants(t, l)
}

func TestReverseFailsWhenFundsAlreadySpent(t *testing.T) {
	l := setupLedger(t, "alice", "bob")
	original := transferAndCapture(t, l, "alice", "bob", "USD", 2500)

	// Bob spends the money, so his wallet can no longer give it back.
	mustPost(t, l, PostRequest{
		Kind:     KindPayout,
		Postings: []Posting{mustPosting("bob", "USD", -2500), mustPosting("reserve", "USD", 2500)},
	})

	if _, err := l.Reverse(ReverseRequest{EntryID: original.ID}); !errors.Is(err, ErrInsufficientFunds) {
		t.Fatalf("reversal with spent funds: got %v, want ErrInsufficientFunds", err)
	}
	if l.IsReversed(original.ID) {
		t.Error("failed reversal marked the entry reversed")
	}
	if l.EntryCount() != 3 {
		t.Errorf("entry count = %d, want 3 (no reversal appended)", l.EntryCount())
	}
	assertInvariants(t, l)
}

func TestReverseMultiCurrencyEntryKeepsFxReferences(t *testing.T) {
	l := setupLedger(t, "alice", "bob")
	mustAccount(t, l, "fx-usd", AccountTypeAsset, OwnerPlatform)
	mustAccount(t, l, "fx-eur", AccountTypeAsset, OwnerPlatform)
	fund(t, l, "alice", "USD", 10000)

	fx := mustPost(t, l, PostRequest{
		Kind:          KindFx,
		CurrencyGroup: "usd-eur",
		Postings: []Posting{
			{Wallet: WalletKey{AccountID: "alice", Currency: "USD"}, Amount: NewAmount("USD", -10000), FxRateID: "fx-1"},
			{Wallet: WalletKey{AccountID: "fx-usd", Currency: "USD"}, Amount: NewAmount("USD", 10000), FxRateID: "fx-1"},
			{Wallet: WalletKey{AccountID: "fx-eur", Currency: "EUR"}, Amount: NewAmount("EUR", -9200), FxRateID: "fx-1"},
			{Wallet: WalletKey{AccountID: "bob", Currency: "EUR"}, Amount: NewAmount("EUR", 9200), FxRateID: "fx-1"},
		},
	}).Entry

	reversal := mustReverse(t, l, ReverseRequest{EntryID: fx.ID, Description: "undo conversion"}).Entry
	if reversal.CurrencyGroup != "usd-eur" {
		t.Errorf("currency group = %q, want usd-eur", reversal.CurrencyGroup)
	}
	for _, p := range reversal.Postings {
		if p.FxRateID != "fx-1" {
			t.Errorf("posting %d lost its fx rate reference", p.Sequence)
		}
	}

	want := map[WalletKey]int64{
		{AccountID: "alice", Currency: "USD"}:  10000,
		{AccountID: "fx-usd", Currency: "USD"}: 0,
		{AccountID: "fx-eur", Currency: "EUR"}: 0,
		{AccountID: "bob", Currency: "EUR"}:    0,
	}
	for key, balance := range want {
		if got := l.Balance(key); got != balance {
			t.Errorf("balance %s = %d, want %d", key, got, balance)
		}
	}
	assertInvariants(t, l)
}

func TestReverseIdempotencyKeyReuseWithDifferentEntry(t *testing.T) {
	l := setupLedger(t, "alice", "bob")
	first := transferAndCapture(t, l, "alice", "bob", "USD", 1000)
	second := transferAndCapture(t, l, "alice", "bob", "USD", 2000)

	req := ReverseRequest{EntryID: first.ID, IdempotencyKey: "rev"}
	mustReverse(t, l, req)
	req.EntryID = second.ID
	if _, err := l.Reverse(req); !errors.Is(err, ErrIdempotencyKeyReuse) {
		t.Fatalf("got %v, want ErrIdempotencyKeyReuse", err)
	}
	assertInvariants(t, l)
}
