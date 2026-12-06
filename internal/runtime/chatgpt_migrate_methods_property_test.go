package runtime

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// macRolloutRequests puts an ssh on PATH whose Mac answers with a rollout the
// cloud rejects, and returns how many times the Mac has been asked for a
// thread's rollout.
func macRolloutRequests(t *testing.T) func(thread string) int {
	bin := t.TempDir()
	calls := filepath.Join(bin, "calls")
	script := "#!/bin/sh\necho \"$*\" >> '" + calls + "'\necho '{}'\n"
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func(thread string) int {
		data, _ := os.ReadFile(calls)
		return strings.Count(string(data), thread)
	}
}

// Only requests that open or continue one conversation ask the Mac for it;
// sidebar and listing requests that name a thread never do.
func TestPropertyChatGPTOnlyConversationOpensMigrateThreads(t *testing.T) {
	requests := macRolloutRequests(t)
	opening := []string{"thread/resume", "thread/read", "thread/turns/list", "thread/items/list", "thread/fork", "turn/start"}
	other := []string{"thread/attachment/list", "thread/list", "thread/archive", "thread/name/set", "model/list", "thread/unsubscribe"}
	proptest.Run(t, 40, func(t *testing.T, r *rand.Rand) {
		filter := NewChatGPTPathFilter(rolloutProviderConn{codexHome: t.TempDir()}, t.TempDir(), "aabbccdd").(*chatgptPathFilter)
		id := fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", r.Uint32(), r.Intn(1<<16), r.Intn(1<<16), r.Intn(1<<16), r.Int63n(1<<48))
		method := proptest.Pick(r, other...)
		migrates := r.Intn(2) == 0
		if migrates {
			method = proptest.Pick(r, opening...)
		}
		filter.migrateThreads([]byte(fmt.Sprintf(`{"id":%d,"method":%q,"params":{"threadId":%q}}`, r.Intn(100), method, id)))
		want := 0
		if migrates {
			want = 1
		}
		if got := requests(id); got != want {
			t.Fatalf("%s for %s asked the Mac %d times, want %d", method, id, got, want)
		}
	})
}
