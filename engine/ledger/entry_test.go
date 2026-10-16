package ledger

import (
	"errors"
	"math"
	"regexp"
	"strings"
	"testing"
)

// mustPosting is NewPosting that panics on invalid input; for test fixtures.
func mustPosting(accountID string, currency Currency, minor int64) Posting {
	p, err := NewPosting(accountID, currency, minor)
	if err != nil {
		panic(err)
	}
	return p
}

func TestNewIDFormatAndUniqueness(t *testing.T) {
	pattern := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	seen := make(map[string]bool, 256)
	for i := 0; i < 256; i++ {
		id := newID()
		if !pattern.MatchString(id) {
			t.Fatalf("newID() = %q, want RFC 4122 v4 UUID", id)
		}
		if seen[id] {
			t.Fatalf("newID() repeated %q", id)
		}
		seen[id] = true
	}
}

func TestNewPostingDerivesDirection(t *testing.T) {
	debit, err := NewPosting("alice", "USD", -10000)
	if err != nil {
		t.Fatalf("NewPosting debit: %v", err)
	}
	if debit.Direction != DirectionDebit {
		t.Errorf("negative amount direction = %q, want debit", debit.Direction)
	}
	if debit.Wallet != (WalletKey{AccountID: "alice", Currency: "USD"}) {
		t.Errorf("wallet = %+v", debit.Wallet)
	}

	credit, err := NewPosting("bob", "EUR", 250)
	if err != nil {
		t.Fatalf("NewPosting credit: %v", err)
	}
	if credit.Direction != DirectionCredit {
		t.Errorf("positive amount direction = %q, want credit", credit.Direction)
	}
}

func TestNewPostingRejectsInvalid(t *testing.T) {
	if _, err := NewPosting("alice", "USD", 0); !errors.Is(err, ErrZeroAmount) {
		t.Errorf("zero amount: got %v, want ErrZeroAmount", err)
	}
	if _, err := NewPosting("alice", "usd", 100); !errors.Is(err, ErrInvalidCurrency) {
		t.Errorf("lowercase currency: got %v, want ErrInvalidCurrency", err)
	}
	if _, err := NewPosting("", "USD", 100); !errors.Is(err, ErrInvalidWallet) {
		t.Errorf("empty account: got %v, want ErrInvalidWallet", err)
	}
}

func TestValidateEntry(t *testing.T) {
	cases := []struct {
		name     string
		kind     EntryKind
		postings []Posting
		want     error
	}{
		{
			name:     "balanced transfer",
			kind:     KindTransfer,
			postings: []Posting{mustPosting("alice", "USD", -10000), mustPosting("bob", "USD", 10000)},
		},
		{
			name:     "invalid kind",
			kind:     EntryKind("teleport"),
			postings: []Posting{mustPosting("alice", "USD", -1), mustPosting("bob", "USD", 1)},
			want:     ErrInvalidEntryKind,
		},
		{
			name:     "single posting",
			kind:     KindTransfer,
			postings: []Posting{mustPosting("alice", "USD", -10000)},
			want:     ErrTooFewPostings,
		},
		{
			name:     "no postings",
			kind:     KindTransfer,
			postings: nil,
			want:     ErrTooFewPostings,
		},
		{
			name:     "unbalanced",
			kind:     KindTransfer,
			postings: []Posting{mustPosting("alice", "USD", -10000), mustPosting("bob", "USD", 9999)},
			want:     ErrUnbalancedEntry,
		},
		{
			name: "multi-currency unbalanced in one currency",
			kind: KindFx,
			postings: []Posting{
				mustPosting("alice", "USD", -10000),
				mustPosting("platform:fx", "USD", 10000),
				mustPosting("platform:fx", "EUR", -9000),
				mustPosting("bob", "EUR", 9001),
			},
			want: ErrUnbalancedEntry,
		},
		{
			name: "zero amount leg",
			kind: KindTransfer,
			postings: []Posting{
				mustPosting("alice", "USD", -10000),
				{Wallet: WalletKey{AccountID: "bob", Currency: "USD"}, Amount: NewAmount("USD", 0), Direction: DirectionCredit},
			},
			want: ErrZeroAmount,
		},
		{
			name: "direction disagrees with sign",
			kind: KindTransfer,
			postings: []Posting{
				mustPosting("alice", "USD", -10000),
				{Wallet: WalletKey{AccountID: "bob", Currency: "USD"}, Amount: NewAmount("USD", 10000), Direction: DirectionDebit},
			},
			want: ErrInvalidDirection,
		},
		{
			name: "invalid currency",
			kind: KindTransfer,
			postings: []Posting{
				mustPosting("alice", "USD", -10000),
				{Wallet: WalletKey{AccountID: "bob", Currency: "usd"}, Amount: NewAmount("usd", 10000), Direction: DirectionCredit},
			},
			want: ErrInvalidCurrency,
		},
		{
			name: "posting with empty account",
			kind: KindTransfer,
			postings: []Posting{
				mustPosting("alice", "USD", -10000),
				{Wallet: WalletKey{AccountID: "", Currency: "USD"}, Amount: NewAmount("USD", 10000), Direction: DirectionCredit},
			},
			want: ErrInvalidWallet,
		},
		{
			name:     "self transfer balances",
			kind:     KindTransfer,
			postings: []Posting{mustPosting("alice", "USD", -5), mustPosting("alice", "USD", 5)},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateEntry(tc.kind, tc.postings)
			if tc.want == nil {
				if err != nil {
					t.Fatalf("ValidateEntry: %v", err)
				}
				return
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("ValidateEntry: got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestValidateEntryMultiCurrencyBalanced(t *testing.T) {
	// The USD->EUR conversion shape from docs/architecture.md section 5.
	postings := normalizePostings([]Posting{
		{Wallet: WalletKey{AccountID: "source", Currency: "USD"}, Amount: NewAmount("USD", -10000), FxRateID: "fx-1"},
		{Wallet: WalletKey{AccountID: "platform:fx", Currency: "USD"}, Amount: NewAmount("USD", 10000), FxRateID: "fx-1"},
		{Wallet: WalletKey{AccountID: "platform:fx", Currency: "EUR"}, Amount: NewAmount("EUR", -9200), FxRateID: "fx-1"},
		{Wallet: WalletKey{AccountID: "dest", Currency: "EUR"}, Amount: NewAmount("EUR", 9200), FxRateID: "fx-1"},
	})
	if err := ValidateEntry(KindFx, postings); err != nil {
		t.Fatalf("ValidateEntry: %v", err)
	}
}

func TestValidateEntryOverflow(t *testing.T) {
	postings := normalizePostings([]Posting{
		{Wallet: WalletKey{AccountID: "a", Currency: "USD"}, Amount: NewAmount("USD", math.MaxInt64), Direction: DirectionCredit},
		{Wallet: WalletKey{AccountID: "b", Currency: "USD"}, Amount: NewAmount("USD", math.MaxInt64), Direction: DirectionCredit},
		{Wallet: WalletKey{AccountID: "c", Currency: "USD"}, Amount: NewAmount("USD", math.MinInt64+1), Direction: DirectionDebit},
	})
	err := ValidateEntry(KindTransfer, postings)
	if !errors.Is(err, ErrAmountOverflow) {
		t.Fatalf("ValidateEntry: got %v, want ErrAmountOverflow", err)
	}
}

func TestNormalizePostings(t *testing.T) {
	in := []Posting{
		{Wallet: WalletKey{AccountID: "a", Currency: "USD"}, Amount: NewAmount("USD", -7)},
		{Wallet: WalletKey{AccountID: "b", Currency: "USD"}, Amount: NewAmount("USD", 7), Direction: DirectionCredit, Sequence: 99},
	}
	out := normalizePostings(in)
	if out[0].Direction != DirectionDebit || out[0].Sequence != 0 {
		t.Errorf("leg 0 = %+v, want debit sequence 0", out[0])
	}
	if out[1].Direction != DirectionCredit || out[1].Sequence != 1 {
		t.Errorf("leg 1 = %+v, want credit sequence 1", out[1])
	}
	if in[1].Sequence != 99 {
		t.Errorf("normalizePostings mutated its input: %+v", in[1])
	}
}

func TestEntryCloneIsDeep(t *testing.T) {
	e := JournalEntry{ID: "e1", Postings: []Posting{mustPosting("a", "USD", -1), mustPosting("b", "USD", 1)}}
	c := e.clone()
	c.Postings[0].Amount.Minor = -999
	c.Postings = append(c.Postings, mustPosting("c", "USD", 3))
	if e.Postings[0].Amount.Minor != -1 {
		t.Errorf("clone shared backing array: %+v", e.Postings[0])
	}
	if len(e.Postings) != 2 {
		t.Errorf("clone append leaked into original: %d postings", len(e.Postings))
	}
}

func TestEntryBalanceByCurrency(t *testing.T) {
	e := JournalEntry{Postings: normalizePostings([]Posting{
		{Wallet: WalletKey{AccountID: "a", Currency: "USD"}, Amount: NewAmount("USD", -100)},
		{Wallet: WalletKey{AccountID: "a", Currency: "EUR"}, Amount: NewAmount("EUR", -90)},
		{Wallet: WalletKey{AccountID: "b", Currency: "USD"}, Amount: NewAmount("USD", 100)},
		{Wallet: WalletKey{AccountID: "b", Currency: "EUR"}, Amount: NewAmount("EUR", 90)},
	})}
	totals, err := e.BalanceByCurrency()
	if err != nil {
		t.Fatalf("BalanceByCurrency: %v", err)
	}
	if len(totals) != 2 || totals["USD"] != 0 || totals["EUR"] != 0 {
		t.Fatalf("totals = %v, want USD 0 and EUR 0", totals)
	}
	if e.PostingCount() != 4 {
		t.Errorf("PostingCount = %d, want 4", e.PostingCount())
	}
}

func TestUnbalancedErrorNamesCurrency(t *testing.T) {
	err := ValidateEntry(KindTransfer, []Posting{
		mustPosting("a", "EUR", -100),
		mustPosting("b", "EUR", 99),
	})
	if !errors.Is(err, ErrUnbalancedEntry) || !strings.Contains(err.Error(), "EUR") {
		t.Fatalf("got %v, want ErrUnbalancedEntry mentioning EUR", err)
	}
}
