package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestInventoryStrictDecoding(t *testing.T) {
	for _, data := range []string{
		`{"administrators":["admin@example.com"],"unexpected":true}`,
		`{"administrators":["admin@example.com"]} {}`,
		`{"administrators":["admin@example.com"],"tenants":[{"id":"a","users":["*"]}]}`,
	} {
		path := filepath.Join(t.TempDir(), "inventory.json")
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		var output bytes.Buffer
		if err := run(path, &output); err == nil || output.Len() != 0 {
			t.Fatal("invalid inventory must not produce a partial policy")
		}
	}
}
