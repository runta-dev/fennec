package setup

import (
	"context"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// Whatever a login shell prints while starting, the agent credentials it
// exports are read back exactly, including the first one in the allowlist.
func TestPropertyNativeShellEnvironmentSurvivesStartupBanner(t *testing.T) {
	for _, key := range nativeEnvKeys {
		t.Setenv(key, "")
	}
	proptest.Run(t, 30, func(t *testing.T, r *rand.Rand) {
		want := map[string]string{}
		if r.Intn(2) == 0 {
			want[nativeEnvKeys[0]] = proptest.Word(r, 30)
		}
		for i := 0; i < r.Intn(4); i++ {
			want[proptest.Pick(r, nativeEnvKeys...)] = proptest.Printable(r, 30) + proptest.Word(r, 4)
		}
		banner := strings.ReplaceAll(proptest.Text(r, 40), "\x00", "")
		if r.Intn(2) == 0 {
			banner += "\n"
		}
		var script strings.Builder
		script.WriteString("#!/bin/sh\nprintf '%s' " + shellQuote(banner) + "\n")
		for key, value := range want {
			script.WriteString("export " + key + "=" + shellQuote(value) + "\n")
		}
		script.WriteString("exec /bin/sh -c \"$2\"\n")
		shell := filepath.Join(t.TempDir(), "shell")
		if err := os.WriteFile(shell, []byte(script.String()), 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("SHELL", shell)
		got := nativeSourceEnvironment(context.Background())
		for _, key := range nativeEnvKeys {
			if got[key] != want[key] {
				t.Fatalf("banner %q: %s=%q, want %q", banner, key, got[key], want[key])
			}
		}
	})
}
