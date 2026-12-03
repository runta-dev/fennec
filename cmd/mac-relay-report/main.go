package main

import (
	"fennec/internal/relayreport"
	"fmt"
	"os"
)

func main() {
	if err := relayreport.Command(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
