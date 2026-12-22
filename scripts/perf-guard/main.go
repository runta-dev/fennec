// perf-guard measures Fennec's Desktop, Menubar, and Mac→cloud
// network operations at the account's real size and fails when one is over its
// budget or slower than recent runs (FEN-600, FEN-648). See docs/performance-guard.md.
//
//	perf-guard desktop -binary B -fixture F -dir D -out R  (macOS)
//	perf-guard mac -ssh ALIAS -project P -out R        Mac local + Mac→cloud network times
//	perf-guard candidates -results DIR -source SHA R... metrics needing same-fixture A/B
//	perf-guard judge -results DIR -source SHA R...     budgets, p95, and regression history
//	perf-guard daemon-load-summary -out DIR -rounds N BASE SHA  daemon-load.sh table
package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: perf-guard desktop|candidates|judge ...")
		os.Exit(2)
	}
	commands := map[string]func([]string) error{
		"desktop":             desktop,
		"input":               inputBench,
		"computer-use":        computerUseBench,
		"stability":           stabilityProbe,
		"candidates":          candidates,
		"judge":               judge,
		"daemon-load-summary": daemonLoadSummary,
	}
	run, ok := commands[os.Args[1]]
	if !ok {
		fmt.Fprintln(os.Stderr, "unknown command", os.Args[1])
		os.Exit(2)
	}
	if err := run(os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "perf-guard:", err)
		os.Exit(1)
	}
}
