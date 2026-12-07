package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// FEN-29, FEN-588: a new install follows the system language ("system", so
// a later change of the Mac's language is followed too), and a saved choice
// is kept.
func TestNewSettingsStartInSystemLanguage(t *testing.T) {
	home := t.TempDir()
	if got := newDesktopSettingsWithMagpie(home, func() bool { return false }).snapshot().(desktopPreferences).Language; got != "system" {
		t.Errorf("new settings language = %q, want system", got)
	}
	settings := newDesktopSettingsWithMagpie(home, func() bool { return false })
	if _, err := settings.set(false)(context.Background(), json.RawMessage(`{"language":"zh-CN"}`)); err != nil {
		t.Fatal(err)
	}
	if got := newDesktopSettingsWithMagpie(home, func() bool { return false }).snapshot().(desktopPreferences).Language; got != "zh-CN" {
		t.Errorf("saved language replaced: %q", got)
	}
}

func TestSettingsWithoutLanguageFollowSystem(t *testing.T) {
	for _, saved := range []string{`{}`, `{"theme":"dark","initialized":true}`, `{`, `{"theme":"invalid"}`} {
		t.Run(saved, func(t *testing.T) {
			home := t.TempDir()
			path := filepath.Join(home, ".config/fennec/settings.json")
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(saved), 0600); err != nil {
				t.Fatal(err)
			}
			settings := newDesktopSettingsWithMagpie(home, func() bool { return false })
			if got := settings.value.Language; got != "system" {
				t.Fatalf("language = %q, want system", got)
			}
			if got := newDesktopWindowSettings(home, settings).get().Language; got != "system" {
				t.Fatalf("Desktop language = %q, want system", got)
			}
		})
	}
}

func TestSettingsReadFailureFollowsSystem(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".config/fennec/settings.json"), 0700); err != nil {
		t.Fatal(err)
	}
	settings := newDesktopSettingsWithMagpie(home, func() bool { return false })
	if got := settings.value.Language; got != "system" {
		t.Fatalf("language = %q, want system", got)
	}
	if got := newDesktopWindowSettings(home, settings).get().Language; got != "system" {
		t.Fatalf("Desktop language = %q, want system", got)
	}
}
