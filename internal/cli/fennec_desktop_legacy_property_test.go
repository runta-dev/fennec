package cli

import (
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// Loading settings turns Fennec Desktop on exactly when fennec_desktop is
// saved true, or when it was never saved and a pre-FEN-171 fennec_terminal
// opt-in is true.
func TestPropertyFennecDesktopHonorsLegacyTerminalOptIn(t *testing.T) {
	proptest.Run(t, 60, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		path := filepath.Join(home, ".config/fennec/settings.json")
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		desktop := proptest.Pick(r, "", "true", "false")
		terminal := proptest.Pick(r, "", "true", "false")
		fields := []string{`"revision":3`, `"theme":"` + proptest.Pick(r, "system", "dark", "light") + `"`, `"language":"en-US"`, `"initialized":true`}
		if desktop != "" {
			fields = append(fields, `"fennec_desktop":`+desktop)
		}
		if terminal != "" {
			fields = append(fields, `"fennec_terminal":`+terminal)
		}
		if r.Intn(2) == 0 {
			fields = append(fields, `"no_auto_update":true`)
		}
		r.Shuffle(len(fields), func(i, j int) { fields[i], fields[j] = fields[j], fields[i] })
		raw := "{" + strings.Join(fields, ",") + "}"
		if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		want := desktop == "true" || desktop == "" && terminal == "true"
		if got := newDesktopSettingsWithMagpie(home, func() bool { return false }).snapshot().(desktopPreferences).FennecDesktop; got != want {
			t.Fatalf("settings %s: fennec desktop %v, want %v", raw, got, want)
		}
	})
}
