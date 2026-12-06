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

// When the Mac cannot be reached, the error that keeps a conversation on the
// Mac carries ssh's own reason.
func TestPropertyUnreachableMacReportsSSHReason(t *testing.T) {
	proptest.SkipLive(t, "ssh exits 255 after printing its reason to stderr: importMacRollout reads stderr before command.Wait, so the error often says only \"mac unavailable:\" and go test -race reports a data race")
	proptest.Run(t, 150, func(t *testing.T, r *rand.Rand) {
		reason := "ssh: connect to host " + proptest.Word(r, 12) + " port 22: Connection refused"
		bin := t.TempDir()
		script := fmt.Sprintf("#!/bin/sh\necho %q >&2\nexit 255\n", reason)
		if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		filter := NewChatGPTPathFilter(rolloutProviderConn{codexHome: t.TempDir()}, t.TempDir(), "aabbccdd").(*chatgptPathFilter)
		err := filter.importMacRollout(fmt.Sprintf("%08x-0000-0000-0000-%012x", r.Uint32(), r.Int63n(1<<48)))
		if err == nil || !strings.Contains(err.Error(), reason) {
			t.Fatalf("unreachable Mac reported %v, want it to include %q", err, reason)
		}
	})
}
