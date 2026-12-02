package cli

import (
	"context"
	"encoding/json"
	"fennec/internal/audit"
	"os"
	"path/filepath"
	"testing"
)

// Settings › Fennec Desktop (FEN-320) is off by default, survives a restart,
// and ignores the fennec_terminal field FEN-171 stopped reading.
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

func TestFennecDesktopIgnoresStaleFennecTerminal(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".config/fennec/settings.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"revision":3,"theme":"system","language":"en-US","initialized":true,"fennec_terminal":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if newDesktopSettings(home).value.FennecDesktop {
		t.Fatal("an old fennec_terminal field turned Fennec Desktop on")
	}
}
