package cli

import (
	"context"
	"encoding/json"
	"fennec/internal/audit"
	"os"
	"path/filepath"
	"testing"
)

// Settings › Fennec Desktop (FEN-320) is off by default for new installs,
// survives restarts and updates, and migrates a pre-FEN-171 fennec_terminal=true
// opt-in when fennec_desktop has not been explicitly saved yet (FEN-575).
func TestFennecDesktopSettingDefaultsOffAndPersists(t *testing.T) {
	home := t.TempDir()
	settings := newDesktopSettings(home)
	if view := desktopSettingsResponse(home, settings.value, audit.Summary{}); view["fennec_desktop"] != false {
		t.Fatalf("a new install must start with Fennec Desktop off: %v", view["fennec_desktop"])
	}
	if _, err := settings.set(false)(context.Background(), json.RawMessage(`{"fennec_desktop":true}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := settings.set(false)(context.Background(), json.RawMessage(`{"theme":"dark"}`)); err != nil {
		t.Fatal(err)
	}
	restored := newDesktopSettings(home)
	if view := desktopSettingsResponse(home, restored.value, audit.Summary{}); view["fennec_desktop"] != true {
		t.Fatalf("Fennec Desktop did not survive a restart: %v", view["fennec_desktop"])
	}
	if _, err := restored.set(false)(context.Background(), json.RawMessage(`{"fennec_desktop":false}`)); err != nil {
		t.Fatal(err)
	}
	if newDesktopSettings(home).value.FennecDesktop {
		t.Fatal("turning Fennec Desktop off was not saved")
	}
}

func TestFennecDesktopMigratesLegacyFennecTerminalOptIn(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".config/fennec/settings.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"revision":3,"theme":"system","language":"en-US","initialized":true,"fennec_terminal":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	migrated := newDesktopSettings(home)
	if !migrated.value.FennecDesktop {
		t.Fatal("legacy fennec_terminal=true opt-in was not preserved")
	}
	// Turning Fennec Desktop off explicitly must persist and drop the legacy key.
	if _, err := migrated.set(false)(context.Background(), json.RawMessage(`{"fennec_desktop":false}`)); err != nil {
		t.Fatal(err)
	}
	if newDesktopSettings(home).value.FennecDesktop {
		t.Fatal("turning Fennec Desktop off after legacy migration did not persist")
	}
}

func TestFennecDesktopExplicitFalseOverridesLegacyFennecTerminal(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".config/fennec/settings.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"revision":3,"theme":"system","language":"en-US","initialized":true,"fennec_terminal":true,"fennec_desktop":false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if newDesktopSettings(home).value.FennecDesktop {
		t.Fatal("explicit fennec_desktop=false must not be overridden by fennec_terminal=true")
	}
}

func TestUpgradePreservesAllUserSettings(t *testing.T) {
	home := t.TempDir()
	configDir := filepath.Join(home, ".config/fennec")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Simulate a v0.5.28 settings.json with user-enabled toggles.
	if err := os.WriteFile(filepath.Join(configDir, "settings.json"), []byte(`{"revision":5,"magpie":true,"magpie_off_agents":["claude"],"no_auto_update":true,"permission_mode":"full","sandbox_mode":"full","sandbox_network":true,"theme":"dark","language":"zh-CN","initialized":true,"get_started_done":true,"fennec_desktop":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// Magpie stays on where it is installed (FEN-828).
	restored := newDesktopSettingsWithMagpie(home, func() bool { return true }).value
	if !restored.FennecDesktop || !restored.Magpie || !restored.NoAutoUpdate || restored.PermissionMode != "full" || restored.Theme != "dark" || restored.Language != "zh-CN" || !restored.GetStartedDone {
		t.Fatalf("user settings lost across upgrade: %+v", restored)
	}
	if len(restored.MagpieOffAgents) != 0 {
		t.Fatalf("legacy Magpie opt-outs were not migrated: %+v", restored.MagpieOffAgents)
	}

	// Simulate a pre-v0.5.29 desktop-settings.json (no notification_sounds field): defaults on.
	if err := os.WriteFile(filepath.Join(configDir, "desktop-settings.json"), []byte(`{"revision":3,"theme":"light","language":"zh-CN","font_size":16,"padding_x":8,"padding_y":4,"sidebar_width":280,"queue_width":300,"rail_width":340,"rail_default":320}`), 0o600); err != nil {
		t.Fatal(err)
	}
	shared := newDesktopSettings(home)
	if err := shared.shareAppearance(home); err != nil {
		t.Fatal(err)
	}
	win := newDesktopWindowSettings(home, shared).get()
	if !win.NotificationSounds || win.Theme != "light" || win.Language != "zh-CN" || win.FontSize != 16 || win.RailWidth != 340 {
		t.Fatalf("desktop window settings not preserved across upgrade: %+v", win)
	}

	// Simulate user turning notification_sounds off and upgrading again.
	if err := os.WriteFile(filepath.Join(configDir, "desktop-settings.json"), []byte(`{"notification_sounds":false,"revision":4,"theme":"light","language":"zh-CN","font_size":16,"padding_x":8,"padding_y":4,"sidebar_width":280,"queue_width":300,"rail_width":340,"rail_default":320}`), 0o600); err != nil {
		t.Fatal(err)
	}
	winOff := windowSettings(home).get()
	if winOff.NotificationSounds {
		t.Fatalf("notification_sounds=false was reset to true on upgrade: %+v", winOff)
	}
}
