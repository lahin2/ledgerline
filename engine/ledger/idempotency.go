package ledger

import (
	"crypto/sha256"
	"fmt"
	"sync"
	"time"
)

// IdempotencyState is the lifecycle of an idempotency record.
type IdempotencyState string

const (
	StateInFlight  IdempotencyState = "in_flight"
	StateSucceeded IdempotencyState = "succeeded"
	StateFailed    IdempotencyState = "failed"
)

// IdempotencyRecord is the stored result of one guarded request. Only the
// lifecycle columns change; a succeeded record's journal entry reference and
// request hash are written once.
type IdempotencyRecord struct {
	Scope          string
	Key            string
	RequestHash    [sha256.Size]byte
	State          IdempotencyState
	JournalEntryID string
	Error          string
	LockedUntil    time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
	ExpiresAt      time.Time
}

// Reservation is the outcome of presenting a (scope, key) pair to the store.
type Reservation int

const (
	// ReservationAcquired means the key was unused and the caller now owns
	// an in-flight record for it.
	ReservationAcquired Reservation = iota
	// ReservationReplayed means an identical request already succeeded; the
	// stored result should be returned without executing again.
	ReservationReplayed
	// ReservationInFlight means an identical request is still executing.
	ReservationInFlight
	// ReservationConflict means the key was already used for a different
	// request payload.
	ReservationConflict
	// ReservationRetrying means a previous attempt failed or its lease
	// expired; the caller now owns a fresh in-flight record for the key.
	ReservationRetrying
)

func (r Reservation) String() string {
	switch r {
	case ReservationAcquired:
		return "acquired"
	case ReservationReplayed:
		return "replayed"
	case ReservationInFlight:
		return "in_flight"
	case ReservationConflict:
		return "conflict"
	case ReservationRetrying:
		return "retrying"
	default:
		return fmt.Sprintf("Reservation(%d)", int(r))
	}
}

const (
	defaultIdempotencyTTL   = 24 * time.Hour
	defaultIdempotencyLease = time.Minute
)

// IdempotencyStore is an in-memory, mutex-guarded store of idempotency
// records keyed by (scope, key). It hands out in-flight reservations with a
// lease so a crashed caller cannot pin a key forever, replays the stored
// result of succeeded requests, and detects key reuse with a different
// payload via the request hash.
type IdempotencyStore struct {
	mu      sync.Mutex
	records map[string]IdempotencyRecord
	ttl     time.Duration
	lease   time.Duration
	now     func() time.Time
}

// IdempotencyOption configures a store.
type IdempotencyOption func(*IdempotencyStore)

// WithIdempotencyClock replaces the store's clock, for deterministic tests.
func WithIdempotencyClock(now func() time.Time) IdempotencyOption {
	return func(s *IdempotencyStore) { s.now = now }
}

// WithIdempotencyTTL sets how long records are retained for replay.
func WithIdempotencyTTL(ttl time.Duration) IdempotencyOption {
	return func(s *IdempotencyStore) {
		if ttl > 0 {
			s.ttl = ttl
		}
	}
}

// WithIdempotencyLease sets the default in-flight lease applied when Begin is
// not given an explicit lease.
func WithIdempotencyLease(lease time.Duration) IdempotencyOption {
	return func(s *IdempotencyStore) {
		if lease > 0 {
			s.lease = lease
		}
	}
}

// NewIdempotencyStore returns an empty store with a 24 hour retention window.
func NewIdempotencyStore(opts ...IdempotencyOption) *IdempotencyStore {
	s := &IdempotencyStore{
		records: make(map[string]IdempotencyRecord),
		ttl:     defaultIdempotencyTTL,
		lease:   defaultIdempotencyLease,
		now:     time.Now,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

func idempotencyRecordKey(scope, key string) string { return scope + "\x00" + key }

// Begin presents a request fingerprint for (scope, key) and returns the
// caller's reservation outcome. A non-positive lease uses the store default.
func (s *IdempotencyStore) Begin(scope, key string, hash [sha256.Size]byte, lease time.Duration) (Reservation, IdempotencyRecord, error) {
	if scope == "" {
		return 0, IdempotencyRecord{}, fmt.Errorf("%w: empty scope", ErrInvalidIdempotencyKey)
	}
	if key == "" {
		return 0, IdempotencyRecord{}, fmt.Errorf("%w: empty key", ErrInvalidIdempotencyKey)
	}
	if lease <= 0 {
		lease = s.lease
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now()
	id := idempotencyRecordKey(scope, key)
	rec, ok := s.records[id]
	if ok && !now.Before(rec.ExpiresAt) {
		delete(s.records, id)
		ok = false
	}
	if !ok {
		s.records[id] = IdempotencyRecord{
			Scope:       scope,
			Key:         key,
			RequestHash: hash,
			State:       StateInFlight,
			LockedUntil: now.Add(lease),
			CreatedAt:   now,
			UpdatedAt:   now,
			ExpiresAt:   now.Add(s.ttl),
		}
		return ReservationAcquired, s.records[id], nil
	}

	switch rec.State {
	case StateSucceeded:
		if rec.RequestHash != hash {
			return ReservationConflict, rec, nil
		}
		return ReservationReplayed, rec, nil
	case StateInFlight:
		if now.Before(rec.LockedUntil) {
			return ReservationInFlight, rec, nil
		}
	case StateFailed:
		// A failed request wrote no ledger effects, so the same key may be
		// retried with a fresh reservation.
	default:
		return 0, IdempotencyRecord{}, fmt.Errorf("%w: %q in store", ErrInvalidIdempotencyState, rec.State)
	}

	rec.State = StateInFlight
	rec.RequestHash = hash
	rec.JournalEntryID = ""
	rec.Error = ""
	rec.LockedUntil = now.Add(lease)
	rec.UpdatedAt = now
	rec.ExpiresAt = now.Add(s.ttl)
	s.records[id] = rec
	return ReservationRetrying, rec, nil
}

// Succeed finalizes a reserved key as succeeded, storing the journal entry it
// produced. The record must be in flight under a reservation held by the
// caller.
func (s *IdempotencyStore) Succeed(scope, key, journalEntryID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now()
	id := idempotencyRecordKey(scope, key)
	rec, ok := s.records[id]
	if !ok {
		return fmt.Errorf("%w: scope=%s key=%s", ErrUnknownIdempotencyRecord, scope, key)
	}
	if rec.State != StateInFlight {
		return fmt.Errorf("%w: scope=%s key=%s is %q", ErrInvalidIdempotencyState, scope, key, rec.State)
	}
	rec.State = StateSucceeded
	rec.JournalEntryID = journalEntryID
	rec.LockedUntil = time.Time{}
	rec.UpdatedAt = now
	s.records[id] = rec
	return nil
}

// Fail finalizes a reserved key as failed, storing the error text for
// diagnostics. The key becomes retryable.
func (s *IdempotencyStore) Fail(scope, key, msg string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now()
	id := idempotencyRecordKey(scope, key)
	rec, ok := s.records[id]
	if !ok {
		return fmt.Errorf("%w: scope=%s key=%s", ErrUnknownIdempotencyRecord, scope, key)
	}
	if rec.State != StateInFlight {
		return fmt.Errorf("%w: scope=%s key=%s is %q", ErrInvalidIdempotencyState, scope, key, rec.State)
	}
	rec.State = StateFailed
	rec.Error = msg
	rec.LockedUntil = time.Time{}
	rec.UpdatedAt = now
	s.records[id] = rec
	return nil
}

// Get returns a copy of the record for (scope, key), if present.
func (s *IdempotencyStore) Get(scope, key string) (IdempotencyRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rec, ok := s.records[idempotencyRecordKey(scope, key)]
	return rec, ok
}

// Len returns the number of retained records.
func (s *IdempotencyStore) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.records)
}
