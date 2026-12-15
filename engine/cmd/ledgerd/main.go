package main

import (
	"flag"
	"fmt"
	"net/http"
	"os"

	"github.com/lahin2/ledgerline/engine/httpapi"
	"github.com/lahin2/ledgerline/engine/ledger"
)

var version = "0.1.0-dev"

func main() {
	showVersion := flag.Bool("version", false, "print the build version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("ledgerline engine %s\n", version)
		return
	}

	addr := os.Getenv("LEDGERLINE_HTTP_ADDR")
	if addr == "" {
		addr = ":8080"
	}

	l := ledger.NewLedger()
	opts := []httpapi.Option{}
	if scorerURL := os.Getenv("LEDGERLINE_RISK_URL"); scorerURL != "" {
		opts = append(opts, httpapi.WithRiskScorer(httpapi.NewHTTPRiskScorer(scorerURL)))
	}
	api := httpapi.NewAPI(l, opts...)
	if err := http.ListenAndServe(addr, api); err != nil {
		fmt.Fprintf(os.Stderr, "ledgerline engine: %v\n", err)
		os.Exit(1)
	}
}
