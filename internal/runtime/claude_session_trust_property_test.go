package runtime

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

// A Claude Code launch trusts its session folder in the profile it reads,
// finishes onboarding only through Magpie, and keeps every other profile key.
func TestPropertyClaudeLaunchTrustsSessionFolderInItsProfile(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	proptest.Run(t, 20, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		native := r.Intn(2) == 0
		if err := os.MkdirAll(filepath.Join(home, ".local/fennec"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, ".local/fennec/agent-mode.json"), []byte(fmt.Sprintf(`{"native":%v}`, native)), 0o600); err != nil {
			t.Fatal(err)
		}
		profile := filepath.Join(home, ".claude.json")
		if native {
			profile = filepath.Join(home, ".local/fennec/native/claude/.claude.json")
		}
		onboarding := proptest.Pick(r, "", "true", "false")
		extra := fmt.Sprintf("value-%d", r.Intn(1000))
		other := fmt.Sprintf("/work/other-%d", r.Intn(1000))
		if r.Intn(3) != 0 {
			doc := map[string]any{"themeChoice": extra, "projects": map[string]any{other: map[string]any{"hasTrustDialogAccepted": false, "note": extra}}}
			if onboarding != "" {
				doc["hasCompletedOnboarding"] = onboarding == "true"
			}
			raw, err := json.Marshal(doc)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(profile), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(profile, raw, 0o600); err != nil {
				t.Fatal(err)
			}
		} else {
			onboarding, extra = "", ""
		}
		id := fmt.Sprintf("%032x", r.Uint64())
		backend := &LocalRuntime{Home: home, Lookup: func(string) (string, error) { return "/usr/bin/claude", nil }, Run: func(ctx context.Context, args ...string) ([]byte, error) {
			if args[0] == "ls" {
				return []byte(`{"terminals":[]}`), nil
			}
			return json.Marshal(LocalTerminal{Address: "t1", State: "live"})
		}}
		if _, err := backend.Launch(context.Background(), LocalLaunch{ID: id, Agent: "claude", LocalDirectory: "/project", Device: "1234abcd"}); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(profile)
		if err != nil {
			t.Fatalf("native=%v: profile not written: %v", native, err)
		}
		var got struct {
			Onboarded   *bool                     `json:"hasCompletedOnboarding"`
			ThemeChoice string                    `json:"themeChoice"`
			Projects    map[string]map[string]any `json:"projects"`
		}
		if err := json.Unmarshal(b, &got); err != nil {
			t.Fatal(err)
		}
		if got.Projects[filepath.Join(home, ".fen", id)]["hasTrustDialogAccepted"] != true {
			t.Fatalf("native=%v: session folder not trusted: %s", native, b)
		}
		wantOnboarded := onboarding
		if !native {
			wantOnboarded = "true"
		}
		gotOnboarded := ""
		if got.Onboarded != nil {
			gotOnboarded = fmt.Sprint(*got.Onboarded)
		}
		if gotOnboarded != wantOnboarded {
			t.Fatalf("native=%v onboarding %q: now %q, want %q", native, onboarding, gotOnboarded, wantOnboarded)
		}
		if got.ThemeChoice != extra || extra != "" && got.Projects[other]["note"] != extra {
			t.Fatalf("native=%v: other profile keys changed: %s", native, b)
		}
	})
}
