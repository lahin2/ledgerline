package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"

	"github.com/lahin2/ledgerline/engine/ledger"
)

type Option func(*Server)

type Server struct {
	ledger       *ledger.Ledger
	scorer       RiskScorer
	mu           sync.Mutex
	idToKey      map[string]WalletKey
	keyToID      map[WalletKey]string
	charges      map[string]Charge
	chargesByKey map[string]Charge
	transfers    map[string]Transfer
}

func WithRiskScorer(sc RiskScorer) Option {
	return func(s *Server) { s.scorer = sc }
}

func NewAPI(l *ledger.Ledger, opts ...Option) *Server {
	s := &Server{
		ledger:       l,
		scorer:       NewAllowAll(),
		idToKey:      make(map[string]WalletKey),
		keyToID:      make(map[WalletKey]string),
		charges:      make(map[string]Charge),
		chargesByKey: make(map[string]Charge),
		transfers:    make(map[string]Transfer),
	}
	for _, opt := range opts {
		opt(s)
	}
	if s.scorer == nil {
		s.scorer = NewAllowAll()
	}
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.route(w, r)
}

func (s *Server) route(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	if !strings.HasPrefix(path, "/v1/") {
		s.writeError(w, http.StatusNotFound, "not_found", "unknown path "+path)
		return
	}
	segs := strings.Split(strings.Trim(path, "/"), "/")
	segs = segs[1:]
	switch {
	case len(segs) == 1 && segs[0] == "charges":
		if r.Method != http.MethodPost {
			s.writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
			return
		}
		s.createCharge(w, r)
	case len(segs) == 2 && segs[0] == "charges":
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET required")
			return
		}
		s.getCharge(w, r, segs[1])
	case len(segs) == 3 && segs[0] == "charges" && segs[2] == "refunds":
		if r.Method != http.MethodPost {
			s.writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
			return
		}
		s.refundCharge(w, r, segs[1])
	case len(segs) == 1 && segs[0] == "wallets":
		switch r.Method {
		case http.MethodPost:
			s.createWallet(w, r)
		case http.MethodGet:
			s.listWallets(w, r)
		default:
			s.writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST or GET required")
		}
	case len(segs) == 2 && segs[0] == "wallets":
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET required")
			return
		}
		s.getWallet(w, r, segs[1])
	case len(segs) == 3 && segs[0] == "wallets" && segs[2] == "balance":
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET required")
			return
		}
		s.getWalletBalance(w, r, segs[1])
	case len(segs) == 1 && segs[0] == "transfers":
		switch r.Method {
		case http.MethodPost:
			s.createTransfer(w, r)
		case http.MethodGet:
			s.listTransfers(w, r)
		default:
			s.writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST or GET required")
		}
	case len(segs) == 2 && segs[0] == "transfers":
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET required")
			return
		}
		s.getTransfer(w, r, segs[1])
	default:
		s.writeError(w, http.StatusNotFound, "not_found", "unknown path")
	}
}

func (s *Server) writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	if err := enc.Encode(v); err != nil {
		return
	}
}

func (s *Server) writeError(w http.ResponseWriter, status int, code, message string) {
	s.writeJSON(w, status, Error{Code: code, Message: message})
}

func (s *Server) decodeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, "bad_request", "cannot read request body")
		return false
	}
	if len(body) == 0 {
		return true
	}
	if err := json.Unmarshal(body, v); err != nil {
		s.writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return false
	}
	return true
}

func idempotencyKey(r *http.Request) (string, bool) {
	k := r.Header.Get("Idempotency-Key")
	if k == "" {
		return "", false
	}
	return k, true
}
