package cli

import (
	"context"
	"encoding/json"
	"math/rand"
	"testing"

	"fennec/internal/proptest"
)

// Until an Appearance choice is saved the menu bar follows the system and the
// Desktop window is dark; after one, both show the last saved choice, across
// restarts and unrelated settings changes.
func TestPropertyDesktopThemeDefaultsDarkUntilChosen(t *testing.T) {
	proptest.Run(t, 12, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		menu := newDesktopSettings(home)
		chosen := ""
		for step := range 1 + r.Intn(6) {
			switch r.Intn(4) {
			case 0:
				theme := proptest.Pick(r, "light", "dark", "system")
				if _, err := menu.set(false)(context.Background(), json.RawMessage(`{"theme":"`+theme+`"}`)); err != nil {
					t.Fatal(err)
				}
				chosen = theme
			case 1:
				language := proptest.Pick(r, "system", "en-US", "zh-CN")
				if _, err := menu.set(false)(context.Background(), json.RawMessage(`{"language":"`+language+`"}`)); err != nil {
					t.Fatal(err)
				}
			case 2:
				if _, err := menu.set(true)(context.Background(), json.RawMessage(`{}`)); err != nil {
					t.Fatal(err)
				}
			case 3:
				menu = newDesktopSettings(home)
			}
			wantMenu, wantWindow := chosen, chosen
			if chosen == "" {
				wantMenu, wantWindow = "system", "dark"
			}
			if got := menu.snapshot().(desktopPreferences).Theme; got != wantMenu {
				t.Fatalf("step %d: menu bar theme %q, want %q", step, got, wantMenu)
			}
			if got := newDesktopWindowSettings(home, menu).get().Theme; got != wantWindow {
				t.Fatalf("step %d: Desktop theme %q, want %q", step, got, wantWindow)
			}
		}
	})
}
