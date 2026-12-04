package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"

	"fennec/internal/tailnetpolicy"
)

func main() {
	inventoryPath := flag.String("inventory", "", "Authoritative tenant inventory JSON; never a client-supplied device list")
	flag.Parse()
	if err := run(*inventoryPath, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(path string, output io.Writer) error {
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open the tenant inventory: %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.Size() > 1<<20 {
		return fmt.Errorf("tenant inventory must be at most 1 MiB")
	}
	decoder := json.NewDecoder(io.LimitReader(file, 1<<20))
	decoder.DisallowUnknownFields()
	var inventory tailnetpolicy.Inventory
	if err := decoder.Decode(&inventory); err != nil {
		return fmt.Errorf("invalid tenant inventory: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return fmt.Errorf("tenant inventory must contain exactly one JSON object")
	}
	policy, err := tailnetpolicy.Generate(inventory)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	return encoder.Encode(policy)
}
