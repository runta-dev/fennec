package setup

import (
	"math/rand"
	"testing"

	"fennec/internal/proptest"
)

// After any sequence of cloud sync choices, an agent's Mac sign-in is
// uploaded unless its latest choice on the current runtime is opted_out.
func TestPropertyCloudSyncUploadsUnlessOptedOut(t *testing.T) {
	agents := []string{"claude", "codex", "pi", "opencode", "kimi", "grok"}
	runtimes := []string{"runtime-a", "runtime-b"}
	proptest.Run(t, 40, func(t *testing.T, r *rand.Rand) {
		directory := t.TempDir()
		stored, choices := "", map[string]string{}
		for range 1 + r.Intn(12) {
			runtime, agent := proptest.Pick(r, runtimes...), proptest.Pick(r, agents...)
			state := proptest.Pick(r, CloudSyncOptedIn, CloudSyncOptedOut)
			if err := SetCloudSyncPreference(directory, "owner", runtime, agent, state); err != nil {
				t.Fatal(err)
			}
			if runtime != stored {
				stored, choices = runtime, map[string]string{}
			}
			choices[agent] = state
			for _, check := range runtimes {
				for _, name := range agents {
					want := true
					if check == stored && choices[name] == CloudSyncOptedOut {
						want = false
					}
					if got := ShouldSyncAgentToCloud(directory, "owner", check, "", name); got != want {
						t.Fatalf("runtime %s agent %s with choices %v on %s: sync=%v, want %v", check, name, choices, stored, got, want)
					}
				}
			}
		}
	})
}
