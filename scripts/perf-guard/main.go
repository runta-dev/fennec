// perf-guard measures Fennec's Desktop, Menubar, cloud board, and Mac→cloud
// network operations at the account's real size and fails when one is over its
// budget or slower than recent runs (FEN-600, FEN-648). See docs/performance-guard.md.
//
//	perf-guard fixture -home H -out F                  preview fixture from a board copy
//	perf-guard meta -fixture F -field project|thread   extract fixture metadata
//	perf-guard desktop -binary B -fixture F -dir D -out R  (macOS)
//	perf-guard board -home H -out R                    cloud board times on a board copy
//	perf-guard mac -ssh ALIAS -project P -out R        Mac local + Mac→cloud network times
//	perf-guard candidates -results DIR -source SHA R... metrics needing same-fixture A/B
//	perf-guard judge -results DIR -source SHA R...     budgets, p95, and regression history
//	perf-guard daemon-load-summary -out DIR -rounds N BASE SHA  daemon-load.sh table
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: perf-guard fixture|meta|desktop|board|mac|candidates|judge ...")
		os.Exit(2)
	}
	commands := map[string]func([]string) error{
		"fixture":             fixture,
		"meta":                fixtureMeta,
		"desktop":             desktop,
		"input":               inputBench,
		"board":               boardBench,
		"computer-use":        computerUseBench,
		"mac":                 macProbe,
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

func fixtureMeta(args []string) error {
	fs := flag.NewFlagSet("meta", flag.ExitOnError)
	path := fs.String("fixture", "", "fixture JSON path")
	field := fs.String("field", "project", "field to print: project or thread")
	fs.Parse(args)
	if *path == "" {
		return fmt.Errorf("-fixture is required")
	}
	raw, err := os.ReadFile(*path)
	if err != nil {
		return err
	}
	var doc struct {
		PerfGuard struct {
			Project string `json:"project"`
			Threads []int  `json:"threads"`
		} `json:"perf_guard"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return err
	}
	switch *field {
	case "project":
		fmt.Println(doc.PerfGuard.Project)
	case "thread":
		if len(doc.PerfGuard.Threads) > 0 {
			fmt.Println(doc.PerfGuard.Threads[0])
		} else {
			fmt.Println(0)
		}
	default:
		return fmt.Errorf("unknown field %q", *field)
	}
	return nil
}
