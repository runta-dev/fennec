package setup

import (
	"context"
	"encoding/json"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// Switching ZCode to Magpie keeps its native provider settings exactly as
// they were, and ZCode run with Magpie off on this Mac is pointed back at them.
func TestPropertyZCodeMagpieSwitchPreservesNativeSelection(t *testing.T) {
	previous := http.DefaultTransport
	http.DefaultTransport = zcodeCatalogTransport{testing: t}
	t.Cleanup(func() { http.DefaultTransport = previous })
	proptest.Run(t, 15, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("ZCODE_DATA_BASE_DIR", "")
		t.Setenv("PATH", filepath.Join(home, "bin"))
		native := map[string]any{"schemaVersion": float64(1 + r.Intn(3)), "config": map[string]any{
			"defaultModelSelection": map[string]any{"providerId": proptest.Pick(r, "native", "zai", "anthropic", proptest.Word(r, 8)), "modelId": proptest.Printable(r, 30)},
			proptest.Word(r, 10):    proptest.Printable(r, 40),
		}}
		if r.Intn(2) == 0 {
			native[proptest.Word(r, 6)] = []any{proptest.Multibyte(r), float64(r.Intn(100)), r.Intn(2) == 0}
		}
		raw, _ := json.Marshal(native)
		nativeFixture(t, home, ".zcode/v2/provider_config.json", string(raw))
		script := "#!/bin/sh\n[ \"$*\" = 'zcode provider magpie' ] || exit 1\n/bin/cat > \"$HOME/.zcode/v2/provider_config.json\" <<'JSON'\n" + zcodeSelectionFixture + "\nJSON\n"
		nativeFixture(t, home, "bin/magpie", script)
		if err := os.Chmod(filepath.Join(home, "bin/magpie"), 0o700); err != nil {
			t.Fatal(err)
		}
		for range 1 + r.Intn(3) {
			if err := ConfigureZCodeMagpie(context.Background(), home, proptest.Pick(r, "vendor/other", "zai/glm-5.4")); err != nil {
				t.Fatal(err)
			}
		}
		nativeFixture(t, home, ".config/fennec/settings.json", proptest.Pick(r, `{"magpie":false}`, `{"magpie":true,"magpie_off_agents":["zcode"]}`))
		env, err := ZCodeLocalEnvironment(home)
		if err != nil || len(env) != 1 || !strings.HasPrefix(env[0], "ZCODE_PERSONAL_PROVIDER_CONFIG_FILE=") {
			t.Fatalf("Magpie off: env %v, err %v", env, err)
		}
		saved, err := os.ReadFile(strings.TrimPrefix(env[0], "ZCODE_PERSONAL_PROVIDER_CONFIG_FILE="))
		var got any
		if err != nil || json.Unmarshal(saved, &got) != nil || !reflect.DeepEqual(got, any(native)) {
			t.Fatalf("Magpie off: ZCode reads %s (%v), want %s", saved, err, raw)
		}
	})
}
