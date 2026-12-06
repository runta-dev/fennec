package setup

import (
	"context"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// A local agent's model reads back from any well-formed Magpie answer: a
// gateway route without its magpie/ prefix, the agent's own plain model name
// as it is, and nothing for the default; only a malformed answer is an error.
func TestPropertyLocalMagpieModelReportsAgentsOwnModel(t *testing.T) {
	proptest.Run(t, 40, func(t *testing.T, r *rand.Rand) {
		home, bin := t.TempDir(), t.TempDir()
		t.Setenv("PATH", bin)
		t.Setenv("CODEX_HOME", "")
		t.Setenv("CLAUDE_CONFIG_DIR", "")
		agent := proptest.Pick(r, "claude", "codex", "pi")
		display := proptest.Pick(r, "Claude Code", "Codex", "Pi")
		var answer, want string
		fail := false
		switch r.Intn(4) {
		case 0:
			want = proptest.Word(r, 8) + proptest.Pick(r, "", "-4", ".5", "[1m]")
			answer = display + " model " + want
		case 1:
			want = strings.ToLower(proptest.Word(r, 6)) + "/" + proptest.Word(r, 10)
			answer = display + " model " + proptest.Pick(r, "", "magpie/") + want
		case 2:
			answer = display + " model default"
		default:
			answer, fail = proptest.Pick(r, "", "nothing useful", display+" model"), true
		}
		if err := os.WriteFile(filepath.Join(bin, "magpie"), []byte("#!/bin/sh\necho "+shellQuote(answer)+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
		got, err := LocalMagpieModel(context.Background(), home, agent)
		if fail {
			if err == nil {
				t.Fatalf("%q read as %q", answer, got)
			}
			return
		}
		if err != nil || got != want {
			t.Fatalf("%q read as %q, %v; want %q", answer, got, err, want)
		}
	})
}
