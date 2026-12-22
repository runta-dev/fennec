// perf-guard measures the isolated cloud browser and evaluates performance reports.
package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: perf-guard computer-use|judge ...")
		os.Exit(2)
	}
	commands := map[string]func([]string) error{
		"computer-use": computerUseBench,
		"judge":        judge,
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
