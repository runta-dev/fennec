package main

import (
	"errors"
	"fennec/internal/board"
	"fennec/internal/cli"
	"fennec/internal/projecticon"
	"fmt"
	"os"
)

func main() {
	board.RenderIcon = projecticon.FromSVG // `fen thread icon` (FEN-267)
	if err := cli.Run(arguments(os.Args[1:]), os.Stdout); err != nil {
		var status interface{ ExitCode() int }
		if errors.As(err, &status) {
			var noticed interface{ Notice() string }
			if errors.As(err, &noticed) {
				if text := noticed.Notice(); text != "" {
					fmt.Fprintln(os.Stderr, text)
				}
			}
			os.Exit(status.ExitCode())
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(cli.ExitCode(err))
	}
}

// arguments routes like the app's bundled fen (the repository's main.go):
// public commands go to the fen client, and the private entrypoints the
// daemon starts on itself (transport-worker under launchd, hc, workers) run
// directly. Without this, the standalone binary answered its own
// transport-worker with usage and `fen projects` waited forever (FEN-540).
func arguments(args []string) []string {
	if cli.PublicInvocation(args) {
		return append([]string{"fen"}, args...)
	}
	return args
}
