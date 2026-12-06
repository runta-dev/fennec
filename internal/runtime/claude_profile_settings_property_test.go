package runtime

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"fennec/internal/proptest"
)

// Preparing a cloud Claude Code launch leaves settings.json with commit and pull
// request attribution hidden and the bypass-permissions warning accepted, and
// keeps every other setting as it was.
func TestPropertyClaudeLaunchSettingsHideAttributionAndAcceptBypass(t *testing.T) {
	proptest.Run(t, 60, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		if err := os.MkdirAll(filepath.Join(home, ".local/fennec"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, ".local/fennec/agent-mode.json"), []byte(`{"native":false}`), 0o600); err != nil {
			t.Fatal(err)
		}
		configDir := filepath.Join(home, ".claude")
		if r.Intn(2) == 0 {
			configDir = filepath.Join(t.TempDir(), "claude-config")
			t.Setenv("CLAUDE_CONFIG_DIR", configDir)
		} else {
			t.Setenv("CLAUDE_CONFIG_DIR", "")
		}
		settings := map[string]any{}
		for range r.Intn(4) {
			settings["key"+proptest.Word(r, 6)] = proptest.Pick[any](r, true, float64(r.Intn(100)), proptest.Word(r, 8), map[string]any{"nested": proptest.Word(r, 4)})
		}
		attribution := map[string]any{}
		if r.Intn(2) == 0 {
			for _, key := range []string{"commit", "pr", "extra"} {
				if r.Intn(2) == 0 {
					attribution[key] = proptest.Pick[any](r, "", "Co-Authored-By: Someone", nil)
				}
			}
			settings["attribution"] = attribution
		}
		if r.Intn(2) == 0 {
			settings["skipDangerousModePermissionPrompt"] = r.Intn(2) == 0
		}
		existed := r.Intn(4) != 0
		if existed {
			if err := os.MkdirAll(configDir, 0o700); err != nil {
				t.Fatal(err)
			}
			data, _ := json.Marshal(settings)
			if err := os.WriteFile(filepath.Join(configDir, "settings.json"), data, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		cwd := filepath.Join(home, ".fen", fmt.Sprintf("%032x", r.Uint64()))
		if err := os.MkdirAll(cwd, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := prepareClaudeProfile(home, cwd); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(configDir, "settings.json"))
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatal(err)
		}
		if got["skipDangerousModePermissionPrompt"] != true {
			t.Fatalf("bypass warning not accepted: %s", data)
		}
		gotAttribution, _ := got["attribution"].(map[string]any)
		if gotAttribution["commit"] != "" || gotAttribution["pr"] != "" {
			t.Fatalf("attribution not hidden: %s", data)
		}
		if extra, ok := attribution["extra"]; existed && ok && !reflect.DeepEqual(gotAttribution["extra"], extra) {
			t.Fatalf("attribution.extra changed: %s", data)
		}
		for key, value := range settings {
			if existed && key != "attribution" && key != "skipDangerousModePermissionPrompt" && !reflect.DeepEqual(got[key], value) {
				t.Fatalf("setting %s changed: %s", key, data)
			}
		}
	})
}
