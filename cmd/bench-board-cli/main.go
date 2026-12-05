// Command bench-board-cli times the board commands cloud agents run as
// fresh processes (`fennec-terminal thread …`, `board-call`) on a board the
// size of a real account, comparing builds in alternating order.
//
//	go run ./cmd/bench-board-cli fixture -home /tmp/board-fixture
//	go run ./cmd/bench-board-cli run -fixture /tmp/board-fixture \
//	    -build before=origin/main -build after=HEAD -rounds 7 -out results.json
//
// See docs/benchmarks/agent-board-commands.md.
package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: bench-board-cli fixture|run [flags]")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "fixture":
		err = fixture(os.Args[2:])
	case "run":
		err = run(os.Args[2:])
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "bench-board-cli:", err)
		os.Exit(1)
	}
}
