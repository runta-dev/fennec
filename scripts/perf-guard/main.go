// perf-guard measures Fennec's everyday operations at the account's real
// size and fails when one is over its budget or slower than recent runs
// (FEN-600). See docs/performance-guard.md.
//
//	perf-guard fixture -home H -out F     preview fixture from a board copy
//	perf-guard desktop -binary B -fixture F -dir D -out R   (macOS)
//	perf-guard board -home H -out R       cloud board times on a board copy
//	perf-guard mac -ssh ALIAS -project P -out R             the Mac's send path
//	perf-guard judge -results DIR -source SHA R...          budgets and history
package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: perf-guard fixture|desktop|board|mac|judge ...")
		os.Exit(2)
	}
	commands := map[string]func([]string) error{
		"fixture": fixture, "desktop": desktop, "board": boardBench, "mac": macProbe, "judge": judge,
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
