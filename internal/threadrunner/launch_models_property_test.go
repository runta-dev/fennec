package threadrunner

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// A Kimi Code thread's model is accepted exactly when it is in the
// configuration its launch reads: Magpie's config.toml when Kimi runs
// through Magpie, its own account's list when it runs natively.
func TestPropertyKimiModelCheckFollowsLaunchConfiguration(t *testing.T) {
	t.Setenv("KIMI_CODE_HOME", "")
	proptest.Run(t, 25, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		native := filepath.Join(home, ".local/fennec/native/kimi")
		gateway := filepath.Join(home, ".kimi-code")
		for _, dir := range []string{native, gateway} {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		models := func(prefix string) []string {
			var out []string
			for i := 1 + r.Intn(4); i > 0; i-- {
				if id := prefix + strings.ToLower(proptest.Word(r, 10)); !slices.Contains(out, id) {
					out = append(out, id)
				}
			}
			return out
		}
		own, routed := models("kimi-code/"), models("magpie/kimi-code/")
		var config strings.Builder
		for _, id := range own {
			fmt.Fprintf(&config, "[models.'%s']\ndisplay_name = '%s'\nmodel = '%s'\nprovider = 'managed:kimi-code'\n\n", id, id, strings.TrimPrefix(id, "kimi-code/"))
		}
		if err := os.WriteFile(filepath.Join(native, "config.toml"), []byte(config.String()), 0o600); err != nil {
			t.Fatal(err)
		}
		config.Reset()
		fmt.Fprintf(&config, "default_model = '%s'\n\n[providers.magpie]\nbase_url = 'http://127.0.0.1:3425/v1'\ntype = 'kimi'\n\n", routed[0])
		for _, id := range routed {
			fmt.Fprintf(&config, "[models.'%s']\ndisplay_name = '%s'\nmodel = '%s'\nprovider = 'magpie'\n\n", id, id, strings.TrimPrefix(id, "magpie/"))
		}
		if err := os.WriteFile(filepath.Join(gateway, "config.toml"), []byte(config.String()), 0o600); err != nil {
			t.Fatal(err)
		}
		throughMagpie := r.Intn(2) == 0
		if err := os.WriteFile(filepath.Join(home, ".local/fennec/agent-mode.json"), []byte(fmt.Sprintf(`{"native":%v}`, !throughMagpie)), 0o600); err != nil {
			t.Fatal(err)
		}
		launched := own
		if throughMagpie {
			launched = routed
		}
		for _, model := range append(append([]string{"kimi-code/" + proptest.Word(r, 6) + "-unlisted"}, own...), routed...) {
			err := checkModel(home, "kimi", model)
			if want := slices.Contains(launched, model); (err == nil) != want {
				t.Fatalf("through Magpie=%v, model %q: err=%v, want accepted=%v (own %v, routed %v)", throughMagpie, model, err, want, own, routed)
			}
		}
	})
}
