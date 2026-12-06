package runtime

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// Resuming a cloud session walks its launch records back to the origin, keeps
// the original launch's Mac device whatever the board routes to now, rejects
// only another agent's history, and treats a session that never launched as
// having nothing to resume.
func TestPropertyResumeChainInheritsOriginalDevice(t *testing.T) {
	proptest.Run(t, 120, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		root := filepath.Join(home, ".local/fennec/launches")
		if err := os.MkdirAll(root, 0o700); err != nil {
			t.Fatal(err)
		}
		agent := proptest.Pick(r, "claude", "codex", "pi", "kimi")
		device := func() string { return fmt.Sprintf("%08x", r.Uint32()) }
		ids := make([]string, 1+r.Intn(4))
		for i := range ids {
			ids[i] = fmt.Sprintf("%016x%016x", r.Uint64(), r.Uint64())
		}
		missing := -1
		if r.Intn(4) == 0 {
			missing = r.Intn(len(ids))
		}
		foreign := -1
		if r.Intn(5) == 0 {
			foreign = r.Intn(len(ids))
		}
		request := LocalLaunch{ID: strings.Repeat("e", 32), ResumeFrom: ids[len(ids)-1], Agent: agent, Device: device()}
		devices := make([]string, len(ids))
		for i, id := range ids {
			record := LocalLaunch{ID: id, Agent: agent, LocalDirectory: "/"}
			if r.Intn(3) != 0 {
				record.Device = device()
			}
			devices[i] = record.Device
			if i > 0 {
				record.ResumeFrom = ids[i-1]
			}
			if i == foreign {
				record.Agent = "opencode"
			}
			if i == missing {
				continue
			}
			data, _ := json.Marshal(record)
			if err := os.WriteFile(filepath.Join(root, id+".json"), data, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		inherited, walkedTo := request.Device, -1
		for i := len(ids) - 1; i >= 0; i-- {
			if i == missing || i == foreign {
				walkedTo = i
				break
			}
			if devices[i] != "" {
				inherited = devices[i]
			}
		}
		runtime := &LocalRuntime{Home: home}
		_, _, err := runtime.resumeArguments(&request, "")
		switch {
		case walkedTo >= 0 && walkedTo == missing:
			if !errors.Is(err, ErrResumeUnavailable) {
				t.Fatalf("chain %v with %s never launched: %v", ids, ids[missing], err)
			}
		case walkedTo >= 0 && walkedTo == foreign:
			if err == nil || errors.Is(err, ErrResumeUnavailable) {
				t.Fatalf("chain %v with another agent at %s: %v", ids, ids[foreign], err)
			}
		default:
			if err != nil && !errors.Is(err, ErrResumeUnavailable) {
				t.Fatalf("chain %v: %v", ids, err)
			}
			if request.Device != inherited {
				t.Fatalf("chain %v: device %s, want the original launch's %s", ids, request.Device, inherited)
			}
		}
	})
}
