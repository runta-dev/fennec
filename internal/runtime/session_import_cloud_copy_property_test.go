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

// Resuming a Mac Claude conversation in a new cloud session never writes the
// Mac copy over or beside a cloud copy that an earlier cloud session continued.
func TestPropertyMacImportNeverShadowsContinuedCloudCopy(t *testing.T) {
	proptest.Run(t, 60, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		conversation := fmt.Sprintf("%08x-%04x-4%03x-8%03x-%012x", r.Uint32(), r.Intn(1<<16), r.Intn(1<<12), r.Intn(1<<12), r.Int63n(1<<48))
		lines := func(n int, who string) []byte {
			var b strings.Builder
			for i := range n {
				fmt.Fprintf(&b, `{"type":"user","uuid":"%s-%d","message":"m%d"}`+"\n", who, i, i)
			}
			return []byte(b.String())
		}
		earlier := filepath.Join(home, ".fen", proptest.Pick(r, "brave-otter", "amber-falcon", "quiet-maple"))
		cloudCopy := lines(1+r.Intn(8), "cloud")
		existing := filepath.Join(cloudAgentHome(home, "claude"), "projects", ClaudeProjectDirectory(earlier), conversation+".jsonl")
		if err := os.MkdirAll(filepath.Dir(existing), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(existing, cloudCopy, 0o600); err != nil {
			t.Fatal(err)
		}
		launch := proptest.Pick(r, "swift-heron", "calm-badger", "bold-lynx")
		bundle := SessionImport{Version: 1, Agent: "claude", LaunchID: launch, Conversation: conversation, Marker: fmt.Sprintf("m%d", r.Intn(1000)), Files: []SessionFile{{Path: conversation + ".jsonl", Data: lines(1+r.Intn(8), "mac")}}}
		written, err := ApplySessionImport(home, bundle)
		if err != nil {
			t.Fatal(err)
		}
		shadow := filepath.Join(cloudAgentHome(home, "claude"), "projects", ClaudeProjectDirectory(filepath.Join(home, ".fen", launch)), conversation+".jsonl")
		if _, statErr := os.Stat(shadow); written != 0 || statErr == nil {
			t.Fatalf("Mac copy (%d lines) written beside the continued cloud copy (%d lines): written=%d", strings.Count(string(bundle.Files[0].Data), "\n"), strings.Count(string(cloudCopy), "\n"), written)
		}
		if data, _ := os.ReadFile(existing); string(data) != string(cloudCopy) {
			t.Fatal("continued cloud copy changed")
		}
	})
}
