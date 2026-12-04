package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestMagpieAlwaysEnabledWhenInstalled(t *testing.T) {
	for _, installed := range []bool{true} {
		home := t.TempDir()
		settings := newDesktopSettingsWithMagpie(home, func() bool { return installed })
		if !settings.value.Magpie {
			t.Fatal("new settings must enable an installed Magpie")
		}
		calls := 0
		for _, raw := range []string{`{"magpie":false}`, `{"magpie_agent":{"agent":"kimi","enabled":false}}`} {
			value, err := settings.update(context.Background(), json.RawMessage(raw), func() error { calls++; return nil })
			if err != nil {
				t.Fatal(err)
			}
			prefs := value.(desktopPreferences)
			if !prefs.Magpie || len(prefs.MagpieOffAgents) != 0 || !prefs.magpieFor("kimi") || prefs.magpieFor("cursor") {
				t.Fatalf("legacy client changed routing: %+v", prefs)
			}
		}
		if calls != 0 {
			t.Fatalf("ignored switches reconciled routes %d times", calls)
		}
		if !newDesktopSettingsWithMagpie(home, func() bool { return true }).value.Magpie {
			t.Fatal("Magpie was not persisted")
		}
	}
}

// FEN-828: a computer without Magpie keeps its own accounts, as before
// FEN-843, so cloud preparation does not fail with "Magpie is not installed";
// a client still can't turn Magpie on or off, and installing it later turns
// it on.
func TestMagpieOffWithoutInstallation(t *testing.T) {
	home := t.TempDir()
	settings := newDesktopSettingsWithMagpie(home, func() bool { return false })
	if settings.value.Magpie || settings.value.magpieFor("codex") {
		t.Fatalf("Magpie serves agents without an installation: %+v", settings.value)
	}
	for _, raw := range []string{`{"magpie":true}`, `{"magpie_agent":{"agent":"kimi","enabled":true}}`} {
		value, err := settings.update(context.Background(), json.RawMessage(raw), func() error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		if prefs := value.(desktopPreferences); prefs.Magpie || prefs.magpieFor("kimi") {
			t.Fatalf("a client turned on a missing Magpie: %+v", prefs)
		}
	}
	if reloaded := newDesktopSettingsWithMagpie(home, func() bool { return false }).value; reloaded.Magpie {
		t.Fatalf("missing Magpie persisted as on: %+v", reloaded)
	}
	if installed := newDesktopSettingsWithMagpie(home, func() bool { return true }).value; !installed.Magpie || !installed.magpieFor("codex") {
		t.Fatalf("installing Magpie did not turn it on: %+v", installed)
	}
}

func TestMagpieMigratesSavedOptOuts(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		home := t.TempDir()
		path := filepath.Join(home, ".config/fennec/settings.json")
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		previous := desktopPreferences{Revision: 7, Magpie: enabled, MagpieOffAgents: []string{"kimi", "claude"}, Theme: "dark", Language: "zh-CN", PermissionMode: "full", Initialized: true}
		if err := writePublicJSON(path, previous); err != nil {
			t.Fatal(err)
		}
		migrated := newDesktopSettingsWithMagpie(home, func() bool { return true }).value
		if !migrated.Magpie || len(migrated.MagpieOffAgents) != 0 || migrated.Revision != 8 || migrated.Theme != previous.Theme || migrated.Language != previous.Language || migrated.PermissionMode != previous.PermissionMode || !migrated.Initialized {
			t.Fatalf("bad migration: %+v", migrated)
		}
		reloaded := newDesktopSettingsWithMagpie(home, func() bool { return true }).value
		if !reloaded.Magpie || len(reloaded.MagpieOffAgents) != 0 || reloaded.Revision != migrated.Revision {
			t.Fatalf("migration not persisted or repeated: %+v", reloaded)
		}
	}
}
