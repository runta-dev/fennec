package cli

import (
	"context"
	"encoding/json"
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
