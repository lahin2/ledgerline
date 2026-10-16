package ledger

import (
	"crypto/sha256"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// DefaultIdempotencyScope namespaces idempotency keys when a caller does not
// supply a scope of its own.
const DefaultIdempotencyScope = "default"

// Option configures a Ledger at construction time.
type Option func(*Ledger)

// WithClock replaces the ledger's clock, for deterministic tests.
func WithClock(now func() time.Time) Option {
	return func(l *Ledger) { l.now = now }
}

// WithIdempotencyStore installs a caller-owned store. The store keeps its own
// clock; the ledger only ever calls it while holding its write lock.
func WithIdempotencyStore(store *IdempotencyStore) Option {
	return func(l *Ledger) { l.idem = store }
}

// WithIdempotencyLease sets the in-flight lease the ledger grants when
// reserving a key.
func WithIdempotencyLease(lease time.Duration) Option {
	return func(l *Ledger) {
		if lease > 0 {
			l.lease = lease
		}
	}
}

// walletState is the materialized balance of one (account, currency) wallet.
// Balances are only ever changed by posting an entry; version counts applied
// entries for optimistic-concurrency diagnostics.
type walletState struct {
	key          WalletKey
	balanceMinor int64
	version      int64
	createdAt    time.Time
	updatedAt    time.Time
}

func (w *walletState) view() Wallet {
	return Wallet{
		Key:          w.key,
		BalanceMinor: w.balanceMinor,
		Version:      w.version,
		CreatedAt:    w.createdAt,
		UpdatedAt:    w.updatedAt,
	}
}

// Ledger is an append-only, in-memory double-entry book. A single write lock
// serializes every mutation so that validation, overdraft checks, balance
// updates, and idempotency bookkeeping commit atomically: concurrent spenders
// can never observe a half-applied entry or both pass an insufficient-funds
// check against the same balance. Readers use the read lock and always see a
// fully consistent snapshot.
type Ledger struct {
	mu         sync.RWMutex
	accounts   map[string]Account
	wallets    map[WalletKey]*walletState
	entries    []JournalEntry
	entryIndex map[string]int
	reversedBy map[string]string
	idem       *IdempotencyStore
	now        func() time.Time
	lease      time.Duration
}

// NewLedger returns an empty ledger. By default it owns a private
// idempotency store with a 24 hour retention window.
func NewLedger(opts ...Option) *Ledger {
	l := &Ledger{
		accounts:   make(map[string]Account),
		wallets:    make(map[WalletKey]*walletState),
		entryIndex: make(map[string]int),
		reversedBy: make(map[string]string),
		now:        time.Now,
		lease:      defaultIdempotencyLease,
	}
	for _, opt := range opts {
		opt(l)
	}
	if l.idem == nil {
		l.idem = NewIdempotencyStore(WithIdempotencyClock(l.now))
	}
	return l
}

// CreateAccountRequest registers a new account.
type CreateAccountRequest struct {
	// ID is a stable caller-chosen identifier; one is generated when empty.
	ID string
	// Type selects the book the account belongs to and derives its normal
	// balance.
	Type AccountType
	// OwnerType and OwnerID record who owns the account.
	OwnerType OwnerType
	OwnerID   string
	// AllowNegative overrides the default overdraft policy: platform and
	// external accounts default to allowed, customer and merchant accounts
	// to denied.
	AllowNegative *bool
	Metadata      map[string]string
}

// CreateAccount registers an account with a unique ID.
func (l *Ledger) CreateAccount(req CreateAccountRequest) (Account, error) {
	normal, err := req.Type.NormalBalance()
	if err != nil {
		return Account{}, err
	}
	if !req.OwnerType.Valid() {
		return Account{}, fmt.Errorf("%w: %q", ErrInvalidOwnerType, req.OwnerType)
	}

	allowNegative := req.OwnerType == OwnerPlatform || req.OwnerType == OwnerExternal
	if req.AllowNegative != nil {
		allowNegative = *req.AllowNegative
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	id := req.ID
	if id == "" {
		id = newID()
	}
	if _, exists := l.accounts[id]; exists {
		return Account{}, fmt.Errorf("%w: %s", ErrDuplicateAccount, id)
	}

	acct := Account{
		ID:            id,
		Type:          req.Type,
		OwnerType:     req.OwnerType,
		OwnerID:       req.OwnerID,
		NormalBalance: normal,
		Status:        StatusActive,
		AllowNegative: allowNegative,
		Metadata:      cloneMetadata(req.Metadata),
		CreatedAt:     l.now(),
	}
	l.accounts[id] = acct
	return acct.clone(), nil
}

// SetAccountStatus freezes, closes, or reactivates an account. Frozen and
// closed accounts reject every posting leg.
func (l *Ledger) SetAccountStatus(id string, status Status) (Account, error) {
	if !status.Valid() {
		return Account{}, fmt.Errorf("%w: %q", ErrInvalidStatus, status)
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	acct, ok := l.accounts[id]
	if !ok {
		return Account{}, fmt.Errorf("%w: %s", ErrUnknownAccount, id)
	}
	acct.Status = status
	l.accounts[id] = acct
	return acct.clone(), nil
}

// Account returns a copy of an account by ID.
func (l *Ledger) Account(id string) (Account, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	acct, ok := l.accounts[id]
	if !ok {
		return Account{}, false
	}
	return acct.clone(), true
}

// Accounts returns copies of all accounts, ordered by ID.
func (l *Ledger) Accounts() []Account {
	l.mu.RLock()
	defer l.mu.RUnlock()

	out := make([]Account, 0, len(l.accounts))
	for _, acct := range l.accounts {
		out = append(out, acct.clone())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Wallet returns a copy of the wallet view for an (account, currency) pair.
func (l *Ledger) Wallet(key WalletKey) (Wallet, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	w, ok := l.wallets[key]
	if !ok {
		return Wallet{}, false
	}
	return w.view(), true
}

// Wallets returns copies of all wallets, ordered by account ID then currency.
func (l *Ledger) Wallets() []Wallet {
	l.mu.RLock()
	defer l.mu.RUnlock()

	out := make([]Wallet, 0, len(l.wallets))
	for _, w := range l.wallets {
		out = append(out, w.view())
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Key.AccountID != out[j].Key.AccountID {
			return out[i].Key.AccountID < out[j].Key.AccountID
		}
		return out[i].Key.Currency < out[j].Key.Currency
	})
	return out
}

// Balance returns the wallet's balance in minor units, or zero when the
// wallet has never received a posting. Use Wallet to tell the two apart.
func (l *Ledger) Balance(key WalletKey) int64 {
	l.mu.RLock()
	defer l.mu.RUnlock()

	if w, ok := l.wallets[key]; ok {
		return w.balanceMinor
	}
	return 0
}

// EntryCount returns how many entries have been appended.
func (l *Ledger) EntryCount() int {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return len(l.entries)
}

// Entry returns a deep copy of a journal entry by ID.
func (l *Ledger) Entry(id string) (JournalEntry, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	idx, ok := l.entryIndex[id]
	if !ok {
		return JournalEntry{}, false
	}
	return l.entries[idx].clone(), true
}

// Entries returns deep copies of all journal entries in append order.
func (l *Ledger) Entries() []JournalEntry {
	l.mu.RLock()
	defer l.mu.RUnlock()

	out := make([]JournalEntry, len(l.entries))
	for i := range l.entries {
		out[i] = l.entries[i].clone()
	}
	return out
}

// IsReversed reports whether an entry has been corrected by a reversing
// entry. The original entry itself is never modified.
func (l *Ledger) IsReversed(id string) bool {
	l.mu.RLock()
	defer l.mu.RUnlock()

	_, ok := l.reversedBy[id]
	return ok
}

// ReversingEntry returns the ID of the entry that reverses the given entry.
func (l *Ledger) ReversingEntry(id string) (string, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	reversal, ok := l.reversedBy[id]
	return reversal, ok
}

// IdempotencyStore returns the store guarding this ledger's mutations.
func (l *Ledger) IdempotencyStore() *IdempotencyStore { return l.idem }

// PostRequest is a candidate journal entry plus the idempotency key guarding
// it. A retry of the identical request under the same key replays the stored
// result instead of posting again.
type PostRequest struct {
	Kind          EntryKind
	Description   string
	CurrencyGroup string
	// OccurredAt is the business time of the event; when zero the ledger
	// stamps it with the posting time.
	OccurredAt time.Time
	Postings   []Posting
	// IdempotencyKey is optional at the engine level but expected on every
	// request that arrives from the API edge. IdempotencyScope namespaces
	// the key (default "default").
	IdempotencyKey   string
	IdempotencyScope string
}

// PostResult is the outcome of a successful Post: the appended entry, and
// whether it came from the idempotency replay cache rather than a new write.
type PostResult struct {
	Entry    *JournalEntry
	Replayed bool
}

// Post validates and appends a balanced journal entry, updating every affected
// wallet atomically. Rejected entries change nothing. When the request carries
// an idempotency key, a duplicate of a succeeded request returns the original
// entry with Replayed set, and reuse of the key with a different payload is
// rejected with ErrIdempotencyKeyReuse.
func (l *Ledger) Post(req PostRequest) (*PostResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	postings := normalizePostings(req.Postings)
	scope, key := normalizeScope(req.IdempotencyScope), req.IdempotencyKey
	res, err := l.reserveLocked(scope, key, requestFingerprint(req))
	if err != nil {
		return nil, err
	}
	if res.replayed {
		return l.replayLocked(res.replayID)
	}

	entry, err := l.commitLocked(req, postings, "")
	if err != nil {
		l.finalizeLocked(res, "", err)
		return nil, err
	}
	l.finalizeLocked(res, entry.ID, nil)
	return &PostResult{Entry: entry}, nil
}

// ReverseRequest asks the ledger to correct a posted entry with a new
// reversing entry, guarded by its own idempotency key.
type ReverseRequest struct {
	EntryID string
	// Description overrides the default "reversal of <id>" memo.
	Description      string
	IdempotencyKey   string
	IdempotencyScope string
}

// Reverse posts a balanced adjustment entry that negates every posting of an
// existing entry, returning affected balances to their pre-entry state when
// funds still allow it. History is never rewritten: the original entry stays
// untouched and the new entry records the link in ReversalOf. Each entry can
// be reversed at most once, and a reversing entry cannot itself be reversed.
func (l *Ledger) Reverse(req ReverseRequest) (*PostResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	scope, key := normalizeScope(req.IdempotencyScope), req.IdempotencyKey
	res, err := l.reserveLocked(scope, key, reverseFingerprint(req))
	if err != nil {
		return nil, err
	}
	if res.replayed {
		return l.replayLocked(res.replayID)
	}

	entry, err := l.reverseLocked(req)
	if err != nil {
		l.finalizeLocked(res, "", err)
		return nil, err
	}
	l.finalizeLocked(res, entry.ID, nil)
	return &PostResult{Entry: entry}, nil
}

// reverseLocked builds and commits the negation of an entry. The write lock
// must be held.
func (l *Ledger) reverseLocked(req ReverseRequest) (*JournalEntry, error) {
	idx, ok := l.entryIndex[req.EntryID]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrUnknownEntry, req.EntryID)
	}
	original := l.entries[idx]
	if _, done := l.reversedBy[original.ID]; done {
		return nil, fmt.Errorf("%w: %s", ErrEntryAlreadyReversed, original.ID)
	}
	if original.ReversalOf != "" {
		return nil, fmt.Errorf("%w: %s reverses %s", ErrCannotReverseReversal, original.ID, original.ReversalOf)
	}

	negated := make([]Posting, 0, len(original.Postings))
	for _, p := range original.Postings {
		amount, err := p.Amount.Negate()
		if err != nil {
			return nil, err
		}
		negated = append(negated, Posting{
			Wallet:    p.Wallet,
			Amount:    amount,
			Direction: directionFor(amount.Minor),
			FxRateID:  p.FxRateID,
		})
	}
	description := req.Description
	if description == "" {
		description = "reversal of " + original.ID
	}
	entry, err := l.commitLocked(PostRequest{
		Kind:          KindAdjustment,
		Description:   description,
		CurrencyGroup: original.CurrencyGroup,
		OccurredAt:    original.OccurredAt,
		Postings:      negated,
	}, normalizePostings(negated), original.ID)
	if err != nil {
		return nil, err
	}
	l.reversedBy[original.ID] = entry.ID
	return entry, nil
}

// reservation tracks the idempotency outcome of one mutating call.
type reservation struct {
	scope    string
	key      string
	acquired bool
	replayed bool
	replayID string
}

// reserveLocked runs the idempotency gate. The write lock must be held.
func (l *Ledger) reserveLocked(scope, key string, fingerprint [sha256.Size]byte) (reservation, error) {
	if key == "" {
		return reservation{}, nil
	}
	out, rec, err := l.idem.Begin(scope, key, fingerprint, l.lease)
	if err != nil {
		return reservation{}, err
	}
	switch out {
	case ReservationAcquired, ReservationRetrying:
		return reservation{scope: scope, key: key, acquired: true}, nil
	case ReservationReplayed:
		return reservation{scope: scope, key: key, replayed: true, replayID: rec.JournalEntryID}, nil
	case ReservationInFlight:
		return reservation{}, fmt.Errorf("%w: scope=%s key=%s", ErrIdempotencyInFlight, scope, key)
	case ReservationConflict:
		return reservation{}, fmt.Errorf("%w: scope=%s key=%s", ErrIdempotencyKeyReuse, scope, key)
	default:
		panic(fmt.Sprintf("ledger: unknown reservation outcome %v", out))
	}
}

// replayLocked rebuilds the stored result of a succeeded request. The write
// lock must be held; the entry is cloned so callers cannot reach ledger
// state.
func (l *Ledger) replayLocked(entryID string) (*PostResult, error) {
	idx, ok := l.entryIndex[entryID]
	if !ok {
		return nil, fmt.Errorf("%w: idempotency record references entry %s", ErrUnknownEntry, entryID)
	}
	entry := l.entries[idx].clone()
	return &PostResult{Entry: &entry, Replayed: true}, nil
}

// finalizeLocked records success or failure for a reserved key. The write lock
// must be held. Both calls are infallible here: the reservation was taken
// moments ago against the same store under this lock.
func (l *Ledger) finalizeLocked(r reservation, entryID string, opErr error) {
	if !r.acquired {
		return
	}
	if opErr != nil {
		if err := l.idem.Fail(r.scope, r.key, opErr.Error()); err != nil {
			panic(fmt.Sprintf("ledger: failing reserved idempotency key: %v", err))
		}
		return
	}
	if err := l.idem.Succeed(r.scope, r.key, entryID); err != nil {
		panic(fmt.Sprintf("ledger: completing reserved idempotency key: %v", err))
	}
}

// commitLocked validates an entry and, only if every rule holds, appends it
// and applies the resulting balances. reversalOf links a reversing entry to
// the entry it corrects and must be empty otherwise. The write lock must be
// held. All validation runs before the first mutation, so a rejected entry
// leaves the ledger unchanged.
func (l *Ledger) commitLocked(req PostRequest, postings []Posting, reversalOf string) (*JournalEntry, error) {
	if err := ValidateEntry(req.Kind, postings); err != nil {
		return nil, err
	}

	accounts := make(map[string]Account, len(postings))
	deltas := make(map[WalletKey]int64, len(postings))
	for _, p := range postings {
		acct, ok := l.accounts[p.Wallet.AccountID]
		if !ok {
			return nil, fmt.Errorf("%w: %s", ErrUnknownAccount, p.Wallet.AccountID)
		}
		if acct.Status != StatusActive {
			return nil, fmt.Errorf("%w: %s is %s", ErrAccountNotActive, acct.ID, acct.Status)
		}
		accounts[acct.ID] = acct
		delta, err := addMinor(deltas[p.Wallet], p.Amount.Minor)
		if err != nil {
			return nil, err
		}
		deltas[p.Wallet] = delta
	}

	next := make(map[WalletKey]int64, len(deltas))
	for key, delta := range deltas {
		current := int64(0)
		if w, ok := l.wallets[key]; ok {
			current = w.balanceMinor
		}
		balance, err := addMinor(current, delta)
		if err != nil {
			return nil, err
		}
		if balance < 0 && !accounts[key.AccountID].AllowNegative {
			return nil, fmt.Errorf("%w: account %s wallet %s would hold %d", ErrInsufficientFunds, key.AccountID, key.Currency, balance)
		}
		next[key] = balance
	}

	now := l.now()
	occurred := req.OccurredAt
	if occurred.IsZero() {
		occurred = now
	}
	entry := JournalEntry{
		ID:            newID(),
		Kind:          req.Kind,
		CurrencyGroup: req.CurrencyGroup,
		Description:   req.Description,
		ReversalOf:    reversalOf,
		Postings:      postings,
		OccurredAt:    occurred,
		CreatedAt:     now,
		PostedAt:      now,
	}
	l.entryIndex[entry.ID] = len(l.entries)
	l.entries = append(l.entries, entry)
	for key, balance := range next {
		w, ok := l.wallets[key]
		if !ok {
			w = &walletState{key: key, createdAt: now}
			l.wallets[key] = w
		}
		w.balanceMinor = balance
		w.version++
		w.updatedAt = now
	}

	public := entry.clone()
	return &public, nil
}

func normalizeScope(scope string) string {
	if scope == "" {
		return DefaultIdempotencyScope
	}
	return scope
}

// requestFingerprint canonically hashes a request so the idempotency store can
// detect key reuse with a different payload.
func requestFingerprint(req PostRequest) [sha256.Size]byte {
	var b strings.Builder
	fmt.Fprintf(&b, "kind=%s\x00desc=%s\x00group=%s\x00occurred=%d", req.Kind, req.Description, req.CurrencyGroup, req.OccurredAt.UnixNano())
	for _, p := range req.Postings {
		fmt.Fprintf(&b, "\x00%s|%s|%d|%s", p.Wallet.AccountID, p.Wallet.Currency, p.Amount.Minor, p.FxRateID)
	}
	return sha256.Sum256([]byte(b.String()))
}

// reverseFingerprint hashes a reversal request for idempotency purposes.
func reverseFingerprint(req ReverseRequest) [sha256.Size]byte {
	return sha256.Sum256([]byte("reverse\x00" + req.EntryID + "\x00" + req.Description))
}
