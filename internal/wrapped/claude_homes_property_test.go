package wrapped

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"fennec/internal/proptest"
)

// Claude sessions spread over every Claude home, plain or gzipped, each count
// once, with every message of their fullest copy.
func TestPropertyClaudeSessionsReadOnceFromTheirFullestCopy(t *testing.T) {
	proptest.Run(t, 12, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		config := filepath.Join(home, "elsewhere", "claude-config")
		homes := []string{filepath.Join(home, ".claude"), config}
		sessions, messages := 1+r.Intn(5), 0
		for s := 0; s < sessions; s++ {
			id := fmt.Sprintf("session-%d-%s", s, proptest.Word(r, 6))
			lines := 2 + r.Intn(5)
			messages += lines
			copies := 1 + r.Intn(3)
			fullCopy := r.Intn(copies)
			for c := 0; c < copies; c++ {
				n := lines
				if c != fullCopy {
					n = 1 + r.Intn(lines)
				}
				var b bytes.Buffer
				for i := 0; i < n; i++ {
					fmt.Fprintf(&b, `{"sessionId":%q,"uuid":"%s-%d","type":"user","timestamp":"2026-03-0%dT10:00:00Z","message":{"role":"user","content":"hello"}}`+"\n", id, id, i, 1+i%9)
				}
				data, ext := b.Bytes(), ".jsonl"
				if r.Intn(2) == 0 {
					var z bytes.Buffer
					w := gzip.NewWriter(&z)
					w.Write(data)
					w.Close()
					data, ext = z.Bytes(), ".jsonl.gz"
				}
				dir := filepath.Join(proptest.Pick(r, homes...), proptest.Pick(r, "projects/-repo-a", "projects/-repo-b/nested", "transcripts"))
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				name := fmt.Sprintf("%s-copy%d%s", id, c, ext)
				if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}
		isolateAgentHomes(t)
		t.Setenv("CLAUDE_CONFIG_DIR", config)
		got := Collect(home, Options{Year: 2026, Location: loc}).Agents["claude"]
		if got.Sessions != sessions || got.MessagesFromMe != messages {
			t.Fatalf("%d sessions and %d messages, want %d and %d", got.Sessions, got.MessagesFromMe, sessions, messages)
		}
	})
}
