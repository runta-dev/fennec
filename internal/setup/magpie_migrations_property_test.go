package setup

import (
	"encoding/json"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"fennec/internal/proptest"
)

// Syncing Magpie's migrations.json keeps every cloud entry, takes the local
// value for each plugin key it carries, and drops keys that are not plugin
// names.
func TestPropertyMagpieMigrationsSyncMergesPluginKeys(t *testing.T) {
	keys := []string{"devin", "grok", "kimi", "yylx", "gemini.cli", "glm-4"}
	invalid := []string{"Bad Key", "-dash", "", "UPPER"}
	proptest.Run(t, 150, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		root := filepath.Join(home, ".config/magpie")
		remote := map[string]any{}
		for _, i := range r.Perm(len(keys))[:r.Intn(len(keys)+1)] {
			remote[keys[i]] = map[string]any{"version": float64(r.Intn(5)), "done": r.Intn(2) == 0}
		}
		if r.Intn(4) > 0 {
			data, _ := json.Marshal(remote)
			if err := os.MkdirAll(root, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "migrations.json"), data, 0o600); err != nil {
				t.Fatal(err)
			}
		} else {
			remote = map[string]any{}
		}
		source := map[string]any{}
		for _, i := range r.Perm(len(keys))[:r.Intn(len(keys)+1)] {
			source[keys[i]] = map[string]any{"version": float64(10 + r.Intn(5))}
		}
		for i := r.Intn(3); i > 0; i-- {
			source[proptest.Pick(r, invalid...)] = map[string]any{"version": float64(99)}
		}
		want := map[string]any{}
		for key, value := range remote {
			want[key] = value
		}
		for key, value := range source {
			if !slices.Contains(invalid, key) {
				want[key] = value
			}
		}

		data, _ := json.Marshal(source)
		if _, err := migrateFixture(home, "migrations.json", string(data)); err != nil {
			t.Fatalf("source %s over cloud %v: %v", data, remote, err)
		}
		raw, err := os.ReadFile(filepath.Join(root, "migrations.json"))
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]any{}
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatalf("stored %s: %v", raw, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("source %s over cloud %v: stored %s, want %v", data, remote, raw, want)
		}
	})
}
