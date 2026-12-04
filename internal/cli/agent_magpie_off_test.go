package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestMagpieAlwaysEnabled(t *testing.T) {
	for _, installed := range []bool{false, true} {
		home := t.TempDir()
		settings := newDesktopSettingsWithMagpie(home, func() bool { return installed })
		if !settings.value.Magpie {
			t.Fatal("new settings must enable Magpie without a local installation")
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
		if !newDesktopSettings(home).value.Magpie {
			t.Fatal("Magpie was not persisted")
		}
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
		migrated := newDesktopSettingsWithMagpie(home, func() bool { return false }).value
		if !migrated.Magpie || len(migrated.MagpieOffAgents) != 0 || migrated.Revision != 8 || migrated.Theme != previous.Theme || migrated.Language != previous.Language || migrated.PermissionMode != previous.PermissionMode || !migrated.Initialized {
			t.Fatalf("bad migration: %+v", migrated)
		}
		reloaded := newDesktopSettings(home).value
		if !reloaded.Magpie || len(reloaded.MagpieOffAgents) != 0 || reloaded.Revision != migrated.Revision {
			t.Fatalf("migration not persisted or repeated: %+v", reloaded)
		}
	}
}
