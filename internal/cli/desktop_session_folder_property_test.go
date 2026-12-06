package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"fennec/internal/proptest"
)

// Every Claude session the desktop starts gets its own folder under
// ~/.fen/desktop-sessions that Claude's profile trusts, while other agents
// keep the home folder and malformed names are refused.
func TestPropertyDesktopClaudeSessionsStartInTrustedFolders(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("SHELL", "sh")
	proptest.Run(t, 30, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		var made []string
		for range 1 + r.Intn(4) {
			agent := proptest.Pick(r, "claude", "claude", "codex", "pi")
			name := fmt.Sprintf("desktop-%d", r.Int63n(1e12))
			bad := r.Intn(5) == 0
			if bad {
				name = proptest.Pick(r, "", "../x", "desktop-1/../..", "other", "desktop-"+proptest.Word(r, 4)+"x")
			}
			dir, err := desktopLocalFolder(context.Background(), home, agent, name)
			switch {
			case agent != "claude":
				if err != nil || dir != "" {
					t.Fatalf("%s %q: folder %q %v, want the home folder", agent, name, dir, err)
				}
			case bad:
				if err == nil {
					t.Fatalf("accepted session name %q: %q", name, dir)
				}
			default:
				if err != nil || dir != filepath.Join(home, ".fen", "desktop-sessions", name) {
					t.Fatalf("claude %q: folder %q %v", name, dir, err)
				}
				made = append(made, dir)
			}
		}
		if len(made) == 0 {
			return
		}
		data, err := os.ReadFile(filepath.Join(home, ".claude.json"))
		if err != nil {
			t.Fatal(err)
		}
		var profile struct {
			Projects map[string]struct {
				Trusted bool `json:"hasTrustDialogAccepted"`
			} `json:"projects"`
		}
		if err := json.Unmarshal(data, &profile); err != nil {
			t.Fatal(err)
		}
		for _, dir := range made {
			if info, err := os.Stat(dir); err != nil || !info.IsDir() || !profile.Projects[dir].Trusted {
				t.Fatalf("session folder %s not made or not trusted: %v %s", dir, err, data)
			}
		}
	})
}
