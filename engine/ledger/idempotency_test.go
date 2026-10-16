package ledger

import (
	"crypto/sha256"
	"errors"
	"sync"
	"testing"
	"time"
)

// manualClock is a deterministically advanced clock shared by tests.
type manualClock struct {
	mu sync.Mutex
	t  time.Time
}

func newManualClock() *manualClock {
	return &manualClock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
}

func (c *manualClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *manualClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func testHash(s string) [sha256.Size]byte { return sha256.Sum256([]byte(s)) }

func TestIdempotencyAcquireThenReplay(t *testing.T) {
	clock := newManualClock()
	store := NewIdempotencyStore(WithIdempotencyClock(clock.Now))
	hash := testHash("request-1")

	res, rec, err := store.Begin("account:alice", "key-1", hash, 0)
	if err != nil || res != ReservationAcquired {
		t.Fatalf("Begin: res=%v err=%v, want acquired", res, err)
	}
	if rec.State != StateInFlight || rec.LockedUntil.IsZero() {
		t.Fatalf("record = %+v, want in_flight with lease", rec)
	}

	if err := store.Succeed("account:alice", "key-1", "entry-1"); err != nil {
		t.Fatalf("Succeed: %v", err)
	}

	res, rec, err = store.Begin("account:alice", "key-1", hash, 0)
	if err != nil || res != ReservationReplayed {
		t.Fatalf("replay Begin: res=%v err=%v, want replayed", res, err)
	}
	if rec.JournalEntryID != "entry-1" {
		t.Errorf("replayed entry = %q, want entry-1", rec.JournalEntryID)
	}
	if rec.RequestHash != hash {
		t.Errorf("replayed hash = %x, want %x", rec.RequestHash, hash)
	}
	if store.Len() != 1 {
		t.Errorf("Len = %d, want 1", store.Len())
	}
}

func TestIdempotencyKeyReuseConflict(t *testing.T) {
	store := NewIdempotencyStore(WithIdempotencyClock(newManualClock().Now))
	if _, _, err := store.Begin("account:alice", "key-1", testHash("a"), 0); err != nil {
		t.Fatal(err)
	}
	if err := store.Succeed("account:alice", "key-1", "entry-1"); err != nil {
		t.Fatal(err)
	}

	res, _, err := store.Begin("account:alice", "key-1", testHash("b"), 0)
	if err != nil || res != ReservationConflict {
		t.Fatalf("Begin with different hash: res=%v err=%v, want conflict", res, err)
	}
}

func TestIdempotencyScopesAreIndependent(t *testing.T) {
	store := NewIdempotencyStore(WithIdempotencyClock(newManualClock().Now))
	res, _, err := store.Begin("account:alice", "key-1", testHash("a"), 0)
	if err != nil || res != ReservationAcquired {
		t.Fatalf("alice: res=%v err=%v", res, err)
	}
	res, _, err = store.Begin("account:bob", "key-1", testHash("b"), 0)
	if err != nil || res != ReservationAcquired {
		t.Fatalf("bob with same key text: res=%v err=%v, want independent acquisition", res, err)
	}
}

func TestIdempotencyInFlightBlocks(t *testing.T) {
	clock := newManualClock()
	store := NewIdempotencyStore(WithIdempotencyClock(clock.Now))
	hash := testHash("a")

	if _, _, err := store.Begin("s", "k", hash, 0); err != nil {
		t.Fatal(err)
	}
	res, _, err := store.Begin("s", "k", hash, 0)
	if err != nil || res != ReservationInFlight {
		t.Fatalf("second Begin: res=%v err=%v, want in_flight", res, err)
	}
}

func TestIdempotencyLeaseExpiryAllowsRetry(t *testing.T) {
	clock := newManualClock()
	store := NewIdempotencyStore(WithIdempotencyClock(clock.Now))
	hash := testHash("a")

	if _, _, err := store.Begin("s", "k", hash, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	clock.Advance(11 * time.Second)

	res, _, err := store.Begin("s", "k", hash, 0)
	if err != nil || res != ReservationRetrying {
		t.Fatalf("Begin after lease expiry: res=%v err=%v, want retrying", res, err)
	}

	// The new owner must be able to finalize; the stale attempt cannot.
	if err := store.Succeed("s", "k", "entry-2"); err != nil {
		t.Fatalf("Succeed after takeover: %v", err)
	}
	if err := store.Succeed("s", "k", "entry-stale"); !errors.Is(err, ErrInvalidIdempotencyState) {
		t.Fatalf("stale Succeed: got %v, want ErrInvalidIdempotencyState", err)
	}
}

func TestIdempotencyFailedRequestIsRetriable(t *testing.T) {
	clock := newManualClock()
	store := NewIdempotencyStore(WithIdempotencyClock(clock.Now))
	hash := testHash("a")

	if _, _, err := store.Begin("s", "k", hash, 0); err != nil {
		t.Fatal(err)
	}
	if err := store.Fail("s", "k", "insufficient funds"); err != nil {
		t.Fatal(err)
	}

	rec, ok := store.Get("s", "k")
	if !ok || rec.State != StateFailed || rec.Error != "insufficient funds" {
		t.Fatalf("record after Fail = %+v, want failed with error", rec)
	}

	res, _, err := store.Begin("s", "k", hash, 0)
	if err != nil || res != ReservationRetrying {
		t.Fatalf("retry after failure: res=%v err=%v, want retrying", res, err)
	}
	if err := store.Succeed("s", "k", "entry-1"); err != nil {
		t.Fatalf("Succeed after retry: %v", err)
	}
}

func TestIdempotencyRetentionExpiry(t *testing.T) {
	clock := newManualClock()
	store := NewIdempotencyStore(WithIdempotencyClock(clock.Now), WithIdempotencyTTL(time.Hour))
	hash := testHash("a")

	if _, _, err := store.Begin("s", "k", hash, 0); err != nil {
		t.Fatal(err)
	}
	if err := store.Succeed("s", "k", "entry-1"); err != nil {
		t.Fatal(err)
	}

	clock.Advance(2 * time.Hour)
	res, rec, err := store.Begin("s", "k", testHash("b"), 0)
	if err != nil || res != ReservationAcquired {
		t.Fatalf("Begin after retention window: res=%v err=%v, want acquired", res, err)
	}
	if rec.JournalEntryID != "" || rec.State != StateInFlight {
		t.Errorf("record after retention expiry = %+v, want fresh in-flight record", rec)
	}
}

func TestIdempotencyFinalizeUnknownKey(t *testing.T) {
	store := NewIdempotencyStore(WithIdempotencyClock(newManualClock().Now))
	if err := store.Succeed("s", "missing", "entry-1"); !errors.Is(err, ErrUnknownIdempotencyRecord) {
		t.Fatalf("Succeed: got %v, want ErrUnknownIdempotencyRecord", err)
	}
	if err := store.Fail("s", "missing", "boom"); !errors.Is(err, ErrUnknownIdempotencyRecord) {
		t.Fatalf("Fail: got %v, want ErrUnknownIdempotencyRecord", err)
	}
}

func TestIdempotencyRejectsEmptyScopeOrKey(t *testing.T) {
	store := NewIdempotencyStore(WithIdempotencyClock(newManualClock().Now))
	if _, _, err := store.Begin("", "k", testHash("a"), 0); !errors.Is(err, ErrInvalidIdempotencyKey) {
		t.Fatalf("empty scope: got %v, want ErrInvalidIdempotencyKey", err)
	}
	if _, _, err := store.Begin("s", "", testHash("a"), 0); !errors.Is(err, ErrInvalidIdempotencyKey) {
		t.Fatalf("empty key: got %v, want ErrInvalidIdempotencyKey", err)
	}
}

func TestIdempotencyConcurrentBeginSingleWinner(t *testing.T) {
	store := NewIdempotencyStore(WithIdempotencyClock(newManualClock().Now))
	hash := testHash("same")

	const workers = 64
	results := make([]Reservation, workers)
	errs := make([]error, workers)
	var start sync.WaitGroup
	var done sync.WaitGroup
	start.Add(1)
	done.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer done.Done()
			start.Wait()
			results[i], _, errs[i] = store.Begin("s", "k", hash, 0)
		}(i)
	}
	start.Done()
	done.Wait()

	counts := map[Reservation]int{}
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d: %v", i, errs[i])
		}
		counts[results[i]]++
	}
	if counts[ReservationAcquired] != 1 {
		t.Fatalf("acquisitions = %d, want exactly 1 (counts=%v)", counts[ReservationAcquired], counts)
	}
	if counts[ReservationReplayed]+counts[ReservationInFlight] != workers-1 {
		t.Fatalf("other outcomes = %v, want the remaining workers replayed or in-flight", counts)
	}
}
