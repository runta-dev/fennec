// ios-perf-guard evaluates Fennec iOS UI and network performance benchmarks
// at realistic account scale and fails on budget overruns or sustained
// regressions across two consecutive runs (FEN-649).
//
//	ios-perf-guard judge -results DIR -source SHA report.json...
package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: ios-perf-guard judge -results DIR -source SHA report.json...")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "judge":
		if err := judge(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "ios-perf-guard:", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintln(os.Stderr, "unknown command", os.Args[1])
		os.Exit(2)
	}
}
