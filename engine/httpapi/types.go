package httpapi

import (
	"time"

	"github.com/lahin2/ledgerline/engine/ledger"
)

// WalletKey aliases the ledger's wallet identity so HTTP-layer wallet
// references can be passed straight into ledger APIs.
type WalletKey = ledger.WalletKey

type Money struct {
	AmountMinor int64  `json:"amount_minor"`
	Currency    string `json:"currency"`
}

type CreateChargeRequest struct {
	Amount              *Money            `json:"amount"`
	DestinationWalletID string            `json:"destination_wallet_id"`
	SourceReference     string            `json:"source_reference"`
	Description         string            `json:"description"`
	Metadata            map[string]string `json:"metadata"`
}

type RefundChargeRequest struct {
	Amount *Money `json:"amount"`
}

type CreateWalletRequest struct {
	AccountID string `json:"account_id"`
	Currency  string `json:"currency"`
}

type CreateTransferRequest struct {
	SourceWalletID      string            `json:"source_wallet_id"`
	DestinationWalletID string            `json:"destination_wallet_id"`
	Amount              *Money            `json:"amount"`
	Description         string            `json:"description"`
	FxRateID            string            `json:"fx_rate_id"`
	Metadata            map[string]string `json:"metadata"`
}

type Error struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	TraceID string         `json:"trace_id,omitempty"`
	Details map[string]any `json:"details,omitempty"`
}

type Charge struct {
	ID                  string    `json:"id"`
	IdempotencyKey      string    `json:"idempotency_key"`
	Amount              Money     `json:"amount"`
	DestinationWalletID string    `json:"destination_wallet_id"`
	SourceReference     string    `json:"source_reference"`
	Status              string    `json:"status"`
	JournalEntryID      string    `json:"journal_entry_id"`
	RiskDecisionID      string    `json:"risk_decision_id"`
	CreatedAt           time.Time `json:"created_at"`
}

type Wallet struct {
	ID             string    `json:"id"`
	AccountID      string    `json:"account_id"`
	Currency       string    `json:"currency"`
	Status         string    `json:"status"`
	BalanceMinor   int64     `json:"balance_minor"`
	HoldMinor      int64     `json:"hold_minor"`
	AvailableMinor int64     `json:"available_minor"`
	Version        int64     `json:"version"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type Balance struct {
	Balance   Money `json:"balance"`
	Hold      Money `json:"hold"`
	Available Money `json:"available"`
}

type FxRate struct {
	ID            string    `json:"id"`
	BaseCurrency  string    `json:"base_currency"`
	QuoteCurrency string    `json:"quote_currency"`
	RateNum       int64     `json:"rate_num"`
	RateDen       int64     `json:"rate_den"`
	Provider      string    `json:"provider"`
	AsOf          time.Time `json:"as_of"`
	ExpiresAt     time.Time `json:"expires_at"`
}

type Transfer struct {
	ID                  string    `json:"id"`
	IdempotencyKey      string    `json:"idempotency_key"`
	SourceWalletID      string    `json:"source_wallet_id"`
	DestinationWalletID string    `json:"destination_wallet_id"`
	SourceAmount        Money     `json:"source_amount"`
	DestinationAmount   Money     `json:"destination_amount"`
	FxRate              *FxRate   `json:"fx_rate"`
	Status              string    `json:"status"`
	JournalEntryID      string    `json:"journal_entry_id"`
	RiskDecisionID      string    `json:"risk_decision_id"`
	Description         string    `json:"description"`
	CreatedAt           time.Time `json:"created_at"`
}

type WalletList struct {
	Data          []Wallet `json:"data"`
	NextPageToken string   `json:"next_page_token,omitempty"`
}

type TransferList struct {
	Data          []Transfer `json:"data"`
	NextPageToken string     `json:"next_page_token,omitempty"`
}
