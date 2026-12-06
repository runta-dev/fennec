package runtime

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"fennec/internal/proptest"
)

// Opening a thread whose cloud copy was deleted asks the Mac for it again,
// while an existing cloud copy or a recent failed move asks nothing.
func TestPropertyChatGPTMacThreadMovesAgainOnceCloudCopyIsGone(t *testing.T) {
	requests := macRolloutRequests(t)
	iteration := 0
	proptest.Run(t, 40, func(t *testing.T, r *rand.Rand) {
		iteration++
		codexHome := t.TempDir()
		id := fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", r.Uint32(), r.Intn(1<<16), r.Intn(1<<16), r.Intn(1<<16), r.Int63n(1<<48))
		rollout := filepath.Join(codexHome, "sessions", "2026", "11", "rollout-2026-11-20T10-00-00-"+id+".jsonl")
		if err := os.MkdirAll(filepath.Dir(rollout), 0o700); err != nil {
			t.Fatal(err)
		}
		filter := NewChatGPTPathFilter(rolloutProviderConn{codexHome: codexHome}, t.TempDir(), "aabbccdd").(*chatgptPathFilter)
		open := []byte(`{"id":1,"method":"thread/resume","params":{"threadId":"` + id + `"}}`)
		var steps []string
		exists, failed, asked := false, false, 0
		plan := make([]string, 1+r.Intn(8))
		for i := range plan {
			plan[i] = proptest.Pick(r, "open", "open", "create", "delete")
		}
		if iteration%4 == 0 {
			plan = []string{"create", "open", "delete", "open"}
		}
		for _, step := range plan {
			steps = append(steps, step)
			switch step {
			case "create":
				os.WriteFile(rollout, []byte("{}\n"), 0o600)
				exists = true
			case "delete":
				os.Remove(rollout)
				exists = false
			case "open":
				filter.migrateThreads(open)
				if !exists && !failed {
					asked, failed = asked+1, true
				}
				if got := requests(id); got != asked {
					t.Fatalf("steps %v: Mac asked %d times, want %d", steps, got, asked)
				}
			}
		}
	})
}
