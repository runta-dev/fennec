package main

import (
	"fennec/internal/board"
	"fennec/internal/cli"
	"fennec/internal/projecticon"
	"fmt"
	"os"
)

func main() {
	board.RenderIcon = projecticon.FromSVG // `fen queue icon` (FEN-267)
	if err := cli.Run(append([]string{"fen"}, os.Args[1:]...), os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(cli.ExitCode(err))
	}
}
