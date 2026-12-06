package launcher

import (
	"bytes"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"fennec/internal/proptest"
)

// A single-binary agent entry is wrapped, survives any interleaving of
// reconciles and updater rewrites without ever going missing, and removal
// leaves exactly the newest real binary and no Fennec files behind.
func TestPropertyRegularExecutableEntryWrapsAndRestores(t *testing.T) {
	proptest.Run(t, 60, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		bin := filepath.Join(home, ".local/bin")
		os.MkdirAll(bin, 0755)
		daemon := filepath.Join(home, "fen")
		os.WriteFile(daemon, []byte("#!/bin/sh\n"), 0755)
		agent := proptest.Pick(r, "kimi", "opencode")
		entry := filepath.Join(bin, agent)
		binary := func() []byte { return []byte("\x7fELF" + proptest.Text(r, 40)) }
		real := binary()
		if err := os.WriteFile(entry, real, 0755); err != nil {
			t.Fatal(err)
		}
		if r.Intn(6) == 0 {
			foreign := []byte(proptest.Word(r, 20))
			os.WriteFile(MovedName(entry), foreign, 0755)
			if err := InstallEntry(entry, daemon, agent); err == nil {
				t.Fatal("install replaced a foreign file at the kept name")
			}
			if got, _ := os.ReadFile(entry); !bytes.Equal(got, real) {
				t.Fatalf("entry changed to %q", got)
			}
			if got, _ := os.ReadFile(MovedName(entry)); !bytes.Equal(got, foreign) {
				t.Fatalf("foreign file changed to %q", got)
			}
			return
		}
		var ops []string
		for i := 1 + r.Intn(6); i > 0; i-- {
			op := proptest.Pick(r, "install", "reconcile", "update", "uninstall")
			ops = append(ops, op)
			switch op {
			case "install", "reconcile":
				var err error
				if op == "install" {
					err = InstallEntry(entry, daemon, agent)
				} else {
					err = ReconcileEntry(entry, daemon, agent)
				}
				if err != nil {
					t.Fatalf("%v: %v", ops, err)
				}
				original, err := OriginalEntry(entry)
				if err != nil {
					t.Fatalf("%v: original: %v", ops, err)
				}
				if got, _ := os.ReadFile(original); original == entry || !bytes.Equal(got, real) {
					t.Fatalf("%v: wrapper runs %s with %q, want %q", ops, original, got, real)
				}
			case "update":
				real = binary()
				if err := os.WriteFile(entry, real, 0755); err != nil {
					t.Fatal(err)
				}
			case "uninstall":
				if err := UninstallEntry(entry); err != nil {
					t.Fatalf("%v: %v", ops, err)
				}
			}
			info, err := os.Stat(entry)
			if err != nil || !info.Mode().IsRegular() || info.Mode()&0111 == 0 {
				t.Fatalf("%v: entry missing or not executable: %v", ops, err)
			}
		}
		if err := UninstallEntry(entry); err != nil {
			t.Fatalf("%v: final uninstall: %v", ops, err)
		}
		if got, _ := os.ReadFile(entry); !bytes.Equal(got, real) {
			t.Fatalf("%v: restored %q, want %q", ops, got, real)
		}
		names, _ := os.ReadDir(bin)
		var left []string
		for _, name := range names {
			left = append(left, name.Name())
		}
		if !slices.Equal(left, []string{agent}) {
			t.Fatalf("%v: left %q", ops, left)
		}
	})
}
