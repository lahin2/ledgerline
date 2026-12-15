package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

type RiskTransaction struct {
	Kind                string
	AmountMinor         int64
	Currency            string
	SourceWalletID      string
	DestinationWalletID string
	SourceReference     string
}

type RiskDecision struct {
	Decision string
	Score    float64
	Reasons  []string
}

type RiskScorer interface {
	Score(ctx context.Context, tx RiskTransaction) (RiskDecision, error)
}

type AllowAll struct{}

func (AllowAll) Score(context.Context, RiskTransaction) (RiskDecision, error) {
	return RiskDecision{Decision: "allow"}, nil
}

func NewAllowAll() RiskScorer {
	return AllowAll{}
}

type HTTPRiskScorer struct {
	URL    string
	Client *http.Client
}

func NewHTTPRiskScorer(url string) *HTTPRiskScorer {
	return &HTTPRiskScorer{URL: url, Client: &http.Client{}}
}

type riskScoreResponse struct {
	Score        float64  `json:"score"`
	Decision     string   `json:"decision"`
	Reasons      []string `json:"reasons"`
	ModelVersion string   `json:"model_version"`
	LatencyMS    int      `json:"latency_ms"`
}

func (h *HTTPRiskScorer) Score(ctx context.Context, tx RiskTransaction) (RiskDecision, error) {
	endpoint := strings.TrimRight(h.URL, "/") + "/v1/risk/score"
	payload := map[string]any{
		"kind":                  tx.Kind,
		"amount_minor":          tx.AmountMinor,
		"currency":              tx.Currency,
		"source_wallet_id":      tx.SourceWalletID,
		"destination_wallet_id": tx.DestinationWalletID,
		"source_reference":      tx.SourceReference,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return RiskDecision{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(string(body)))
	if err != nil {
		return RiskDecision{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := h.Client.Do(req)
	if err != nil {
		return RiskDecision{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return RiskDecision{}, fmt.Errorf("risk scorer returned %d", resp.StatusCode)
	}
	var out riskScoreResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return RiskDecision{}, err
	}
	switch out.Decision {
	case "approve":
		return RiskDecision{Decision: "allow", Score: out.Score, Reasons: out.Reasons}, nil
	case "review":
		return RiskDecision{Decision: "review", Score: out.Score, Reasons: out.Reasons}, nil
	case "decline":
		return RiskDecision{Decision: "decline", Score: out.Score, Reasons: out.Reasons}, nil
	default:
		return RiskDecision{}, fmt.Errorf("risk scorer returned unknown decision %q", out.Decision)
	}
}
