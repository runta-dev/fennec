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
		name          string
		seen, consent bool
		wantSeen      bool
	}{
		{"neither", false, false, false},
		{"seen only", true, false, true},
		{"consent only", false, true, true},
		{"both", true, true, true},
	}
	for _, goos := range []string{"darwin", "linux", "ios", "windows"} {
		wrappedGOOS = goos
		for _, tc := range cases {
			prefs := desktopPreferences{WrappedSeen: tc.seen, WrappedReadConsent: tc.consent}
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
