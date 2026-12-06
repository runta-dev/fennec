package audit

import (
	"math/rand"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// Successful no-op reachability commands never count as activity, while every
// other command, and any blocked or failed no-op, is counted.
func TestPropertyReachabilityProbesAreNeverActivity(t *testing.T) {
	proptest.Run(t, 60, func(t *testing.T, r *rand.Rand) {
		store := NewStore(t.TempDir())
		want := 0
		for range 1 + r.Intn(10) {
			pad := func() string { return proptest.Pick(r, "", " ", "\t", "  ") }
			e := Entry{Kind: proptest.Pick(r, "exec", "exec", "exec", "sftp"), SandboxMode: "workspace", Decision: "auto_sandbox"}
			probe := r.Intn(2) == 0
			if probe {
				e.Command = pad() + proptest.Pick(r, "true", ":", "/usr/bin/true", "/bin/true", "exit 0", "exit") + pad()
			} else {
				e.Command = proptest.Pick(r, "true && ", "ls ", "git status ", "exit 1", "echo ") + proptest.Word(r, 8)
			}
			switch r.Intn(4) {
			case 0:
				e.Blocked, e.ExitCode, e.Decision = true, 1, "sandbox_blocked"
			case 1:
				e.ExitCode = 1 + r.Intn(127)
			}
			if !(probe && e.Kind == "exec" && !e.Blocked && e.ExitCode == 0) {
				want++
			}
			if err := store.Record(e); err != nil {
				t.Fatal(err)
			}
		}
		result, err := store.Query(QueryOptions{Limit: MaxPageSize})
		if err != nil {
			t.Fatal(err)
		}
		if result.Summary.Total7d != want {
			t.Fatalf("counted %d entries, want %d: %+v", result.Summary.Total7d, want, result.Entries)
		}
		for _, e := range result.Entries {
			switch strings.TrimSpace(e.Command) {
			case "true", ":", "/usr/bin/true", "/bin/true", "exit 0", "exit":
				if e.Kind == "exec" && !e.Blocked && e.ExitCode == 0 {
					t.Fatalf("probe listed as activity: %+v", e)
				}
			}
		}
	})
}
