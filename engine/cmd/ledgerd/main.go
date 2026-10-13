// Command ledgerd is the Ledgerline ledger and API engine.
//
// Day 1 scaffold: no ledger logic is implemented yet. This entrypoint only
// reports its build version so the module compiles and the service can be
// wired into deployment tooling.
package main

import (
	"flag"
	"fmt"
	"os"
)

// version is overridden at build time via -ldflags "-X main.version=...".
var version = "0.1.0-dev"

func main() {
	showVersion := flag.Bool("version", false, "print the build version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("ledgerline engine %s\n", version)
		return
	}

	fmt.Fprintf(os.Stderr, "ledgerline engine %s: ledger logic not implemented yet\n", version)
}
