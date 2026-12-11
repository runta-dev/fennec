package cli

import (
	"testing"

	"fennec/internal/audit"
)

func TestDesktopSettingsResponseGatesAgentsWrappedToDarwin(t *testing.T) {
	previous := wrappedGOOS
	t.Cleanup(func() { wrappedGOOS = previous })
	for goos, want := range map[string]bool{"darwin": true, "linux": false, "ios": false, "windows": false} {
		wrappedGOOS = goos
		view := desktopSettingsResponse(t.TempDir(), desktopPreferences{}, audit.Summary{})
		if got := view["agents_wrapped"]; got != want {
			t.Fatalf("agents_wrapped on %s = %v, want %v", goos, got, want)
		}
	}
	wrappedGOOS = "darwin"
	viewOff := desktopSettingsResponse(t.TempDir(), desktopPreferences{NoAgentsWrapped: true}, audit.Summary{})
	if got := viewOff["agents_wrapped"]; got != false {
		t.Fatalf("agents_wrapped on darwin with NoAgentsWrapped = %v, want false", got)
	}
}

func TestDesktopSettingsResponseWrappedNeighborsIgnoreOS(t *testing.T) {
	previous := wrappedGOOS
	t.Cleanup(func() { wrappedGOOS = previous })
	cases := []struct {
		name                string
		seen, consent       bool
		generated, lastPage bool
		wantSeen            bool
	}{
		{"neither", false, false, false, false, false},
		{"opened only", true, false, false, false, false},
		{"consent only", false, true, false, false, false},
		{"opened and consented", true, true, false, false, false},
		{"generated", false, false, true, false, true},
		{"generated before the flag", false, false, false, true, true},
	}
	for _, goos := range []string{"darwin", "linux", "ios", "windows"} {
		wrappedGOOS = goos
		for _, tc := range cases {
			prefs := desktopPreferences{WrappedSeen: tc.seen, WrappedReadConsent: tc.consent, WrappedGenerated: tc.generated}
			if tc.lastPage {
				prefs.WrappedLastOutput = "/tmp/year/index.html"
			}
			view := desktopSettingsResponse(t.TempDir(), prefs, audit.Summary{})
			if got := view["wrapped_seen"]; got != tc.wantSeen {
				t.Fatalf("%s/%s: wrapped_seen = %v, want %v", goos, tc.name, got, tc.wantSeen)
			}
			if got := view["wrapped_read_consent"]; got != tc.consent {
				t.Fatalf("%s/%s: wrapped_read_consent = %v, want %v", goos, tc.name, got, tc.consent)
			}
		}
	}
}

func TestWrappedGeneratedOutlivesItsReadyRecord(t *testing.T) {
	home := t.TempDir()
	settings := newDesktopSettings(home)
	if settings.value.WrappedGenerated {
		t.Fatal("a fresh install has no generated Year")
	}
	if err := settings.setWrappedOutput("/tmp/year/index.html", "2026-12-11T22:00:00Z"); err != nil {
		t.Fatal(err)
	}
	// Not now after Regenerate clears the record; the Year was still generated.
	if err := settings.setWrappedOutput("", ""); err != nil {
		t.Fatal(err)
	}
	restored := newDesktopSettings(home)
	if !restored.value.WrappedGenerated || restored.value.WrappedLastOutput != "" {
		t.Fatalf("generated = %v, last output = %q", restored.value.WrappedGenerated, restored.value.WrappedLastOutput)
	}
	if got := desktopSettingsResponse(home, restored.value, audit.Summary{})["wrapped_seen"]; got != true {
		t.Fatalf("wrapped_seen = %v after a generated Year", got)
	}
}
