package cli

import (
	"context"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// A stale local core heals a refused terminal.run with exactly one restart
// and one more attempt; no other method ever restarts the core.
func TestPropertyStaleLocalCoreRestartsOnlyForTerminalRun(t *testing.T) {
	proptest.Run(t, 12, func(t *testing.T, r *rand.Rand) {
		dir := t.TempDir()
		restarts := filepath.Join(dir, "restarts")
		program := filepath.Join(dir, "hc")
		holder := strconv.Itoa(r.Intn(9)) + ":" + strconv.Itoa(r.Intn(99)) + ":" + proptest.Word(r, 6)
		core := strconv.Itoa(r.Intn(9)) + ":" + strconv.Itoa(r.Intn(99)) + ":" + proptest.Word(r, 6)
		refusal := `{"kind":"` + proptest.Pick(r, "unavailable", "refused") + `","message":"no holder: holder build ` + holder + ` is not current for core build ` + core + `"}`
		script := `#!/bin/sh
if [ "$1" = server ] && [ "$2" = restart ]; then echo "$HC_SESSION" >> "` + restarts + `"; exit 0; fi
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed 's/.*"id":\([0-9]*\).*/\1/')
  if [ -f "` + restarts + `" ]; then
    printf '{"jsonrpc":"2.0","id":%s,"result":{"address":"t1"}}\n' "$id"
  else
    printf '{"jsonrpc":"2.0","id":%s,"error":%s}\n' "$id" '` + refusal + `'
  fi
done
`
		if err := os.WriteFile(program, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		session := "fen-" + proptest.Word(r, 8)
		method := proptest.Pick(r, "terminal.run", "terminal.run", "terminal.kill", "terminal.write", "terminal.list")
		local := &boardLocalCore{lifetime: ctx, program: program, session: session}
		result, err := local.call(ctx, method, map[string]any{"argv": []string{"true"}})
		data, _ := os.ReadFile(restarts)
		restarted := strings.Fields(string(data))
		if method == "terminal.run" {
			if err != nil || !strings.Contains(string(result), `"t1"`) {
				t.Fatalf("terminal.run on a stale core (%s): %s %v", refusal, result, err)
			}
			if len(restarted) != 1 || restarted[0] != session {
				t.Fatalf("restarts %q, want one for %s", restarted, session)
			}
			return
		}
		if err == nil || len(restarted) != 0 {
			t.Fatalf("%s on a stale core: err %v, restarts %q", method, err, restarted)
		}
	})
}
