package setup

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"fennec/internal/proptest"
)

// Syncing plugin-providers.json keeps every valid local entry in order, keeps
// the cloud's fuller model list when the local one only fell back, and keeps
// cloud-only entries after them.
func TestPropertyPluginProvidersSyncKeepsFullerCloudLists(t *testing.T) {
	type entry struct {
		ID       string   `json:"id"`
		Models   []string `json:"models"`
		FellBack bool     `json:"fellBack,omitempty"`
	}
	ids := []string{"openai", "gemini", "yylx", "kimi", "glm", "minimax"}
	list := func(r *rand.Rand, allowInvalid bool) []entry {
		out := []entry{}
		for _, i := range r.Perm(len(ids))[:r.Intn(len(ids)+1)] {
			e := entry{ID: ids[i], FellBack: r.Intn(2) == 0}
			if allowInvalid && r.Intn(6) == 0 {
				e.ID = proptest.Pick(r, "", "Bad Plugin", "-dash")
			}
			for m := r.Intn(5); m > 0; m-- {
				e.Models = append(e.Models, fmt.Sprintf("%s-model-%d", e.ID, m))
			}
			out = append(out, e)
		}
		return out
	}
	proptest.Run(t, 150, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		root := filepath.Join(home, ".config/magpie")
		remote := list(r, false)
		hasRemote := r.Intn(4) > 0
		if hasRemote {
			data, _ := json.Marshal(remote)
			if err := os.MkdirAll(root, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "plugin-providers.json"), data, 0o600); err != nil {
				t.Fatal(err)
			}
		} else {
			remote = nil
		}
		source := list(r, true)

		remoteByID := map[string]entry{}
		for _, e := range remote {
			remoteByID[e.ID] = e
		}
		want := []entry{}
		seen := map[string]bool{}
		for _, e := range source {
			if !slices.Contains(ids, e.ID) {
				continue
			}
			seen[e.ID] = true
			if rem, ok := remoteByID[e.ID]; ok && e.FellBack && !rem.FellBack && len(rem.Models) > len(e.Models) {
				want = append(want, rem)
				continue
			}
			want = append(want, e)
		}
		for _, e := range remote {
			if !seen[e.ID] {
				want = append(want, e)
			}
		}

		data, _ := json.Marshal(source)
		if _, err := migrateFixture(home, "plugin-providers.json", string(data)); err != nil {
			t.Fatalf("source %s over cloud %v: %v", data, remote, err)
		}
		raw, err := os.ReadFile(filepath.Join(root, "plugin-providers.json"))
		if err != nil {
			t.Fatal(err)
		}
		got := []entry{}
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatalf("stored %s: %v", raw, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("source %s over cloud %v: stored %s, want %v", data, remote, raw, want)
		}
	})
}
