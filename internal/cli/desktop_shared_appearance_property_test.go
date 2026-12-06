package cli

import (
	"context"
	"encoding/json"
	"math/rand"
	"testing"

	"fennec/internal/proptest"
)

// Desktop and the menu bar show one Appearance and one Language: after any
// sequence of changes from either side both read the latest choice.
func TestPropertyDesktopAndMenuBarShareAppearanceAndLanguage(t *testing.T) {
	themes := []string{"system", "light", "dark"}
	languages := []string{"system", "zh-CN", "zh-TW", "en-US", "en-GB", "ja", "ko"}
	proptest.Run(t, 12, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		menu := newDesktopSettingsWithMagpie(home, func() bool { return false })
		window := newDesktopWindowSettings(home, menu)
		theme, themeChosen, language := "dark", false, "system"
		for step := range 1 + r.Intn(8) {
			change := map[string]any{}
			if r.Intn(2) == 0 {
				theme, themeChosen = proptest.Pick(r, themes...), true
				change["theme"] = theme
			}
			if r.Intn(2) == 0 {
				language = proptest.Pick(r, languages...)
				change["language"] = language
			}
			fromWindow := r.Intn(2) == 0
			if fromWindow && r.Intn(2) == 0 {
				change["font_size"] = 8 + r.Intn(25)
			}
			raw, _ := json.Marshal(change)
			var err error
			if fromWindow {
				_, err = window.set(context.Background(), raw)
			} else {
				_, err = menu.set(false)(context.Background(), raw)
			}
			if err != nil {
				t.Fatalf("step %d window=%v %s: %v", step, fromWindow, raw, err)
			}
			got := window.get()
			shared := menu.snapshot().(desktopPreferences)
			if got.Theme != theme || got.Language != language || shared.Language != language || themeChosen && shared.Theme != theme {
				t.Fatalf("step %d window=%v %s: desktop %s/%s, menu bar %s/%s, want %s/%s", step, fromWindow, raw, got.Theme, got.Language, shared.Theme, shared.Language, theme, language)
			}
		}
	})
}
