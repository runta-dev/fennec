package setup

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// The model a Magpie Kimi Code launch starts on is always one of the choices
// it lists: the configuration's default_model when that names a listed model,
// otherwise none.
func TestPropertyKimiLaunchModelIsAListedChoice(t *testing.T) {
	t.Setenv("KIMI_CODE_HOME", "")
	proptest.Run(t, 60, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		var config strings.Builder
		keys := []string{}
		for i := 0; i < 1+r.Intn(4); i++ {
			model := fmt.Sprintf("%s%d/%s", strings.ToLower(proptest.Word(r, 6)), i, strings.ToLower(proptest.Word(r, 8)))
			key := proptest.Pick(r, "magpie/"+model, model, fmt.Sprintf("native-%d", i))
			keys = append(keys, key)
			fmt.Fprintf(&config, "[models.%q]\nprovider = %q\nmodel = %q\n", key, proptest.Pick(r, "magpie", "native"), model)
			if r.Intn(2) == 0 {
				fmt.Fprintf(&config, "display_name = %q\n", proptest.Printable(r, 20))
			}
		}
		config.WriteString("[providers.magpie]\nbase_url = 'http://127.0.0.1:3425/v1'\napi_key = 'fixture'\n[providers.native]\nbase_url = 'https://example.invalid/v1'\napi_key = 'fixture'\n")
		def := proptest.Pick(r, append(keys, "", "missing/model")...)
		text := fmt.Sprintf("default_model = %q\n", def) + config.String()
		path := filepath.Join(home, ".kimi-code/config.toml")
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		state, err := magpieKimiModels(home)
		if err != nil {
			t.Fatalf("%v\n%s", err, text)
		}
		listed := map[string]bool{}
		for _, choice := range state.Models {
			listed[choice.ID] = true
		}
		if state.Model != "" && !listed[state.Model] {
			t.Fatalf("launch model %q is not among %v\n%s", state.Model, state.Models, text)
		}
		want := ""
		if def != "" && listed[def] {
			want = def
		}
		if state.Model != want {
			t.Fatalf("launch model %q, want %q\n%s", state.Model, want, text)
		}
	})
}
