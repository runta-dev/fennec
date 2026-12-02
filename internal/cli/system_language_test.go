package cli

import (
	"context"
	"encoding/json"
	"testing"
)

func TestPanelLanguageFollowsSystem(t *testing.T) {
	for tag, want := range map[string]string{
		"en-CN": "en-US", "en-US": "en-US", "en-GB": "en-GB", "en_GB.UTF-8": "en-GB",
		"zh-Hans-CN": "zh-CN", "zh_CN.UTF-8": "zh-CN", "zh-Hant-TW": "zh-TW", "zh-HK": "zh-TW",
		"ja-JP": "ja", "ko-KR": "ko", "de-DE": "en-US", "": "en-US", "C.UTF-8": "en-US",
	} {
		if got := panelLanguage(tag); got != want {
			t.Errorf("panelLanguage(%q) = %q, want %q", tag, got, want)
		}
	}
}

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
