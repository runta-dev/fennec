package cli

import (
	"testing"
	"testing/quick"

	"fennec/internal/audit"
	"fennec/internal/proptest"
)

// Whatever an older or hand-edited preference file holds, the settings view
// offers Wrapped only on macOS and only while it has not been switched off.
func TestPropertyWrappedOfferedOnlyOnDarwin(t *testing.T) {
	previous := wrappedGOOS
	t.Cleanup(func() { wrappedGOOS = previous })
	home := t.TempDir()
	systems := []string{"darwin", "linux", "ios", "windows", "freebsd", "android"}
	check := func(prefs desktopPreferences, system uint8) bool {
		wrappedGOOS = systems[int(system)%len(systems)]
		got := desktopSettingsResponse(home, prefs, audit.Summary{})["agents_wrapped"]
		want := wrappedGOOS == "darwin" && !prefs.NoAgentsWrapped
		if got != want {
			t.Logf("on %s with agents_wrapped=%v no_agents_wrapped=%v: got %v", wrappedGOOS, prefs.AgentsWrapped, prefs.NoAgentsWrapped, got)
		}
		return got == want
	}
	if err := quick.Check(check, proptest.Quick(t, 300)); err != nil {
		t.Fatal(err)
	}
}
