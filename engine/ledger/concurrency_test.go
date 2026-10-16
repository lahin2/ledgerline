package ledger

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
)

func TestConcurrentTransfersConserveTotal(t *testing.T) {
	l := setupLedger(t, "alice", "bob")
	fund(t, l, "alice", "USD", 1_000_000)
	fund(t, l, "bob", "USD", 1_000_000)

	const workers = 8
	const perWorker = 50
	const amount = int64(1000)

	var start sync.WaitGroup
	var done sync.WaitGroup
	var failures atomic.Int64
	start.Add(1)
	done.Add(workers)
	for w := 0; w < workers; w++ {
		go func(w int) {
			defer done.Done()
			start.Wait()
			for i := 0; i < perWorker; i++ {
				from, to := "alice", "bob"
				if i%2 == 1 {
					from, to = to, from
				}
				_, err := l.Post(PostRequest{
					Kind:             KindTransfer,
					Postings:         []Posting{mustPosting(from, "USD", -amount), mustPosting(to, "USD", amount)},
					IdempotencyKey:   fmt.Sprintf("w%d-i%d", w, i),
					IdempotencyScope: "test",
				})
				if err != nil {
					failures.Add(1)
					t.Errorf("worker %d transfer %d: %v", w, i, err)
				}
			}
		}(w)
	}
	start.Done()
	done.Wait()

	if failures.Load() != 0 {
		t.Fatalf("%d concurrent transfers failed", failures.Load())
	}
	alice := l.Balance(WalletKey{AccountID: "alice", Currency: "USD"})
	bob := l.Balance(WalletKey{AccountID: "bob", Currency: "USD"})
	if alice+bob != 2_000_000 {
		t.Fatalf("total = %d, want 2000000 (alice=%d bob=%d)", alice+bob, alice, bob)
	}
	if alice < 0 || bob < 0 {
		t.Fatalf("negative customer balance: alice=%d bob=%d", alice, bob)
	}
	if want := 2 + workers*perWorker; l.EntryCount() != want {
		t.Fatalf("entry count = %d, want %d", l.EntryCount(), want)
	}
	assertInvariants(t, l)
}

func TestConcurrentSpendsCannotOverdraft(t *testing.T) {
	l := setupLedger(t, "alice")
	fund(t, l, "alice", "USD", 100)

	const workers = 40
	const amount = int64(10)

	var start sync.WaitGroup
	var done sync.WaitGroup
	var accepted atomic.Int64
	var rejected atomic.Int64
	start.Add(1)
	done.Add(workers)
	for w := 0; w < workers; w++ {
		go func(w int) {
			defer done.Done()
			start.Wait()
			_, err := l.Post(PostRequest{
				Kind: KindPayout,
				Postings: []Posting{
					mustPosting("alice", "USD", -amount),
					mustPosting("reserve", "USD", amount),
				},
				IdempotencyKey:   fmt.Sprintf("spend-%d", w),
				IdempotencyScope: "test",
			})
			switch {
			case err == nil:
				accepted.Add(1)
			case errors.Is(err, ErrInsufficientFunds):
				rejected.Add(1)
			default:
				t.Errorf("worker %d: unexpected error %v", w, err)
			}
		}(w)
	}
	start.Done()
	done.Wait()

	// 100 minor units at 10 per spend: exactly ten can succeed no matter how
	// the goroutines interleave.
	if accepted.Load() != 10 || rejected.Load() != 30 {
		t.Fatalf("accepted=%d rejected=%d, want 10 and 30", accepted.Load(), rejected.Load())
	}
	if got := l.Balance(WalletKey{AccountID: "alice", Currency: "USD"}); got != 0 {
		t.Fatalf("alice balance = %d, want 0", got)
	}
	if got := l.Balance(WalletKey{AccountID: "reserve", Currency: "USD"}); got != 0 {
		t.Fatalf("reserve balance = %d, want 0", got)
	}
	if l.EntryCount() != 11 {
		t.Fatalf("entry count = %d, want 11", l.EntryCount())
	}
	assertInvariants(t, l)
}

func TestConcurrentSameIdempotencyKeyPostsOnce(t *testing.T) {
	l := setupLedger(t, "alice", "bob")
	fund(t, l, "alice", "USD", 10000)

	req := PostRequest{
		Kind:             KindTransfer,
		Description:      "single-flight payment",
		Postings:         []Posting{mustPosting("alice", "USD", -500), mustPosting("bob", "USD", 500)},
		IdempotencyKey:   "single-flight",
		IdempotencyScope: "account:alice",
	}

	const workers = 32
	var start sync.WaitGroup
	var done sync.WaitGroup
	ids := make([]string, workers)
	replayed := make([]bool, workers)
	start.Add(1)
	done.Add(workers)
	for w := 0; w < workers; w++ {
		go func(w int) {
			defer done.Done()
			start.Wait()
			res, err := l.Post(req)
			if err != nil {
				t.Errorf("worker %d: %v", w, err)
				return
			}
			ids[w] = res.Entry.ID
			replayed[w] = res.Replayed
		}(w)
	}
	start.Done()
	done.Wait()

	written := 0
	for w := 0; w < workers; w++ {
		if ids[w] == "" {
			t.Fatalf("worker %d produced no entry", w)
		}
		if ids[w] != ids[0] {
			t.Fatalf("worker %d posted a different entry: %s vs %s", w, ids[w], ids[0])
		}
		if !replayed[w] {
			written++
		}
	}
	if written != 1 {
		t.Fatalf("fresh writes = %d, want exactly 1", written)
	}
	if l.EntryCount() != 2 {
		t.Fatalf("entry count = %d, want 2 (funding + one transfer)", l.EntryCount())
	}
	if got := l.Balance(WalletKey{AccountID: "bob", Currency: "USD"}); got != 500 {
		t.Fatalf("bob balance = %d, want 500 (posted once)", got)
	}
	assertInvariants(t, l)
}

func TestConcurrentCreateAccountRejectsDuplicateIDs(t *testing.T) {
	l, _ := newTestLedger(t)

	const workers = 16
	var start sync.WaitGroup
	var done sync.WaitGroup
	var created atomic.Int64
	start.Add(1)
	done.Add(workers)
	for w := 0; w < workers; w++ {
		go func() {
			defer done.Done()
			start.Wait()
			_, err := l.CreateAccount(CreateAccountRequest{
				ID:        "contended",
				Type:      AccountTypeLiability,
				OwnerType: OwnerCustomer,
			})
			switch {
			case err == nil:
				created.Add(1)
			case errors.Is(err, ErrDuplicateAccount):
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	start.Done()
	done.Wait()

	if created.Load() != 1 {
		t.Fatalf("created = %d, want exactly 1", created.Load())
	}
	if len(l.Accounts()) != 1 {
		t.Fatalf("accounts = %d, want 1", len(l.Accounts()))
	}
}

func TestConcurrentReadersSeeBalancedSnapshots(t *testing.T) {
	l := setupLedger(t, "alice", "bob")
	fund(t, l, "alice", "USD", 1_000_000)

	const writers = 4
	const perWriter = 40
	const readers = 4

	var start sync.WaitGroup
	var done sync.WaitGroup
	var writersDone sync.WaitGroup
	stop := make(chan struct{})
	start.Add(1)
	writersDone.Add(writers)
	done.Add(writers + readers)

	for w := 0; w < writers; w++ {
		go func(w int) {
			defer done.Done()
			defer writersDone.Done()
			start.Wait()
			for i := 0; i < perWriter; i++ {
				from, to := "alice", "bob"
				if i%2 == 1 {
					from, to = to, from
				}
				if _, err := l.Post(PostRequest{
					Kind:             KindTransfer,
					Postings:         []Posting{mustPosting(from, "USD", -10), mustPosting(to, "USD", 10)},
					IdempotencyKey:   fmt.Sprintf("r%d-i%d", w, i),
					IdempotencyScope: "test",
				}); err != nil {
					t.Errorf("writer %d: %v", w, err)
				}
			}
		}(w)
	}
	go func() {
		writersDone.Wait()
		close(stop)
	}()
	for r := 0; r < readers; r++ {
		go func() {
			defer done.Done()
			start.Wait()
			for {
				select {
				case <-stop:
					return
				default:
				}
				for _, e := range l.Entries() {
					totals, err := e.BalanceByCurrency()
					if err != nil {
						t.Errorf("reader saw corrupt entry %s: %v", e.ID, err)
						return
					}
					for cur, total := range totals {
						if total != 0 {
							t.Errorf("reader saw unbalanced entry %s in %s: %d", e.ID, cur, total)
							return
						}
					}
				}
				_ = l.Balance(WalletKey{AccountID: "alice", Currency: "USD"})
				_ = l.EntryCount()
			}
		}()
	}
	start.Done()
	done.Wait()

	if got := l.Balance(WalletKey{AccountID: "alice", Currency: "USD"}) + l.Balance(WalletKey{AccountID: "bob", Currency: "USD"}); got != 1_000_000 {
		t.Fatalf("total = %d, want 1000000", got)
	}
	if l.EntryCount() != 1+writers*perWriter {
		t.Fatalf("entry count = %d, want %d", l.EntryCount(), 1+writers*perWriter)
	}
	assertInvariants(t, l)
}
